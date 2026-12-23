package main

import (
	"context"
	"os/exec"
	"strings"
	"time"
)

const sandboxState = "/state"

func smokeSandbox(binary, state string) []string {
	const setenv = "--setenv"
	const scratch = "/tmp"
	args := []string{"--unshare-all", "--unshare-user", "--disable-userns", "--die-with-parent", "--new-session", "--clearenv", "--cap-drop", "ALL", "--ro-bind", binary, "/candidate/raes", "--proc", "/proc", "--dev", "/dev", "--tmpfs", scratch, "--chdir", scratch, setenv, "PATH", "/nonexistent", setenv, "HOME", scratch, setenv, "TMPDIR", scratch, setenv, "LANG", "C", setenv, "LC_ALL", "C"}
	if state != "" {
		args = append(args, "--bind", state, sandboxState)
	}
	return append(args, "--", "/candidate/raes")
}
func sandboxRun(ctx context.Context, binary string, args ...string) ([]byte, error) {
	return sandboxRunState(ctx, binary, "", args...)
}

// sandboxRunState gives the process one private directory from the host.
func sandboxRunState(ctx context.Context, binary, state string, args ...string) ([]byte, error) {
	child, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(child, "/usr/bin/bwrap")
	cmd.Args = append(cmd.Args, smokeSandbox(binary, state)...)
	cmd.Args = append(cmd.Args, args...)
	cmd.Env = []string{"PATH=/nonexistent", "LANG=C", "LC_ALL=C"}
	configureProcessGroup(cmd)
	defer func() { _ = stopProcessGroup(cmd) }()
	out := &boundedOutput{limit: verifierLimit, cancel: cancel}
	diag := &boundedOutput{limit: verifierLimit, cancel: cancel}
	cmd.Stdout = out
	cmd.Stderr = diag
	if cmd.Run() != nil || out.overflow || diag.overflow || diag.Len() != 0 {
		return nil, refuse(smokeFailedCode)
	}
	return out.Bytes(), nil
}
func smokeCLI(ctx context.Context, binary, version string) error {
	v, e := sandboxRun(ctx, binary, "--version")
	if e != nil {
		return e
	}
	if string(v) != "raes "+version+"\n" {
		return refuse("release-smoke-version-mismatch")
	}
	for _, check := range []struct {
		args  []string
		names []string
	}{{[]string{"--help"}, []string{"sdl", "processor", "conformance", "semantic", "runtime"}}, {[]string{"runtime", "--help"}, []string{"store"}}} {
		data, e := sandboxRun(ctx, binary, check.args...)
		if e != nil {
			return e
		}
		if !helpLists(data, check.names) {
			return refuse(smokeFailedCode)
		}
	}
	return nil
}

func helpLists(data []byte, names []string) bool {
	found := map[string]bool{}
	for line := range strings.SplitSeq(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 {
			found[fields[0]] = true
		}
	}
	for _, name := range names {
		if !found[name] {
			return false
		}
	}
	return true
}
