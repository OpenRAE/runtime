package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestNativeNoticesKeepUpstreamLicenseAndNoticeBytes(t *testing.T) {
	dir := t.TempDir()
	license := []byte("exact upstream license\n")
	notice := []byte("exact upstream notice\n")
	writeFixture(t, filepath.Join(dir, "LICENSE"), license)
	writeFixture(t, filepath.Join(dir, "NOTICE.md"), notice)
	writeFixture(t, filepath.Join(dir, "license.go"), []byte("excluded source"))
	nested := []byte("exact nested license\n")
	if err := os.Mkdir(filepath.Join(dir, "copied"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(dir, "copied", "LICENSE"), nested)
	data, err := moduleNotices(dir, "example.org/dep@v1.0.0", true)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, license) || !bytes.Contains(data, notice) || !bytes.Contains(data, nested) || bytes.Contains(data, []byte("excluded source")) {
		t.Errorf("notices did not preserve the selected upstream texts")
	}
	other, err := moduleNotices(dir, "example.org/dep@v1.0.0", true)
	if err != nil || !bytes.Equal(data, other) {
		t.Errorf("notices are not deterministic: %v", err)
	}
}

func TestNativeNoticesRefuseMissingLinkedOrOversizedLicense(t *testing.T) {
	for _, kind := range []string{"missing", "linked", "oversized"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			switch kind {
			case "linked":
				other := filepath.Join(t.TempDir(), "LICENSE")
				writeFixture(t, other, []byte("outside"))
				if err := os.Symlink(other, filepath.Join(dir, "LICENSE")); err != nil {
					t.Fatal(err)
				}
			case "oversized":
				writeFixture(t, filepath.Join(dir, "LICENSE"), []byte(strings.Repeat("x", evidenceLimit+1)))
			}
			want := licenseUnavailableCode
			if kind == "missing" {
				want = "release-license-missing"
			}
			if _, err := moduleNotices(dir, "example.org/dep@v1.0.0", true); failureCode(err) != want {
				t.Error("wrong license refusal", err)
			}
		})
	}
}

func TestNestedLicenseDoesNotLicenseTheModule(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "LICENSES"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(dir, "LICENSES", "NOTICE"), []byte("notice"))
	writeFixture(t, filepath.Join(dir, "LICENSES", "LICENSE"), []byte("copied code"))
	if _, err := moduleNotices(dir, "example.org/dep@v1.0.0", true); failureCode(err) != "release-license-missing" {
		t.Error("wrong license refusal", err)
	}
}

func TestNativeNoticeTraversalModes(t *testing.T) {
	dir := t.TempDir()
	writeFixture(t, filepath.Join(dir, "LICENSE"), []byte("module license\n"))
	writeFixture(t, filepath.Join(dir, "NOTICE"), []byte("module notice\n"))
	writeFixture(t, filepath.Join(dir, "COPYING.examples", "NOTICE"), []byte("nested notice\n"))
	writeFixture(t, filepath.Join(dir, "copied", "LICENSE"), []byte("nested license\n"))
	writeFixture(t, filepath.Join(dir, "README"), []byte("not a notice\n"))
	root, err := openDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	for _, nested := range []bool{false, true} {
		got, err := noticeFiles(root, nested)
		want := []string{"LICENSE", "NOTICE"}
		if nested {
			want = []string{"COPYING.examples/NOTICE", "LICENSE", "NOTICE", "copied/LICENSE"}
		}
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("nested=%t: files=%q want=%q error=%v", nested, got, want, err)
		}
	}
}

func TestRuntimeNoticeBudgetBoundaries(t *testing.T) {
	t.Parallel()
	const label = "module"
	// The budget includes the section header, filename and reserved separator bytes.
	header := "\n\n## " + label + "\n"
	maximum := evidenceLimit - len(header) - len("LICENSE") - 16
	for _, size := range []int{maximum - 1, maximum, maximum + 1} {
		dir := t.TempDir()
		license := bytes.Repeat([]byte("x"), size)
		writeFixture(t, filepath.Join(dir, "LICENSE"), license)
		data, err := moduleNotices(dir, label, true)
		if size <= maximum {
			want := append([]byte(header+"\n### LICENSE\n\n"), license...)
			want = append(want, '\n')
			if err != nil || !bytes.Equal(data, want) {
				t.Fatal(size, err)
			}
		} else if failureCode(err) != licenseUnavailableCode {
			t.Fatal(size, err)
		}
	}
}
