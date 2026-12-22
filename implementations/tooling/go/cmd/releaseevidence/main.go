package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/OpenRAE/rae/implementations/go/base/fault"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	status := runCommand(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(status)
}

// runIdentity provides the shared input check used by later build and verify operations.
func runIdentity(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	return runIdentityUsing(ctx, args, stdout, stderr, sdlSource{Proxy: moduleProxy, GitURL: raeGitURL})
}
func runIdentityUsing(ctx context.Context, args []string, stdout, stderr io.Writer, source sdlSource) int {
	flags := flag.NewFlagSet("releaseevidence identity", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	repo := flags.String("repo-root", ".", "trusted profile checkout")
	candidate := flags.String("candidate-root", ".", "candidate source checkout")
	tag := flags.String("release-tag", "", "runtime module tag")
	launch := flags.Bool("launch", false, "require released SDL")
	if len(args) == 0 || args[0] != "identity" || flags.Parse(args[1:]) != nil || flags.NArg() != 0 {
		_, _ = fmt.Fprintln(stderr, "usage: releaseevidence identity [options]")
		return 2
	}
	root, err := openDirectory(*repo)
	if err != nil {
		return identityFailure(stderr, err)
	}
	defer func() { _ = root.Close() }()
	p, err := loadProfile(root)
	if err != nil {
		return identityFailure(stderr, err)
	}
	version, err := releaseVersion(*tag, p)
	if err != nil {
		return identityFailure(stderr, err)
	}
	identity, err := deriveSDL(ctx, *candidate, p.SDL, *launch, source)
	if err != nil {
		return identityFailure(stderr, err)
	}
	if checkErr := json.NewEncoder(stdout).Encode(struct {
		Version string      `json:"version"`
		SDL     sdlIdentity `json:"sdl"`
	}{Version: version, SDL: identity}); checkErr != nil {
		return 1
	}
	return 0
}
func identityFailure(w io.Writer, err error) int {
	if _, known := fault.CategoryOf(err); known || errors.Is(err, context.Canceled) {
		_, _ = fmt.Fprintln(w, err)
		return 1
	}
	_, _ = fmt.Fprintln(w, "release operation failed unexpectedly")
	return 70
}
