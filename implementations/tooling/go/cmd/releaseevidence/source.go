package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"io/fs"
	"regexp"
	"strings"
)

// sourceArchive reads blobs, not git-archive output. Attributes, filters and
// substitution rules cannot alter the selected object bytes.
const (
	sourceUnavailableCode = "release-source-unavailable"
	noticesFilename       = "THIRD_PARTY_NOTICES.md"
)

func sourceArchive(ctx context.Context, repo, sha string, profile releaseProfile) ([]byte, error) {
	if !regexp.MustCompile(`^[0-9a-f]{40}$`).MatchString(sha) {
		return nil, refuse(sourceUnavailableCode)
	}
	root, err := openDirectory(repo)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	git := func(args ...string) ([]byte, error) {
		return execute(ctx, "git", repo, args, releaseEnvironment(false), artifactLimit)
	}
	kind, err := git("cat-file", "-t", sha)
	if err != nil || string(kind) != "commit\n" {
		return nil, refuse(sourceUnavailableCode)
	}
	tree, err := git("ls-tree", "-rz", "--full-tree", sha, "--", profile.ModuleDir, licenseName, noticesFilename)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	gz := gzip.NewWriter(&out)
	tw := tar.NewWriter(gz)
	if err = writeSourceTree(tw, string(tree), profile, git); err != nil {
		return nil, err
	}
	if err = tw.Close(); err != nil {
		return nil, err
	}
	// The compressor writes only to a bytes.Buffer, whose writes cannot fail.
	_ = gz.Close()
	return out.Bytes(), nil
}

func sourceEntry(entry string, profile releaseProfile, seen map[string]bool) (string, string, int64, error) {
	meta, name, ok := strings.Cut(entry, "\t")
	fields := strings.Fields(meta)
	if !ok || len(fields) != 3 || fields[1] != gitBlob || (fields[0] != "100644" && fields[0] != "100755") {
		return "", "", 0, refuse(archiveInvalidCode)
	}
	if !fs.ValidPath(name) || strings.Contains(name, "\\") || seen[name] {
		return "", "", 0, refuse(archiveInvalidCode)
	}
	if !strings.HasPrefix(name, profile.ModuleDir+"/") && name != licenseName && name != noticesFilename {
		return "", "", 0, refuse(archiveInvalidCode)
	}
	for part := range strings.SplitSeq(name, "/") {
		if part == gitMetadataName || part == secretStoreComponent {
			return "", "", 0, refuse(pathUnsafeCode)
		}
	}
	seen[name] = true
	mode := int64(0644)
	if fields[0] == "100755" {
		mode = 0755
	}
	return name, fields[2], mode, nil
}
func writeTarFile(tw *tar.Writer, name string, data []byte, mode int64) error {
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: mode, Typeflag: tar.TypeReg, Size: int64(len(data))}); err != nil {
		return err
	}
	_, err := tw.Write(data)
	return err
}

func writeSourceTree(tw *tar.Writer, tree string, profile releaseProfile, git func(...string) ([]byte, error)) error {
	total := 0
	seen := map[string]bool{}
	for entry := range strings.SplitSeq(strings.TrimSuffix(tree, "\x00"), "\x00") {
		name, hash, mode, err := sourceEntry(entry, profile, seen)
		if err != nil {
			return err
		}
		data, err := git("cat-file", gitBlob, hash)
		if err != nil {
			return err
		}
		total += len(data)
		if total > artifactLimit || len(seen) > 16384 {
			return refuse(archiveInvalidCode)
		}
		if err = writeTarFile(tw, name, data, mode); err != nil {
			return err
		}
	}
	if !seen[licenseName] || !seen[noticesFilename] || !seen[profile.ModuleDir+"/go.mod"] || !seen[profile.ModuleDir+"/go.sum"] {
		return refuse(sourceUnavailableCode)
	}

	return nil
}
