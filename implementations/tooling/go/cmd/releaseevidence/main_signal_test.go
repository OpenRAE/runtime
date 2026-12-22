package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestRuntimeMainSignal(t *testing.T) {
	if encoded := os.Getenv("RELEASE_SIGNAL_HELPER"); encoded != "" {
		var arguments []string
		if err := json.Unmarshal([]byte(encoded), &arguments); err != nil {
			t.Fatal(err)
		}
		os.Args = append([]string{"releaseevidence"}, arguments...)
		main()
		return
	}
	for _, signal := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
		t.Run(signal.String(), func(t *testing.T) { checkMainSignal(t, signal) })
	}
}

func signalCommand(t *testing.T) (*exec.Cmd, string) {
	t.Helper()
	candidate, identity, _ := sdlFixture(t, true)
	profile := reviewedProfile(t)
	profile.SDL = identity
	trusted := t.TempDir()
	data, err := json.Marshal(profile)
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(trusted, profilePath), data)
	marker := filepath.Join(t.TempDir(), "started")
	bin := t.TempDir()
	writeFixture(t, filepath.Join(bin, "go"), []byte(fmt.Sprintf("#!/bin/sh\nif [ \"$1\" = clean ]; then exit 0; fi\necho $$ > %s\nexec /bin/sleep 3600\n", marker)))
	root, err := openDirectory(bin)
	if err != nil {
		t.Fatal(err)
	}
	if err = root.Chmod("go", 0700); err != nil {
		t.Fatal(err)
	}
	_ = root.Close()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	arguments, err := json.Marshal([]string{"identity", "--repo-root", trusted, "--candidate-root", candidate, "--release-tag", "implementations/go/v0.1.0"})
	if err != nil {
		t.Fatal(err)
	}
	command := exec.CommandContext(t.Context(), "/proc/self/exe")
	command.Path = executable
	command.Args = []string{executable, "-test.run=^TestRuntimeMainSignal$"}
	command.Env = append(releaseEnvironment(false), "PATH="+bin, "RELEASE_SIGNAL_HELPER="+string(arguments))
	return command, marker
}

func awaitSignalChild(t *testing.T, marker string) int {
	t.Helper()
	timer := time.NewTimer(20 * time.Second)
	defer timer.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-timer.C:
			t.Fatal("child did not start")
			return 0
		case <-ticker.C:
			data, err := readTestFile(t, filepath.Dir(marker), filepath.Base(marker))
			if err != nil || len(strings.TrimSpace(string(data))) == 0 {
				continue
			}
			var childPID int
			if _, err = fmt.Sscan(strings.TrimSpace(string(data)), &childPID); err != nil || childPID <= 1 {
				t.Fatalf("invalid child PID: %q %v", data, err)
			}
			return childPID
		}
	}
}

func TestRuntimeAwaitSignalChildEmptyMarker(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "started")
	writeFixture(t, marker, nil)
	root, err := openDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	written := make(chan error, 1)
	timer := time.AfterFunc(100*time.Millisecond, func() {
		written <- root.WriteFile("started", []byte("42\n"), 0600)
	})
	defer timer.Stop()
	if pid := awaitSignalChild(t, marker); pid != 42 {
		t.Fatal("wrong child PID", pid)
	}
	if err = <-written; err != nil {
		t.Fatal(err)
	}
}

func checkMainSignal(t *testing.T, signal syscall.Signal) {
	t.Helper()
	command, marker := signalCommand(t)
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = command.Process.Kill() })
	childPID := awaitSignalChild(t, marker)
	t.Cleanup(func() { _ = syscall.Kill(-childPID, syscall.SIGKILL) })
	if err := command.Process.Signal(signal); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	select {
	case err := <-done:
		exit, ok := errors.AsType[*exec.ExitError](err)
		if !ok || exit.ExitCode() != 1 {
			t.Fatalf("signal must cancel through the command: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("command did not cancel")
	}
	if err := syscall.Kill(childPID, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("child survived: %v", err)
	}
}
