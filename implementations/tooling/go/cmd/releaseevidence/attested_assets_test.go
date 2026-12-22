package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func signedAssetResult(t *testing.T, id releaseIdentity, a asset, predicate any) []byte {
	t.Helper()
	return signedSubjectsResult(t, id, []attestedSubject{{Name: a.Filename, Digest: map[string]string{"sha256": a.SHA256}}}, predicate)
}

func signedSubjectsResult(t *testing.T, id releaseIdentity, subjects []attestedSubject, predicate any) []byte {
	t.Helper()
	v := map[string]any{}
	signature := map[string]any{}
	v["signature"] = signature
	signature["certificate"] = map[string]string{"issuer": githubIssuer, "sourceRepositoryURI": githubURLPrefix + id.Repository, "sourceRepositoryDigest": id.SourceSHA, "sourceRepositoryRef": sourceRef(id), "buildSignerURI": githubURLPrefix + id.Repository + "/" + nativeWorkflow + "@" + sourceRef(id), "buildSignerDigest": id.WorkflowSHA, "buildConfigURI": githubURLPrefix + id.WorkflowRef, "buildConfigDigest": id.WorkflowSHA, "runInvocationURI": invocation(id)}
	v["statement"] = map[string]any{"_type": "https://in-toto.io/Statement/v1", "predicateType": provenanceType, "subject": subjects, "predicate": predicate}
	return encodeVerification(t, v)
}

func TestRuntimeAttestedAssetLoop(t *testing.T) {
	opts, id, p, policy, _, _ := admissionFileFixture(t)
	index, assets, err := admittedInputs(opts, id, p, policy)
	if err != nil {
		t.Fatal(err)
	}
	predicate := releasePredicate(id, p.SDL, policy, "inventory")
	expected := attestationExpectation{identity: id, profile: p, predicate: predicate}
	for _, kind := range []string{"success", "middle-refusal", "wrong-directory", "wrong-subject"} {
		t.Run(kind, func(t *testing.T) {
			checkAttestedLoop(t, kind, opts, index, assets, expected)
		})
	}
}

// This test needs the real sandbox. The runner replaces only the GitHub service.
func TestRuntimeProtectedVerifyConsumer(t *testing.T) {
	t.Parallel()
	requireReleaseIntegration(t)
	opts, id, p, policy := releaseBuildFixture(t)
	opts.command = verifyOperation
	if err := buildRelease(t.Context(), opts, id, p, policy); err != nil {
		t.Fatal(err)
	}
	_, assets, err := admittedInputs(opts, id, p, policy)
	if err != nil {
		t.Fatal(err)
	}
	inventory := ""
	for _, a := range assets {
		if a.Filename == inventoryFilename {
			inventory = a.SHA256
		}
	}
	predicate := releasePredicate(id, p.SDL, policy, inventory)
	expected := attestationExpectation{identity: id, profile: p, predicate: predicate}
	for _, a := range assets {
		t.Run("changed-"+a.Filename, func(t *testing.T) {
			local := copyAttestedInputs(t, opts, assets)
			t.Parallel()
			directory := local.evidence
			if strings.HasSuffix(a.Filename, ".tar.gz") {
				directory = local.dist
			}
			data, e := readTestFile(t, directory, a.Filename)
			if e != nil {
				t.Fatal(e)
			}
			path := filepath.Join(directory, a.Filename)
			writeFixture(t, path, []byte("changed"))
			t.Cleanup(func() { writeFixture(t, path, data) })
			checkProtectedVerify(t, changedAttestedInput(a), local, policy, assets, expected)
		})
	}
	for _, kind := range []string{"success", "producer", "signature", "subject", "predicate", "replacement"} {
		t.Run(kind, func(t *testing.T) {
			local := copyAttestedInputs(t, opts, assets)
			t.Parallel()
			checkProtectedVerify(t, kind, local, policy, assets, expected)
		})
	}
}

func changedAttestedInput(a asset) string {
	if a.Filename == indexFilename {
		return "changed-index"
	}
	if strings.HasSuffix(a.Filename, ".tar.gz") {
		return "changed-subject"
	}
	return "changed-evidence"
}

func checkAttestedLoop(t *testing.T, kind string, opts options, index releaseIndex, assets []asset, expected attestationExpectation) {
	t.Helper()
	f := &attestationFixture{t: t, opts: opts, id: expected.identity, assets: assets, predicate: expected.predicate, kind: kind}
	if kind == "wrong-directory" {
		index.Subjects = nil
	}
	err := verifyAttestedAssets(t.Context(), opts, index, assets, expected, f.runAsset)
	switch kind {
	case "success":
		if err != nil || f.calls != 6 {
			t.Fatalf("calls=%d err=%v", f.calls, err)
		}
	case "middle-refusal":
		if failureCode(err) != "fixture-refused" || f.calls != 3 {
			t.Fatalf("calls=%d err=%v", f.calls, err)
		}
	case "wrong-directory":
		if failureCode(err) != "fixture-wrong-directory" || f.calls == 6 {
			t.Fatalf("calls=%d err=%v", f.calls, err)
		}
	default:
		if failureCode(err) != "admission-subject-digest-mismatch" || f.calls != 1 {
			t.Fatalf("calls=%d err=%v", f.calls, err)
		}
	}
}

type attestationFixture struct {
	t         *testing.T
	opts      options
	id        releaseIdentity
	assets    []asset
	predicate any
	kind      string
	calls     int
}

func (f *attestationFixture) runAsset(_ context.Context, args []string) ([]byte, error) {
	a := f.assets[f.calls]
	f.calls++
	directory := f.opts.evidence
	if strings.HasSuffix(a.Filename, ".tar.gz") {
		directory = f.opts.dist
	}
	if !slices.Equal(args, verifyArguments(filepath.Join(directory, a.Filename), f.id)) {
		return nil, refuse("fixture-wrong-directory")
	}
	if f.kind == "middle-refusal" && f.calls == 3 {
		return nil, refuse("fixture-refused")
	}
	if f.kind == "signature" {
		return nil, refuse("fixture-signature-refused")
	}
	if f.kind == "wrong-subject" {
		a.Filename = "foreign"
	}
	if f.kind == "subject" {
		a.SHA256 = "foreign"
	}
	predicate := f.predicate
	if f.kind == "predicate" {
		predicate = map[string]any{}
	}
	if f.kind == "replacement" && f.calls == 3 {
		f.replaceInventory()
	}
	return signedAssetResult(f.t, f.id, a, predicate), nil
}

func (f *attestationFixture) replaceInventory() {
	f.t.Helper()
	data, err := readTestFile(f.t, f.opts.evidence, inventoryFilename)
	if err != nil {
		f.t.Fatal(err)
	}
	path := filepath.Join(f.opts.evidence, inventoryFilename)
	f.t.Cleanup(func() { writeFixture(f.t, path, data) })
	replacement := path + ".replacement"
	writeFixture(f.t, replacement, []byte("changed"))
	if err = os.Rename(replacement, path); err != nil {
		f.t.Fatal(err)
	}
}

func (f *attestationFixture) run(ctx context.Context, args []string) ([]byte, error) {
	if args[0] != "api" {
		return f.runAsset(ctx, args)
	}
	jobs := []producerJob{}
	for _, name := range []string{"release-build / build", "release-build / check", "release-admit / attest"} {
		jobs = append(jobs, producerJob{Name: name, Status: "completed", Conclusion: "success", SHA: f.id.SourceSHA, RunID: 1, Attempt: 1})
	}
	if f.kind == "producer" {
		jobs[1].Conclusion = "skipped"
	}
	return json.Marshal(map[string]any{"total_count": len(jobs), "jobs": jobs})
}

func checkProtectedVerify(t *testing.T, kind string, opts options, policy map[string]string, assets []asset, expected attestationExpectation) {
	t.Helper()
	local := opts
	local.admission = filepath.Join(t.TempDir(), "admission.json")
	f := &attestationFixture{t: t, opts: opts, id: expected.identity, assets: assets, predicate: expected.predicate, kind: kind}
	err := protectedOperationUsing(t.Context(), local, expected.identity, expected.profile, policy, f.run)
	if kind != "success" {
		want := map[string]string{"producer": "admission-producer-unavailable", "signature": "fixture-signature-refused", "subject": "admission-subject-digest-mismatch", "predicate": runIdentityMismatchCode, "replacement": "admission-evidence-digest-mismatch", "changed-subject": "admission-subject-digest-mismatch", "changed-evidence": "admission-evidence-digest-mismatch", "changed-index": "evidence-index-unparsable"}[kind]
		if failureCode(err) != want || !refusalOutputAbsent(t, local.admission) {
			t.Fatalf("wrong refusal or partial output: %v", err)
		}
		return
	}
	data, readErr := readTestFile(t, filepath.Dir(local.admission), filepath.Base(local.admission))
	if err != nil || readErr != nil || f.calls != 6 {
		t.Fatalf("calls=%d err=%v read=%v", f.calls, err, readErr)
	}
	var record admissionRecord
	if err = json.Unmarshal(data, &record); err != nil {
		t.Fatal(err)
	}
	if record.Release != expected.identity || record.SDL != expected.profile.SDL || !slices.Equal(record.Assets, assets) {
		t.Fatal("wrong admission")
	}
	entries, err := os.ReadDir(filepath.Dir(local.admission))
	if err != nil || len(entries) != 1 {
		t.Fatal("partial stage", err)
	}
}

func refusalOutputAbsent(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Lstat(path)
	entries, directoryErr := os.ReadDir(filepath.Dir(path))
	return errors.Is(err, os.ErrNotExist) && directoryErr == nil && len(entries) == 0
}

func TestRuntimeRefusalOutputAbsent(t *testing.T) {
	for _, kind := range []string{"absent", "file", "stage", "link"} {
		t.Run(kind, func(t *testing.T) {
			directory := t.TempDir()
			path := filepath.Join(directory, "admission.json")
			switch kind {
			case "file":
				writeFixture(t, path, []byte("authority"))
			case "stage":
				writeFixture(t, filepath.Join(directory, ".stage"), []byte("partial"))
			case "link":
				if err := os.Symlink("missing", path); err != nil {
					t.Fatal(err)
				}
			}
			if got := refusalOutputAbsent(t, path); got != (kind == "absent") {
				t.Fatalf("output absence=%v for %s", got, kind)
			}
		})
	}
}

// Each case can replace its own inputs. The built fixture stays read-only.
func copyAttestedInputs(t *testing.T, opts options, assets []asset) options {
	t.Helper()
	local := opts
	dir := t.TempDir()
	local.dist = filepath.Join(dir, "dist")
	local.evidence = filepath.Join(dir, "evidence")
	for _, a := range assets {
		source, destination := opts.evidence, local.evidence
		if strings.HasSuffix(a.Filename, ".tar.gz") {
			source, destination = opts.dist, local.dist
		}
		data, err := readTestFile(t, source, a.Filename)
		if err != nil {
			t.Fatal(err)
		}
		writeFixture(t, filepath.Join(destination, a.Filename), data)
	}
	return local
}
