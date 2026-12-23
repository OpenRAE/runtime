package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRuntimeFixtureCompileOffline(t *testing.T) {
	opts, identity, profile, policy := releaseBuildFixture(t)
	t.Setenv("GOPROXY", "off")
	workspace := t.TempDir()
	dist, err := createOutput(filepath.Join(workspace, "dist"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dist.Close() }()
	build := artifactBuild{opts: opts, identity: identity, profile: profile, dist: dist, workspace: workspace}
	if err = build.prepare(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = build.compile(t.Context()); err != nil {
		t.Fatal("local proxy must supply candidate dependency:", err)
	}
	if _, err = os.Stat(build.binary); err != nil {
		t.Fatal(err)
	}
	archive, executable := packageFixtureBinary(t, build)

	build.result.subjects = []subject{
		{Role: sourceRole, File: asset{Filename: build.names[sourceRole], Size: int64(len(build.source)), SHA256: digestBytes(build.source)}},
		{Role: linuxAMD64Role, File: asset{Filename: build.names[linuxAMD64Role], Size: int64(len(archive)), SHA256: digestBytes(archive)}, Executable: &executable},
	}
	evidence, err := createOutput(filepath.Join(workspace, "evidence"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = evidence.Close() }()
	if err = writeReleaseEvidence(opts, identity, profile, policy, evidence, build.result); err != nil {
		t.Fatal(err)
	}
	var index releaseIndex
	indexData, err := evidence.ReadFile(indexFilename)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(indexData, &index); err != nil {
		t.Fatal(err)
	}
	if err = validateIndex(index, profile); err != nil {
		t.Fatal(err)
	}
	checkIndexGuards(t, index, profile)
	checkBuildInfoGuards(t, build)
	checkAdditionalBuildFailures(t, build, policy)
}

func packageFixtureBinary(t *testing.T, build artifactBuild) ([]byte, asset) {
	t.Helper()
	workspace, profile, opts := build.workspace, build.profile, build.opts
	var err error
	if err = rebuildSource(t.Context(), build.source, workspace, profile, opts.sdlSource, build.args, build.binary); err != nil {
		t.Fatal(err)
	}
	archive, executable, err := packageExecutable(t.Context(), build.binary, build.sourceRoot, profile, build.result.info, build.result.licenses.Modules)
	if err != nil {
		t.Fatal(err)
	}
	if executable.Size == 0 || len(archive) == 0 {
		t.Fatal("empty fixture archive")
	}
	installed := filepath.Join(workspace, "installed")
	if err = extractArchive(t.Context(), archive, installed); err != nil {
		t.Fatal(err)
	}
	root, err := openDirectory(installed)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if err = matchAsset(root, executable, "missing", "mismatch"); err != nil {
		t.Fatal(err)
	}

	return archive, executable
}

func checkIndexGuards(t *testing.T, index releaseIndex, profile releaseProfile) {
	t.Helper()
	for _, kind := range []string{"schema", "tag", "subject", "evidence"} {
		t.Run(kind, func(t *testing.T) {
			bad := index
			switch kind {
			case "schema":
				bad.Schema = "invalid"
			case "tag":
				bad.Release.Tag = "v0.1.0"
			case "subject":
				bad.Subjects = nil
			case "evidence":
				bad.Evidence = nil
			}
			want := map[string]string{"schema": indexUnsupportedCode, "tag": "admission-release-tag-malformed", "subject": "admission-subject-cardinality", "evidence": "admission-required-evidence-missing"}[kind]
			if err := validateIndex(bad, profile); failureCode(err) != want {
				t.Fatal("wrong index refusal", err)
			}
		})
	}
}

func TestRuntimeEvidenceDeclarations(t *testing.T) {
	profile := reviewedProfile(t)
	names, err := expectedNames(profile, "implementations/go/v0.1.0")
	if err != nil {
		t.Fatal(err)
	}
	good := []asset{}
	for name := range requiredEvidence(names) {
		good = append(good, asset{Filename: name, SHA256: strings.Repeat("a", 64)})
	}
	if err = validateEvidenceDeclarations(good, names); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"missing", "extra", "duplicate", "index", "bad-digest"} {
		t.Run(kind, func(t *testing.T) {
			records := slices.Clone(good)
			switch kind {
			case "missing":
				records = records[1:]
			case "extra":
				records = append(records, asset{Filename: "foreign", SHA256: strings.Repeat("a", 64)})
			case "duplicate":
				records = append(records, records[0])
			case "index":
				records[0].Filename = indexFilename
			case "bad-digest":
				records[0].SHA256 = "invalid"
			}
			want := map[string]string{"missing": "admission-required-evidence-missing", "extra": "admission-unexpected-evidence", "duplicate": indexUnsupportedCode, "index": indexUnsupportedCode, "bad-digest": indexUnsupportedCode}[kind]
			if err := validateEvidenceDeclarations(records, names); failureCode(err) != want {
				t.Fatal("wrong declaration refusal", err)
			}
		})
	}
	for _, size := range []int64{-1, 0, artifactLimit, artifactLimit + 1} {
		record := asset{Filename: "asset", Size: size, SHA256: strings.Repeat("a", 64)}
		if validAsset(record) != (size >= 0 && size <= artifactLimit) {
			t.Fatalf("asset size %d", size)
		}
	}
}

func TestRuntimeHelpListings(t *testing.T) {
	for _, fixture := range []struct {
		data  string
		valid bool
	}{
		{"store  commands\n", true}, {"\n  store\n", true}, {"stores\n", false}, {"other store\n", false}, {"", false},
	} {
		if helpLists([]byte(fixture.data), []string{"store"}) != fixture.valid {
			t.Fatalf("help %q", fixture.data)
		}
	}
}

func TestRuntimeScriptTools(t *testing.T) {
	root, err := filepath.Abs("../../../../..")
	if err != nil {
		t.Fatal(err)
	}
	data, err := readTestFile(t, root, "tools/build-release.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"python", "uv ", "curl", "wget"} {
		if strings.Contains(string(data), tool) {
			t.Fatalf("script needs %s", tool)
		}
	}
	command := exec.CommandContext(t.Context(), "bash")
	command.Args = append(command.Args, "-n", filepath.Join(root, "tools/build-release.sh"))
	if err = command.Run(); err != nil {
		t.Fatal(err)
	}
}

func checkBuildInfoGuards(t *testing.T, build artifactBuild) {
	t.Helper()
	for _, kind := range []string{"binary", "command", "sdl-version", "sdl-sum", "locks", "toolchain"} {
		t.Run(kind, func(t *testing.T) {
			candidate := build
			switch kind {
			case "binary":
				candidate.binary = filepath.Join(t.TempDir(), "absent")
			case "command":
				candidate.profile.Binary = "foreign"
			case "sdl-version":
				candidate.profile.SDL.Version = "v1.2.4"
			case "sdl-sum":
				candidate.profile.SDL.Sum = "h1:foreign"
			case "locks":
				candidate.result.mod = []byte("invalid")
			case "toolchain":
				candidate.opts.repo = t.TempDir()
			}
			want := map[string]string{"binary": "release-build-info-invalid", "command": "release-build-info-invalid", "sdl-version": "release-build-info-invalid", "sdl-sum": "release-build-info-invalid", "locks": "runtime-dependency-unlocked", "toolchain": pathUnsafeCode}[kind]
			if err := candidate.inspect(); failureCode(err) != want {
				t.Fatal("wrong build identity refusal", err)
			}
		})
	}
}
