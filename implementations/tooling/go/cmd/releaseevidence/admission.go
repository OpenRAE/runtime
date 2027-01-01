package main

import (
	"context"
	"encoding/json"
	"slices"

	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/OpenRAE/rae/implementations/go/base/ingress"
)

func protectedIdentity(id releaseIdentity) error {
	ref := sourceRef(id)
	if id.Repository != runtimeRepository || (ref != "refs/heads/dev" && ref != "refs/heads/main") || (id.WorkflowRef != id.Repository+"/.github/workflows/ci.yml@"+ref && id.WorkflowRef != id.Repository+"/.github/workflows/release-please.yml@refs/heads/main") || id.SourceSHA != id.WorkflowSHA {
		return refuse(runIdentityMismatchCode)
	}
	return nil
}

// deriveGitSDL selects lock bytes from the commit. The candidate work tree and
// the downloaded source archive cannot supply the dependency identity.
func deriveGitSDL(ctx context.Context, opts options, p releaseProfile) (sdlIdentity, error) {
	scratch, err := os.MkdirTemp("", "runtime-admission-source-")
	if err != nil {
		return sdlIdentity{}, refuse(outputUnavailableCode)
	}
	defer func() { _ = os.RemoveAll(scratch) }()
	root, err := openDirectory(scratch)
	if err != nil {
		return sdlIdentity{}, err
	}
	defer func() { _ = root.Close() }()
	if err = root.MkdirAll(p.ModuleDir, 0700); err != nil {
		return sdlIdentity{}, refuse(outputUnavailableCode)
	}
	for _, name := range []string{p.ModuleDir + "/go.mod", p.ModuleDir + "/go.sum", "go.work", p.ModuleDir + "/go.work"} {
		if err = copyGitLock(ctx, opts, root, p.ModuleDir, name); err != nil {
			return sdlIdentity{}, err
		}
	}
	return deriveSDL(ctx, scratch, p.SDL, opts.launch || opts.releaseID != "", opts.sdlSource)
}

func admittedInputs(opts options, id releaseIdentity, p releaseProfile, policy map[string]string) (releaseIndex, []asset, error) {
	var index releaseIndex
	root, err := openDirectory(opts.evidence)
	if err != nil {
		return index, nil, err
	}
	defer func() { _ = root.Close() }()
	index, err = readCheckedIndex(root, id, p, policy)
	if err != nil {
		return index, nil, err
	}
	names, err := expectedNames(p, id.Tag)
	if err != nil {
		return index, nil, err
	}
	want := requiredEvidence(names)
	want[indexFilename] = true
	if err = exactDirectory(root, want, "admission-unexpected-evidence"); err != nil {
		return index, nil, err
	}
	dist, err := openDirectory(opts.dist)
	if err != nil {
		return index, nil, err
	}
	defer func() { _ = dist.Close() }()
	want = map[string]bool{}
	assets := []asset{}
	for _, s := range index.Subjects {
		want[s.File.Filename] = true
		if err = matchAsset(dist, s.File, "admission-subject-missing", "admission-subject-digest-mismatch"); err != nil {
			return index, nil, err
		}
		assets = append(assets, s.File)
	}
	if err = exactDirectory(dist, want, "admission-unexpected-distribution"); err != nil {
		return index, nil, err
	}
	for _, a := range index.Evidence {
		if err = matchAsset(root, a, "admission-evidence-missing", "admission-evidence-digest-mismatch"); err != nil {
			return index, nil, err
		}
		assets = append(assets, a)
	}
	a, err := fileIdentity(root, indexFilename)
	if err != nil {
		return index, nil, err
	}
	assets = append(assets, a)
	sortAssets(assets)
	return index, assets, nil
}

func protectedOperation(ctx context.Context, opts options, id releaseIdentity, p releaseProfile, policy map[string]string) error {
	return protectedOperationUsing(ctx, opts, id, p, policy, runVerifier)
}

func protectedOperationUsing(ctx context.Context, opts options, id releaseIdentity, p releaseProfile, policy map[string]string, run func(context.Context, []string) ([]byte, error)) error {
	if err := protectedIdentity(id); err != nil {
		return err
	}
	sdl, err := deriveGitSDL(ctx, opts, p)
	if err != nil {
		return err
	}
	index, assets, err := admittedInputs(opts, id, p, policy)
	if err != nil {
		return err
	}
	inventory := ""
	for _, a := range assets {
		if a.Filename == inventoryFilename {
			inventory = a.SHA256
		}
	}
	predicate := releasePredicate(id, sdl, policy, inventory)
	if opts.command == predicateOperation {
		// This path checks data only. It never builds or runs a candidate.
		root, e := openDirectory(filepath.Dir(opts.predicate))
		if e != nil {
			return e
		}
		defer func() { _ = root.Close() }()
		return writeNewJSON(root, filepath.Base(opts.predicate), predicate)
	}
	if err = checkUnsigned(ctx, opts, id, p, policy); err != nil {
		return err
	}
	if err = checkProducers(ctx, id, run); err != nil {
		return err
	}
	expected := attestationExpectation{identity: id, profile: p, predicate: predicate}
	if err = verifyAttestedAssets(ctx, opts, index, assets, expected, run); err != nil {
		return err
	}
	// Detect replacement during the verifier calls before writing authority.
	_, current, err := admittedInputs(opts, id, p, policy)
	if err != nil {
		return err
	}
	if !slices.Equal(assets, current) {
		return refuse("admission-evidence-digest-mismatch")
	}
	id.ReleaseID = opts.releaseID
	return writeAdmission(ctx, opts.admission, admissionRecord{Release: id, Policy: policy, SDL: sdl, Assets: assets})
}

func checkProducers(ctx context.Context, id releaseIdentity, run func(context.Context, []string) ([]byte, error)) error {
	if !regexp.MustCompile(`^[1-9][0-9]*$`).MatchString(id.RunID) || !regexp.MustCompile(`^[1-9][0-9]*$`).MatchString(id.RunAttempt) {
		return refuse(runIdentityMismatchCode)
	}
	data, err := run(ctx, []string{"api", "repos/" + id.Repository + "/actions/runs/" + id.RunID + "/attempts/" + id.RunAttempt + "/jobs?per_page=100"})
	if err != nil {
		return err
	}
	if _, err = ingress.Parse(data, ingress.Limits{MaxBytes: verifierLimit, MaxDepth: 512}, ingress.Object); err != nil {
		return refuse("verifier-output-unparsable")
	}
	var result struct {
		Total int           `json:"total_count"`
		Jobs  []producerJob `json:"jobs"`
	}
	if json.Unmarshal(data, &result) != nil || result.Total != len(result.Jobs) {
		return refuse(runIdentityMismatchCode)
	}
	required := requiredProducers(id)
	for _, j := range result.Jobs {
		if _, ok := required[j.Name]; !ok {
			continue
		}
		if required[j.Name] || !j.matches(id) {
			return refuse("admission-producer-unavailable")
		}
		required[j.Name] = true
	}

	for _, found := range required {
		if !found {
			return refuse("admission-producer-unavailable")
		}
	}
	return nil
}

func copyGitLock(ctx context.Context, opts options, root *os.Root, moduleDir, name string) error {
	tree, e := execute(ctx, "git", opts.candidate, []string{"ls-tree", opts.sourceSHA, "--", name}, releaseEnvironment(false), evidenceLimit)
	if e != nil {
		return e
	}
	if strings.HasSuffix(name, "go.work") {
		if len(tree) != 0 {
			return refuse("release-sdl-workspace")
		}
		return nil
	}
	fields := strings.Fields(string(tree))
	if len(fields) != 4 || fields[0] != "100644" || fields[1] != gitBlob || fields[3] != name {
		return refuse(sourceUnavailableCode)
	}
	data, e := execute(ctx, "git", opts.candidate, []string{"cat-file", gitBlob, fields[2]}, releaseEnvironment(false), evidenceLimit)
	if e != nil {
		return e
	}
	moduleRoot, e := root.OpenRoot(moduleDir)
	if e != nil {
		return refuse(pathUnsafeCode)
	}
	e = writeNew(moduleRoot, filepath.Base(name), data)
	_ = moduleRoot.Close()
	if e != nil {
		return e
	}
	return nil
}

func readCheckedIndex(root *os.Root, id releaseIdentity, p releaseProfile, policy map[string]string) (releaseIndex, error) {
	var index releaseIndex
	data, err := readDocument(root, indexFilename, "admission-evidence-oversized", "evidence-index-unparsable")
	if err != nil {
		return index, err
	}
	if err = decodeDocument(data, &index); err != nil {
		return index, err
	}
	if index.Release != id {
		return index, refuse(runIdentityMismatchCode)
	}
	if !maps.Equal(index.Policy, policy) {
		return index, refuse("admission-policy-hash-mismatch")
	}
	if err = validateIndex(index, p); err != nil {
		return index, err
	}
	return index, nil
}

type attestationExpectation struct {
	identity  releaseIdentity
	profile   releaseProfile
	predicate any
}

func verifyAttestedAssets(ctx context.Context, opts options, index releaseIndex, assets []asset, expected attestationExpectation, run func(context.Context, []string) ([]byte, error)) error {
	for _, a := range assets {
		directory := opts.evidence
		for _, s := range index.Subjects {
			if s.File.Filename == a.Filename {
				directory = opts.dist
			}
		}
		data, e := run(ctx, verifyArguments(filepath.Join(directory, a.Filename), expected.identity))
		if e != nil {
			return e
		}
		if e = verifyStatement(data, expected.identity, a, expected.predicate, expected.profile); e != nil {
			return e
		}
	}
	return nil
}

type producerJob struct {
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	SHA        string `json:"head_sha"`
	RunID      int64  `json:"run_id"`
	Attempt    int    `json:"run_attempt"`
}

func (j producerJob) matches(id releaseIdentity) bool {
	return j.Status == "completed" && j.Conclusion == "success" && j.SHA == id.SourceSHA && strconv.FormatInt(j.RunID, 10) == id.RunID && strconv.FormatInt(int64(j.Attempt), 10) == id.RunAttempt
}

func requiredProducers(id releaseIdentity) map[string]bool {
	if id.WorkflowRef == id.Repository+"/.github/workflows/release-please.yml@refs/heads/main" {
		return map[string]bool{"release-go / release-build / build": false, "release-go / release-build / check": false, "release-go / release-admit / attest": false}
	}
	return map[string]bool{"release-build / build": false, "release-build / check": false, "release-admit / attest": false}
}
