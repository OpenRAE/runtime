package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"regexp"
	"syscall"
)

func safeName(n string) bool {
	return len(n) <= 255 && regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`).MatchString(n)
}
func fileIdentity(root *os.Root, name string) (asset, error) {
	file, err := openRegular(root, name)
	if err != nil {
		return asset{}, err
	}
	defer func() { _ = file.Close() }()
	before, err := file.Stat()
	if err != nil || before.Size() > artifactLimit {
		return asset{}, refuse("release-input-oversized")
	}
	digest := sha256.New()
	size, err := io.Copy(digest, io.LimitReader(file, artifactLimit+1))
	if err != nil {
		return asset{}, refuse("release-input-unavailable")
	}
	after, err := root.Lstat(name)
	if err != nil || !os.SameFile(before, after) || after.Size() != size || size != before.Size() || size > artifactLimit {
		return asset{}, refuse("release-input-changed")
	}
	return asset{Filename: name, Size: size, SHA256: hex.EncodeToString(digest.Sum(nil))}, nil
}

func writeNewJSON(root *os.Root, name string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return writeNew(root, name, append(data, '\n'))
}

func writeNew(root *os.Root, name string, data []byte) error {
	if !safeName(name) {
		return refuse(pathUnsafeCode)
	}
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return refuse(outputUnavailableCode)
	}
	ok := false
	defer func() {
		_ = file.Close()
		if !ok {
			_ = root.Remove(name)
		}
	}()
	if _, checkErr := file.Write(data); checkErr != nil {
		return refuse(outputUnavailableCode)
	}
	if checkErr := file.Sync(); checkErr != nil {
		return refuse(outputUnavailableCode)
	}
	if checkErr := file.Close(); checkErr != nil {
		return refuse(outputUnavailableCode)
	}
	ok = true
	return nil
}
