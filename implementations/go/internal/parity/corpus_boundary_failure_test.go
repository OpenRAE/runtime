package parity

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"testing/iotest"
)

func corpusManifestBytes(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(corpusPath, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestCorpusAdmissionRejectsIncompleteAndAmbiguousCases(t *testing.T) {
	manifest := corpusManifestBytes(t)
	const valid = `{"name":"fixture","surface":"cli","command":"version","result":{}}`
	for name, files := range map[string]fstest.MapFS{
		"manifest absent":       {},
		"case directory absent": {"manifest.json": {Data: manifest}},
		"no cases":              {"manifest.json": {Data: manifest}, "cases": {Mode: fs.ModeDir}},
		"invalid JSON":          {"manifest.json": {Data: manifest}, "cases/a.json": {Data: []byte(`{`)}},
		"identity absent":       {"manifest.json": {Data: manifest}, "cases/a.json": {Data: []byte(`{"result":{}}`)}},
		"result absent":         {"manifest.json": {Data: manifest}, "cases/a.json": {Data: []byte(`{"name":"a","surface":"cli","command":"version"}`)}},
		"ambiguous identity":    {"manifest.json": {Data: manifest}, "cases/a.json": {Data: []byte(valid)}, "cases/b.json": {Data: []byte(valid)}},
	} {
		t.Run(name, func(t *testing.T) {
			if cases, err := Load(files); err == nil || cases != nil {
				t.Fatalf("invalid corpus returned cases: %v", err)
			}
		})
	}
	for _, files := range []map[string]string{{"": "sha256:a"}, {"a": "invalid"}, {"a": "sha256:" + strings.Repeat("a", 64)}} {
		raw, err := json.Marshal(map[string]any{"name": "fixture", "surface": "cli", "command": "version", "result": map[string]any{}, "files": files})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = loadCase(fstest.MapFS{"case.json": {Data: raw}}, "case.json"); err == nil {
			t.Fatal("an invalid or unavailable input was admitted")
		}
	}
}

func TestCorpusManifestRequiresCompleteProvenance(t *testing.T) {
	for _, field := range []string{"schema", "python_commit", "python_tree", "recorder_sha256", "lock_sha256", "python_version", "unicode_version", "hash_seed"} {
		t.Run(field, func(t *testing.T) {
			raw := invalidCorpusManifest(t, field)
			if err := validateManifest(fstest.MapFS{"manifest.json": {Data: raw}}); err == nil {
				t.Fatal("invalid provenance was admitted")
			}
		})
	}
	if hexDigest(strings.Repeat("g", 64), 64) || hexDigest("a", 64) {
		t.Fatal("non-hexadecimal input was accepted as an object identity")
	}
}

func invalidCorpusManifest(t *testing.T, field string) []byte {
	t.Helper()
	var manifest map[string]any
	if err := json.Unmarshal(corpusManifestBytes(t), &manifest); err != nil {
		t.Fatal(err)
	}
	if field == "schema" {
		manifest[field] = "unknown"
	} else {
		provenance, ok := manifest["provenance"].(map[string]any)
		if !ok {
			t.Fatal("fixture provenance is not an object")
		}
		provenance[field] = "invalid"
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

type closeFailureFS struct{ fs.FS }
type closeFailureFile struct{ fs.File }

func (files closeFailureFS) Open(name string) (fs.File, error) {
	file, err := files.FS.Open(name)
	if err != nil {
		return nil, err
	}
	return closeFailureFile{file}, nil
}

func (file closeFailureFile) Close() error {
	return errors.Join(file.File.Close(), fs.ErrPermission)
}

func compressedCorpusInput(t *testing.T, data []byte) []byte {
	t.Helper()
	var output bytes.Buffer
	writer := gzip.NewWriter(&output)
	if _, err := writer.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}

func TestCorpusStorageRefusesReadCloseAndDecodeFailures(t *testing.T) {
	if _, err := readLimited(fstest.MapFS{}, "missing", 1); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing input returned %v", err)
	}
	if _, err := readLimited(closeFailureFS{fstest.MapFS{"a": {Data: []byte("x")}}}, "a", 1); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("close failure returned %v", err)
	}
	if _, err := readBounded(iotest.ErrReader(fs.ErrPermission), 1); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("read failure returned %v", err)
	}
	if _, err := readBounded(strings.NewReader("too long"), 1); err == nil {
		t.Fatal("the reader exceeded its byte limit")
	}
}

func TestCorpusBlobStorageRefusesMalformedInputs(t *testing.T) {
	identity := strings.Repeat("a", 64)
	for _, encoded := range [][]byte{
		[]byte(`{`), []byte(`{"parts":0}`), []byte(`{"parts":513}`), []byte(`{"parts":1}`),
		{0x1f, 0x8b}, compressedCorpusInput(t, []byte("different content")),
	} {
		if value, err := readBlob(fstest.MapFS{"inputs/" + identity: {Data: encoded}}, identity); err == nil || value != nil {
			t.Fatalf("invalid blob returned data: %v", err)
		}
	}
	for _, identity := range []string{"invalid", strings.Repeat("a", 64)} {
		if _, err := readBlob(fstest.MapFS{}, identity); err == nil {
			t.Fatal("an unavailable blob was returned")
		}
	}
	for _, marker := range [][]byte{nil, {1, 'x'}} {
		if _, err := readPieces(fstest.MapFS{"pieces/" + identity + "/0": {Data: marker}}, identity, []byte(`{"parts":1}`)); err == nil {
			t.Fatal("an invalid piece marker was accepted")
		}
	}
	encoded := compressedCorpusInput(t, []byte("fixture"))
	sum := sha256.Sum256([]byte("fixture"))
	id := hex.EncodeToString(sum[:])
	if _, err := readBlob(fstest.MapFS{"inputs/" + id: {Data: encoded[:len(encoded)-1]}}, id); err == nil {
		t.Fatal("a truncated compressed input was returned")
	}
}

func TestCorpusDocumentDecodingRejectsMalformedInputs(t *testing.T) {
	for _, document := range []string{`{`, `{"document_ref":true}`} {
		if _, err := documentBytes(fstest.MapFS{"case.json": {Data: []byte(document)}}, "case.json"); err == nil {
			t.Fatal("an invalid document reference was accepted")
		}
	}
	var value struct{ Name string }
	for _, document := range []string{`{`, `{"Name":"a"} {}`} {
		if err := decodeJSON([]byte(document), "fixture", &value); err == nil {
			t.Fatal("a malformed or trailing JSON value was accepted")
		}
	}
}

func TestCorpusWorkspaceFailuresDoNotInvokeTheConsole(t *testing.T) {
	for name, files := range map[string]map[string][]byte{
		"unsupported recipe": {"input-recipes.json": []byte(`{}`)},
		"invalid name":       {"": nil},
		"malformed setup":    {"setup.json": []byte(`{`)},
		"unsupported setup":  {"setup.json": []byte(`{"commands":[["unknown"]]}`)},
	} {
		t.Run(name, func(t *testing.T) {
			called := false
			err := executeCase(t.Context(), Case{Files: files}, func(string, int, []byte, map[string]any) error { called = true; return nil })
			if err == nil || called {
				t.Fatalf("invalid workspace invoked its inspection: %v", err)
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := executeCase(ctx, Case{}, func(string, int, []byte, map[string]any) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled command returned %v", err)
	}
	if err := runSetup(ctx, t.TempDir(), map[string][]byte{"setup.json": []byte(`{"commands":[["sdl","resolve","scenario.yaml"]]}`)}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled setup returned %v", err)
	}
	if _, err := commandRunner()(t.Context(), Case{Files: map[string][]byte{"input-recipes.json": nil}}); err == nil {
		t.Fatal("a refused workspace produced a command result")
	}
	directory := t.TempDir()
	file := filepath.Join(directory, "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{file, directory} {
		if err := materialize(target, map[string][]byte{"file/child": nil}); err == nil {
			t.Fatal("a file was accepted as a directory")
		}
	}
	if err := os.Mkdir(filepath.Join(directory, "directory"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := materialize(directory, map[string][]byte{"directory": nil}); err == nil {
		t.Fatal("a directory was replaced as a file")
	}
}

func TestCorpusComparisonsRefuseInvalidRecordsAndMissingRunners(t *testing.T) {
	for _, pair := range [][2]string{{`{`, `{}`}, {`{}`, `{`}, {`{} {}`, `{}`}} {
		if _, err := compareResults(json.RawMessage(pair[0]), json.RawMessage(pair[1])); err == nil {
			t.Fatal("an unreadable result compared successfully")
		}
	}
	if difference, err := compareResults(json.RawMessage(`-1.20`), json.RawMessage(`-12e-1`)); err != nil || difference != "" {
		t.Fatalf("equivalent negative numbers differ: %s, %v", difference, err)
	}
	cases := []Case{{Surface: "cli", Command: "version"}}
	for _, registration := range []struct {
		runners map[string]Runner
		keys    []string
	}{
		{map[string]Runner{}, nil},
		{map[string]Runner{}, []string{"cli version", "cli version"}},
		{map[string]Runner{"missing": commandRunner()}, nil},
	} {
		if err := checkCoverage(cases, registration.runners, registration.keys, true); err == nil {
			t.Fatal("an incomplete runner registry passed")
		}
	}
}

func TestCorpusGeneratedInventoryDistinguishesChangedAndUnreadableFiles(t *testing.T) {
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "result.json"), []byte(`{"value":2}`), 0o600); err != nil {
		t.Fatal(err)
	}
	generated := map[string]any{}
	if err := collectGenerated(Case{}, directory, generated); err != nil || len(generated) != 1 {
		t.Fatalf("generated artifact was not inventoried: %v", err)
	}
	if err := os.WriteFile(filepath.Join(directory, "result.json"), []byte(`{`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := collectGenerated(Case{}, directory, generated); err == nil {
		t.Fatal("an unreadable generated artifact was inventoried")
	}
	if err := os.Remove(filepath.Join(directory, "result.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(directory, "absent"), filepath.Join(directory, "result.json")); err != nil {
		t.Fatal(err)
	}
	if err := collectGenerated(Case{}, directory, generated); err == nil {
		t.Fatal("an unavailable generated artifact was inventoried")
	}
	if got := optionValue([]string{"--format=json", "--", "--format", "text"}, "--format"); got != "json" {
		t.Fatalf("format after the option terminator took effect: %q", got)
	}
	if _, err := projectStdout(Case{}, []byte(`{`)); err == nil {
		t.Fatal("an unreadable command result was projected")
	}
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "absent"))
	if err := executeCase(t.Context(), Case{}, func(string, int, []byte, map[string]any) error { return nil }); err == nil {
		t.Fatal("an unavailable workspace was used")
	}
}

func TestCorpusTraceRejectsMalformedRequestsResponsesAndBindings(t *testing.T) {
	for _, raw := range []string{`{`, `[]`, `{}`, `{"responses":[true]}`} {
		if _, err := httpTraceComparison(json.RawMessage(raw)); err == nil {
			t.Fatal("a malformed trace compared successfully")
		}
	}
	for _, raw := range []string{`{`, `{"value":4}`, `{"value":"text"}`} {
		if err := saveTraceBindings(json.RawMessage(raw), map[string]string{"saved": "/absent/leaf"}, map[string]string{}); err == nil {
			t.Fatal("an absent trace field was saved")
		}
	}
	if _, err := tracePointerText(map[string]any{"value": 4}, "/value"); err == nil {
		t.Fatal("a non-text trace field was saved as text")
	}
	for _, request := range []string{`{`, `{"requests":[{"method":"bad method","path":"http://testserver/"}]}`, `{"requests":[{"method":"GET","path":"http://testserver/","body_file":"absent"}]}`, `{"requests":[{"method":"GET","path":"http://testserver/","save":{"saved":"/absent/leaf"}}]}`} {
		if _, err := httpTrace(t.Context(), Case{Files: map[string][]byte{"request.json": []byte(request)}}); err == nil {
			t.Fatal("an invalid HTTP trace completed")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := httpTrace(ctx, Case{Files: map[string][]byte{"request.json": []byte(`{}`)}}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled trace returned %v", err)
	}
	if _, err := httpDescription(ctx, Case{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled HTTP description returned %v", err)
	}
}
