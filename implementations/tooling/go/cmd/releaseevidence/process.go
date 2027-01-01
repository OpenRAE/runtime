package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

type boundedOutput struct {
	data     bytes.Buffer
	limit    int
	overflow bool
	cancel   context.CancelFunc
}

func (b *boundedOutput) Len() int      { return b.data.Len() }
func (b *boundedOutput) Bytes() []byte { return b.data.Bytes() }

func (b *boundedOutput) Write(data []byte) (int, error) {
	if b.overflow || len(data) > b.limit-b.Len() {
		b.overflow = true
		if b.cancel != nil {
			b.cancel()
		}
		return len(data), nil
	}
	return b.data.Write(data)
}

func releaseEnvironment(verifier bool) []string {
	env := []string{"LC_ALL=C", "LANG=C", "GOENV=off", "GOWORK=off", "GOTOOLCHAIN=local", "GOFLAGS=-mod=readonly", "CGO_ENABLED=0", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_NO_REPLACE_OBJECTS=1", "GIT_NO_LAZY_FETCH=1"}
	for _, name := range []string{"HOME", "TMPDIR", "GOROOT", "GOPATH", "GOMODCACHE", "GOCACHE", "GOPROXY", "GOSUMDB"} {
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+value)
		}
	}
	if verifier {
		if token := os.Getenv("GH_TOKEN"); token != "" {
			env = append(env, "GH_TOKEN="+token)
		}
	}
	return env
}

func resolveGo() (string, error) {
	path, err := exec.LookPath("go")
	if err != nil || !filepath.IsAbs(path) {
		return "", refuse(verifierUnavailableCode)
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return "", refuse(verifierUnavailableCode)
	}
	file, err := os.Stat(path)
	if err != nil || !file.Mode().IsRegular() || file.Mode().Perm()&0111 == 0 || file.Mode().Perm()&0022 != 0 {
		return "", refuse(verifierUnavailableCode)
	}
	directory, err := os.Stat(filepath.Dir(path))
	if err != nil || !directory.IsDir() || directory.Mode().Perm()&0002 != 0 {
		return "", refuse(verifierUnavailableCode)
	}
	return path, nil
}

func configureProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return stopProcessGroup(cmd) }
	cmd.WaitDelay = time.Second
}

func stopProcessGroup(cmd *exec.Cmd) error {
	if cmd.Process == nil || cmd.Process.Pid <= 1 {
		return os.ErrProcessDone
	}
	err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return os.ErrProcessDone
	}
	return err
}

func toolCommand(ctx context.Context, executable string, args, env []string) (*exec.Cmd, error) {
	path := "/usr/bin:/bin"
	// The caller fixes the executable and validates selectors; no shell is used.
	cmd := exec.CommandContext(ctx, "/usr/bin/git")
	switch executable {
	case "go":
		goPath, err := resolveGo()
		if err != nil {
			return nil, err
		}
		cmd.Path = goPath
		path = filepath.Dir(goPath) + ":" + path
	case "syft":
		syft, err := exec.LookPath(executable)
		if err != nil || !filepath.IsAbs(syft) {
			return nil, refuse(verifierUnavailableCode)
		}
		cmd.Path = syft
	case "/usr/bin/gh":
		cmd.Path = "/usr/bin/gh"
	case "git":
	default:
		return nil, refuse(verifierUnavailableCode)
	}
	cmd.Args = append([]string{cmd.Path}, args...)
	cmd.Env = slices.DeleteFunc(slices.Clone(env), func(value string) bool {
		return strings.HasPrefix(value, "PATH=")
	})
	cmd.Env = append(cmd.Env, "PATH="+path)
	return cmd, nil
}

func execute(ctx context.Context, executable, dir string, args, env []string, limit int) ([]byte, error) {
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd, err := toolCommand(child, executable, args, env)
	if err != nil {
		return nil, err
	}
	cmd.Dir = dir
	configureProcessGroup(cmd)
	defer func() { _ = stopProcessGroup(cmd) }()
	output := &boundedOutput{limit: limit, cancel: cancel}
	diagnostics := &boundedOutput{limit: limit, cancel: cancel}
	cmd.Stdout = output
	cmd.Stderr = diagnostics
	err = cmd.Run()
	if output.overflow || diagnostics.overflow {
		return nil, refuse("verifier-output-oversized")
	}
	if child.Err() != nil {
		return nil, refuse(verifierUnavailableCode)
	}
	if err != nil {
		if _, ok := errors.AsType[*exec.ExitError](err); ok {
			return nil, refuse("verifier-rejected")
		}
		return nil, refuse(verifierUnavailableCode)
	}
	return output.Bytes(), nil
}
