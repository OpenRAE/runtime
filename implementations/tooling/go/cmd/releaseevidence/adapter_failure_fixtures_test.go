package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"

	"golang.org/x/mod/module"
)

func goOutputFixture(t *testing.T, data []byte) {
	t.Helper()
	bin := t.TempDir()
	writeFixture(t, filepath.Join(bin, "response"), data)
	writeFixture(t, filepath.Join(bin, "go"), []byte("#!/bin/sh\nexec /bin/cat '"+filepath.Join(bin, "response")+"'\n"))
	root, err := openDirectory(bin)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if err = root.Chmod("go", 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
}

func TestRuntimeCompiledNoticeAdapterFailures(t *testing.T) {
	for _, kind := range []string{"json", "relative", "missing-standard", "module-path", "module-version", "missing-module", "total", "valid"} {
		t.Run(kind, func(t *testing.T) { checkCompiledNoticeAdapter(t, kind) })
	}
}
func checkCompiledNoticeAdapter(t *testing.T, kind string) {
	t.Helper()
	standard, cache := t.TempDir(), t.TempDir()
	writeFixture(t, filepath.Join(standard, "LICENSE"), []byte("standard license"))
	info := &debug.BuildInfo{GoVersion: "go1.27.5", Deps: []*debug.Module{{Path: "example.org/dep", Version: "v1.0.0"}}}
	writeFixture(t, filepath.Join(cache, "example.org/dep@v1.0.0/LICENSE"), []byte("module license"))
	switch kind {
	case "relative":
		standard = "relative"
	case "missing-standard":
		standard = t.TempDir()
	case "module-path":
		info.Deps[0].Path = "--invalid"
	case "module-version":
		info.Deps[0].Version = "v1/escape"
	case "missing-module":
		cache = t.TempDir()
	}
	data, err := json.Marshal(map[string]string{"GOROOT": standard, "GOMODCACHE": cache})
	if err != nil {
		t.Fatal(err)
	}
	if kind == "json" {
		data = []byte("{")
	}
	goOutputFixture(t, data)
	original := []byte("original")
	if kind == "total" {
		original = []byte(strings.Repeat("a", evidenceLimit))
	}
	got, err := compiledNotices(t.Context(), t.TempDir(), info, original, nil)
	if kind == "valid" {
		if err != nil || !strings.Contains(string(got), "module license") || !strings.HasPrefix(string(got), "original") {
			t.Fatal("wrong compiled notices", err)
		}
		return
	}
	want := licenseUnavailableCode
	if kind == "missing-standard" {
		want = "release-license-missing"
	}
	if failureCode(err) != want {
		t.Fatal(kind, err)
	}
}

func TestRuntimeDownloadAdapterFailures(t *testing.T) {
	for _, kind := range []string{"json", "path", "zip", "sum", "mod-missing", "mod-sum"} {
		t.Run(kind, func(t *testing.T) { checkDownloadAdapter(t, kind) })
	}
}
func checkDownloadAdapter(t *testing.T, kind string) {
	t.Helper()
	_, p, source := sdlFixture(t, true)
	scratch := t.TempDir()
	escaped, err := module.EscapePath(p.Module)
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(scratch, "cache/cache/download", escaped, "@v", p.Version)
	proxy := strings.TrimPrefix(source.Proxy, "file://")
	for _, ext := range []string{".zip", ".mod"} {
		data, e := readTestFile(t, proxy, filepath.Join(escaped, "@v", p.Version+ext))
		if e != nil {
			t.Fatal(e)
		}
		writeFixture(t, base+ext, data)
	}
	result := map[string]string{"Path": p.Module, "Version": p.Version, "Sum": p.Sum, "GoModSum": p.GoModSum, "Zip": base + ".zip", "GoMod": base + ".mod"}
	switch kind {
	case "path":
		result["Zip"] = filepath.Join(t.TempDir(), "foreign.zip")
	case "zip":
		writeFixture(t, base+".zip", []byte("truncated"))
	case "sum":
		p.Sum = "h1:" + strings.Repeat("A", 43) + "="
		result["Sum"] = p.Sum
	case "mod-missing":
		if err = os.Remove(base + ".mod"); err != nil {
			t.Fatal(err)
		}
	case "mod-sum":
		writeFixture(t, base+".mod", []byte("module foreign\n"))
	}
	data, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if kind == "json" {
		data = []byte("{")
	}
	goOutputFixture(t, data)
	err = downloadSDL(t.Context(), scratch, p, source.Proxy)
	want := map[string]string{"json": "release-sdl-sum-mismatch", "path": pathUnsafeCode, "zip": "release-sdl-zip-invalid", "sum": "release-sdl-sum-mismatch", "mod-missing": pathUnsafeCode, "mod-sum": "release-sdl-sum-mismatch"}[kind]
	if failureCode(err) != want {
		t.Fatal(kind, err)
	}
}
