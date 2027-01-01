package main

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
)

func TestRuntimeMissingTemporaryParent(t *testing.T) {
	opts, id, p, policy := releaseBuildFixture(t)
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing"))
	if _, err := deriveGitSDL(t.Context(), opts, p); failureCode(err) != outputUnavailableCode {
		t.Fatal(err)
	}
	if _, err := deriveSDL(t.Context(), opts.candidate, p.SDL, false, opts.sdlSource); failureCode(err) != outputUnavailableCode {
		t.Fatal(err)
	}
	if err := buildRelease(t.Context(), opts, id, p, policy); failureCode(err) != outputUnavailableCode {
		t.Fatal(err)
	}
	for _, dir := range []string{opts.dist, opts.evidence} {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatal("partial output", err)
		}
	}
}

func TestRuntimeGitLockFailureFixtures(t *testing.T) {
	opts, id, p, _ := releaseBuildFixture(t)
	root, err := openDirectory(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	name := p.ModuleDir + "/go.mod"
	if err = copyGitLock(t.Context(), opts, root, p.ModuleDir, name); failureCode(err) != pathUnsafeCode {
		t.Fatal(err)
	}
	if err = root.MkdirAll(p.ModuleDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err = copyGitLock(t.Context(), opts, root, p.ModuleDir, name); err != nil {
		t.Fatal(err)
	}
	if err = copyGitLock(t.Context(), opts, root, p.ModuleDir, name); failureCode(err) != outputUnavailableCode {
		t.Fatal("stale lock replaced", err)
	}
	if err = copyGitLock(t.Context(), opts, root, p.ModuleDir, p.ModuleDir+"/absent"); failureCode(err) != "release-source-unavailable" {
		t.Fatal(err)
	}
	opts.sourceSHA = strings.Repeat("f", 40)
	fresh, err := openDirectory(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = fresh.Close() }()
	if err = fresh.MkdirAll(p.ModuleDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err = copyGitLock(t.Context(), opts, fresh, p.ModuleDir, name); failureCode(err) != "verifier-rejected" {
		t.Fatal("wrong missing commit refusal", err)
	}
	if _, err = sourceArchive(t.Context(), opts.candidate, opts.sourceSHA, p); failureCode(err) != "release-source-unavailable" {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	opts.sourceSHA = id.SourceSHA
	// Git can read the locks without Go; the later Go cache cleanup fails.
	if _, err = deriveGitSDL(t.Context(), opts, p); failureCode(err) != outputUnavailableCode {
		t.Fatal(err)
	}
}

func TestRuntimeSDLRequirementCountFixtures(t *testing.T) {
	p := reviewedProfile(t).SDL
	for _, count := range []int{0, 1, 2} {
		m := &modfile.File{}
		for range count {
			m.Require = append(m.Require, &modfile.Require{Mod: module.Version{Path: p.Module, Version: p.Version}})
		}
		err := checkSDLRequirement(m, p)
		if count == 1 {
			if err != nil {
				t.Fatal(err)
			}
		} else if failureCode(err) != "release-sdl-locks-invalid" {
			t.Fatal(count, err)
		}
	}
	for _, sums := range []string{"bad\n", p.Module + " " + p.Version + " " + p.Sum + "\n", p.Module + " " + p.Version + " " + p.Sum + "\n" + p.Module + " " + p.Version + " " + p.Sum + "\n"} {
		if err := checkSDLSums([]byte(sums), p); failureCode(err) != "release-sdl-locks-invalid" {
			t.Fatal(err)
		}
	}
}

func TestRuntimePieceSizeFixtures(t *testing.T) {
	for _, size := range []int{262142, 262144, 262146} {
		data, err := decodePieces(pieceArchive(t, "valid", 1, []byte(strings.Repeat("a", size)+"\n")).File)
		if size <= 262144 {
			if err != nil || len(data) != size/2 {
				t.Fatal(size, err)
			}
		} else if failureCode(err) != "release-corpus-invalid" {
			t.Fatal(size, err)
		}
	}
	for _, data := range []string{"g0", "a", strings.Repeat("a", 262145)} {
		if _, err := decodePieces(pieceArchive(t, "valid", 1, []byte(data)).File); failureCode(err) != "release-corpus-invalid" {
			t.Fatal(err)
		}
	}
}

func TestRuntimePieceCountFixtures(t *testing.T) {
	// Empty pieces may be present. Only their concatenated ZIP supplies identity.
	corpus := corpusFixture(t, []byte(`{}`))
	p := reviewedProfile(t).SDL
	p.CorpusSHA256 = digestBytes(corpus)
	p.SchemaSHA256 = digestBytes([]byte(`{}`))
	for _, count := range []int{63, 64, 65} {
		r := pieceArchive(t, "many", count, nil)
		// Use one piece for the valid ZIP and leave the other ordered pieces empty.
		encoded := hex.EncodeToString(corpus)
		first := pieceArchive(t, "valid", 1, []byte(encoded)).File[0]
		first.Name = r.File[0].Name
		r.File[0] = first
		err := checkCorpus(r, "", p)
		if count <= 64 {
			if err != nil {
				t.Fatal(count, err)
			}
		} else if failureCode(err) != "release-corpus-invalid" {
			t.Fatal(count, err)
		}
	}
}

func TestRuntimeSourceCountFixtures(t *testing.T) {
	p := reviewedProfile(t)
	for _, count := range []int{16383, 16384, 16385} {
		var tree strings.Builder
		names := []string{"LICENSE", "THIRD_PARTY_NOTICES.md", p.ModuleDir + "/go.mod", p.ModuleDir + "/go.sum"}
		for i := range count {
			name := fmt.Sprintf("%s/f%d", p.ModuleDir, i)
			if i < len(names) {
				name = names[i]
			}
			fmt.Fprintf(&tree, "100644 blob %s\t%s%c", strings.Repeat("a", 40), name, byte(0))
		}
		w := tar.NewWriter(io.Discard)
		err := writeSourceTree(w, tree.String(), p, func(...string) ([]byte, error) { return nil, nil })
		if count <= 16384 {
			if err != nil {
				t.Fatal(count, err)
			}
		} else if failureCode(err) != archiveInvalidCode {
			t.Fatal(count, err)
		}
	}
}

func TestRuntimeNoticeFailureFixtures(t *testing.T) {
	if _, err := moduleNotices(filepath.Join(t.TempDir(), "missing"), "fixture", true); failureCode(err) != licenseUnavailableCode {
		t.Fatal(err)
	}
	for _, kind := range []string{"encoding", "total"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			data := []byte{0xff}
			if kind == "total" {
				data = bytes.Repeat([]byte("a"), evidenceLimit-10)
			}
			writeFixture(t, filepath.Join(dir, "LICENSE"), data)
			if _, err := moduleNotices(dir, "fixture", true); failureCode(err) != licenseUnavailableCode {
				t.Fatal(err)
			}
		})
	}
}

func TestRuntimeProfileProducerFixtures(t *testing.T) {
	for _, kind := range []string{"duplicate", "issuer", "repository", "workflow"} {
		t.Run(kind, func(t *testing.T) {
			p := reviewedProfile(t)
			switch kind {
			case "duplicate":
				p.Producers = append(p.Producers, p.Producers[0])
			case "issuer":
				p.Producers[0].Issuer = "foreign"
			case "repository":
				p.Producers[0].Repository = "foreign"
			case "workflow":
				p.Producers[0].WorkflowRef = "foreign"
			}
			dir := t.TempDir()
			data, err := json.Marshal(p)
			if err != nil {
				t.Fatal(err)
			}
			writeFixture(t, filepath.Join(dir, profilePath), data)
			root, err := openDirectory(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = root.Close() }()
			if _, err = loadProfile(root); failureCode(err) != profileInvalidCode {
				t.Fatal(err)
			}
		})
	}
}

func TestRuntimeProtectedIdentityFailureFixtures(t *testing.T) {
	opts, id, p, policy, _, _ := admissionFileFixture(t)
	opts.command = verifyOperation
	opts.admission = filepath.Join(t.TempDir(), "admission.json")
	id.Repository = "foreign"
	if err := protectedOperation(t.Context(), opts, id, p, policy); failureCode(err) != runIdentityMismatchCode {
		t.Fatal(err)
	}
	if _, err := os.Stat(opts.admission); !os.IsNotExist(err) {
		t.Fatal("foreign authority written", err)
	}
	for _, value := range []string{"0", "-1", "01", ""} {
		id.RunID = value
		if err := checkProducers(t.Context(), id, func(context.Context, []string) ([]byte, error) {
			t.Fatal("invalid run reached service")
			return nil, nil
		}); failureCode(err) != runIdentityMismatchCode {
			t.Fatal(value, err)
		}
	}
}
