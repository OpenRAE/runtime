package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRuntimeGoResolution(t *testing.T) {
	for _, kind := range []string{"relative", "missing", "non-executable", "world-writable-file", "group-writable-file", "world-writable-directory", "directory", "broken-link", "valid", "linked", "group-writable"} {
		t.Run(kind, func(t *testing.T) { checkGoResolution(t, kind) })
	}
}

func checkGoResolution(t *testing.T, kind string) {
	t.Helper()
	root := t.TempDir()
	bin := filepath.Join(root, "go", "bin")
	path := filepath.Join(bin, "go")
	writeFixture(t, path, []byte("#!/bin/sh\nprintf '%s\\n%s\\n' \"$0\" \"$PATH\"\n"))
	setToolFixtureMode(t, path, 0700)
	search := bin
	var err error
	switch kind {
	case "relative":
		t.Chdir(root)
		search = "go/bin"
	case "missing":
		err = os.Remove(path)
	case "non-executable":
		setToolFixtureMode(t, path, 0600)
	case "world-writable-file":
		setToolFixtureMode(t, path, 0702)
	case "group-writable-file":
		setToolFixtureMode(t, path, 0720)
	case "world-writable-directory":
		setToolFixtureMode(t, bin, 0702)
	case "directory":
		search = t.TempDir()
		err = os.Mkdir(filepath.Join(search, "go"), 0700)
	case "broken-link":
		search = t.TempDir()
		err = os.Symlink(filepath.Join(root, "absent"), filepath.Join(search, "go"))
	case "linked":
		search = t.TempDir()
		err = os.Symlink(path, filepath.Join(search, "go"))
	case "group-writable":
		setToolFixtureMode(t, bin, 0770)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", search)
	output, runErr := execute(t.Context(), "go", "", nil, releaseEnvironment(false), verifierLimit)
	if kind == "valid" || kind == "linked" || kind == "group-writable" {
		want := path + "\n" + bin + ":/usr/bin:/bin\n"
		if runErr != nil || string(output) != want {
			t.Fatalf("output=%q want=%q error=%v", output, want, runErr)
		}
		return
	}
	if failureCode(runErr) != "verifier-unavailable" || len(output) != 0 {
		t.Fatalf("unsafe Go accepted: output=%q error=%v", output, runErr)
	}
}

func TestRuntimeChildPath(t *testing.T) {
	bin := t.TempDir()
	writeFixture(t, filepath.Join(bin, "go"), []byte("#!/bin/sh\nprintf '%s' \"$PATH\"\n"))
	setToolFixtureMode(t, filepath.Join(bin, "go"), 0700)
	t.Setenv("PATH", bin+":"+t.TempDir())
	env := append(releaseEnvironment(false), "PATH=/untrusted", "PATH=/also-untrusted")
	output, err := execute(t.Context(), "go", "", nil, env, verifierLimit)
	if err != nil || string(output) != bin+":/usr/bin:/bin" {
		t.Fatalf("child PATH=%q error=%v", output, err)
	}
}

func TestRuntimeFixedGitPath(t *testing.T) {
	bin := t.TempDir()
	writeFixture(t, filepath.Join(bin, "git"), []byte("#!/bin/sh\nexit 97\n"))
	setToolFixtureMode(t, filepath.Join(bin, "git"), 0700)
	t.Setenv("PATH", bin)
	output, err := execute(t.Context(), "git", "", []string{"--version"}, releaseEnvironment(false), verifierLimit)
	if err != nil || !strings.HasPrefix(string(output), "git version ") {
		t.Fatalf("Git path changed: output=%q error=%v", output, err)
	}
}

func TestRuntimeSystemToolChildPath(t *testing.T) {
	bin := t.TempDir()
	writeFixture(t, filepath.Join(bin, "go"), []byte("#!/bin/sh\nexit 97\n"))
	setToolFixtureMode(t, filepath.Join(bin, "go"), 0700)
	t.Setenv("PATH", bin)
	for _, executable := range []string{"git", "/usr/bin/gh"} {
		t.Run(executable, func(t *testing.T) {
			env := append(releaseEnvironment(false), "PATH=/untrusted", "PATH=/also-untrusted")
			cmd, err := toolCommand(t.Context(), executable, nil, env)
			if err != nil {
				t.Fatal(err)
			}
			var paths []string
			for _, value := range cmd.Env {
				if strings.HasPrefix(value, "PATH=") {
					paths = append(paths, value)
				}
			}
			if len(paths) != 1 || paths[0] != "PATH=/usr/bin:/bin" {
				t.Fatalf("%s child PATH=%q", executable, paths)
			}
		})
	}
}

func setToolFixtureMode(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if err = root.Chmod(filepath.Base(path), mode); err != nil {
		t.Fatal(err)
	}
}

func TestRuntimeSBOMRefusals(t *testing.T) {
	for kind, test := range map[string]struct{ script, want string }{
		"absent tool":      {"", verifierUnavailableCode},
		"failed tool":      {"exit 1", "verifier-rejected"},
		"invalid document": {"echo text", "release-sbom-invalid"},
		"no metadata":      {"echo '{}'", "release-sbom-invalid"},
	} {
		t.Run(kind, func(t *testing.T) {
			bin := t.TempDir()
			writeFixture(t, filepath.Join(bin, "go"), []byte("#!/bin/sh\necho /modules\n"))
			setToolFixtureMode(t, filepath.Join(bin, "go"), 0700)
			if test.script != "" {
				writeFixture(t, filepath.Join(bin, "syft"), []byte("#!/bin/sh\n"+test.script+"\n"))
				setToolFixtureMode(t, filepath.Join(bin, "syft"), 0700)
			}
			t.Setenv("PATH", bin)
			data, err := scanSBOM(t.Context(), t.TempDir(), "file", filepath.Join(bin, "raes"), subject{})
			if failureCode(err) != test.want || data != nil {
				t.Fatalf("data=%q error=%v; want %s", data, err, test.want)
			}
		})
	}
}
