package parity

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const recordedReleaseVersion = "12.0.0"

// commandRunner invokes the combined binary for recorded backend conformance cases.
func commandRunner() Runner {
	return func(ctx context.Context, c Case) (json.RawMessage, error) {
		var result map[string]any
		err := executeCase(ctx, c, func(dir string, code int, stdout []byte, generated map[string]any) error {
			projected, err := projectStdout(c, stdout)
			if err != nil {
				return err
			}
			if err = collectGenerated(c, dir, generated); err != nil {
				return err
			}
			result = map[string]any{"exit_code": code, "stdout": projected}
			if len(generated) > 0 {
				result["generated_files"] = generated
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		return json.Marshal(result)
	}
}

// executeCase materializes the case, runs its setup and its leaf, and passes
// the working directory, the exit status, standard output and the setup's
// generated files to inspect before it removes the directory.
func executeCase(ctx context.Context, c Case, inspect func(dir string, code int, stdout []byte, generated map[string]any) error) error {
	work, err := os.MkdirTemp("", "rae-command-parity-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(work) }()
	dir := filepath.Join(work, "case")
	if err = materialize(dir, c.Files); err != nil {
		return err
	}

	if err = runSetup(ctx, dir, c.Files); err != nil {
		return err
	}
	code, stdout, err := runComposedConsole(ctx, dir, c.Args, c.Files["stdin.bin"])
	if err != nil {
		return err
	}
	return inspect(dir, code, stdout, map[string]any{})
}

func materialize(dir string, files map[string][]byte) error {
	if _, ok := files["input-recipes.json"]; ok {
		return fs.ErrInvalid
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	for name, content := range files {
		if !fs.ValidPath(name) {
			return fs.ErrInvalid
		}
		target := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(target, content, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// runSetup runs the recorded preparation commands, which resolve lockfiles.
func runSetup(ctx context.Context, dir string, files map[string][]byte) error {
	raw, present := files["setup.json"]
	if !present {
		return nil
	}
	var setup struct {
		Commands [][]string `json:"commands"`
	}
	if err := json.Unmarshal(raw, &setup); err != nil {
		return err
	}
	for _, args := range setup.Commands {
		if len(args) < 3 || args[0] != "sdl" || args[1] != "resolve" {
			return fs.ErrInvalid
		}
		// A refused setup resolve writes no lockfile; the recorded command
		// then observes its absence. The workspace inventory records what
		// each command wrote.
		if _, _, err := runComposedConsole(ctx, dir, args, nil); err != nil {
			return err
		}
	}
	return nil
}

// collectGenerated inventories each JSON file in the case workspace that the
// setup and the command created or changed, whatever the exit status, as the
// recorder does.
func collectGenerated(c Case, dir string, generated map[string]any) error {
	return filepath.WalkDir(dir, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(name, ".json") {
			return err
		}
		relative, err := filepath.Rel(dir, name)
		if err != nil {
			return err
		}
		relative = filepath.ToSlash(relative)
		raw, err := os.ReadFile(name) //nolint:gosec // The walk stays below the private case directory.
		if err != nil {
			return err
		}
		if original, present := c.Files[relative]; present && bytes.Equal(original, raw) {
			return nil
		}
		var payload any
		if err = json.Unmarshal(raw, &payload); err != nil {
			return err
		}
		generated[relative] = payload
		return nil
	})
}

// optionValue returns the last value of a long option in args.
func optionValue(args []string, name string) string {
	value := ""
	for i := 0; i < len(args); i++ {
		if args[i] == "--" {
			break
		}
		if args[i] == name && i+1 < len(args) {
			value = args[i+1]
			i++
		} else if after, ok := strings.CutPrefix(args[i], name+"="); ok {
			value = after
		}
	}
	return value
}

func projectStdout(c Case, stdout []byte) (any, error) {
	if len(bytes.TrimSpace(stdout)) == 0 || optionValue(c.Args, "--format") == "text" {
		return nil, nil //nolint:nilnil // Text has no machine-readable projection.
	}
	decoder := json.NewDecoder(bytes.NewReader(stdout))
	decoder.UseNumber()
	var document any
	if err := decoder.Decode(&document); err != nil {
		return nil, err
	}
	return machinePayload(document, false), nil
}
