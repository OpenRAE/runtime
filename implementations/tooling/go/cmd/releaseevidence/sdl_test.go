package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/hex"

	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/mod/module"
	"golang.org/x/mod/sumdb/dirhash"
	modzip "golang.org/x/mod/zip"
)

const pseudoSDLTestVersion = "v0.0.0-20261225044039-1a39a27cbb1a"

func corpusFixture(t *testing.T, schema []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, v := range []struct {
		name string
		data []byte
	}{{"schema-publication/entries/sdl-authoring-input-v1.json", []byte(`{"contract_id":"sdl-authoring-input-v1","schema_path":"contracts/schemas/sdl/sdl-authoring-input-v1.json","stability":"draft"}`)}, {"schemas/sdl/sdl-authoring-input-v1.json", schema}} {
		f, err := w.Create(v.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write(v.data); err != nil {
			t.Fatal(err)
		}
	}
	if checkErr := w.Close(); checkErr != nil {
		t.Fatal(checkErr)
	}
	return b.Bytes()
}
func gitFixture(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.CommandContext(t.Context(), "git")
	c.Args = append(c.Args, args...)
	c.Dir = dir
	c.Env = append(releaseEnvironment(false), "GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=fixture@example.invalid", "GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=fixture@example.invalid", "GIT_AUTHOR_DATE=2026-12-18T23:04:46Z", "GIT_COMMITTER_DATE=2026-12-18T23:04:46Z")
	data, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git: %v: %s", err, data)
	}
	return strings.TrimSpace(string(data))
}
func sdlFixture(t *testing.T, released bool) (string, sdlIdentity, sdlSource) {
	t.Helper()
	repo := t.TempDir()
	product := filepath.Join(repo, "implementations/go")
	corpus := corpusFixture(t, []byte(`{"type":"object"}`))
	writeFixture(t, filepath.Join(product, "internal/contract/corpus/data/0000"), []byte(hex.EncodeToString(corpus)+"\n"))
	writeFixture(t, filepath.Join(product, "fixture.go"), []byte("package fixture\nconst Name = \"SDL\"\n"))
	writeFixture(t, filepath.Join(product, "LICENSE"), []byte("fixture licence\n"))
	writeFixture(t, filepath.Join(product, "go.mod"), []byte("module "+sdlModule+"\n\ngo 1.27.5\n"))
	writeFixture(t, filepath.Join(repo, "LICENSE"), []byte("fixture licence\n"))
	gitFixture(t, repo, "init", "-q")
	gitFixture(t, repo, "add", ".")
	gitFixture(t, repo, "commit", "-qm", "fixture")
	revision := gitFixture(t, repo, "rev-parse", "HEAD")
	version := "v0.0.0-20261218230446-" + revision[:12]
	if released {
		version = "v1.2.3"
		gitFixture(t, repo, "tag", "implementations/go/"+version)
	}
	proxy := t.TempDir()
	escaped, err := module.EscapePath(sdlModule)
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(proxy, escaped, "@v", version)
	if checkErr := os.MkdirAll(filepath.Dir(base), 0700); checkErr != nil {
		t.Fatal(checkErr)
	}
	cache, err := os.OpenRoot(filepath.Dir(base))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cache.Close() }()
	f, err := cache.Create(filepath.Base(base) + ".zip")
	if err != nil {
		t.Fatal(err)
	}
	if checkErr := modzip.CreateFromVCS(f, module.Version{Path: sdlModule, Version: version}, repo, revision, "implementations/go"); checkErr != nil {
		t.Fatal(checkErr)
	}
	if checkErr := f.Close(); checkErr != nil {
		t.Fatal(checkErr)
	}
	sum, err := dirhash.HashZip(base+".zip", dirhash.Hash1)
	if err != nil {
		t.Fatal(err)
	}
	productRoot, err := os.OpenRoot(product)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = productRoot.Close() }()
	mod, err := productRoot.ReadFile("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	gomodsum, err := dirhash.Hash1([]string{"go.mod"}, func(string) (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(mod)), nil })
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, base+".mod", mod)
	writeFixture(t, base+".info", []byte(`{"Version":"`+version+`","Time":"2026-12-18T23:04:46Z"}`))
	p := reviewedProfile(t).SDL
	p.Version = version
	p.Revision = revision
	p.Sum = sum
	p.GoModSum = gomodsum
	p.CorpusSHA256 = digestBytes(corpus)
	p.SchemaSHA256 = digestBytes([]byte(`{"type":"object"}`))
	candidate := t.TempDir()
	writeSDLProduct(t, candidate, p)
	return candidate, p, sdlSource{Proxy: "file://" + proxy, GitURL: repo}
}
func writeSDLProduct(t *testing.T, dir string, p sdlIdentity) {
	t.Helper()
	writeFixture(t, filepath.Join(dir, "implementations/go/go.mod"), []byte("module github.com/OpenRAE/runtime/implementations/go\n\ngo 1.27.5\nrequire "+sdlModule+" "+p.Version+"\n"))
	writeFixture(t, filepath.Join(dir, "implementations/go/go.sum"), []byte(sdlModule+" "+p.Version+" "+p.Sum+"\n"+sdlModule+" "+p.Version+"/go.mod "+p.GoModSum+"\n"))
}
func TestRuntimeReleasedSDL(t *testing.T) {
	candidate, p, source := sdlFixture(t, true)
	got, err := deriveSDL(t.Context(), candidate, p, true, source)
	if err != nil || got != p {
		t.Fatalf("identity=%v, error=%v; want %v", got, err, p)
	}
}
func TestRuntimePseudoLaunch(t *testing.T) {
	candidate, p, source := sdlFixture(t, false)
	if _, err := deriveSDL(t.Context(), candidate, p, true, source); failureCode(err) != "release-sdl-ineligible" {
		t.Fatal("wrong launch refusal", err)
	}
	if _, checkErr := deriveSDL(t.Context(), candidate, p, false, source); checkErr != nil {
		t.Fatal(checkErr)
	}
}
func TestRuntimeSDLSubstitution(t *testing.T) {
	candidate, p, source := sdlFixture(t, false)
	for _, kind := range []string{"sum", "metadata", "revision", "timestamp", "corpus", "schema", "replace", "workspace", "indirect", "missing-sum", "missing-download"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			writeSDLProduct(t, dir, p)
			bad := p
			s := source
			switch kind {
			case "sum":
				bad.Sum = "h1:" + strings.Repeat("A", 43) + "="
			case "metadata":
				bad.GoModSum = "h1:" + strings.Repeat("A", 43) + "="
			case "revision":
				writeFixture(t, filepath.Join(source.GitURL, "foreign.txt"), []byte("another revision"))
				gitFixture(t, source.GitURL, "add", ".")
				gitFixture(t, source.GitURL, "commit", "-qm", "foreign revision")
				bad.Revision = gitFixture(t, source.GitURL, "rev-parse", "HEAD")
			case "timestamp":
				bad.Version = strings.Replace(p.Version, "20261218", "20261217", 1)
			case "corpus":
				bad.CorpusSHA256 = strings.Repeat("a", 64)
			case "schema":
				bad.SchemaSHA256 = strings.Repeat("a", 64)
			case "replace":
				writeFixture(t, filepath.Join(dir, "implementations/go/go.mod"), []byte("module github.com/OpenRAE/runtime/implementations/go\nrequire "+sdlModule+" "+p.Version+"\nreplace "+sdlModule+" => ./foreign\n"))
			case "workspace":
				writeFixture(t, filepath.Join(dir, "go.work"), []byte("go 1.27.5\n"))
			case "indirect":
				writeFixture(t, filepath.Join(dir, "implementations/go/go.mod"), []byte("module github.com/OpenRAE/runtime/implementations/go\nrequire "+sdlModule+" "+p.Version+" // indirect\n"))
			case "missing-sum":
				writeFixture(t, filepath.Join(dir, "implementations/go/go.sum"), nil)
			case "missing-download":
				s.Proxy = "file://" + t.TempDir()
			}
			if kind == "sum" || kind == "metadata" || kind == "revision" || kind == "timestamp" || kind == "corpus" || kind == "schema" {
				writeSDLProduct(t, dir, bad)
			}
			checkSDLSubstitution(t, kind, dir, bad, s)
		})
	}
	if _, checkErr := deriveSDL(t.Context(), candidate, p, false, source); checkErr != nil {
		t.Fatal(checkErr)
	}
}

func checkSDLSubstitution(t *testing.T, kind, dir string, p sdlIdentity, source sdlSource) {
	t.Helper()
	var err error
	if kind == "timestamp" {
		// Use Git so a missing proxy version cannot mask the timestamp check.
		err = verifySDLRevision(t.Context(), t.TempDir(), p, source.GitURL)
	} else {
		_, err = deriveSDL(t.Context(), dir, p, false, source)
	}
	want := map[string]string{"sum": "release-sdl-sum-mismatch", "metadata": "release-sdl-sum-mismatch", "revision": "release-sdl-revision-mismatch", "timestamp": "release-sdl-revision-mismatch", "corpus": "release-corpus-mismatch", "schema": "release-contract-mismatch", "replace": "release-sdl-locks-invalid", "workspace": "release-sdl-workspace", "indirect": "release-sdl-locks-invalid", "missing-sum": "release-sdl-locks-invalid", "missing-download": "verifier-rejected"}[kind]
	if failureCode(err) != want {
		t.Fatal("wrong substitution refusal", err)
	}
}

func TestRuntimeCorpusBounds(t *testing.T) {
	p := reviewedProfile(t).SDL
	good := corpusFixture(t, []byte(`{}`))
	p.CorpusSHA256 = digestBytes(good)
	p.SchemaSHA256 = digestBytes([]byte(`{}`))
	for _, kind := range []string{"valid", "empty", "hex", "oversized", "many", "duplicate", "schema", "publication"} {
		t.Run(kind, func(t *testing.T) {
			p := p
			pieces := []byte(hex.EncodeToString(good) + "\n")
			count := 1
			switch kind {
			case "empty":
				count = 0
			case "hex":
				pieces = []byte("zz")
			case "oversized":
				pieces = bytes.Repeat([]byte("a"), 262146)
			case "many":
				count = 65
			case "duplicate":
				count = 2
			case "schema":
				p.SchemaSHA256 = strings.Repeat("a", 64)
			case "publication":
				p.ContractID = "foreign"
			}
			r := pieceArchive(t, kind, count, pieces)

			err := checkCorpus(r, "", p)
			want := map[string]string{"empty": "release-corpus-invalid", "hex": "release-corpus-invalid", "oversized": "release-corpus-invalid", "many": "release-corpus-invalid", "duplicate": "release-corpus-invalid", "schema": "release-contract-mismatch", "publication": "release-contract-mismatch"}[kind]
			if (kind == "valid" && err != nil) || failureCode(err) != want {
				t.Fatalf("corpus result=%v, case=%s", err, kind)
			}
		})
	}
}
func TestRuntimeRealPinnedCorpus(t *testing.T) {
	p := reviewedProfile(t).SDL
	escaped, err := module.EscapePath(sdlModule)
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(os.Getenv("RAES_TEST_CALLER_MODULE_CACHE"), "cache/download", escaped, "@v", p.Version+".zip")
	r, err := zip.OpenReader(name)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	if checkErr := checkCorpus(&r.Reader, sdlModule+"@"+p.Version+"/", p); checkErr != nil {
		t.Fatal(checkErr)
	}
}

// Keep the command boundary in this phase under test.
func TestRuntimeIdentityCommand(t *testing.T) {
	var out, diagnostics bytes.Buffer
	if status := runIdentity(context.Background(), []string{"--unknown=sentinel"}, &out, &diagnostics); status != 2 || out.Len() != 0 || strings.Contains(diagnostics.String(), "sentinel") {
		t.Fatalf("status=%d stdout=%q stderr=%q", status, out.String(), diagnostics.String())
	}
}

func pieceArchive(t *testing.T, kind string, count int, pieces []byte) *zip.Reader {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for i := range count {
		name := "internal/contract/corpus/data/0000"
		if kind == "many" {
			name += strings.Repeat("x", i)
		}
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, checkErr := f.Write(pieces); checkErr != nil {
			t.Fatal(checkErr)
		}
	}
	if checkErr := w.Close(); checkErr != nil {
		t.Fatal(checkErr)
	}
	r, err := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestRuntimeFixtureCacheIsolation(t *testing.T) {
	caller := os.Getenv("RAES_TEST_CALLER_MODULE_CACHE")
	private := os.Getenv("GOMODCACHE")
	if !filepath.IsAbs(caller) || !filepath.IsAbs(private) || caller == private {
		t.Fatalf("caller cache=%q private cache=%q", caller, private)
	}
}

func TestRuntimeMissingPinnedCorpusFails(t *testing.T) {
	cache := t.TempDir()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.CommandContext(t.Context(), "/proc/self/exe", "-test.run=^TestRuntimeRealPinnedCorpus$", "-test.v")
	command.Path = executable
	command.Env = append(releaseEnvironment(false), "PATH="+os.Getenv("PATH"), "GOMODCACHE="+cache)
	data, err := command.CombinedOutput()
	if err == nil || !bytes.Contains(data, []byte("--- FAIL: TestRuntimeRealPinnedCorpus")) || !bytes.Contains(data, []byte(cache+"/cache/download/")) || !bytes.Contains(data, []byte(".zip: no such file or directory")) {
		t.Fatalf("missing pinned ZIP: error=%v output=%s", err, data)
	}
}
