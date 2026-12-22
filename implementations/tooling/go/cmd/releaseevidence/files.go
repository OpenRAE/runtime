package main

import (
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/OpenRAE/rae/implementations/go/base/ingress"
)

var digestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

const secretStoreComponent = ".secrets"

func openDirectory(name string) (*os.Root, error) {
	abs, err := filepath.Abs(name)
	if err != nil {
		return nil, refuse(pathUnsafeCode)
	}
	current := string(filepath.Separator)
	for part := range strings.SplitSeq(strings.TrimPrefix(abs, current), string(filepath.Separator)) {
		if part == secretStoreComponent || part == gitMetadataName {
			return nil, refuse(pathUnsafeCode)
		}
		current = filepath.Join(current, part)
		info, statErr := os.Lstat(current)
		if statErr != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return nil, refuse(pathUnsafeCode)
		}
	}
	root, err := os.OpenRoot(abs)
	if err != nil {
		return nil, refuse(pathUnsafeCode)
	}
	return root, nil
}

func openRegular(root *os.Root, name string) (*os.File, error) {
	if !fs.ValidPath(name) || strings.Contains(name, "\\") {
		return nil, refuse(pathUnsafeCode)
	}
	if checkErr := checkFileParents(root, name); checkErr != nil {
		return nil, checkErr
	}
	before, err := root.Lstat(name)
	if err != nil || !before.Mode().IsRegular() {
		return nil, refuse(pathUnsafeCode)
	}
	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, refuse(pathUnsafeCode)
	}
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(before, opened) {
		_ = file.Close()
		return nil, refuse(pathUnsafeCode)
	}
	return file, nil
}

func checkFileParents(root *os.Root, name string) error {
	parts := strings.Split(name, "/")
	for i, part := range parts {
		if part == secretStoreComponent || part == gitMetadataName {
			return refuse(pathUnsafeCode)
		}
		info, err := root.Lstat(strings.Join(parts[:i+1], "/"))
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return refuse(pathUnsafeCode)
		}
		if i < len(parts)-1 && !info.IsDir() {
			return refuse(pathUnsafeCode)
		}
	}
	return nil
}

func readDocument(root *os.Root, name, oversized, unparsable string) ([]byte, error) {
	file, err := openRegular(root, name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, evidenceLimit+1))
	if err != nil {
		return nil, refuse(unparsable)
	}
	if len(data) > evidenceLimit {
		return nil, refuse(oversized)
	}
	if !utf8.Valid(data) {
		return nil, refuse(unparsable)
	}
	if _, checkErr := ingress.Parse(data, ingress.Limits{MaxBytes: evidenceLimit, MaxDepth: 512}, ingress.Object); checkErr != nil {
		return nil, refuse(unparsable)
	}
	return data, nil
}

func decodeDocument(data []byte, value any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if checkErr := decoder.Decode(value); checkErr != nil {
		return refuse(indexUnsupportedCode)
	}
	return nil
}
