package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func publicationFiles(t *testing.T) (string, string, string, admissionRecord, publicationAuthorization) {
	t.Helper()
	f := nativeFixture(t)
	assets, err := f.verify()
	if err != nil {
		t.Fatal(err)
	}
	id := admissionIdentity()
	id.ReleaseID = "123"
	draft := true
	record := admissionRecord{Release: id, Assets: assets, SDL: reviewedProfile(t).SDL, Policy: map[string]string{"policy": strings.Repeat("a", 64)}}
	record.SDL.Version = "v0.1.0"
	auth := publicationAuthorization{Release: id, Assets: assets, Draft: &draft}
	dir := t.TempDir()
	a := filepath.Join(dir, "admission.json")
	b := filepath.Join(dir, "authorization.json")
	return a, b, filepath.Dir(f.dist), record, auth
}
func publicationJSON(t *testing.T, name string, v any) {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, name, data)
}
func TestRuntimePublicationAuthority(t *testing.T) {
	for _, mode := range []string{"valid", "foreign-repository", "release-id", "sha", "tag", "draft", "assets", "digest", "size", "duplicate", "missing", "pseudo-sdl", "unknown-field", "missing-admission", "missing-authorization", "retained-root"} {
		t.Run(mode, func(t *testing.T) {
			publicationAuthorityCase(t, mode)
		})
	}
}
func publicationAuthorityCase(t *testing.T, mode string) {
	t.Helper()
	a, b, dir, r, auth := publicationFiles(t)
	alterPublication(t, mode, &r, &auth, &dir)
	publicationJSON(t, a, r)
	publicationJSON(t, b, auth)
	if mode == "unknown-field" {
		writeFixture(t, b, []byte(`{"unknown":true}`))
	}
	if mode == "missing-admission" {
		a += "missing"
	}
	if mode == "missing-authorization" {
		b += "missing"
	}
	called := false
	runner := func(_ context.Context, _ string, env []string) error {
		called = true
		for _, e := range env {
			if strings.HasPrefix(e, "GH_TOKEN=") {
				t.Fatal("credential before publication adapter")
			}
		}
		return nil
	}
	err := publishAuthorized(t.Context(), a, b, dir, runner)
	if mode == "valid" {
		if err != nil || !called {
			t.Fatal(err)
		}
		return
	}
	want := map[string]string{"foreign-repository": "admission-release-identity-mismatch", "release-id": "admission-release-identity-mismatch", "sha": "admission-release-identity-mismatch", "draft": "admission-release-identity-mismatch", "assets": "admission-release-identity-mismatch", "tag": "admission-release-tag-malformed", "digest": "admission-unexpected-subject", "size": "admission-unexpected-subject", "duplicate": "admission-unexpected-subject", "missing": "admission-unexpected-subject", "pseudo-sdl": "admission-sdl-identity-mismatch", "unknown-field": indexUnsupportedCode, "missing-admission": pathUnsafeCode, "missing-authorization": pathUnsafeCode, "retained-root": pathUnsafeCode}[mode]
	if failureCode(err) != want || called {
		t.Fatal("wrong publication authority refusal", mode, err)
	}
}
func TestRuntimePublicationCommand(t *testing.T) {
	var out, diagnostics strings.Builder
	for _, tc := range []struct {
		args []string
		code int
	}{
		{[]string{"--admission", "missing", "--authorization", "missing", "--retained-root", "missing", "--unknown"}, 2},
		{[]string{"--admission", "x", "--authorization", "y"}, 2},
		{[]string{"--admission", "missing", "--authorization", "missing", "--retained-root", "missing"}, 1},
	} {
		if code := runPublication(t.Context(), tc.args, &out, &diagnostics); code != tc.code {
			t.Fatal("wrong command refusal", code)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := executePublication(ctx, t.TempDir(), nil); failureCode(err) != "verifier-unavailable" {
		t.Fatal("wrong publisher cancellation refusal", err)
	}
	// The production adapter runs the embedded control and refuses missing authority.
	if err := executePublication(t.Context(), t.TempDir(), []string{"PATH=/usr/bin:/bin"}); failureCode(err) != "verifier-rejected" {
		t.Fatal("wrong empty authority refusal", err)
	}
}

func alterPublication(t *testing.T, mode string, r *admissionRecord, auth *publicationAuthorization, dir *string) {
	t.Helper()
	switch mode {
	case "foreign-repository":
		r.Release.Repository = "foreign/runtime"
		auth.Release = r.Release
	case "release-id":
		r.Release.ReleaseID = "0"
		auth.Release = r.Release
	case "sha":
		r.Release.SourceSHA = "bad"
		auth.Release = r.Release
	case "tag":
		r.Release.Tag = "implementations/go/v01.0.0"
		auth.Release = r.Release
	case "draft":
		auth.Draft = nil
	case "assets":
		auth.Assets = nil
	case "digest":
		r.Assets[0].SHA256 = "bad"
	case "size":
		r.Assets[0].Size = artifactLimit + 1
	case "duplicate":
		r.Assets[0] = r.Assets[1]
	case "missing":
		r.Assets = r.Assets[1:]
		auth.Assets = r.Assets
	case "pseudo-sdl":
		r.SDL.Version = "v0.0.0-20261225044039-1a39a27cbb1a"
	case "retained-root":
		*dir = filepath.Join(*dir, "absent")
	}
}

func TestRuntimePublicationCommandSuccess(t *testing.T) {
	a, b, dir, r, auth := publicationFiles(t)
	publicationJSON(t, a, r)
	publicationJSON(t, b, auth)
	var out, diagnostics strings.Builder
	runner := func(context.Context, string, []string) error { return nil }
	if code := runPublicationUsing(t.Context(), []string{"--admission", a, "--authorization", b, "--retained-root", dir}, &out, &diagnostics, runner); code != 0 || out.String() != "publish passed\n" {
		t.Fatal(code, diagnostics.String())
	}
	if err := publicationDocument(filepath.Join(dir, "absent", "record"), &r); failureCode(err) != pathUnsafeCode {
		t.Fatal("wrong absent parent refusal", err)
	}
}

func TestRuntimePublicationPrivateStageUnavailable(t *testing.T) {
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "absent"))
	if err := executePublication(t.Context(), "/tmp", nil); failureCode(err) != outputUnavailableCode {
		t.Fatal("wrong stage refusal", err)
	}
}

func TestRuntimePublicationSizeBoundaries(t *testing.T) {
	t.Parallel()
	a, b, dir, record, approval := publicationFiles(t)
	if a == "" || b == "" || dir == "" {
		t.Fatal("missing publication fixture")
	}
	for _, size := range []int64{-1, 0, artifactLimit - 1, artifactLimit, artifactLimit + 1} {
		record.Assets[0].Size = size
		approval.Assets = record.Assets
		err := validatePublication(record, approval)
		if size >= 0 && size <= artifactLimit {
			if err != nil {
				t.Fatal(size, err)
			}
		} else if failureCode(err) != "admission-unexpected-subject" {
			t.Fatal(size, err)
		}
	}
}
