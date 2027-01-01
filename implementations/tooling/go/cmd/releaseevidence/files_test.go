package main

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestNativeFilesRefuseLinksAndSpecialFiles(t *testing.T) {
	for _, kind := range []string{"link", "fifo", "directory", "parent-link"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			outside := t.TempDir()
			writeFixture(t, filepath.Join(outside, "file"), []byte("outside"))
			name := unsafeFixture(t, root, outside, kind)
			dir, err := openDirectory(root)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = dir.Close() }()
			if file, checkErr := openRegular(dir, name); failureCode(checkErr) != pathUnsafeCode {
				if file != nil {
					_ = file.Close()
				}
				t.Error("wrong file refusal", checkErr)
			}
		})
	}
}

func unsafeFixture(t *testing.T, root, outside, kind string) string {
	t.Helper()
	name := "file"
	switch kind {
	case "link":
		if checkErr := os.Symlink(filepath.Join(outside, "file"), filepath.Join(root, name)); checkErr != nil {
			t.Fatal(checkErr)
		}
	case "fifo":
		if checkErr := syscall.Mkfifo(filepath.Join(root, name), 0o600); checkErr != nil {
			t.Fatal(checkErr)
		}
	case "directory":
		if checkErr := os.Mkdir(filepath.Join(root, name), 0o700); checkErr != nil {
			t.Fatal(checkErr)
		}
	case "parent-link":
		if checkErr := os.Symlink(outside, filepath.Join(root, "parent")); checkErr != nil {
			t.Fatal(checkErr)
		}
		name = "parent/file"
	}
	return name
}

func writeFixture(t *testing.T, name string, data []byte) {
	t.Helper()
	if checkErr := os.MkdirAll(filepath.Dir(name), 0700); checkErr != nil {
		t.Fatal(checkErr)
	}
	root, err := os.OpenRoot(filepath.Dir(name))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if checkErr := root.WriteFile(filepath.Base(name), data, 0600); checkErr != nil {
		t.Fatal(checkErr)
	}
}
