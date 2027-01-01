package parity

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestCorpusConsoleRecoversAfterMalformedWorkerOutput(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("the worker fixture requires sh")
	}
	if err := stopCorpusConsole(); err != nil {
		t.Fatal(err)
	}
	command := exec.CommandContext(t.Context(), "sh", "-c", "read request; printf 'invalid-json\\n'")
	worker, openErr := openCorpusConsole(command)
	if openErr != nil {
		t.Fatal(openErr)
	}
	consoleWorker.Lock()
	consoleWorker.worker = worker
	consoleWorker.Unlock()
	t.Cleanup(func() {
		if closeErr := stopCorpusConsole(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if _, malformedErr := runCorpusConsole(t.Context(), t.TempDir(), []string{"--version"}, nil); malformedErr == nil {
		t.Fatal("malformed worker output was accepted")
	}
	response, err := runCorpusConsole(t.Context(), t.TempDir(), []string{"--version"}, nil)
	if err != nil || response.Code != 0 || response.PID <= 0 {
		t.Fatalf("worker did not recover: response=%+v error=%v", response, err)
	}
}

func TestCorpusConsoleCancelsAndReapsAnUnresponsiveWorker(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("the worker fixture requires sh")
	}
	if err := stopCorpusConsole(); err != nil {
		t.Fatal(err)
	}
	directory := t.TempDir()
	command := exec.CommandContext(t.Context(), "sh", "-c", "read request; read another")
	input, err := command.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = input.Close() })
	output, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = output.Close() })
	pipe, ok := output.(*os.File)
	if !ok {
		t.Fatal("the stdout pipe is not a file")
	}
	if err = command.Start(); err != nil {
		t.Fatal(err)
	}
	entered, resume := make(chan struct{}), make(chan struct{})
	reader := &pausedConsoleReader{next: output, entered: entered, resume: resume}
	worker := &corpusConsole{command: command, input: input, encoder: json.NewEncoder(input), decoder: json.NewDecoder(reader)}
	consoleWorker.Lock()
	consoleWorker.worker = worker
	consoleWorker.Unlock()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	var callErr error
	var resumed sync.Once
	releaseReader := func() { resumed.Do(func() { close(resume) }) }
	t.Cleanup(func() {
		cancel()
		releaseReader()
		_ = command.Process.Kill()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("cancelled console call did not settle")
			return
		}
		if closeErr := stopCorpusConsole(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	go func() {
		_, callErr = runCorpusConsole(ctx, directory, []string{"--version"}, nil)
		close(done)
	}()
	waitForConsoleSignal(t, entered, "console output reader did not start")
	cancel()
	// Keep a read pending while the cancelled child exits. Wait must not
	// close StdoutPipe until the decoder has finished consuming it.
	select {
	case <-done:
		t.Error("console call returned before its output reader finished")
	case <-time.After(time.Second):
	}
	if _, statErr := pipe.Stat(); errors.Is(statErr, os.ErrClosed) {
		t.Error("Wait closed stdout while its reader was still active")
	}
	releaseReader()
	waitForConsoleSignal(t, done, "cancelled console call did not return")
	if !errors.Is(callErr, context.Canceled) || worker.command.ProcessState == nil {
		t.Fatalf("worker cancellation did not reap the process: %v", callErr)
	}
}

func waitForConsoleSignal(t *testing.T, signal <-chan struct{}, failure string) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(5 * time.Second):
		t.Fatal(failure)
	}
}

type pausedConsoleReader struct {
	next            io.Reader
	entered, resume chan struct{}
	once            sync.Once
}

func (r *pausedConsoleReader) Read(raw []byte) (int, error) {
	r.once.Do(func() { close(r.entered) })
	<-r.resume
	return r.next.Read(raw)
}

func TestCorpusConsoleRejectsAnUnavailableExecutable(t *testing.T) {
	command := exec.CommandContext(t.Context(), filepath.Join(t.TempDir(), "absent")) //nolint:gosec // This deliberately absent executable is in the test-owned directory.
	if _, err := openCorpusConsole(command); err == nil {
		t.Fatal("an unavailable worker executable was accepted")
	}
}
