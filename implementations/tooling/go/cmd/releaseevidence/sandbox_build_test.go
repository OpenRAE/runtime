package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func requireReleaseIntegration(t *testing.T) {
	t.Helper()
	binary := os.Getenv("RAES_TEST_SANDBOX_PROBE")
	if _, err := sandboxRun(t.Context(), binary); err != nil {
		if os.Getenv("RAES_REQUIRE_SANDBOX") == "1" {
			t.Fatal("required sandbox is unavailable:", err)
		}
		t.Skip("bubblewrap is unavailable")
	}
}
func probeBinary(t *testing.T, source string) string {
	t.Helper()
	directory := t.TempDir()
	writeFixture(t, filepath.Join(directory, "go.mod"), []byte("module example.org/probe\ngo 1.27.5\n"))
	writeFixture(t, filepath.Join(directory, "main.go"), []byte(source))
	binary := filepath.Join(directory, "probe")
	if _, err := goCommand(t.Context(), directory, "build", "-trimpath", "-buildvcs=false", "-o", binary, "."); err != nil {
		t.Fatal(err)
	}
	return binary
}
func TestRuntimeSandbox(t *testing.T) {
	t.Parallel()
	requireReleaseIntegration(t)
	host := filepath.Join(t.TempDir(), "sentinel")
	writeFixture(t, host, []byte("private"))
	source := fmt.Sprintf(`package main
import("fmt";"net";"os";"strings";"time")
func main(){switch os.Args[1]{case "host":if _,e:=os.ReadFile(%q);e==nil{os.Exit(1)};if e:=os.WriteFile(%q,[]byte("changed"),0600);e==nil{os.Exit(1)};fmt.Println("denied");case "network":c,e:=net.DialTimeout("tcp","1.1.1.1:443",time.Second);if e==nil{c.Close();os.Exit(1)};fmt.Println("denied");case "timeout":time.Sleep(time.Minute);case "overflow":fmt.Print(strings.Repeat("x",2*1024*1024));case "stderr":fmt.Fprint(os.Stderr,"refuse");case "exit":os.Exit(1)}}
`, host, host)
	binary := probeBinary(t, source)
	for _, mode := range []string{"host", "network"} {
		contents, err := sandboxRun(t.Context(), binary, mode)
		if err != nil || string(contents) != "denied\n" {
			t.Fatalf("%s: %q %v", mode, contents, err)
		}
	}
	for _, mode := range []string{"timeout", "overflow", "stderr", "exit"} {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		_, err := sandboxRun(ctx, binary, mode)
		cancel()
		if failureCode(err) != smokeFailedCode {
			t.Fatalf("%s refusal: %v", mode, err)
		}
	}
	if _, err := sandboxRun(t.Context(), filepath.Join(t.TempDir(), "missing"), "host"); failureCode(err) != smokeFailedCode {
		t.Fatal("wrong missing binary refusal", err)
	}
	contents, err := readTestFile(t, filepath.Dir(host), filepath.Base(host))
	if err != nil || string(contents) != "private" {
		t.Fatal("host changed", err)
	}
}
func TestNativeBuildDeniesCandidateAccessToHostOutputs(t *testing.T) {
	t.Parallel()
	requireReleaseIntegration(t)
	opts, identity, profile, policy := releaseBuildFixture(t)
	data, err := sourceArchive(t.Context(), opts.candidate, identity.SourceSHA, profile)
	if err != nil {
		t.Fatal(err)
	}
	candidate := filepath.Join(t.TempDir(), "candidate")
	if err = extractArchive(t.Context(), data, candidate); err != nil {
		t.Fatal(err)
	}
	host := filepath.Join(t.TempDir(), "host-output")
	writeFixture(t, host, []byte("private"))
	// This candidate refuses to run if it can read or write a host output.
	probe := fmt.Sprintf(`package main
import "os"
func init(){if _,e:=os.ReadFile(%q);e==nil{os.Exit(1)};if e:=os.WriteFile(%q,[]byte("changed"),0600);e==nil{os.Exit(1)}}`, host, host)
	writeFixture(t, filepath.Join(candidate, "implementations/go/cmd/raes/isolation_fixture.go"), []byte(probe))
	gitFixture(t, candidate, "init", "-q")
	gitFixture(t, candidate, "add", ".")
	gitFixture(t, candidate, "commit", "-qm", "fixture")
	opts.candidate = candidate
	identity.SourceSHA = gitFixture(t, candidate, "rev-parse", "HEAD")
	if err = buildRelease(t.Context(), opts, identity, profile, policy); err != nil {
		t.Fatal(err)
	}
	contents, err := readTestFile(t, filepath.Dir(host), filepath.Base(host))
	if err != nil || string(contents) != "private" {
		t.Fatal("host output changed", err)
	}
}
func TestNativeSmokeReapsChildrenInItsProcessNamespace(t *testing.T) {
	t.Parallel()
	requireReleaseIntegration(t)
	contents := probeBinary(t, `package main
import("fmt";"os";"os/exec";"time")
func main(){if len(os.Args)>1{time.Sleep(time.Hour);return};c:=exec.Command(os.Args[0],"child");c.Stdout=os.Stdout;c.Stderr=os.Stderr;if c.Start()!=nil{os.Exit(1)};fmt.Println("done")}`)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	out, err := sandboxRun(ctx, contents)
	if err != nil || string(out) != "done\n" {
		t.Fatalf("descendants retained pipes: %q %v", out, err)
	}
}

// storeFixture has the part of the public store interface that the release consumer uses.
const storeFixture = `package store
import ("context"; "os"; "path/filepath")
type Ledger struct{ directory string }
type State struct{ Snapshot string; Revision int64 }
type Lease struct{}
func (Lease) Close() error { return nil }
func NewSQLite(directory string) (*Ledger, error) { return &Ledger{directory}, nil }
func NewPostgreSQL() {}
func (l *Ledger) name() string { return filepath.Join(l.directory, "ledger") }
func (l *Ledger) Acquire(context.Context, string) (Lease, error) { return Lease{}, nil }
func (l *Ledger) AdmitRuntime(context.Context, string, string) error { return nil }
func (l *Ledger) Close() error { return nil }
func (l *Ledger) LoadSnapshotState(context.Context) (State, error) {
 data, err := os.ReadFile(l.name())
 if os.IsNotExist(err) { return State{}, nil }
 return State{Revision: int64(len(data))}, err
}
func (l *Ledger) SaveSnapshot(context.Context, string, int64) (State, error) {
 return State{Revision: 8}, os.WriteFile(l.name(), []byte("snapshot"), 0600)
}
func Check(directory, target, run string) bool {
 data, err := os.ReadFile(filepath.Join(directory, "ledger"))
 return err == nil && string(data) == "snapshot" && target == "consumer" && run == "run:consumer"
}
`

func releaseBuildFixture(t *testing.T) (options, releaseIdentity, releaseProfile, map[string]string) {
	t.Helper()
	root, err := filepath.Abs("../../../../..")
	if err != nil {
		t.Fatal(err)
	}
	candidate, sdl, source := sdlFixture(t, true)
	profile := reviewedProfile(t)
	profile.SDL = sdl
	writeFixture(t, filepath.Join(candidate, "LICENSE"), []byte("fixture licence\n"))
	writeFixture(t, filepath.Join(candidate, "THIRD_PARTY_NOTICES.md"), []byte("fixture notices\n"))
	writeFixture(t, filepath.Join(candidate, "implementations/go/runtime/release/version.go"), []byte("package release\nvar version = \"dev\"\nfunc Version() string { return version }\n"))
	writeFixture(t, filepath.Join(candidate, "implementations/go/cmd/raes/main.go"), []byte(`package main
import (
 "fmt"
 "os"
 "github.com/OpenRAE/runtime/implementations/go/runtime/release"
 "github.com/OpenRAE/runtime/implementations/go/runtime/store"
 sdl "github.com/OpenRAE/rae/implementations/go"
)
func main() {
 if sdl.Name != "SDL" { os.Exit(1) }
 switch {
 case len(os.Args) == 2 && os.Args[1] == "--version": fmt.Println("raes " + release.Version())
 case len(os.Args) == 2 && os.Args[1] == "--help": fmt.Println("sdl\nprocessor\nconformance\nsemantic\nruntime")
 case len(os.Args) == 3 && os.Args[1] == "runtime" && os.Args[2] == "--help": fmt.Println("store")
 case len(os.Args) == 9 && os.Args[2] == "store" && os.Args[3] == "check" && store.Check(os.Args[4], os.Args[6], os.Args[8]): fmt.Println("control-plane-store-check-succeeded")
 default: os.Exit(2)
 }
}
`))
	writeFixture(t, filepath.Join(candidate, "implementations/go", noticesFilename), []byte("fixture module notices\n"))
	writeFixture(t, filepath.Join(candidate, "implementations/go/runtime/temporal/temporal.go"), []byte("package temporal\n"))
	writeFixture(t, filepath.Join(candidate, "implementations/go/runtime/store/store.go"), []byte(storeFixture))
	gitFixture(t, candidate, "init", "-q")
	gitFixture(t, candidate, "add", ".")
	gitFixture(t, candidate, "commit", "-qm", "fixture")
	trusted := t.TempDir()
	for _, name := range []string{profilePath, "implementations/tooling/release/toolchain-lock.json", "implementations/tooling/go/go.mod", "implementations/tooling/go/go.sum", "tools/build-release.sh", "tools/build-checks.sh"} {
		contents, readErr := readTestFile(t, root, name)
		if readErr != nil {
			t.Fatal(readErr)
		}
		writeFixture(t, filepath.Join(trusted, name), contents)
	}
	// The build test uses closed workflow inputs. Workflow tests verify the real files.
	for _, name := range []string{".github/workflows/ci.yml", ".github/workflows/release-build.yml", nativeWorkflow} {
		writeFixture(t, filepath.Join(trusted, name), []byte("name: release\non: workflow_call\njobs:\n  build:\n    runs-on: ubuntu-24.04\n    steps:\n      - uses: actions/checkout@"+strings.Repeat("a", 40)+"\n"))
	}
	writeLicenseFixture(t, root, trusted, sdl)
	profileData, err := json.Marshal(profile)
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(trusted, profilePath), profileData)
	sha := gitFixture(t, candidate, "rev-parse", "HEAD")
	identity := releaseIdentity{Repository: profile.Repository, SourceSHA: sha, WorkflowRef: profile.Repository + "/.github/workflows/ci.yml@refs/heads/dev", WorkflowSHA: sha, RunID: "1", RunAttempt: "1", Tag: "implementations/go/v0.1.0"}
	dir := t.TempDir()
	opts := options{repo: trusted, candidate: candidate, dist: filepath.Join(dir, "dist"), evidence: filepath.Join(dir, "evidence"), tag: identity.Tag, sourceSHA: sha, sdlSource: source}
	policyRoot, err := openDirectory(trusted)
	if err != nil {
		t.Fatal(err)
	}
	policy, err := policyIdentity(policyRoot)
	_ = policyRoot.Close()
	if err != nil {
		t.Fatal(err)
	}
	return opts, identity, profile, policy
}
func TestNativeBuildPackagesTheExactSourceAndExtractedExecutable(t *testing.T) {
	requireReleaseIntegration(t)
	opts, identity, profile, policy := releaseBuildFixture(t)
	setTestIdentity(t, identity)
	for _, operation := range []string{"build", "check"} {
		var out, diag bytes.Buffer
		if code := runCommandUsing(t.Context(), commandTestArgs(operation, opts, identity), &out, &diag, opts.sdlSource); code != 0 {
			t.Fatalf("%s: %d %s", operation, code, diag.String())
		}
	}

	// A valid check creates no handoff. The exact evidence set is enforced.
	entries, err := os.ReadDir(opts.evidence)
	if err != nil || len(entries) != 4 {
		t.Fatal(entries, err)
	}
	writeFixture(t, filepath.Join(opts.evidence, "handoff.json"), []byte("{}"))
	if err = checkUnsigned(t.Context(), opts, identity, profile, policy); failureCode(err) != "admission-unexpected-evidence" {
		t.Fatal("wrong handoff refusal", err)
	}
	if err = os.Remove(filepath.Join(opts.evidence, "handoff.json")); err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(filepath.Join(opts.evidence, inventoryFilename))
	if err != nil {
		t.Fatal(err)
	}
	var inventory buildInventory
	if err = json.Unmarshal(contents, &inventory); err != nil {
		t.Fatal(err)
	}
	inventory.BuildInputs["sdl"] = "foreign"
	contents, err = json.Marshal(inventory)
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(opts.evidence, inventoryFilename), contents)
	if err = checkUnsigned(t.Context(), opts, identity, profile, policy); failureCode(err) != "admission-evidence-digest-mismatch" {
		t.Fatal("wrong SDL substitution refusal", err)
	}
}
func TestRuntimeExtractedCLI(t *testing.T) {
	t.Parallel()
	requireReleaseIntegration(t)
	opts, identity, profile, policy := releaseBuildFixture(t)
	if err := buildRelease(t.Context(), opts, identity, profile, policy); err != nil {
		t.Fatal(err)
	}
	names, err := expectedNames(profile, identity.Tag)
	if err != nil {
		t.Fatal(err)
	}
	archive, err := readTestFile(t, opts.dist, names[linuxAMD64Role])
	if err != nil {
		t.Fatal(err)
	}
	installed := filepath.Join(t.TempDir(), "installed")
	if err = extractArchive(t.Context(), archive, installed); err != nil {
		t.Fatal(err)
	}
	if err = smokeCLI(t.Context(), filepath.Join(installed, profile.Binary), "wrong"); failureCode(err) != "release-smoke-version-mismatch" {
		t.Fatalf("version guard: %v", err)
	}
	for _, kind := range []string{"root", "runtime"} {
		source := `package main
import("fmt";"os")
func main(){if os.Args[1]=="--version"{fmt.Println("raes 0.1.0");return};if os.Args[1]=="--help"{fmt.Println("sdl\nprocessor\nconformance\nsemantic\nruntime");return};fmt.Println("store")}`
		if kind == "root" {
			source = strings.Replace(source, "semantic", "foreign", 1)
		} else {
			source = strings.Replace(source, "store", "foreign", 1)
		}
		binary := probeBinary(t, source)
		if err = smokeCLI(t.Context(), binary, "0.1.0"); failureCode(err) != smokeFailedCode {
			t.Fatalf("%s help guard: %v", kind, err)
		}
	}
}

func TestRuntimeSameSDL(t *testing.T) {
	t.Parallel()
	requireReleaseIntegration(t)
	opts, identity, profile, policy := releaseBuildFixture(t)
	data, err := sourceArchive(t.Context(), opts.candidate, identity.SourceSHA, profile)
	if err != nil {
		t.Fatal(err)
	}
	candidate := filepath.Join(t.TempDir(), "candidate")
	if err = extractArchive(t.Context(), data, candidate); err != nil {
		t.Fatal(err)
	}
	gitFixture(t, candidate, "init", "-q")
	gitFixture(t, candidate, "add", ".")
	gitFixture(t, candidate, "commit", "-qm", "first")
	opts.candidate = candidate
	identity.SourceSHA = gitFixture(t, candidate, "rev-parse", "HEAD")
	if err = buildRelease(t.Context(), opts, identity, profile, policy); err != nil {
		t.Fatal(err)
	}
	if err = checkUnsigned(t.Context(), opts, identity, profile, policy); err != nil {
		t.Fatal(err)
	}
	firstSHA := identity.SourceSHA
	writeFixture(t, filepath.Join(candidate, "implementations/go/release-fixture.txt"), []byte("second runtime revision\n"))
	gitFixture(t, candidate, "add", ".")
	gitFixture(t, candidate, "commit", "-qm", "second")
	identity.SourceSHA = gitFixture(t, candidate, "rev-parse", "HEAD")
	if identity.SourceSHA == firstSHA {
		t.Fatal("candidate did not change")
	}
	dir := t.TempDir()
	opts.dist = filepath.Join(dir, "dist")
	opts.evidence = filepath.Join(dir, "evidence")
	if err = buildRelease(t.Context(), opts, identity, profile, policy); err != nil {
		t.Fatal(err)
	}
	if err = checkUnsigned(t.Context(), opts, identity, profile, policy); err != nil {
		t.Fatal(err)
	}
}
func TestRuntimeReleaseWithoutPython(t *testing.T) {
	requireReleaseIntegration(t)
	// CI runs the real script with its own locked dependencies and an empty cache.
	opts, identity, profile, policy := releaseBuildFixture(t)
	bin := t.TempDir()
	for _, name := range []string{"go", "git", "bash", "dirname", "mktemp", "rm"} {
		path, err := lookPathForTest(name)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.Symlink(path, filepath.Join(bin, name)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	if err := buildRelease(t.Context(), opts, identity, profile, policy); err != nil {
		t.Fatal(err)
	}
}

func setTestIdentity(t *testing.T, identity releaseIdentity) {
	t.Helper()
	for name, value := range map[string]string{"GITHUB_REPOSITORY": identity.Repository, "GITHUB_WORKFLOW_REF": identity.WorkflowRef, "GITHUB_WORKFLOW_SHA": identity.WorkflowSHA, "GITHUB_RUN_ID": identity.RunID, "GITHUB_RUN_ATTEMPT": identity.RunAttempt} {
		t.Setenv(name, value)
	}
}
func commandTestArgs(operation string, opts options, identity releaseIdentity) []string {
	return []string{operation, "--repo-root", opts.repo, "--candidate-root", opts.candidate, "--source-sha", identity.SourceSHA, "--release-tag", identity.Tag, "--dist", opts.dist, "--evidence-dir", opts.evidence}
}

// TestMain builds this read-only probe once before any test changes the environment.
func prepareSandboxProbe(directory string) error {
	root, err := openDirectory(directory)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	for name, data := range map[string]string{"go.mod": "module example.org/probe\ngo 1.27.5\n", "main.go": "package main\nfunc main() {}\n"} {
		if err = writeNew(root, name, []byte(data)); err != nil {
			return err
		}
	}
	binary := filepath.Join(directory, "probe")
	if _, err = goCommand(context.Background(), directory, "build", "-trimpath", "-buildvcs=false", "-o", binary, "."); err != nil {
		return err
	}
	return os.Setenv("RAES_TEST_SANDBOX_PROBE", binary)
}

// All fixtures use one private module cache. Go locks concurrent cache writes.
func prepareTestEnvironment(directory string) error {
	data, err := goCommand(context.Background(), "", "env", "GOMODCACHE")
	if err != nil {
		return err
	}
	if err = os.Setenv("RAES_TEST_CALLER_MODULE_CACHE", strings.TrimSpace(string(data))); err != nil {
		return err
	}

	for name, value := range map[string]string{"GOMODCACHE": filepath.Join(directory, "modules"), "GOSUMDB": "off"} {
		if err := os.Setenv(name, value); err != nil {
			return err
		}
	}
	return prepareSandboxProbe(directory)
}
