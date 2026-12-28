package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func admissionIdentity() releaseIdentity {
	sha := strings.Repeat("a", 40)
	return releaseIdentity{Repository: "OpenRAE/runtime", SourceSHA: sha, WorkflowSHA: sha, WorkflowRef: "OpenRAE/runtime/.github/workflows/ci.yml@refs/heads/dev", RunID: "42", RunAttempt: "1", Tag: "implementations/go/v0.1.0"}
}
func TestNativeVerifierPinsSourceAndSigner(t *testing.T) {
	id := admissionIdentity()
	args := verifyArguments("/tmp/a b;unused", id)
	for _, pair := range [][2]string{{"--source-digest", id.SourceSHA}, {"--signer-digest", id.WorkflowSHA}, {"--cert-oidc-issuer", "https://token.actions.githubusercontent.com"}, {"--signer-workflow", "OpenRAE/runtime/.github/workflows/go-release.yml"}, {"--source-ref", "refs/heads/dev"}, {"--predicate-type", provenanceType}} {
		i := slices.Index(args, pair[0])
		if i < 0 || i+1 >= len(args) || args[i+1] != pair[1] {
			t.Fatalf("missing pinned argument %v: %v", pair, args)
		}
	}
}
func signedFixture(t *testing.T) (map[string]any, releaseIdentity, asset, any) {
	t.Helper()
	id := admissionIdentity()
	p := reviewedProfile(t)
	a := asset{Filename: indexFilename, Size: 2, SHA256: strings.Repeat("b", 64)}
	predicate := releasePredicate(id, p.SDL, map[string]string{"policy": strings.Repeat("c", 64)}, strings.Repeat("d", 64))
	cert := map[string]any{"issuer": "https://token.actions.githubusercontent.com", "sourceRepositoryURI": "https://github.com/" + id.Repository, "sourceRepositoryDigest": id.SourceSHA, "sourceRepositoryRef": "refs/heads/dev", "buildSignerURI": "https://github.com/" + id.Repository + "/" + nativeWorkflow + "@refs/heads/dev", "buildSignerDigest": id.WorkflowSHA, "buildConfigURI": "https://github.com/" + id.WorkflowRef, "buildConfigDigest": id.WorkflowSHA, "runInvocationURI": "https://github.com/" + id.Repository + "/actions/runs/42/attempts/1"}
	statement := map[string]any{"_type": "https://in-toto.io/Statement/v1", "predicateType": provenanceType, "subject": []any{map[string]any{"name": a.Filename, "digest": map[string]string{"sha256": a.SHA256}}}, "predicate": predicate}
	return map[string]any{"signature": map[string]any{"certificate": cert}, "statement": statement}, id, a, predicate
}
func encodeVerification(t *testing.T, v map[string]any) []byte {
	t.Helper()
	b, e := json.Marshal([]any{map[string]any{"verificationResult": v}})
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func TestNativeVerifiedStatementBindsCandidateRunAndSubject(t *testing.T) {
	v, id, a, p := signedFixture(t)
	if e := verifyStatement(encodeVerification(t, v), id, a, p, reviewedProfile(t)); e != nil {
		t.Fatal(e)
	}
	checkCertificateMutations(t, v, id, a, p)
	for _, field := range []string{"source", "attempt", "subject", "predicate", "sdl"} {
		t.Run(field, func(t *testing.T) {
			expected := id
			record := a
			predicate := p
			switch field {
			case "source":
				expected.SourceSHA = strings.Repeat("f", 40)
			case "attempt":
				expected.RunAttempt = "2"
			case "subject":
				record.SHA256 = strings.Repeat("f", 64)
			case "predicate":
				predicate = map[string]any{}
			case "sdl":
				sdl := reviewedProfile(t).SDL
				sdl.SchemaSHA256 = strings.Repeat("f", 64)
				predicate = releasePredicate(id, sdl, map[string]string{"policy": strings.Repeat("c", 64)}, strings.Repeat("d", 64))
			}
			want := runIdentityMismatchCode
			if field == "subject" {
				want = "admission-subject-digest-mismatch"
			}
			if e := verifyStatement(encodeVerification(t, v), expected, record, predicate, reviewedProfile(t)); failureCode(e) != want {
				t.Fatal("wrong statement refusal", e)
			}
		})
	}
	for _, tc := range []struct{ data, code string }{
		{"", "verifier-output-unparsable"},
		{`[]`, "verifier-no-attestation"},
		{`[{},{}]`, "verifier-identity-absent"},
		{`[{}]`, "verifier-identity-absent"},
		{`[{"verificationResult":{},"verificationResult":{}}]`, "verifier-output-unparsable"},
		{strings.Repeat(" ", verifierLimit+1), "verifier-output-oversized"},
	} {
		if e := verifyStatement([]byte(tc.data), id, a, p, reviewedProfile(t)); failureCode(e) != tc.code {
			t.Fatal("wrong verifier output refusal", e)
		}
	}
}
func TestRuntimeReplay(t *testing.T) { TestNativeVerifiedStatementBindsCandidateRunAndSubject(t) }
func TestRuntimeFreshStage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "admission.json")
	record := admissionRecord{Release: admissionIdentity(), SDL: reviewedProfile(t).SDL, Assets: []asset{{Filename: indexFilename, Size: 2, SHA256: strings.Repeat("a", 64)}}}
	if e := writeAdmission(t.Context(), path, record); e != nil {
		t.Fatal(e)
	}
	data, e := readTestFile(t, filepath.Dir(path), filepath.Base(path))
	if e != nil || !json.Valid(data) {
		t.Fatalf("handoff: %s %v", data, e)
	}
	if e = writeAdmission(t.Context(), path, record); failureCode(e) != outputUnavailableCode {
		t.Fatal("wrong existing output refusal", e)
	}
	got, e := readTestFile(t, filepath.Dir(path), filepath.Base(path))
	if e != nil || !bytes.Equal(got, data) {
		t.Fatal("foreign output changed")
	}
	entries, e := os.ReadDir(filepath.Dir(path))
	if e != nil || len(entries) != 1 {
		t.Fatal("stage retained", e)
	}
}
func TestRuntimePartialStage(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	path := filepath.Join(t.TempDir(), "admission.json")
	if e := writeAdmission(ctx, path, admissionRecord{}); !errors.Is(e, context.Canceled) {
		t.Fatal("wrong cancellation error", e)
	}
	if _, e := os.Stat(path); !os.IsNotExist(e) {
		t.Fatal("partial authorization exists")
	}
	if e := writeAdmission(t.Context(), filepath.Join(t.TempDir(), "missing", "admission.json"), admissionRecord{}); failureCode(e) != pathUnsafeCode {
		t.Fatal("wrong missing parent refusal", e)
	}
}
func TestNativeHandoffExistsOnlyAfterAdmission(t *testing.T) {
	TestRuntimePartialStage(t)
	TestRuntimeFreshStage(t)
}
func TestRuntimeAdmissionOptions(t *testing.T) {
	opts := options{repo: ".", candidate: ".", dist: "dist", evidence: "evidence"}
	id := admissionIdentity()
	args := append(commandTestArgs("verify", opts, id), "--emit-admission", "admission.json")
	if _, e := parseOptions(args); e != nil {
		t.Fatal(e)
	}
	for _, extra := range [][]string{{"--release-id", ""}, {"--release-id", "0"}, {"--release-id", "-1"}, {"--release-id", "1;bad"}, {"--emit-predicate", "other"}} {
		if _, e := parseOptions(append(slices.Clone(args), extra...)); failureCode(e) != profileInvalidCode {
			t.Fatal("wrong flag refusal", extra, e)
		}
	}
	if _, e := parseOptions(args[:len(args)-2]); failureCode(e) != profileInvalidCode {
		t.Fatal("wrong missing handoff refusal", e)
	}
}

func TestRuntimePolicyHash(t *testing.T) {
	opts, id, p, initialPolicy := releaseBuildFixture(t)
	if id.SourceSHA == "" || p.Repository == "" || len(initialPolicy) == 0 {
		t.Fatal("incomplete fixture")
	}
	root, e := openDirectory(opts.repo)
	if e != nil {
		t.Fatal(e)
	}
	defer func() { _ = root.Close() }()
	policy, e := policyIdentity(root)
	if e != nil {
		t.Fatal(e)
	}
	if policy["tools/build-checks.sh"] == "" {
		t.Fatal("bootstrap script is outside policy hash")
	}
	names := []string{}
	for name := range policy {
		if name != "tooling_sha256" {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	var text strings.Builder
	for _, name := range names {
		text.WriteString(policy[name] + "  " + name + "\n")
	}
	if policy["tooling_sha256"] != digestBytes([]byte(text.String())) {
		t.Fatal("missing canonical tooling policy hash")
	}
}
func TestRuntimeNoSecrets(t *testing.T) {
	TestRuntimeProcessEnvironment(t)
}

func admissionFileFixture(t *testing.T) (options, releaseIdentity, releaseProfile, map[string]string, map[string]string, func()) {
	t.Helper()
	opts, id, p, policy := releaseBuildFixture(t)
	if e := os.Mkdir(opts.dist, 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.Mkdir(opts.evidence, 0700); e != nil {
		t.Fatal(e)
	}
	names, e := expectedNames(p, id.Tag)
	if e != nil {
		t.Fatal(e)
	}
	index := releaseIndex{Schema: indexSchema, Release: id, Policy: policy}
	for role, name := range names {
		data := []byte(name)
		writeFixture(t, filepath.Join(opts.dist, name), data)
		s := subject{Role: role, File: asset{Filename: name, Size: int64(len(data)), SHA256: digestBytes(data)}}
		if role != sourceRole {
			s.Executable = &asset{Filename: p.Binary, Size: 1, SHA256: strings.Repeat("a", 64)}
		}
		index.Subjects = append(index.Subjects, s)
	}
	for name := range requiredEvidence(names) {
		data := []byte("{}")
		writeFixture(t, filepath.Join(opts.evidence, name), data)
		index.Evidence = append(index.Evidence, asset{Filename: name, Size: int64(len(data)), SHA256: digestBytes(data)})
	}
	writeIndex := func() {
		t.Helper()
		data, e := json.Marshal(index)
		if e != nil {
			t.Fatal(e)
		}
		writeFixture(t, filepath.Join(opts.evidence, indexFilename), data)
	}
	writeIndex()
	if _, assets, e := admittedInputs(opts, id, p, policy); e != nil || len(assets) != 6 {
		t.Fatal("complete set refused", e)
	}
	return opts, id, p, policy, names, writeIndex
}
func TestNativeAdmissionCompleteSet(t *testing.T) {
	opts, id, p, policy, names, writeIndex := admissionFileFixture(t)

	for _, kind := range []string{"repository", "policy", "subject", "missing", "extra", "index"} {
		t.Run(kind, func(t *testing.T) {
			local := opts
			expected := id
			trusted := maps.Clone(policy)
			switch kind {
			case "repository":
				expected.Repository = "foreign"
			case "policy":
				trusted["foreign"] = "changed"
			case "subject":
				writeFixture(t, filepath.Join(opts.dist, names[sourceRole]), []byte("changed"))
				defer writeFixture(t, filepath.Join(opts.dist, names[sourceRole]), []byte(names[sourceRole]))
			case "missing":
				local.dist = t.TempDir()
			case "extra":
				writeFixture(t, filepath.Join(opts.evidence, "foreign"), nil)
				defer func() { _ = os.Remove(filepath.Join(opts.evidence, "foreign")) }()
			case "index":
				writeFixture(t, filepath.Join(opts.evidence, indexFilename), []byte(`{}`))
				defer writeIndex()
			}
			want := map[string]string{"repository": runIdentityMismatchCode, "policy": "admission-policy-hash-mismatch", "subject": "admission-subject-digest-mismatch", "missing": "admission-subject-missing", "extra": "admission-unexpected-evidence", "index": runIdentityMismatchCode}[kind]
			if _, _, e := admittedInputs(local, expected, p, trusted); failureCode(e) != want {
				t.Fatal("wrong admission input refusal", e)
			}
		})
	}
}

func TestRuntimeGitIdentityIgnoresWorktree(t *testing.T) {
	candidate, sdl, source := sdlFixture(t, true)
	gitFixture(t, candidate, "init", "-q")
	gitFixture(t, candidate, "add", ".")
	gitFixture(t, candidate, "commit", "-qm", "fixture")
	sha := gitFixture(t, candidate, "rev-parse", "HEAD")
	p := reviewedProfile(t)
	p.SDL = sdl
	opts := options{candidate: candidate, sourceSHA: sha, sdlSource: source}
	writeFixture(t, filepath.Join(candidate, "implementations/go/go.mod"), []byte("hostile worktree"))
	if _, e := deriveSDL(t.Context(), candidate, sdl, false, source); failureCode(e) != "release-sdl-locks-invalid" {
		t.Fatal("wrong worktree refusal", e)
	}
	if got, e := deriveGitSDL(t.Context(), opts, p); e != nil || got != sdl {
		t.Fatal("Git identity failed", e)
	}
	writeSDLProduct(t, candidate, sdl)
	writeFixture(t, filepath.Join(candidate, "go.work"), []byte("go 1.27.5\n"))
	gitFixture(t, candidate, "add", ".")
	gitFixture(t, candidate, "commit", "-qm", "hostile")
	opts.sourceSHA = gitFixture(t, candidate, "rev-parse", "HEAD")
	if _, e := deriveGitSDL(t.Context(), opts, p); failureCode(e) != "release-sdl-workspace" {
		t.Fatal("wrong workspace refusal", e)
	}
}

func checkCertificateMutations(t *testing.T, v map[string]any, id releaseIdentity, a asset, p any) {
	t.Helper()
	for _, field := range []string{"issuer", "sourceRepositoryURI", "sourceRepositoryDigest", "sourceRepositoryRef", "buildSignerURI", "buildSignerDigest", "buildConfigURI", "buildConfigDigest", "runInvocationURI"} {
		t.Run(field, func(t *testing.T) {
			signature, ok := v["signature"].(map[string]any)
			if !ok {
				t.Fatal("signature fixture")
			}
			cert, ok := signature["certificate"].(map[string]any)
			if !ok {
				t.Fatal("certificate fixture")
			}
			old := cert[field]
			cert[field] = "foreign"
			defer func() { cert[field] = old }()
			want := map[string]string{"issuer": "admission-attestation-foreign-producer", "sourceRepositoryURI": "verifier-identity-untrusted-host", "buildSignerURI": "verifier-identity-untrusted-host"}[field]
			if want == "" {
				want = runIdentityMismatchCode
			}
			if e := verifyStatement(encodeVerification(t, v), id, a, p, reviewedProfile(t)); failureCode(e) != want {
				t.Fatal("wrong certificate refusal", e)
			}
		})
	}
}

func TestRuntimePredicateUsesProtectedConsumer(t *testing.T) {
	opts, id, p, policy, names, rewrite := admissionFileFixture(t)
	if len(names) != 2 || rewrite == nil || p.Repository == "" || len(policy) == 0 {
		t.Fatal("incomplete fixture")
	}
	setTestIdentity(t, id)
	output := filepath.Join(t.TempDir(), "predicate.json")
	args := append(commandTestArgs(predicateOperation, opts, id), "--output", output)
	var stdout, stderr bytes.Buffer
	if code := runCommandUsing(t.Context(), args, &stdout, &stderr, opts.sdlSource); code != 0 {
		t.Fatalf("predicate status=%d %s", code, stderr.String())
	}
	data, e := readTestFile(t, filepath.Dir(output), filepath.Base(output))
	if e != nil {
		t.Fatal(e)
	}
	var predicate map[string]any
	if e = json.Unmarshal(data, &predicate); e != nil {
		t.Fatal(e)
	}
	encoded, e := json.Marshal(predicate)
	if e != nil || !bytes.Contains(encoded, []byte(p.SDL.Revision)) || !bytes.Contains(encoded, []byte(id.SourceSHA)) {
		t.Fatal("missing dependency bindings", e)
	}
	if code := runCommandUsing(t.Context(), args, &stdout, &stderr, opts.sdlSource); code != 1 {
		t.Fatal("existing output replaced", code)
	}
}

func TestRuntimeProtectedVerifyRejectsInvalidArchives(t *testing.T) {
	requireReleaseIntegration(t)
	opts, id, p, policy, _, _ := admissionFileFixture(t)
	opts.command = verifyOperation
	opts.admission = filepath.Join(t.TempDir(), "admission.json")
	if err := protectedOperation(t.Context(), opts, id, p, policy); failureCode(err) != "admission-evidence-digest-mismatch" {
		t.Fatal("wrong invalid archive refusal", err)
	}
	if _, e := os.Stat(opts.admission); !os.IsNotExist(e) {
		t.Fatal("refusal wrote handoff")
	}
}
func TestRuntimePseudoVersionAdmission(t *testing.T) {
	opts, id, p, policy := releaseBuildFixture(t)
	p.SDL.Version = pseudoSDLTestVersion
	for _, kind := range []string{"release-id", "launch"} {
		t.Run(kind, func(t *testing.T) {
			local := opts
			local.command = verifyOperation
			if kind == "release-id" {
				local.releaseID = "1"
			} else {
				local.launch = true
			}
			if e := protectedOperation(t.Context(), local, id, p, policy); failureCode(e) != "release-sdl-ineligible" {
				t.Fatal("pseudo-version launch did not reach eligibility guard", e)
			}
		})
	}
}

// admissionCheckContext gives each context check a deterministic observation.
type admissionCheckContext func() error

func (c admissionCheckContext) Err() error                { return c() }
func (admissionCheckContext) Deadline() (time.Time, bool) { return time.Time{}, false }
func (admissionCheckContext) Done() <-chan struct{}       { return nil }
func (admissionCheckContext) Value(any) any               { return nil }

func checkAdmissionStage(t *testing.T, directory string) {
	t.Helper()
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || !strings.HasPrefix(entries[0].Name(), "release-admission-") {
		t.Fatalf("private stage: %v", entries)
	}
	data, err := readTestFile(t, directory, entries[0].Name())
	if err != nil || !json.Valid(data) {
		t.Fatalf("stage=%q error=%v", data, err)
	}
}

func TestRuntimeAdmissionStageInterruption(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "admission.json")
	checks := 0
	ctx := admissionCheckContext(func() error {
		checks++
		entries, err := os.ReadDir(directory)
		if err != nil {
			t.Fatal(err)
		}
		if checks == 1 {
			if len(entries) != 0 {
				t.Fatal("stage exists before first check")
			}
			return nil
		}
		checkAdmissionStage(t, directory)
		return context.Canceled
	})
	if err := writeAdmission(ctx, path, admissionRecord{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("interruption: %v", err)
	}
	if checks != 2 {
		t.Fatalf("checks=%d; want 2", checks)
	}
	entries, err := os.ReadDir(directory)
	if err != nil || len(entries) != 0 {
		t.Fatalf("partial admission or stage retained: %v %v", entries, err)
	}
	if err = writeAdmission(t.Context(), path, admissionRecord{}); err != nil {
		t.Fatal(err)
	}
	entries, err = os.ReadDir(directory)
	if err != nil || len(entries) != 1 || entries[0].Name() != "admission.json" {
		t.Fatalf("retry: %v %v", entries, err)
	}
}
