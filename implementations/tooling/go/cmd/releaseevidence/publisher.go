package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"flag"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"time"

	"golang.org/x/mod/module"
)

// The retained publisher control is part of the protected tool, never the candidate.
//
//go:embed publisher.sh
var publicationScript string

const publicationTagPrefix = "implementations/go/"
const publicationArch = "amd64"
const publicationOS = "linux"
const publicationLocale = "LC_ALL=C"

type publicationAuthorization struct {
	Release releaseIdentity `json:"release"`
	Draft   *bool           `json:"draft"`
	Assets  []asset         `json:"assets"`
}

type publicationRunner func(context.Context, string, []string) error

func runPublication(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	return runPublicationUsing(ctx, args, stdout, stderr, executePublication)
}
func runPublicationUsing(ctx context.Context, args []string, stdout, stderr io.Writer, run publicationRunner) int {
	flags := flag.NewFlagSet("publish", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	admission := flags.String("admission", "", "retained admission record")
	authorization := flags.String("authorization", "", "separate approved authorization")
	retained := flags.String("retained-root", "", "retained dist and evidence directories")
	if flags.Parse(args) != nil || flags.NArg() != 0 || *admission == "" || *authorization == "" || *retained == "" {
		return 2
	}
	err := publishAuthorized(ctx, *admission, *authorization, *retained, run)
	if err != nil {
		return identityFailure(stderr, err)
	}
	_, _ = io.WriteString(stdout, "publish passed\n")
	return 0
}

func publicationDocument(name string, value any) error {
	root, err := openDirectory(filepath.Dir(name))
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	data, err := readDocument(root, filepath.Base(name), "admission-document-oversized", indexUnsupportedCode)
	if err != nil {
		return err
	}
	return decodeDocument(data, value)
}

func publishAuthorized(ctx context.Context, admission, authorization, retained string, run publicationRunner) error {
	var record admissionRecord
	if err := publicationDocument(admission, &record); err != nil {
		return err
	}
	var approval publicationAuthorization
	if err := publicationDocument(authorization, &approval); err != nil {
		return err
	}
	if !validSDL(record.SDL) || module.IsPseudoVersion(record.SDL.Version) {
		return refuse("admission-sdl-identity-mismatch")
	}
	if err := validatePublication(record, approval); err != nil {
		return err
	}
	id := record.Release
	root, err := openDirectory(retained)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	// No source checkout, rebuild, candidate executable or inherited credentials.
	data, err := json.Marshal(record.Assets)
	if err != nil {
		return err
	}
	env := []string{"PATH=/usr/bin:/bin", publicationLocale, "GITHUB_REPOSITORY=" + runtimeRepository, "EXPECTED_SHA=" + id.SourceSHA, "EXPECTED_TAG=" + id.Tag, "EXPECTED_RELEASE_ID=" + id.ReleaseID, "EXPECTED_DRAFT=" + strconv.FormatBool(*approval.Draft), "ADMITTED_ASSETS=" + string(data)}
	return run(ctx, root.Name(), env)
}
func validatePublication(record admissionRecord, approval publicationAuthorization) error {
	id := record.Release
	if approval.Draft == nil || approval.Release != id || !slices.Equal(approval.Assets, record.Assets) || id.Repository != runtimeRepository || !regexp.MustCompile(`^[1-9][0-9]*$`).MatchString(id.ReleaseID) || !regexp.MustCompile(`^[0-9a-f]{40}$`).MatchString(id.SourceSHA) {
		return refuse("admission-release-identity-mismatch")
	}
	names, err := expectedNames(releaseProfile{TagPrefix: publicationTagPrefix, Binary: "raes", Targets: []target{{OS: publicationOS, Arch: publicationArch}}}, id.Tag)
	if err != nil {
		return err
	}
	expected := requiredEvidence(names)
	expected[indexFilename] = true
	for _, name := range names {
		expected[name] = true
	}
	if len(record.Assets) != len(expected) {
		return refuse("admission-unexpected-subject")
	}
	for _, a := range record.Assets {
		if !expected[a.Filename] || a.Size < 0 || a.Size > artifactLimit || !digestPattern.MatchString(a.SHA256) {
			return refuse("admission-unexpected-subject")
		}
		delete(expected, a.Filename)
	}
	return nil
}

func executePublication(ctx context.Context, dir string, env []string) error {
	private, err := os.MkdirTemp("", "runtime-publication-")
	if err != nil {
		return refuse(outputUnavailableCode)
	}
	defer func() { _ = os.RemoveAll(private) }()
	child, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(child, "/bin/bash")
	cmd.Args = append(cmd.Args, "-c", publicationScript)
	cmd.Dir = dir
	env = append(env, "RUNNER_TEMP="+private, "GITHUB_OUTPUT="+filepath.Join(private, "output"), "GH_TOKEN="+os.Getenv("GH_TOKEN"), "HOME="+private)
	cmd.Env = env
	configureProcessGroup(cmd)
	defer func() { _ = stopProcessGroup(cmd) }()
	output := &boundedOutput{limit: verifierLimit, cancel: cancel}
	diagnostics := &boundedOutput{limit: verifierLimit, cancel: cancel}
	cmd.Stdout = output
	cmd.Stderr = diagnostics
	err = cmd.Run()
	if output.overflow || diagnostics.overflow {
		return refuse("verifier-output-oversized")
	}
	if child.Err() != nil {
		return refuse(verifierUnavailableCode)
	}
	if err != nil {
		return refuse("verifier-rejected")
	}
	return nil
}
