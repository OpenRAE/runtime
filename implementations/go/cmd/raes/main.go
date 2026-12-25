// Command raes composes the RAES authoring and runtime commands.
package main

import (
	"context"
	"io"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"github.com/OpenRAE/rae/implementations/go/command/authoring"
	"github.com/OpenRAE/runtime/implementations/go/runtime/command"
	"github.com/OpenRAE/runtime/implementations/go/runtime/release"
)

func main() {
	os.Exit(run(os.Args[1:], authoring.Streams{In: os.Stdin, Out: os.Stdout, Err: os.Stderr}))
}

// run cancels the active command on an interrupt or termination signal, so
// that the command can remove its temporary files before the process exits.
func run(args []string, streams authoring.Streams) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	streams.In = cancellableInput(ctx, streams.In)
	return command.Run(ctx, args, streams, release.Version())
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

// cancellableInput ends a blocked read when ctx is cancelled. It does not
// consume input before the first read.
func cancellableInput(ctx context.Context, input io.Reader) io.Reader {
	open := sync.OnceValue(func() io.Reader {
		reader, writer := io.Pipe()
		context.AfterFunc(ctx, func() { _ = reader.CloseWithError(ctx.Err()) })
		go func() {
			_, err := io.Copy(writer, input)
			_ = writer.CloseWithError(err)
		}()
		return reader
	})
	return readerFunc(func(p []byte) (int, error) { return open().Read(p) })
}
