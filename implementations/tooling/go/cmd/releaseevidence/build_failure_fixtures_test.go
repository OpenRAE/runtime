package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
)

func checkAdditionalBuildFailures(t *testing.T, build artifactBuild, policy map[string]string) {
	t.Helper()
	for _, kind := range []string{"tag", "sbom", "workflow", "toolchain", "inventory", "index"} {
		t.Run("evidence-"+kind, func(t *testing.T) {
			checkEvidenceFailure(t, kind, build, policy)
		})
	}
	t.Run("sbom-stale", func(t *testing.T) {
		root, e := openDirectory(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		defer func() { _ = root.Close() }()
		name := build.result.subjects[0].File.Filename + ".cdx.json"
		if e = writeNew(root, name, nil); e != nil {
			t.Fatal(e)
		}
		if e = writeSubjectSBOMs(t.Context(), build.opts.repo, root, build.result); failureCode(e) != outputUnavailableCode {
			t.Fatal(e)
		}
	})
	t.Run("build-rebuild-mismatch", func(t *testing.T) {
		b := build
		b.workspace = t.TempDir()
		binary := filepath.Join(b.workspace, b.profile.Binary)
		writeFixture(t, binary, []byte("wrong bytes"))
		if e := rebuildSource(t.Context(), b.source, b.workspace, b.profile, b.opts.sdlSource, b.args, binary); failureCode(e) != "release-source-rebuild-mismatch" {
			t.Fatal(e)
		}
	})
	goPath, e := exec.LookPath("go")
	if e != nil {
		t.Fatal(e)
	}
	for _, kind := range []string{"download", "verify", "build"} {
		t.Run("go-"+kind, func(t *testing.T) {
			checkGoBuildFailure(t, kind, build, goPath)
		})
	}
	t.Run("rebuild-go-failure", func(t *testing.T) {
		b := build
		b.workspace = t.TempDir()
		t.Setenv("PATH", t.TempDir())
		if e := rebuildSource(t.Context(), b.source, b.workspace, b.profile, b.opts.sdlSource, b.args, b.binary); failureCode(e) != "release-build-failed" {
			t.Fatal(e)
		}
	})
}

func TestRuntimeSubjectGuardFixtures(t *testing.T) {
	p := reviewedProfile(t)
	a := asset{Filename: "runtime-0.1.0-source.tar.gz", SHA256: strings.Repeat("a", 64)}
	for _, kind := range []string{"invalid-asset", "wrong-name", "source-executable", "missing-executable", "invalid-executable", "wrong-executable"} {
		t.Run(kind, func(t *testing.T) {
			s := subject{Role: sourceRole, File: a}
			name := a.Filename
			switch kind {
			case "invalid-asset":
				s.File.Size = -1
			case "wrong-name":
				name = "foreign"
			case "source-executable":
				s.Executable = &a
			case "missing-executable":
				s.Role = linuxAMD64Role
			case "invalid-executable":
				s.Role = linuxAMD64Role
				s.Executable = &asset{Filename: p.Binary}
			case "wrong-executable":
				s.Role = linuxAMD64Role
				e := a
				e.Filename = "foreign"
				s.Executable = &e
			}
			want := indexUnsupportedCode
			if kind == "wrong-name" {
				want = "admission-subject-version-mismatch"
			}
			if e := validateSubject(s, name, p); failureCode(e) != want {
				t.Fatal("wrong subject refusal", e)
			}
		})
	}
	if e := checkLockedModules(&debug.BuildInfo{Main: debug.Module{Path: "different"}}, []byte("module example.org/main\n"), nil); failureCode(e) != "runtime-dependency-unlocked" {
		t.Fatal(e)
	}
}

func TestRuntimeToolchainFailureFixtures(t *testing.T) {
	for _, kind := range []string{"json", "version", "digest", "zero", "negative", "valid"} {
		t.Run(kind, func(t *testing.T) {
			checkToolchainFailure(t, kind)
		})
	}
}

func checkEvidenceFailure(t *testing.T, kind string, build artifactBuild, policy map[string]string) {
	t.Helper()
	b := build
	const scanner = "implementations/tooling/release/syft.yaml"
	configuration, e := readTestFile(t, build.opts.repo, scanner)
	if e != nil {
		t.Fatal(e)
	}
	evidence, e := createOutput(filepath.Join(t.TempDir(), "evidence"))
	if e != nil {
		t.Fatal(e)
	}
	defer func() { _ = evidence.Close() }()
	switch kind {
	case "tag":
		b.identity.Tag = "invalid"
	case "sbom":
		b.result.binary = filepath.Join(t.TempDir(), "missing")
		b.result.moduleRoot = filepath.Join(t.TempDir(), "missing")
	case "workflow":
		b.opts.repo = t.TempDir()
		writeFixture(t, filepath.Join(b.opts.repo, scanner), configuration)
	case "toolchain":
		b.opts.repo = t.TempDir()
		writeFixture(t, filepath.Join(b.opts.repo, scanner), configuration)
		for _, name := range []string{nativeWorkflow, ".github/workflows/ci.yml", ".github/workflows/release-build.yml"} {
			data, readErr := readTestFile(t, build.opts.repo, name)
			if readErr != nil {
				t.Fatal(readErr)
			}
			writeFixture(t, filepath.Join(b.opts.repo, name), data)
		}
	case "inventory", "index":
		name := inventoryFilename
		if kind == "index" {
			name = indexFilename
		}
		if e = writeNew(evidence, name, []byte("retain")); e != nil {
			t.Fatal(e)
		}
	}
	want := map[string]string{"tag": "admission-release-tag-malformed", "sbom": "verifier-rejected", "workflow": "workflow-input-invalid", "toolchain": pathUnsafeCode, "inventory": outputUnavailableCode, "index": outputUnavailableCode}[kind]
	if e = writeReleaseEvidence(t.Context(), b.opts, b.identity, b.profile, policy, evidence, b.result); failureCode(e) != want {
		t.Fatal("wrong evidence refusal", e)
	}
}

func checkGoBuildFailure(t *testing.T, kind string, build artifactBuild, goPath string) {
	t.Helper()
	var e error
	bin := t.TempDir()
	// Only the selected build command fails. SDL download and cleanup stay real.
	condition := "[ \"$1\" = mod ] && [ \"$2\" = " + kind + " ]"
	if kind == "download" {
		condition += " && [ \"$#\" = 2 ]"
	}
	if kind == "build" {
		condition = "[ \"$1\" = build ]"
	}
	shim := filepath.Join(bin, "go")
	writeFixture(t, shim, []byte("#!/bin/sh\nif "+condition+"; then exit 1; fi\nexec '"+goPath+"' \"$@\"\n"))
	shimRoot, rootErr := openDirectory(bin)
	if rootErr != nil {
		t.Fatal(rootErr)
	}
	defer func() { _ = shimRoot.Close() }()
	if e = shimRoot.Chmod("go", 0700); e != nil {
		t.Fatal(e)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	b := build
	if e = b.compile(t.Context()); failureCode(e) != "release-build-failed" {
		t.Fatal(kind, e)
	}
}

func checkToolchainFailure(t *testing.T, kind string) {
	t.Helper()
	dir := t.TempDir()
	lock := goToolchain{Version: "go1.27.5", SHA256: strings.Repeat("a", 64), Size: 1}
	switch kind {
	case "version":
		lock.Version = "go1.27.4"
	case "digest":
		lock.SHA256 = "invalid"
	case "zero":
		lock.Size = 0
	case "negative":
		lock.Size = -1
	}
	data, e := json.Marshal(map[string]any{"go": lock})
	if e != nil {
		t.Fatal(e)
	}
	if kind == "json" {
		data = []byte("{")
	}
	writeFixture(t, filepath.Join(dir, "implementations/tooling/release/toolchain-lock.json"), data)
	got, e := toolchainInput(dir)
	if kind == "valid" {
		if e != nil || got != lock {
			t.Fatal(e)
		}
	} else if failureCode(e) != toolchainUnavailableCode {
		t.Fatal(e)
	}
}
