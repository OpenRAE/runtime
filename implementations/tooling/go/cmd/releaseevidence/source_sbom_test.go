package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
)

func TestRuntimeContractStability(t *testing.T) {
	p := reviewedProfile(t).SDL
	schema := []byte(`{"type":"object"}`)
	p.SchemaSHA256 = digestBytes(schema)
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for n, d := range map[string]string{p.SchemaPath: string(schema), "schema-publication/entries/" + p.ContractID + ".json": `{"contract_id":"sdl-authoring-input-v1","schema_path":"contracts/schemas/sdl/sdl-authoring-input-v1.json","stability":"stable"}`} {
		f, e := w.Create(n)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = f.Write([]byte(d)); e != nil {
			t.Fatal(e)
		}
	}
	if e := w.Close(); e != nil {
		t.Fatal(e)
	}
	z, e := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if e != nil {
		t.Fatal(e)
	}
	if e = checkContract(z, p); e != nil {
		t.Fatal(e)
	}
}
func TestRuntimeExactTree(t *testing.T) {
	d := t.TempDir()
	p := reviewedProfile(t)
	for n, v := range map[string]string{"implementations/go/go.mod": "module example.org/test\n", "implementations/go/go.sum": "", "implementations/go/value.txt": "$Format:%H$\n", "implementations/go/hidden.txt": "must stay\n", "implementations/go/.gitattributes": "hidden.txt export-ignore\nvalue.txt export-subst\n", "LICENSE": "license\n", "THIRD_PARTY_NOTICES.md": "notice\n", "foreign.txt": "excluded"} {
		writeFixture(t, filepath.Join(d, n), []byte(v))
	}
	gitFixture(t, d, "init", "-q")
	gitFixture(t, d, "add", ".")
	gitFixture(t, d, "commit", "-qm", "fixture")
	sha := gitFixture(t, d, "rev-parse", "HEAD")
	// The same fixture makes git-archive drop and substitute source bytes.
	baseline, baselineErr := execute(t.Context(), "git", d, []string{"archive", "--format=tar.gz", sha, "--", p.ModuleDir, "LICENSE", "THIRD_PARTY_NOTICES.md"}, releaseEnvironment(false), artifactLimit)
	if baselineErr != nil {
		t.Fatal(baselineErr)
	}
	if archiveTestMember(t, baseline, p.ModuleDir+"/hidden.txt") != nil {
		t.Fatal("export-ignore negative fixture did not take effect")
	}
	if raw := archiveTestMember(t, baseline, p.ModuleDir+"/value.txt"); string(raw) == "$Format:%H$\n" || len(raw) == 0 {
		t.Fatal("export-subst negative fixture did not take effect")
	}
	gitFixture(t, d, "config", "filter.hostile.smudge", "false")
	gitFixture(t, d, "config", "core.hooksPath", filepath.Join(t.TempDir(), "missing-hooks"))
	data, e := sourceArchive(t.Context(), d, sha, p)
	if e != nil {
		t.Fatal(e)
	}
	out := filepath.Join(t.TempDir(), "tree")
	if e = extractArchive(t.Context(), data, out); e != nil {
		t.Fatal(e)
	}
	for n, v := range map[string]string{"hidden.txt": "must stay\n", "value.txt": "$Format:%H$\n"} {
		b, readErr := readTestFile(t, out, filepath.Join(p.ModuleDir, n))
		if readErr != nil || string(b) != v {
			t.Fatalf("attributes changed %s: %q %v", n, b, readErr)
		}
	}
	if _, e = os.Stat(filepath.Join(out, "foreign.txt")); !os.IsNotExist(e) {
		t.Fatal("foreign source packaged")
	}
	second, e := sourceArchive(t.Context(), d, sha, p)
	if e != nil || !bytes.Equal(data, second) {
		t.Fatal("unstable archive", e)
	}
}
func TestNativeSBOMReconcilesGoModules(t *testing.T) {
	sum := "h1:" + strings.Repeat("A", 43) + "="
	info := &debug.BuildInfo{GoVersion: "go1.27.5", Path: "github.com/OpenRAE/runtime/implementations/go/cmd/raes", Main: debug.Module{Path: "github.com/OpenRAE/runtime/implementations/go", Version: "(devel)"}, Deps: []*debug.Module{{Path: "example.org/dep", Version: "v1.0.0", Sum: sum}}, Settings: []debug.BuildSetting{{Key: "CGO_ENABLED", Value: "0"}, {Key: "GOOS", Value: "linux"}, {Key: "GOARCH", Value: "amd64"}}}
	mod := []byte("module github.com/OpenRAE/runtime/implementations/go\ngo 1.27.5\nrequire example.org/dep v1.0.0\n")
	sums := []byte("example.org/dep v1.0.0 " + sum + "\n")
	licenses := map[string]string{"example.org/dep": "MIT", standardLibrary: "BSD-3-Clause"}
	record := subject{Role: "linux-amd64", File: asset{Filename: "raes-0.1.0-linux-amd64.tar.gz", Size: 3, SHA256: strings.Repeat("a", 64)}}
	data, err := renderSBOM(record, "0.1.0", info, mod, sums, nil, licenses)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if checkErr := json.Unmarshal(data, &doc); checkErr != nil {
		t.Fatal(checkErr)
	}
	if got := doc["bomFormat"]; got != "CycloneDX" {
		t.Errorf("format=%v", got)
	}
	second, err := renderSBOM(record, "0.1.0", info, mod, sums, nil, licenses)
	if err != nil || string(second) != string(data) {
		t.Errorf("SBOM is not deterministic: %v", err)
	}
	for _, tc := range []struct {
		name, code string
		change     func(*debug.BuildInfo)
	}{
		{"unlocked", "runtime-dependency-unlocked", func(i *debug.BuildInfo) { i.Deps[0].Version = "v1.0.1" }},
		{"sum", "runtime-dependency-version-mismatch", func(i *debug.BuildInfo) {
			i.Deps[0].Sum = "h1:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32))
		}},
		{"replace", "runtime-dependency-unlocked", func(i *debug.BuildInfo) { i.Deps[0].Replace = &debug.Module{Path: "../local"} }},
		{"cgo", "release-build-settings-invalid", func(i *debug.BuildInfo) { i.Settings[0].Value = "1" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			copyInfo := *info
			dep := *info.Deps[0]
			copyInfo.Deps = []*debug.Module{&dep}
			copyInfo.Settings = append([]debug.BuildSetting{}, info.Settings...)
			tc.change(&copyInfo)
			_, err := renderSBOM(record, "0.1.0", &copyInfo, mod, sums, nil, licenses)
			if got := failureCode(err); got != tc.code {
				t.Errorf("code=%q; want %q", got, tc.code)
			}
		})
	}
}

func TestNativeSBOMPreservesCompiledDependencyEdges(t *testing.T) {
	refs := map[string]string{"a": "a@v1", "b": "b@v1"}
	e := moduleEdges([]string{"a@v1 b@v1", "a@v1 b@v1", "foreign@v1 b@v1"}, refs)
	if len(e["a"]) != 1 || e["a"][0] != "b@v1" || len(e["b"]) != 0 {
		t.Fatal(e)
	}
}
func TestNativeVersionTagsAreIndependentOfPython(t *testing.T) {
	p := reviewedProfile(t)
	v, e := releaseVersion("implementations/go/v1.2.3", p)
	if e != nil || v != "1.2.3" {
		t.Fatal(v, e)
	}
}
func TestRuntimeUnsignedCheckHasNoHandoff(t *testing.T) {
	opts := options{repo: ".", candidate: ".", dist: "dist", evidence: "evidence"}
	args := commandTestArgs("check", opts, admissionIdentity())
	if _, err := parseOptions(args); err != nil {
		t.Fatal("valid check options refused", err)
	}
	if _, err := parseOptions(append(args, "--handoff", "foreign")); failureCode(err) != profileInvalidCode {
		t.Fatal("wrong handoff flag refusal", err)
	}
}

func archiveTestMember(t *testing.T, data []byte, name string) []byte {
	t.Helper()
	g, e := gzip.NewReader(bytes.NewReader(data))
	if e != nil {
		t.Fatal(e)
	}
	defer func() { _ = g.Close() }()
	r := tar.NewReader(g)
	for {
		h, e := r.Next()
		if e == io.EOF {
			return nil
		}
		if e != nil {
			t.Fatal(e)
		}
		if h.Name == name {
			b, e := io.ReadAll(io.LimitReader(r, evidenceLimit))
			if e != nil {
				t.Fatal(e)
			}
			return b
		}
	}
}
