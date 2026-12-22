package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	modzip "golang.org/x/mod/zip"

	"github.com/OpenRAE/rae/implementations/go/base/fault"
)

func TestRuntimeInputBoundaries(t *testing.T) {
	dir := t.TempDir()
	writeFixture(t, filepath.Join(dir, "regular"), []byte("valid"))
	root, err := openDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	for _, name := range []string{"../outside", "a\\b", ".git/config", ".secrets/value", "regular/child", "missing"} {
		if f, checkErr := openRegular(root, name); checkErr == nil {
			_ = f.Close()
			t.Fatalf("accepted %q", name)
		}
	}
	if data, err := readRegularBytes(root, "regular", 5); err != nil || string(data) != "valid" {
		t.Fatalf("read=%q err=%v", data, err)
	}
	if _, err := readRegularBytes(root, "regular", 4); err == nil {
		t.Fatal("oversized file accepted")
	}
	for _, value := range [][]byte{[]byte(`{"a":1,"a":2}`), []byte(`[]`), {0xff}} {
		writeFixture(t, filepath.Join(dir, "document"), value)
		if _, err := readDocument(root, "document", "oversized", "unparsable"); err == nil {
			t.Fatal("invalid document accepted")
		}
	}
	for _, name := range []string{filepath.Join(dir, ".git"), filepath.Join(dir, ".secrets"), filepath.Join(dir, "regular"), filepath.Join(dir, "absent")} {
		if r, err := openDirectory(name); err == nil {
			_ = r.Close()
			t.Fatalf("accepted directory %q", name)
		}
	}
}
func TestRuntimeProcessBounds(t *testing.T) {
	for _, tc := range []struct {
		command string
		args    []string
		limit   int
		cancel  bool
		code    string
	}{{"git", []string{"--version"}, 1000, false, ""}, {"git", []string{"--version"}, 1, false, "verifier-output-oversized"}, {"git", []string{"--invalid-sentinel"}, 1000, false, "verifier-rejected"}, {"git", []string{"--version"}, 1000, true, "verifier-unavailable"}, {"foreign", nil, 1000, false, "verifier-unavailable"}} {
		ctx, cancel := context.WithCancel(t.Context())
		if tc.cancel {
			cancel()
		}
		out, err := execute(ctx, tc.command, "", tc.args, releaseEnvironment(false), tc.limit)
		cancel()
		if tc.code == "" {
			if err != nil || !strings.HasPrefix(string(out), "git version") {
				t.Fatalf("output=%q err=%v", out, err)
			}
			continue
		}
		var refusal *releaseError
		if !errors.As(err, &refusal) || refusal.Code != tc.code {
			t.Fatalf("error=%v want code %s", err, tc.code)
		}
	}
}
func TestRuntimeIdentityLocalConsumer(t *testing.T) {
	candidate, p, source := sdlFixture(t, true)
	profile := reviewedProfile(t)
	profile.SDL = p
	data, err := json.Marshal(profile)
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(candidate, profilePath), data)
	var out, diagnostics bytes.Buffer
	args := []string{"identity", "--repo-root", candidate, "--candidate-root", candidate, "--release-tag", "implementations/go/v0.1.0"}
	if status := runIdentityUsing(t.Context(), args, &out, &diagnostics, source); status != 0 || !strings.Contains(out.String(), p.Revision) || diagnostics.Len() != 0 {
		t.Fatalf("status=%d stdout=%q stderr=%q", status, out.String(), diagnostics.String())
	}
	for _, extra := range [][]string{{"--release-tag=bad"}, {"--candidate-root=missing"}, {"--repo-root=missing"}, {"--repo-root=" + t.TempDir()}, {"extra"}, {"--unknown=synthetic-private-value"}} {
		out.Reset()
		diagnostics.Reset()
		if status := runIdentityUsing(t.Context(), append(args, extra...), &out, &diagnostics, source); status == 0 || out.Len() != 0 || strings.Contains(diagnostics.String(), "synthetic-private-value") {
			t.Fatalf("status=%d stdout=%q stderr=%q", status, out.String(), diagnostics.String())
		}
	}
	if status := identityFailure(io.Discard, errors.New("synthetic-private-value")); status != 70 {
		t.Fatalf("status=%d", status)
	}
	if status := identityFailure(io.Discard, refuse("verifier-unavailable")); status != 1 {
		t.Fatalf("status=%d", status)
	}
	if category, ok := fault.CategoryOf(refuse("release-sdl-locks-invalid")); !ok || category != fault.EvidenceIntegrity {
		t.Fatalf("category=%v known=%v", category, ok)
	}
}
func TestRuntimeContractMembers(t *testing.T) {
	p := reviewedProfile(t).SDL
	p.SchemaSHA256 = digestBytes([]byte(`{}`))
	for _, kind := range []string{"valid", "duplicate", "path", "link", "missing", "bad-json", "duplicate-key", "foreign-contract", "foreign-path", "large"} {
		t.Run(kind, func(t *testing.T) {
			r := contractArchive(t, kind, p)
			err := checkContract(r, p)
			if (err == nil) != (kind == "valid") {
				t.Fatalf("error=%v case=%s", err, kind)
			}
		})
	}
}
func TestRuntimeGitSourceSubstitution(t *testing.T) {
	_, p, source := sdlFixture(t, true)
	// The tag exists at the reviewed commit, but a different module sum must fail.
	p.Sum = "h1:" + strings.Repeat("A", 43) + "="
	if err := verifySDLRevision(t.Context(), t.TempDir(), p, source.GitURL); err == nil {
		t.Fatal("different Git module accepted")
	}
	p.Revision = strings.Repeat("a", 40)
	if err := verifySDLRevision(t.Context(), t.TempDir(), p, source.GitURL); err == nil {
		t.Fatal("foreign tag commit accepted")
	}
}
func TestRuntimeRevisionArchive(t *testing.T) {
	for _, kind := range []string{"foreign", "link", "truncated", "valid"} {
		data := revisionArchive(t, kind)
		_, err := revisionFiles(data)
		if (err == nil) != (kind == "valid") {
			t.Fatalf("error=%v case=%s", err, kind)
		}
	}
}
func nilProcess() *exec.Cmd { return &exec.Cmd{} }

func TestRuntimeProcessEnvironment(t *testing.T) {
	t.Setenv("GH_TOKEN", "synthetic-private-value")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "synthetic-aws-value")
	env := strings.Join(releaseEnvironment(false), "\n")
	if strings.Contains(env, "synthetic-") {
		t.Fatal("secret in child environment")
	}
	if !strings.Contains(strings.Join(releaseEnvironment(true), "\n"), "GH_TOKEN=synthetic-private-value") {
		t.Fatal("verifier token absent")
	}
	dir := t.TempDir()
	writeFixture(t, filepath.Join(dir, "probe.go"), []byte(`package main
import("os";"strings")
func main(){_,_=os.Stdout.WriteString(strings.Join([]string{os.Getenv("GH_TOKEN"),os.Getenv("AWS_SECRET_ACCESS_KEY")},"|"))}
`))
	baseline, err := execute(t.Context(), "go", dir, []string{"run", "probe.go"}, os.Environ(), verifierLimit)
	if err != nil || !strings.Contains(string(baseline), "synthetic-private-value") {
		t.Fatalf("baseline=%q error=%v", baseline, err)
	}
	protected, err := execute(t.Context(), "go", dir, []string{"run", "probe.go"}, releaseEnvironment(false), verifierLimit)
	if err != nil || string(protected) != "|" {
		t.Fatalf("protected output=%q error=%v", protected, err)
	}
}

func revisionArchive(t *testing.T, kind string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	h := &tar.Header{Name: "implementations/go/go.mod", Size: 3, Mode: 0600, Typeflag: tar.TypeReg}
	if kind == "foreign" {
		h.Name = "foreign"
	}
	if kind == "link" {
		h.Typeflag = tar.TypeSymlink
		h.Size = 0
		h.Linkname = "outside"
	}
	if err := w.WriteHeader(h); err != nil {
		t.Fatal(err)
	}
	if kind != "link" {
		if _, err := w.Write([]byte("mod")); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	data := b.Bytes()
	if kind == "truncated" {
		data = data[:30]
	}
	return data
}

func contractArchive(t *testing.T, kind string, p sdlIdentity) *zip.Reader {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	pub := `{"contract_id":"sdl-authoring-input-v1","schema_path":"contracts/schemas/sdl/sdl-authoring-input-v1.json","stability":"draft"}`
	pub = publicationFixture(kind, pub)
	for _, entry := range []struct{ name, data string }{{"schema-publication/entries/sdl-authoring-input-v1.json", pub}, {p.SchemaPath, `{}`}} {
		h := &zip.FileHeader{Name: entry.name, Method: zip.Deflate}
		if kind == "path" {
			h.Name = "../escape"
		}
		if kind == "link" {
			h.SetMode(os.ModeSymlink | 0600)
		}
		if kind == "missing" {
			continue
		}
		f, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(f, entry.data); err != nil {
			t.Fatal(err)
		}
	}
	if kind == "duplicate" {
		addDuplicateContract(t, w, p.SchemaPath)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func publicationFixture(kind, pub string) string {
	switch kind {
	case "bad-json":
		pub = `{`
	case "duplicate-key":
		pub = strings.TrimSuffix(pub, "}") + `,"contract_id":"sdl-authoring-input-v1"}`
	case "foreign-contract":
		pub = strings.Replace(pub, "sdl-authoring-input-v1", "foreign", 1)
	case "foreign-path":
		pub = strings.Replace(pub, "contracts/", "", 1)
	case "large":
		pub = strings.Repeat("a", evidenceLimit+1)
	}
	return pub
}
func TestRuntimeSDLCleanup(t *testing.T) {
	candidate, p, source := sdlFixture(t, true)
	scratch := t.TempDir()
	t.Setenv("TMPDIR", scratch)
	if _, err := deriveSDL(t.Context(), candidate, p, true, source); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(scratch)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("private cache directories=%d; want 0", len(entries))
	}
}

func TestRuntimeProcessOverflow(t *testing.T) {
	b := boundedOutput{limit: 1}
	if _, err := b.Write([]byte("overflow")); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Write([]byte("again")); err != nil || b.Len() != 0 {
		t.Fatalf("output=%q error=%v", b.Bytes(), err)
	}
	if err := stopProcessGroup(nilProcess()); !errors.Is(err, os.ErrProcessDone) {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := execute(t.Context(), "git", "", nil, releaseEnvironment(false), 100); err == nil {
		t.Fatal("missing executable accepted")
	}
}

func addDuplicateContract(t *testing.T, w *zip.Writer, name string) {
	t.Helper()
	if _, err := w.Create(name); err != nil {
		t.Fatal(err)
	}
}
func TestRuntimePseudoRevisionMetadata(t *testing.T) {
	_, p, source := sdlFixture(t, false)
	for _, field := range []string{"timestamp", "short-revision"} {
		bad := p
		if field == "timestamp" {
			bad.Version = strings.Replace(p.Version, "20261218", "20261217", 1)
		} else {
			bad.Version = strings.Replace(p.Version, p.Revision[:12], strings.Repeat("a", 12), 1)
		}
		err := verifySDLRevision(t.Context(), t.TempDir(), bad, source.GitURL)
		var refusal *releaseError
		if !errors.As(err, &refusal) || refusal.Code != "release-sdl-revision-mismatch" {
			t.Fatalf("error=%v; want revision mismatch for %s", err, field)
		}
	}
}
func TestRuntimeGitModuleMetadata(t *testing.T) {
	_, p, source := sdlFixture(t, true)
	p.GoModSum = "h1:" + strings.Repeat("A", 43) + "="
	if err := verifySDLRevision(t.Context(), t.TempDir(), p, source.GitURL); err == nil {
		t.Fatal("Git module metadata mismatch accepted")
	}
}

func TestRuntimeGitModuleBounds(t *testing.T) {
	for _, files := range [][]modzip.File{nil, {revisionFile{name: "go.mod", data: bytes.Repeat([]byte("a"), evidenceLimit+1)}}} {
		if err := verifyGitMod(files, "unused"); err == nil {
			t.Fatal("absent or excessive Git module metadata accepted")
		}
	}
}
