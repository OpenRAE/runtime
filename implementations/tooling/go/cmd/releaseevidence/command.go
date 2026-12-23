package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
)

type options struct {
	command, repo, candidate, dist, evidence, tag, sourceSHA string
	sdlSource                                                sdlSource
	releaseID, admission, predicate                          string
	launch                                                   bool
}

func runCommand(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	return runCommandUsing(ctx, args, stdout, stderr, sdlSource{Proxy: moduleProxy, GitURL: raeGitURL})
}

func runCommandUsing(ctx context.Context, args []string, stdout, stderr io.Writer, source sdlSource) int {
	if len(args) > 0 && args[0] == "publish" {
		return runPublication(ctx, args[1:], stdout, stderr)
	}
	if len(args) > 0 && args[0] == "identity" {
		return runIdentityUsing(ctx, args, stdout, stderr, source)
	}
	if len(args) > 0 && args[0] == licensesOperation {
		return runLicenses(ctx, args[1:], stdout, stderr, source)
	}
	opts, err := parseOptions(args)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "usage: releaseevidence identity|licenses|build|check|predicate|verify [options]")
		return 2
	}
	opts.sdlSource = source
	if err = operate(ctx, opts); err != nil {
		return identityFailure(stderr, err)
	}
	_, _ = fmt.Fprintln(stdout, opts.command+" passed")
	return 0
}
func parseOptions(args []string) (options, error) {
	opts := options{sdlSource: sdlSource{Proxy: moduleProxy, GitURL: raeGitURL}}
	if len(args) == 0 || (args[0] != "build" && args[0] != "check" && args[0] != verifyOperation && args[0] != predicateOperation) {
		return opts, refuse(profileInvalidCode)
	}
	opts.command = args[0]
	flags := flag.NewFlagSet(opts.command, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&opts.repo, "repo-root", ".", "trusted tools and policy")
	flags.StringVar(&opts.candidate, "candidate-root", ".", "candidate Git repository")
	flags.StringVar(&opts.dist, "dist", "", "archive directory")
	flags.StringVar(&opts.evidence, "evidence-dir", "", "evidence directory")
	flags.StringVar(&opts.tag, "release-tag", "", "module tag")
	flags.StringVar(&opts.sourceSHA, "source-sha", "", "exact commit")
	if opts.command == verifyOperation {
		flags.StringVar(&opts.admission, "emit-admission", "", "new admission JSON file")
		flags.StringVar(&opts.releaseID, "release-id", "", "release identity")
		flags.BoolVar(&opts.launch, "launch", false, "require released SDL")
	}
	if opts.command == predicateOperation {
		flags.StringVar(&opts.predicate, "output", "", "new predicate JSON file")
	}
	if flags.Parse(args[1:]) != nil || flags.NArg() != 0 || opts.dist == "" || opts.evidence == "" || !regexp.MustCompile(`^[0-9a-f]{40}$`).MatchString(opts.sourceSHA) {
		return opts, refuse(profileInvalidCode)
	}
	if !validOperationOutputs(opts, flags) {
		return opts, refuse(profileInvalidCode)
	}
	return opts, nil
}
func validOperationOutputs(opts options, flags *flag.FlagSet) bool {
	if opts.command == verifyOperation && (opts.admission == "" || opts.releaseID != "" && !regexp.MustCompile(`^[1-9][0-9]*$`).MatchString(opts.releaseID)) || opts.command == predicateOperation && opts.predicate == "" {
		return false
	}
	emptyReleaseID := false
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "release-id" && f.Value.String() == "" {
			emptyReleaseID = true
		}
	})
	return !emptyReleaseID
}
func identityFromEnvironment(opts options) (releaseIdentity, error) {
	identity := releaseIdentity{Repository: os.Getenv("GITHUB_REPOSITORY"), SourceSHA: opts.sourceSHA, WorkflowRef: os.Getenv("GITHUB_WORKFLOW_REF"), WorkflowSHA: os.Getenv("GITHUB_WORKFLOW_SHA"), RunID: os.Getenv("GITHUB_RUN_ID"), RunAttempt: os.Getenv("GITHUB_RUN_ATTEMPT"), Tag: opts.tag}
	if identity.Repository != runtimeRepository || !regexp.MustCompile(`^OpenRAE/runtime/\.github/workflows/[a-z-]+\.yml@refs/(heads|pull)/[A-Za-z0-9/_-]+$`).MatchString(identity.WorkflowRef) || !regexp.MustCompile(`^[0-9a-f]{40}$`).MatchString(identity.WorkflowSHA) || !regexp.MustCompile(`^[1-9][0-9]*$`).MatchString(identity.RunID) || !regexp.MustCompile(`^[1-9][0-9]*$`).MatchString(identity.RunAttempt) {
		return identity, refuse("release-identity-incomplete")
	}
	return identity, nil
}
func operate(ctx context.Context, opts options) error {
	root, err := openDirectory(opts.repo)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	profile, err := loadProfile(root)
	if err != nil {
		return err
	}
	if _, err = releaseVersion(opts.tag, profile); err != nil {
		return err
	}
	identity, err := identityFromEnvironment(opts)
	if err != nil {
		return err
	}
	policy, err := policyIdentity(root)
	if err != nil {
		return err
	}
	if opts.command == "build" {
		return buildRelease(ctx, opts, identity, profile, policy)
	}
	if opts.command == "check" {
		return checkUnsigned(ctx, opts, identity, profile, policy)
	}
	return protectedOperation(ctx, opts, identity, profile, policy)
}

// checkUnsigned repeats the build from Git objects. It writes no admission record.
func checkUnsigned(ctx context.Context, opts options, identity releaseIdentity, profile releaseProfile, policy map[string]string) error {
	dist, err := openDirectory(opts.dist)
	if err != nil {
		return err
	}
	defer func() { _ = dist.Close() }()
	evidence, err := openDirectory(opts.evidence)
	if err != nil {
		return err
	}
	defer func() { _ = evidence.Close() }()
	names, err := expectedNames(profile, identity.Tag)
	if err != nil {
		return err
	}
	want := requiredEvidence(names)
	want[indexFilename] = true
	if err = exactDirectory(evidence, want, "admission-unexpected-evidence"); err != nil {
		return err
	}
	archives := map[string]bool{}
	for _, n := range names {
		archives[n] = true
	}
	if err = exactDirectory(dist, archives, "admission-unexpected-subject"); err != nil {
		return err
	}
	temp, err := os.MkdirTemp("", "runtime-unsigned-")
	if err != nil {
		return refuse(outputUnavailableCode)
	}
	defer func() { _ = os.RemoveAll(temp) }()
	copyOpts := opts
	copyOpts.dist = filepath.Join(temp, "dist")
	copyOpts.evidence = filepath.Join(temp, "evidence")
	if err = buildRelease(ctx, copyOpts, identity, profile, policy); err != nil {
		return err
	}
	if err = compareFiles(dist, copyOpts.dist, archives); err != nil {
		return err
	}
	return compareFiles(evidence, copyOpts.evidence, want)
}
func compareFiles(actual *os.Root, expectedDir string, names map[string]bool) error {
	expected, err := openDirectory(expectedDir)
	if err != nil {
		return err
	}
	defer func() { _ = expected.Close() }()
	for n := range names {
		a, ae := fileIdentity(actual, n)
		b, be := fileIdentity(expected, n)
		if ae != nil || be != nil || a != b {
			return refuse("admission-evidence-digest-mismatch")
		}
	}
	return nil
}
