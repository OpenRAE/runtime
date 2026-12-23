package main

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/OpenRAE/rae/implementations/tooling/go/archive"
)

func TestRuntimeOutputFailureFixtures(t *testing.T) {
	root, err := openDirectory(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if err = writeNewJSON(root, "invalid", make(chan int)); !errors.As(err, new(*json.UnsupportedTypeError)) {
		t.Fatal("wrong JSON type error", err)
	}
	if _, err = root.Stat("invalid"); !os.IsNotExist(err) {
		t.Fatal("invalid JSON left output", err)
	}
	if err = writeNew(root, "../foreign", nil); failureCode(err) != pathUnsafeCode {
		t.Fatal(err)
	}
	if err = writeAdmission(t.Context(), filepath.Join(root.Name(), "bad name"), admissionRecord{}); failureCode(err) != pathUnsafeCode {
		t.Fatal(err)
	}
	if err = writeNew(root, "sentinel", []byte("retain")); err != nil {
		t.Fatal(err)
	}
	if err = writeNew(root, "sentinel", []byte("replace")); failureCode(err) != outputUnavailableCode {
		t.Fatal(err)
	}
	got, err := root.ReadFile("sentinel")
	if err != nil || string(got) != "retain" {
		t.Fatal("changed output", err)
	}
	// This mount is read-only, even for the test process.
	readonly, err := openDirectory("/sys")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = readonly.Close() }()
	if err = writeNew(readonly, "runtime-release-test", nil); failureCode(err) != outputUnavailableCode {
		t.Fatal("read-only output accepted", err)
	}
	_ = root.Close()
	if err = exactDirectory(root, nil, "closed"); failureCode(err) != "closed" {
		t.Fatal(err)
	}
	if _, err = fileIdentity(root, "sentinel"); failureCode(err) != pathUnsafeCode {
		t.Fatal(err)
	}
}

func TestRuntimeDocumentLimitFixtures(t *testing.T) {
	dir := t.TempDir()
	root, err := openDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	for _, size := range []int{evidenceLimit - 1, evidenceLimit, evidenceLimit + 1} {
		data := append([]byte("{}"), bytes.Repeat([]byte(" "), size-2)...)
		writeFixture(t, filepath.Join(dir, "doc"), data)
		got, err := readDocument(root, "doc", "too-large", "invalid")
		if size <= evidenceLimit {
			if err != nil || !bytes.Equal(got, data) {
				t.Fatal(size, err)
			}
		} else if failureCode(err) != "too-large" {
			t.Fatal(size, err)
		}
	}
}

func TestRuntimeRegularFileLimitFixtures(t *testing.T) {
	dir := t.TempDir()
	root, err := openDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	checkRegularFileLimits(t, dir, root)
}

func TestRuntimeVerifierBoundaryFixtures(t *testing.T) {
	v, id, a, p := signedFixture(t)
	for _, size := range []int{verifierLimit - 1, verifierLimit, verifierLimit + 1} {
		data := encodeVerification(t, v)
		data = append(data, bytes.Repeat([]byte(" "), size-len(data))...)
		err := verifyStatement(data, id, a, p, reviewedProfile(t))
		if size <= verifierLimit {
			if err != nil {
				t.Fatal(size, err)
			}
		} else if failureCode(err) != "verifier-output-oversized" {
			t.Fatal(err)
		}
	}
}

func TestRuntimeStatementFailureFixtures(t *testing.T) {
	v, id, a, p := signedFixture(t)
	checkStatementFailures(t, v, id, a, p)
}

func TestRuntimeArchiveFailureFixtures(t *testing.T) {
	root, err := openDirectory(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	sink := extractionSink{root: root}
	if _, err = sink.File("short", strings.NewReader("x"), 2); !errors.Is(err, archive.ErrManifestMismatch) {
		t.Fatal("wrong short tar error", err)
	}
	if _, err = sink.File("exact", strings.NewReader("xy"), 2); err != nil {
		t.Fatal(err)
	}
	data, err := root.ReadFile("exact")
	if err != nil || string(data) != "xy" {
		t.Fatal("wrong extraction", err)
	}
	if _, err = sink.File("exact", strings.NewReader("changed"), 7); !errors.Is(err, os.ErrExist) {
		t.Fatal("wrong existing entry error", err)
	}
	if err = sink.Symlink("link", "target"); failureCode(err) != archiveInvalidCode {
		t.Fatal(err)
	}
	sentinel := errors.New("write refused")
	w := tar.NewWriter(rejectingWriter{sentinel})
	if err = writeTarFile(w, "file", nil, 0600); !errors.Is(err, sentinel) {
		t.Fatal(err)
	}
	w = tar.NewWriter(io.Discard)
	_ = w.Close()
	if err = writeTarFile(w, "file", []byte("x"), 0600); !errors.Is(err, tar.ErrWriteAfterClose) {
		t.Fatal("wrong closed tar error", err)
	}
	p := reviewedProfile(t)
	var b bytes.Buffer
	w = tar.NewWriter(&b)
	line := "100644 blob " + strings.Repeat("a", 40) + "\tLICENSE"
	if err = writeSourceTree(w, line, p, func(...string) ([]byte, error) { return nil, sentinel }); !errors.Is(err, sentinel) {
		t.Fatal(err)
	}
	if err = writeSourceTree(w, line, p, func(...string) ([]byte, error) { return []byte("license"), nil }); failureCode(err) != "release-source-unavailable" {
		t.Fatal(err)
	}
	if _, err = readRevisionFile(failingReader{}, &tar.Header{Name: "LICENSE", Typeflag: tar.TypeReg, Size: 1}); failureCode(err) != "release-sdl-revision-mismatch" {
		t.Fatal(err)
	}
}

func TestRuntimeZipLimitFixtures(t *testing.T) {
	checkZipLimits(t)
}

type rejectingWriter struct{ err error }

func (w rejectingWriter) Write([]byte) (int, error) { return 0, w.err }

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("read refused") }

func TestRuntimeMetadataAndLockFailures(t *testing.T) {
	p := reviewedProfile(t)
	for _, kind := range []string{"missing-mod", "missing-sum", "invalid-mod", "wrong-module", "replacement"} {
		t.Run(kind, func(t *testing.T) {
			checkMetadataFailure(t, kind, p)
		})
	}
}

func TestRuntimeAdmissionInputFailureFixtures(t *testing.T) {
	checkAdmissionInputs(t)
}

func checkRegularFileLimits(t *testing.T, dir string, root *os.Root) {
	t.Helper()
	for _, size := range []int{0, 1, 2} {
		writeFixture(t, filepath.Join(dir, "data"), bytes.Repeat([]byte("x"), size))
		got, err := readRegularBytes(root, "data", 1)
		if size <= 1 {
			if err != nil || len(got) != size {
				t.Fatal(size, err)
			}
		} else if failureCode(err) != "release-input-oversized" {
			t.Fatal(err)
		}
	}
	var err error
	writeFixture(t, filepath.Join(dir, "doc"), []byte(`{"truncated":`))
	if _, err = readDocument(root, "doc", "too-large", "invalid"); failureCode(err) != "invalid" {
		t.Fatal(err)
	}
	for _, n := range []int{254, 255, 256} {
		if safeName(strings.Repeat("a", n)) != (n <= 255) {
			t.Fatal("name boundary", n)
		}
	}
	file, err := root.Create("large")
	if err != nil {
		t.Fatal(err)
	}
	if err = file.Truncate(artifactLimit + 1); err != nil {
		t.Fatal(err)
	}
	_ = file.Close()
	if _, err = fileIdentity(root, "large"); failureCode(err) != "release-input-oversized" {
		t.Fatal(err)
	}
}

func checkStatementFailures(t *testing.T, v map[string]any, id releaseIdentity, a asset, p any) {
	t.Helper()
	for _, subjects := range [][]attestedSubject{nil, {{Name: "foreign"}}, {{Name: a.Filename, Digest: map[string]string{"sha256": a.SHA256}}, {Name: a.Filename, Digest: map[string]string{"sha256": a.SHA256}}}, {{Name: a.Filename, Digest: map[string]string{"sha256": a.SHA256, "other": "x"}}}} {
		if err := verifySubject(subjects, a); failureCode(err) != "admission-subject-digest-mismatch" {
			t.Fatal(err)
		}
	}
	statement, ok := v["statement"].(map[string]any)
	if !ok {
		t.Fatal("statement fixture")
	}
	for _, field := range []string{"_type", "predicateType", "subject"} {
		old := statement[field]
		statement[field] = nil
		if err := verifyStatement(encodeVerification(t, v), id, a, p, reviewedProfile(t)); failureCode(err) != runIdentityMismatchCode {
			t.Fatal("wrong statement refusal", field, err)
		}
		statement[field] = old
	}
	if err := verifyStatement(encodeVerification(t, v), id, a, make(chan int), reviewedProfile(t)); !errors.As(err, new(*json.UnsupportedTypeError)) {
		t.Fatal("wrong predicate type error", err)
	}
	for _, n := range []int{31, 32, 33} {
		if moduleSum("h1:"+base64.StdEncoding.EncodeToString(make([]byte, n))) != (n == 32) {
			t.Fatal("sum boundary", n)
		}
	}
	if moduleSum("invalid") {
		t.Fatal("missing sum prefix accepted")
	}
	if moduleSum("h1:?") {
		t.Fatal("invalid base64 accepted")
	}
	edges := moduleEdges([]string{"broken", "a@v1 b@v1", "a@v1 b@v1", "a@v1 foreign@v1"}, map[string]string{"a": "A", "b": "B"})
	if len(edges["a"]) != 1 || edges["a"][0] != "B" || len(edges["b"]) != 0 {
		t.Fatal(edges)
	}
}

func checkZipLimits(t *testing.T) {
	t.Helper()
	for _, limit := range []int64{0, 1, 2} {
		zr := pieceArchive(t, "valid", 1, []byte("x"))
		data, e := zipMember(zr.File[0], limit)
		if limit >= 1 {
			if e != nil || string(data) != "x" {
				t.Fatal(e)
			}
		} else if failureCode(e) != "release-corpus-invalid" {
			t.Fatal(e)
		}
		zr.File[0].Method = 65535
		if _, e = zipMember(zr.File[0], 2); failureCode(e) != "release-corpus-invalid" {
			t.Fatal("unknown method", e)
		}
	}
}

func checkAdmissionInputs(t *testing.T) {
	t.Helper()
	opts, id, p, policy, _, _ := admissionFileFixture(t)
	for _, kind := range []string{"evidence-dir", "dist-dir", "evidence-bytes", "index-json", "index-size"} {
		t.Run(kind, func(t *testing.T) {
			checkAdmissionFailure(t, kind, opts, id, p, policy)
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, e := compiledNotices(ctx, t.TempDir(), &debug.BuildInfo{}, nil, nil); failureCode(e) != "release-build-failed" {
		t.Fatal(e)
	}
	if e := verifyGitZip(filepath.Join(t.TempDir(), "missing"), nil, p.SDL); failureCode(e) != outputUnavailableCode {
		t.Fatal(e)
	}
}

func checkMetadataFailure(t *testing.T, kind string, p releaseProfile) {
	t.Helper()
	dir := t.TempDir()
	r, e := openDirectory(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer func() { _ = r.Close() }()
	mod := "module " + p.ModulePath + "\ngo 1.27.5\n"
	switch kind {
	case "invalid-mod":
		mod = "invalid"
	case "wrong-module":
		mod = "module foreign\n"
	case "replacement":
		mod += "replace example.org/a => ../a\n"
	}
	if kind != "missing-mod" {
		writeFixture(t, filepath.Join(dir, "go.mod"), []byte(mod))
	}
	if kind != "missing-sum" {
		writeFixture(t, filepath.Join(dir, "go.sum"), nil)
	}
	want := "runtime-dependency-unlocked"
	if kind == "missing-mod" || kind == "missing-sum" {
		want = pathUnsafeCode
	}
	if _, _, e = sourceMetadata(r, p); failureCode(e) != want {
		t.Fatal("wrong metadata refusal", e)
	}
}

func checkAdmissionFailure(t *testing.T, kind string, opts options, id releaseIdentity, p releaseProfile, policy map[string]string) {
	t.Helper()
	local := opts
	switch kind {
	case "evidence-dir":
		local.evidence = filepath.Join(t.TempDir(), "absent")
	case "dist-dir":
		local.dist = filepath.Join(t.TempDir(), "absent")
	default:
		name := indexFilename
		data := []byte(`{"unsupported":1}`)
		if kind == "evidence-bytes" {
			name = inventoryFilename
			data = []byte("changed")
		}
		if kind == "index-size" {
			data = bytes.Repeat([]byte("x"), evidenceLimit+1)
		}
		path := filepath.Join(opts.evidence, name)
		old, e := readTestFile(t, opts.evidence, name)
		if e != nil {
			t.Fatal(e)
		}
		writeFixture(t, path, data)
		defer writeFixture(t, path, old)
	}
	want := map[string]string{"evidence-dir": pathUnsafeCode, "dist-dir": pathUnsafeCode, "evidence-bytes": "admission-evidence-digest-mismatch", "index-json": indexUnsupportedCode, "index-size": "admission-evidence-oversized"}[kind]
	if _, _, e := admittedInputs(local, id, p, policy); failureCode(e) != want {
		t.Fatal("wrong admission input refusal", e)
	}
}
