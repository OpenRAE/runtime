package main

import (
	"context"
	"crypto/rand"
	"path/filepath"
)

type admissionRecord struct {
	Release releaseIdentity   `json:"release"`
	Policy  map[string]string `json:"policy"`
	SDL     sdlIdentity       `json:"sdl"`
	Assets  []asset           `json:"assets"`
}

// writeAdmission links a complete, synced JSON file to a new name. Link cannot
// replace an existing destination. No partial record is visible to consumers.
func writeAdmission(ctx context.Context, destination string, record admissionRecord) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	root, err := openDirectory(filepath.Dir(destination))
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	name := filepath.Base(destination)
	if !safeName(name) {
		return refuse(pathUnsafeCode)
	}

	stage := "release-admission-" + rand.Text()
	if err = writeNewJSON(root, stage, record); err != nil {
		return err
	}
	defer func() { _ = root.Remove(stage) }()
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = root.Link(stage, name); err != nil {
		return refuse(outputUnavailableCode)
	}
	dir, err := root.Open(".")
	if err != nil {
		_ = root.Remove(name)
		return refuse(outputUnavailableCode)
	}
	defer func() { _ = dir.Close() }()
	if err = dir.Sync(); err != nil {
		_ = root.Remove(name)
		return refuse(outputUnavailableCode)
	}
	return nil
}
