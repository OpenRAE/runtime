package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRuntimeRuntimeOnly(t *testing.T) {
	p := reviewedProfile(t)
	tag := "implementations/go/v1.2.3"
	names, e := expectedNames(p, tag)
	if e != nil {
		t.Fatal(e)
	}
	if names[sourceRole] != "runtime-1.2.3-source.tar.gz" || names[linuxAMD64Role] != "raes-1.2.3-linux-amd64.tar.gz" {
		t.Fatal(names)
	}
	subjects := []subject{{Role: sourceRole, File: asset{Filename: names[sourceRole], SHA256: strings.Repeat("a", 64)}}, {Role: linuxAMD64Role, File: asset{Filename: names[linuxAMD64Role], SHA256: strings.Repeat("b", 64)}, Executable: &asset{Filename: p.Binary, SHA256: strings.Repeat("c", 64)}}}
	if e = validateSubjects(subjects, names, p); e != nil {
		t.Fatal(e)
	}
	subjects[1].Executable.Filename = "raes-mcp"
	if e = validateSubjects(subjects, names, p); failureCode(e) != indexUnsupportedCode {
		t.Fatal("wrong executable refusal", e)
	}
	subjects[1].Executable.Filename = p.Binary
	subjects = append(subjects, subjects[0])
	if e = validateSubjects(subjects, names, p); failureCode(e) != "admission-subject-cardinality" {
		t.Fatal("wrong subject count refusal", e)
	}
}
func TestRuntimeSourceGuardrails(t *testing.T) {
	p := reviewedProfile(t)
	for _, entry := range []string{"120000 blob " + strings.Repeat("a", 40) + "\tLICENSE", "160000 commit " + strings.Repeat("a", 40) + "\timplementations/go/submodule", "100644 blob " + strings.Repeat("a", 40) + "\t../escape", "100644 blob " + strings.Repeat("a", 40) + "\tforeign", "100644 blob " + strings.Repeat("a", 40) + "\timplementations/go/.git/config"} {
		want := archiveInvalidCode
		if strings.Contains(entry, ".git/") {
			want = pathUnsafeCode
		}
		if _, _, _, e := sourceEntry(entry, p, map[string]bool{}); failureCode(e) != want {
			t.Fatalf("entry %q: %v", entry, e)
		}
	}
	seen := map[string]bool{}
	line := "100755 blob " + strings.Repeat("a", 40) + "\timplementations/go/cmd/raes/main.go"
	if _, _, mode, e := sourceEntry(line, p, seen); e != nil || mode != 0755 {
		t.Fatal(mode, e)
	}
	if _, _, _, e := sourceEntry(line, p, seen); failureCode(e) != archiveInvalidCode {
		t.Fatal("wrong duplicate entry refusal", e)
	}
	if _, e := sourceArchive(t.Context(), t.TempDir(), "--flag", p); failureCode(e) != "release-source-unavailable" {
		t.Fatal("wrong source flag refusal", e)
	}
}
func TestRuntimeArchiveEscape(t *testing.T) {
	for _, kind := range []string{"traversal", "link", "hardlink", "duplicate", "special"} {
		t.Run(kind, func(t *testing.T) {
			data := unsafeArchiveFixture(t, kind)
			if e := extractArchive(t.Context(), data, filepath.Join(t.TempDir(), "output")); failureCode(e) != archiveInvalidCode {
				t.Fatalf("unsafe archive: %v", e)
			}
		})
	}
}
func TestNativeBuildRefusesStaleOutputWithoutReplacingIt(t *testing.T) {
	p := reviewedProfile(t)
	base := t.TempDir()
	dist := filepath.Join(base, "dist")
	if e := os.Mkdir(dist, 0700); e != nil {
		t.Fatal(e)
	}
	writeFixture(t, filepath.Join(dist, "sentinel"), []byte("retain"))
	o := options{dist: dist, evidence: filepath.Join(base, "evidence")}
	if e := buildRelease(t.Context(), o, releaseIdentity{}, p, nil); failureCode(e) != outputUnavailableCode {
		t.Fatal(e)
	}
	b, e := readTestFile(t, dist, "sentinel")
	if e != nil || string(b) != "retain" {
		t.Fatal("stale output changed", e)
	}
	// The first reserved directory must be removed when the second already exists.
	o.dist = filepath.Join(base, "fresh")
	o.evidence = dist
	if e = buildRelease(t.Context(), o, releaseIdentity{}, p, nil); failureCode(e) != outputUnavailableCode {
		t.Fatal("wrong existing evidence refusal", e)
	}
	if _, e = os.Stat(o.dist); !os.IsNotExist(e) {
		t.Fatal("partial output retained", e)
	}
}
func TestRuntimeUnsignedMutation(t *testing.T) {
	a, e := os.OpenRoot(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer func() { _ = a.Close() }()
	expected := t.TempDir()
	if e = writeNew(a, "file", []byte("actual")); e != nil {
		t.Fatal(e)
	}
	writeFixture(t, filepath.Join(expected, "file"), []byte("different"))
	if e = compareFiles(a, expected, map[string]bool{"file": true}); failureCode(e) != "admission-evidence-digest-mismatch" {
		t.Fatal("wrong byte comparison refusal", e)
	}
	writeFixture(t, filepath.Join(expected, "file"), []byte("actual"))
	if e = compareFiles(a, expected, map[string]bool{"file": true}); e != nil {
		t.Fatal(e)
	}
}

func setUnsafeHeader(h *tar.Header, kind string) {
	switch kind {
	case "traversal":
		h.Name = "../escape"
	case "link":
		h.Typeflag = tar.TypeSymlink
		h.Linkname = "../escape"
	case "hardlink":
		h.Typeflag = tar.TypeLink
		h.Linkname = "../escape"
	case "special":
		h.Typeflag = tar.TypeFifo
	}
}
func TestRuntimeMissingSet(t *testing.T) {
	r, e := os.OpenRoot(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer func() { _ = r.Close() }()
	if e = exactDirectory(r, map[string]bool{"required": true}, "missing-set"); failureCode(e) != "missing-set" {
		t.Fatal("missing file was accepted", e)
	}
	if e = writeNew(r, "required", []byte("ok")); e != nil {
		t.Fatal(e)
	}
	if e = exactDirectory(r, map[string]bool{"required": true}, "missing-set"); e != nil {
		t.Fatal(e)
	}
}

func unsafeArchiveFixture(t *testing.T, kind string) []byte {
	t.Helper()
	var b bytes.Buffer
	g := gzip.NewWriter(&b)
	w := tar.NewWriter(g)
	h := &tar.Header{Name: "file", Mode: 0600, Typeflag: tar.TypeReg}
	setUnsafeHeader(h, kind)
	if e := w.WriteHeader(h); e != nil {
		t.Fatal(e)
	}
	if kind == "duplicate" {
		if e := w.WriteHeader(h); e != nil {
			t.Fatal(e)
		}
	}
	if e := w.Close(); e != nil {
		t.Fatal(e)
	}
	if e := g.Close(); e != nil {
		t.Fatal(e)
	}
	return b.Bytes()
}
func TestRuntimeSourceDirectory(t *testing.T) {
	parent := t.TempDir()
	link := filepath.Join(parent, "linked")
	if e := os.Symlink(t.TempDir(), link); e != nil {
		t.Fatal(e)
	}
	if _, e := sourceArchive(t.Context(), link, strings.Repeat("a", 40), reviewedProfile(t)); failureCode(e) != pathUnsafeCode {
		t.Fatalf("candidate path was not checked: %v", e)
	}
}
