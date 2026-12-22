package main

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/mod/module"
	"golang.org/x/mod/sumdb/dirhash"
	modzip "golang.org/x/mod/zip"
)

const licenseName = "LICENSE"

func gitCommand(ctx context.Context, dir string, args ...string) ([]byte, error) {
	return execute(ctx, "git", dir, args, releaseEnvironment(false), artifactLimit)
}
func verifySDLRevision(ctx context.Context, scratch string, p sdlIdentity, url string) error {
	dir := filepath.Join(scratch, "git")
	if _, checkErr := gitCommand(ctx, scratch, "init", "--bare", dir); checkErr != nil {
		return checkErr
	}
	selector := p.Revision
	if !module.IsPseudoVersion(p.Version) {
		selector = "refs/tags/implementations/go/" + p.Version
	}
	if _, checkErr := gitCommand(ctx, dir, "fetch", "--no-tags", "--depth=1", "--", url, selector); checkErr != nil {
		return checkErr
	}
	revision, err := gitCommand(ctx, dir, "rev-parse", "--verify", "FETCH_HEAD^{commit}")
	if err != nil || strings.TrimSpace(string(revision)) != p.Revision {
		return refuse("release-sdl-revision-mismatch")
	}
	if module.IsPseudoVersion(p.Version) {
		if checkErr := checkPseudoRevision(ctx, dir, p); checkErr != nil {
			return checkErr
		}
	}
	archive, err := gitCommand(ctx, dir, "archive", "--format=tar", p.Revision, "--", "implementations/go", licenseName)
	if err != nil {
		return err
	}
	files, err := revisionFiles(archive)
	if err != nil {
		return err
	}
	if checkErr := verifyGitMod(files, p.GoModSum); checkErr != nil {
		return checkErr
	}
	return verifyGitZip(scratch, files, p)
}
func verifyGitZip(scratch string, files []modzip.File, p sdlIdentity) error {
	output, err := os.CreateTemp(scratch, "revision-*.zip")
	if err != nil {
		return refuse(outputUnavailableCode)
	}
	defer func() { _ = output.Close() }()
	if checkErr := modzip.Create(output, module.Version{Path: p.Module, Version: p.Version}, files); checkErr != nil {
		return refuse("release-sdl-revision-mismatch")
	}
	if checkErr := output.Close(); checkErr != nil {
		return refuse(outputUnavailableCode)
	}
	sum, err := dirhash.HashZip(output.Name(), dirhash.Hash1)
	if err != nil || sum != p.Sum {
		return refuse("release-sdl-revision-mismatch")
	}
	return nil
}
func checkPseudoRevision(ctx context.Context, dir string, p sdlIdentity) error {
	short, err := module.PseudoVersionRev(p.Version)
	if err != nil || short != p.Revision[:12] {
		return refuse("release-sdl-revision-mismatch")
	}
	stamp, err := module.PseudoVersionTime(p.Version)
	if err != nil {
		return refuse("release-sdl-revision-mismatch")
	}
	data, err := gitCommand(ctx, dir, "show", "-s", "--format=%cI", p.Revision)
	if err != nil {
		return err
	}
	actual, err := time.Parse(time.RFC3339, strings.TrimSpace(string(data)))
	if err != nil || !actual.Equal(stamp) {
		return refuse("release-sdl-revision-mismatch")
	}
	return nil
}

type revisionFile struct {
	name string
	data []byte
	info fs.FileInfo
}

func (f revisionFile) Path() string                { return f.name }
func (f revisionFile) Lstat() (fs.FileInfo, error) { return f.info, nil }
func (f revisionFile) Open() (io.ReadCloser, error) {
	return io.NopCloser(bytes.NewReader(f.data)), nil
}
func revisionFiles(data []byte) ([]modzip.File, error) {
	r := tar.NewReader(bytes.NewReader(data))
	files := []modzip.File{}
	var licence *revisionFile
	hasLicence := false
	for {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, refuse("release-sdl-revision-mismatch")
		}
		if h.FileInfo().IsDir() || h.Typeflag == tar.TypeXGlobalHeader {
			continue
		}

		f, readErr := readRevisionFile(r, h)
		if readErr != nil {
			return nil, readErr
		}
		if h.Name == licenseName {
			licence = &f
			continue
		}
		hasLicence = hasLicence || f.name == licenseName
		files = append(files, f)
	}
	if !hasLicence && licence != nil {
		files = append(files, *licence)
	}
	return files, nil
}

func readRevisionFile(r io.Reader, h *tar.Header) (revisionFile, error) {
	if h.Typeflag != tar.TypeReg || h.Size > artifactLimit {
		return revisionFile{}, refuse("release-sdl-revision-mismatch")
	}
	content, err := io.ReadAll(r)
	if err != nil {
		return revisionFile{}, refuse("release-sdl-revision-mismatch")
	}
	name, ok := strings.CutPrefix(h.Name, "implementations/go/")
	if h.Name == licenseName {
		name = licenseName
		ok = true
	}
	if !ok || !fs.ValidPath(name) {
		return revisionFile{}, refuse("release-sdl-revision-mismatch")
	}
	return revisionFile{name: name, data: content, info: h.FileInfo()}, nil
}

func verifyGitMod(files []modzip.File, expected string) error {
	for _, file := range files {
		if file.Path() != "go.mod" {
			continue
		}
		r, err := file.Open()
		if err != nil {
			return refuse("release-sdl-revision-mismatch")
		}
		defer func() { _ = r.Close() }()
		data, err := io.ReadAll(io.LimitReader(r, evidenceLimit+1))
		if err != nil || len(data) > evidenceLimit {
			return refuse("release-sdl-revision-mismatch")
		}
		sum, err := hashMod(data)
		if err != nil || sum != expected {
			return refuse("release-sdl-revision-mismatch")
		}
		return nil
	}
	return refuse("release-sdl-revision-mismatch")
}
