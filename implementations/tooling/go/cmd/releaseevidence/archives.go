package main

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
)

func digestBytes(data []byte) string { sum := sha256.Sum256(data); return hex.EncodeToString(sum[:]) }

func readRegularBytes(root *os.Root, name string, limit int) ([]byte, error) {
	file, err := openRegular(root, name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if err != nil {
		return nil, refuse("release-input-unavailable")
	}
	if len(data) > limit {
		return nil, refuse("release-input-oversized")
	}
	return data, nil
}
