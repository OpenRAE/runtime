package main

import (
	"bytes"
	"context"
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
	if _, err := sourceModuleInfo(nil, []byte("invalid"), nil); err == nil {
		t.Fatal("invalid module accepted")
	}
	if _, err := sourceModuleInfo(nil, []byte("go 1.27.5\n"), nil); err == nil {
		t.Fatal("missing module accepted")
	}
	if _, err := expectedNames(profile, "invalid"); err == nil {
		t.Fatal("invalid tag accepted")
	}
	profile.Targets = append(profile.Targets, profile.Targets[0])
	if _, err := expectedNames(profile, identity.Tag); err == nil {
		t.Fatal("duplicate target accepted")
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
	if status := runCommandUsing(t.Context(), args, &output, &diagnostics, candidate.sdlSource); status != 1 || output.Len() != 0 {
		t.Fatalf("status=%d stdout=%q stderr=%q", status, output.String(), diagnostics.String())
	}
}

func TestRuntimeUnsignedFailureBoundaries(t *testing.T) {
	opts, identity, profile, policy := releaseBuildFixture(t)
	names, err := expectedNames(profile, identity.Tag)
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"dist", "evidence", "tag", "missing", "extra", "rebuild"} {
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
	candidate.candidate = t.TempDir()
	if err := checkUnsigned(t.Context(), candidate, identity, profile, policy); err == nil {
		t.Fatal("invalid unsigned input accepted")
	}
}

func writeUnsignedEvidence(t *testing.T, candidate options, names map[string]string, kind string) {
	t.Helper()
	if kind == "extra" || kind == "rebuild" {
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
			if err = build.prepare(t.Context()); err == nil {
				t.Fatal("invalid build input accepted")
			}
		})
	}
}

func TestRuntimeBuildMetadataFailures(t *testing.T) {
	opts, _, profile, _ := releaseBuildFixture(t)
	workspace := t.TempDir()
	if _, err := constructArtifacts(t.Context(), opts, releaseIdentity{}, profile, nil, workspace); err == nil {
		t.Fatal("missing identity accepted")
	}
	if _, err := toolchainInput(t.TempDir()); err == nil {
		t.Fatal("absent toolchain accepted")
	}
	if _, err := workflowActions(t.TempDir()); err == nil {
		t.Fatal("absent workflow accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := rebuildSource(ctx, nil, workspace, profile, opts.sdlSource, nil, ""); err == nil {
		t.Fatal("invalid archive accepted")
	}
	if _, err := compareMissingDirectory(t); err == nil {
		t.Fatal("absent comparison accepted")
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
