package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRuntimeCommandInputs(t *testing.T) {
	for _, args := range [][]string{nil, {"verify"}, {"build"}, {"check", "--source-sha", "--flag"}, {"check", "--unknown"}, {"identity", "--unknown=--injection"}} {
		var out, diag bytes.Buffer
		if code := runCommand(t.Context(), args, &out, &diag); code != 2 {
			t.Fatalf("invalid command accepted: %d", code)
		}
	}
	base := []string{"build", "--dist", "dist", "--evidence-dir", "evidence", "--source-sha", strings.Repeat("a", 40), "--release-tag", "implementations/go/v1.2.3"}
	o, e := parseOptions(base)
	if e != nil || o.sourceSHA != strings.Repeat("a", 40) {
		t.Fatal(o, e)
	}
	for _, extra := range [][]string{{"extra"}, {"--handoff", "foreign"}, {"--source-sha", "$(command)"}} {
		if _, e = parseOptions(append(append([]string{}, base...), extra...)); failureCode(e) != profileInvalidCode {
			t.Fatal("wrong argument refusal", e)
		}
	}
}

func TestRuntimeCommandIdentity(t *testing.T) {
	o := options{sourceSHA: strings.Repeat("a", 40)}
	var e error
	for n, v := range map[string]string{"GITHUB_REPOSITORY": "OpenRAE/runtime", "GITHUB_WORKFLOW_REF": "OpenRAE/runtime/.github/workflows/ci.yml@refs/pull/14/merge", "GITHUB_WORKFLOW_SHA": strings.Repeat("b", 40), "GITHUB_RUN_ID": "12", "GITHUB_RUN_ATTEMPT": "1"} {
		t.Setenv(n, v)
	}
	if _, e = identityFromEnvironment(o); e != nil {
		t.Fatal(e)
	}
	for _, n := range []string{"GITHUB_REPOSITORY", "GITHUB_WORKFLOW_REF", "GITHUB_WORKFLOW_SHA", "GITHUB_RUN_ID", "GITHUB_RUN_ATTEMPT"} {
		t.Run(n, func(t *testing.T) {
			t.Setenv(n, "foreign")
			if _, identityErr := identityFromEnvironment(o); failureCode(identityErr) != "release-identity-incomplete" {
				t.Fatal("wrong identity refusal", identityErr)
			}
		})
	}
	o.repo = t.TempDir()
	o.dist = filepath.Join(t.TempDir(), "dist")
	if e = operate(t.Context(), o); failureCode(e) != pathUnsafeCode {
		t.Fatal("wrong missing profile refusal", e)
	}
	if _, e = os.Stat(o.dist); !os.IsNotExist(e) {
		t.Fatal("invalid inputs created output", e)
	}
}
