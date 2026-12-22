package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRuntimeCommandFailureBoundaries(t *testing.T) {
	opts, identity, profile, _ := releaseBuildFixture(t)
	setTestIdentity(t, identity)
	for _, kind := range []string{"profile-root", "profile", "tag", "identity", "policy", "build", "check"} {
		t.Run(kind, func(t *testing.T) { checkCommandFailure(t, opts, identity, kind) })
	}
	if _, err := sourceModuleInfo(nil, []byte("invalid"), nil); failureCode(err) != "runtime-dependency-unlocked" {
		t.Fatal("wrong module refusal", err)
	}
	if _, err := sourceModuleInfo(nil, []byte("go 1.27.5\n"), nil); failureCode(err) != "runtime-dependency-unlocked" {
		t.Fatal("wrong missing module refusal", err)
	}
	if _, err := expectedNames(profile, "invalid"); failureCode(err) != "admission-release-tag-malformed" {
		t.Fatal("wrong tag refusal", err)
	}
	profile.Targets = append(profile.Targets, profile.Targets[0])
	if _, err := expectedNames(profile, identity.Tag); failureCode(err) != profileInvalidCode {
		t.Fatal("wrong duplicate target refusal", err)
	}
}

func checkCommandFailure(t *testing.T, opts options, identity releaseIdentity, kind string) {
	t.Helper()

	candidate := opts
	switch kind {
	case "profile-root":
		candidate.repo = filepath.Join(t.TempDir(), "absent")
	case "profile":
		candidate.repo = t.TempDir()
	case "tag":
		candidate.tag = "v0.1.0"
	case "identity":
		t.Setenv("GITHUB_RUN_ID", "0")
	case "policy":
		candidate.repo = t.TempDir()
		data, err := readTestFile(t, opts.repo, profilePath)
		if err != nil {
			t.Fatal(err)
		}
		writeFixture(t, filepath.Join(candidate.repo, profilePath), data)
	case "build":
		candidate.candidate = t.TempDir()
	}
	operation := "build"
	if kind == "check" {
		operation = "check"
	}
	var output, diagnostics bytes.Buffer
	args := commandTestArgs(operation, candidate, identity)
	// commandTestArgs takes source identity from the explicit identity argument.
	args = append(args, "--release-tag", candidate.tag)
	want := map[string]string{"profile-root": pathUnsafeCode, "profile": pathUnsafeCode, "tag": "admission-release-tag-malformed", "identity": "release-identity-incomplete", "policy": pathUnsafeCode, "build": "release-source-unavailable", "check": pathUnsafeCode}[kind]
	if status := runCommandUsing(t.Context(), args, &output, &diagnostics, candidate.sdlSource); status != 1 || output.Len() != 0 || !strings.Contains(diagnostics.String(), "["+want+"]") {
		t.Fatalf("status=%d stdout=%q stderr=%q", status, output.String(), diagnostics.String())
	}
}

func TestRuntimeUnsignedFailureBoundaries(t *testing.T) {
	opts, identity, profile, policy := releaseBuildFixture(t)
	names, err := expectedNames(profile, identity.Tag)
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"dist", "evidence", "tag", "missing", "extra", "source"} {
		t.Run(kind, func(t *testing.T) { checkUnsignedFailure(t, opts, identity, profile, policy, names, kind) })
	}
}

func checkUnsignedFailure(t *testing.T, opts options, identity releaseIdentity, profile releaseProfile, policy map[string]string, names map[string]string, kind string) {
	t.Helper()

	candidate := opts
	directory := t.TempDir()
	candidate.dist = filepath.Join(directory, "dist")
	candidate.evidence = filepath.Join(directory, "evidence")
	if kind != "dist" {
		root, err := createOutput(candidate.dist)
		if err != nil {
			t.Fatal(err)
		}
		_ = root.Close()
	}
	if kind != "evidence" {
		root, err := createOutput(candidate.evidence)
		if err != nil {
			t.Fatal(err)
		}
		_ = root.Close()
	}
	for _, name := range names {
		if kind != "dist" {
			writeFixture(t, filepath.Join(candidate.dist, name), []byte("archive"))
		}
	}
	if kind == "tag" {
		identity.Tag = "invalid"
	}
	writeUnsignedEvidence(t, candidate, names, kind)
	if kind == "source" {
		candidate.candidate = t.TempDir()
	}
	want := map[string]string{"dist": pathUnsafeCode, "evidence": pathUnsafeCode, "tag": "admission-release-tag-malformed", "missing": "admission-unexpected-evidence", "extra": "admission-unexpected-subject", "source": "release-source-unavailable"}[kind]
	if err := checkUnsigned(t.Context(), candidate, identity, profile, policy); failureCode(err) != want {
		t.Fatal("wrong unsigned input refusal", err)
	}
}

func writeUnsignedEvidence(t *testing.T, candidate options, names map[string]string, kind string) {
	t.Helper()
	if kind == "extra" || kind == "source" {
		for name := range requiredEvidence(names) {
			writeFixture(t, filepath.Join(candidate.evidence, name), []byte("evidence"))
		}
		writeFixture(t, filepath.Join(candidate.evidence, indexFilename), []byte("index"))
		if kind == "extra" {
			writeFixture(t, filepath.Join(candidate.dist, "foreign"), nil)
		}
	}
}

func TestRuntimeBuildInputFailures(t *testing.T) {
	opts, identity, profile, _ := releaseBuildFixture(t)
	for _, kind := range []string{"source", "tag", "dist", "extract"} {
		t.Run(kind, func(t *testing.T) {
			workspace := t.TempDir()
			dist, err := createOutput(filepath.Join(workspace, "dist"))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = dist.Close() }()
			build := artifactBuild{opts: opts, identity: identity, profile: profile, dist: dist, workspace: workspace}
			switch kind {
			case "source":
				build.identity.SourceSHA = strings.Repeat("a", 40)
			case "tag":
				build.identity.Tag = "invalid"
			case "dist":
				_ = dist.Close()
			case "extract":
				build.workspace = filepath.Join(workspace, "missing", "child")
			}
			want := map[string]string{"source": "release-source-unavailable", "tag": "admission-release-tag-malformed", "dist": outputUnavailableCode, "extract": pathUnsafeCode}[kind]
			if err = build.prepare(t.Context()); failureCode(err) != want {
				t.Fatal("wrong build input refusal", err)
			}
		})
	}
}

func TestRuntimeBuildMetadataFailures(t *testing.T) {
	opts, _, profile, _ := releaseBuildFixture(t)
	workspace := t.TempDir()
	id := admissionIdentity()
	id.SourceSHA = ""
	if _, err := constructArtifacts(t.Context(), opts, id, profile, nil, workspace); failureCode(err) != "release-source-unavailable" {
		t.Fatal("wrong missing identity refusal", err)
	}
	if _, err := toolchainInput(t.TempDir()); failureCode(err) != pathUnsafeCode {
		t.Fatal("wrong toolchain refusal", err)
	}
	if _, err := workflowActions(t.TempDir()); failureCode(err) != "workflow-input-invalid" {
		t.Fatal("wrong workflow refusal", err)
	}
	if err := rebuildSource(t.Context(), nil, workspace, profile, opts.sdlSource, nil, ""); failureCode(err) != archiveInvalidCode {
		t.Fatal("wrong archive refusal", err)
	}
	if _, err := compareMissingDirectory(t); failureCode(err) != pathUnsafeCode {
		t.Fatal("wrong comparison refusal", err)
	}
	if _, err := os.Stat(filepath.Join(workspace, "handoff.json")); !os.IsNotExist(err) {
		t.Fatal("unexpected handoff", err)
	}
}

func compareMissingDirectory(t *testing.T) (bool, error) {
	t.Helper()
	root, err := openDirectory(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	return false, compareFiles(root, filepath.Join(t.TempDir(), "absent"), map[string]bool{"file": true})
}
