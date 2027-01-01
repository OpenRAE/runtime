package main

import (
	"io"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/OpenRAE/rae/implementations/go/command/authoring"
)

// startedInput reports the first read, so the signal arrives while it blocks.
type startedInput struct {
	io.Reader

	started chan struct{}
}

func (s startedInput) Read(p []byte) (int, error) {
	close(s.started)
	return s.Reader.Read(p)
}

func TestSignalCancelsTheActiveCommand(t *testing.T) {
	for _, number := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
		t.Run(number.String(), func(t *testing.T) {
			reader, writer := io.Pipe()
			t.Cleanup(func() { _ = writer.Close() })
			input := startedInput{reader, make(chan struct{})}
			done := make(chan int, 1)
			go func() {
				done <- run([]string{"semantic", "validate", "-"}, authoring.Streams{In: input, Out: io.Discard, Err: io.Discard})
			}()
			select {
			case <-input.started:
			case <-time.After(time.Minute):
				t.Fatal("the command did not read its input")
			}
			if err := syscall.Kill(os.Getpid(), number); err != nil {
				t.Fatal(err)
			}
			select {
			case code := <-done:
				if code == 0 {
					t.Fatal("the interrupted command reported success")
				}
			case <-time.After(time.Minute):
				t.Fatal("the command did not stop after the signal")
			}
		})
	}
}

func TestRunLeavesUnusedInputUnread(t *testing.T) {
	input := strings.NewReader("next command")
	code := run([]string{"--version"}, authoring.Streams{In: input, Out: io.Discard, Err: io.Discard})
	if code != 0 || input.Len() != len("next command") {
		t.Fatalf("version = %d with %d unread bytes, want 0 and unread input", code, input.Len())
	}
}
