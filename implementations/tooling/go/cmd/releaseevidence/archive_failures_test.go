package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime/debug"
	"testing"

	"github.com/OpenRAE/rae/implementations/tooling/go/archive"
)

func TestNativePackagingRefusesMissingRequiredInputs(t *testing.T) {
	for _, kind := range []string{"valid", "binary-parent", "binary", "source", "license", "notices", "module-notices", "toolchain"} {
		t.Run(kind, func(t *testing.T) {
			checkPackagingInput(t, kind)
		})
	}
}

func checkPackagingInput(t *testing.T, kind string) {
	t.Helper()
	p := reviewedProfile(t)
	root, bin := t.TempDir(), t.TempDir()
	binary := filepath.Join(bin, p.Binary)
	writeFixture(t, binary, []byte("executable"))
	writeFixture(t, filepath.Join(root, "LICENSE"), []byte("license"))
	writeFixture(t, filepath.Join(root, "THIRD_PARTY_NOTICES.md"), []byte("notices"))
	writeFixture(t, filepath.Join(root, p.ModuleDir, noticesFilename), []byte("module notices"))
	writeFixture(t, filepath.Join(root, p.ModuleDir, "go.mod"), []byte("module example.org/fixture\ngo 1.27.5\n"))
	binary, root = removePackagingInput(t, kind, binary, root)
	data, record, err := packageExecutable(t.Context(), binary, root, p, &debug.BuildInfo{}, nil)
	if kind == "valid" {
		if err != nil || len(data) == 0 || record.Filename != p.Binary || record.Size != int64(len("executable")) {
			t.Fatal("valid packaging input refused", err)
		}
		return
	}
	want := pathUnsafeCode
	switch kind {
	case "toolchain":
		want = "release-build-failed"
	case "module-notices":
		want = licenseNoticeCode
	}
	if failureCode(err) != want || len(data) != 0 || record != (asset{}) {
		t.Fatalf("missing %s accepted: %v", kind, err)
	}
}

func removePackagingInput(t *testing.T, kind, binary, root string) (string, string) {
	t.Helper()
	var remove string
	switch kind {
	case "binary-parent":
		binary = filepath.Join(t.TempDir(), "absent", "raes")
	case "binary":
		remove = binary
	case "source":
		root = filepath.Join(root, "absent")
	case "license":
		remove = filepath.Join(root, "LICENSE")
	case "notices":
		remove = filepath.Join(root, "THIRD_PARTY_NOTICES.md")
	case "module-notices":
		remove = filepath.Join(root, reviewedProfile(t).ModuleDir, noticesFilename)
	case "toolchain":
		t.Setenv("PATH", t.TempDir())
	}
	if remove != "" {
		if err := os.Remove(remove); err != nil {
			t.Fatal(err)
		}
	}
	return binary, root
}

func TestNativeExtractionRejectsInvalidOrRepeatedOutputs(t *testing.T) {
	destination := filepath.Join(t.TempDir(), "extracted")
	if err := extractArchive(t.Context(), []byte("invalid gzip"), destination); failureCode(err) != "admission-archive-invalid" {
		t.Fatalf("invalid archive accepted: %v", err)
	}
	if err := extractArchive(t.Context(), nil, destination); failureCode(err) != "release-output-unavailable" {
		t.Fatalf("existing extraction output accepted: %v", err)
	}
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	sink := extractionSink{root: root}
	if _, checkErr := sink.File("short", bytes.NewReader([]byte("x")), 2); !errors.Is(checkErr, archive.ErrManifestMismatch) {
		t.Fatal("wrong short entry error", checkErr)
	}
	if _, checkErr := sink.File("short", bytes.NewReader(nil), 0); !errors.Is(checkErr, os.ErrExist) {
		t.Fatal("wrong duplicate entry error", checkErr)
	}
	if checkErr := sink.Symlink("link", "outside"); failureCode(checkErr) != "admission-archive-invalid" {
		t.Fatalf("archive link accepted: %v", checkErr)
	}
}

func TestNativeReservedOutputsRefuseAbsentParentsAndUnsafeNames(t *testing.T) {
	for _, path := range []string{filepath.Join(t.TempDir(), "absent", "dist"), filepath.Join(t.TempDir(), "a=b")} {
		if output, err := reserveOutput(path); failureCode(err) != pathUnsafeCode || output != nil {
			t.Fatalf("unsafe output accepted: %v", err)
		}
	}
}
