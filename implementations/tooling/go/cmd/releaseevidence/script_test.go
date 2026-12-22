package main

import (
	"errors"
	"os/exec"
	"testing"
)

func lookPathForTest(name string) (string, error) { return exec.LookPath(name) }
func readTestFile(t *testing.T, dir, name string) ([]byte, error) {
	t.Helper()
	r, e := openDirectory(dir)
	if e != nil {
		return nil, e
	}
	defer func() { _ = r.Close() }()
	return readRegularBytes(r, name, artifactLimit)
}
func failureCode(err error) string {
	if e, ok := errors.AsType[*releaseError](err); ok {
		return e.Code
	}
	return ""
}
