package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

type storedAsset struct {
	ID      int    `json:"id"`
	Name    string `json:"name"`
	Content []byte `json:"content"`
}
type publisherState struct {
	Mode       string                 `json:"mode"`
	Draft      bool                   `json:"draft"`
	Uploads    int                    `json:"uploads"`
	Files      map[string]storedAsset `json:"files"`
	TagCreated bool                   `json:"tag_created"`
	Changes    int                    `json:"changes"`
	Publishes  int                    `json:"publishes"`
}

// TestMain lets the test executable serve as the maintained client's fixture.
// The parent sets this private state path only for the fake gh child.
func TestMain(m *testing.M) {
	if name := os.Getenv("RAES_NATIVE_GH_FIXTURE"); name != "" {
		os.Exit(fixtureGH(name, os.Args[1:]))
	}
	if os.Getenv("RELEASE_SIGNAL_HELPER") != "" {
		os.Exit(m.Run())
	}
	os.Exit(runFixtureTests(m))
}

func runFixtureTests(m *testing.M) int {
	root, err := os.MkdirTemp("", "release-probe-")
	if err != nil {
		_, _ = os.Stderr.WriteString("cannot create probe directory\n")
		return 1
	}
	code := 1
	if prepareTestEnvironment(root) == nil {
		code = m.Run()
	} else {
		_, _ = os.Stderr.WriteString("cannot build sandbox probe\n")
	}
	if _, err = execute(context.Background(), "go", "", []string{"clean", "-modcache"}, append(releaseEnvironment(false), "GOMODCACHE="+filepath.Join(root, "modules")), verifierLimit); err != nil {
		_, _ = os.Stderr.WriteString("cannot clean fixture module cache\n")
		code = 1
	}
	if err = os.RemoveAll(root); err != nil {
		_, _ = os.Stderr.WriteString("cannot remove probe directory\n")
		code = 1
	}
	return code
}

func fixtureGH(name string, args []string) int {
	data, err := publisherFixtureRead(name)
	if err != nil {
		return 1
	}
	var state publisherState
	if json.Unmarshal(data, &state) != nil {
		return 1
	}
	endpoint, method, input := "", "GET", ""
	for i, arg := range args {
		if strings.HasPrefix(arg, "repos/") || strings.HasPrefix(arg, "https://uploads.github.com/") {
			endpoint = arg
		}
		if arg == "--method" && i+1 < len(args) {
			method = args[i+1]
		}
		if arg == "--input" && i+1 < len(args) {
			input = args[i+1]
		}
	}
	if state.Mode == "output-oversized" {
		_, _ = os.Stderr.WriteString(strings.Repeat("x", verifierLimit+1))
		return 1
	}
	code := fixtureAPI(&state, endpoint, method, input)
	data, err = json.Marshal(state)
	if err != nil {
		return 1
	}
	if checkErr := publisherFixtureWrite(name, data); checkErr != nil {
		return 1
	}
	return code
}

func fixtureJSONOutput(value any) int {
	if checkErr := json.NewEncoder(os.Stdout).Encode(value); checkErr != nil {
		return 1
	}
	return 0
}

func fixtureAPI(state *publisherState, endpoint, method, input string) int {
	if strings.Contains(endpoint, "/git/") {
		return fixtureGitAPI(state, endpoint, method)
	}
	if strings.Contains(endpoint, "/releases/assets/") {
		return fixtureDownload(state, endpoint)
	}
	if strings.Contains(endpoint, "/assets?name=") {
		return fixtureUpload(state, endpoint, input)
	}
	if strings.HasSuffix(endpoint, "/assets") {
		return fixtureAssetList(state)
	}
	if strings.HasSuffix(endpoint, "/releases/123") {
		return fixtureRelease(state, method)
	}
	return 1
}

func fixtureGitObject(state *publisherState, annotated bool) map[string]string {
	kind, sha := "commit", strings.Repeat("a", 40)
	if state.Mode == "tag-moved" {
		sha = strings.Repeat("d", 40)
	}
	if (state.Mode == "annotated" && annotated) || state.Mode == "tag-cycle" {
		kind, sha = "tag", strings.Repeat("e", 40)
	}
	return map[string]string{"type": kind, "sha": sha}
}

func fixtureGitAPI(state *publisherState, endpoint, method string) int {
	if strings.Contains(endpoint, "/git/matching-refs/") {
		if state.Mode == "tag-list-error" {
			return 1
		}

		if !state.TagCreated {
			return fixtureJSONOutput([][]any{{}})
		}
		return fixtureJSONOutput([][]any{{map[string]any{"ref": "refs/tags/implementations/go/v0.1.0", "object": fixtureGitObject(state, true)}}})
	}
	if strings.HasSuffix(endpoint, "/git/refs") && method == "POST" {
		if state.TagCreated {
			return 1
		}
		state.TagCreated = true
		fixtureChangeAssets(state, "tag")
		return fixtureJSONOutput(map[string]string{"ref": "refs/tags/implementations/go/v0.1.0"})
	}
	return fixtureJSONOutput(map[string]any{"object": fixtureGitObject(state, strings.Contains(endpoint, "/git/ref/"))})
}

func fixtureAssetList(state *publisherState) int {
	if state.Mode == "listing-error" {
		return 1
	}
	assets := []storedAsset{}
	for _, a := range state.Files {
		assets = append(assets, a)
	}
	return fixtureJSONOutput([][]storedAsset{assets})
}

func fixtureRelease(state *publisherState, method string) int {
	if method == "PATCH" {
		state.Publishes++
		if state.Mode == "final-tamper" {
			for n, a := range state.Files {
				a.Content = []byte("changed after publication")
				state.Files[n] = a
				break
			}
		}
		state.Draft = false
	}
	id := 123
	if state.Mode == "release-changed" && state.Uploads > 0 || state.Mode == "response-changed" && method == "PATCH" {
		id = 999
	}
	sha := strings.Repeat("a", 40)
	if state.Mode == "release-target-changed" {
		sha = strings.Repeat("b", 40)
	}
	return fixtureJSONOutput(map[string]any{"id": id, "tag_name": "implementations/go/v0.1.0", "draft": state.Draft, "target_commitish": sha})
}

func fixtureDownload(state *publisherState, endpoint string) int {
	for _, a := range state.Files {
		if strings.HasSuffix(endpoint, "/"+strconv.Itoa(a.ID)) {
			if _, checkErr := os.Stdout.Write(a.Content); checkErr != nil {
				return 1
			}
			return 0
		}
	}
	return 1
}

func fixtureUpload(state *publisherState, endpoint, input string) int {
	_, name, ok := strings.Cut(endpoint, "?name=")
	if !ok {
		return 1
	}
	if _, exists := state.Files[name]; exists {
		return 1
	}
	data, err := publisherFixtureRead(input)
	if err != nil {
		return 1
	}
	state.Uploads++
	asset := storedAsset{ID: 100 + state.Uploads, Name: name, Content: data}
	state.Files[name] = asset
	if state.Uploads == 6 {
		fixtureChangeAssets(state, "upload")
	}
	if state.Mode == "uncertain-upload" {
		return 1
	}
	return fixtureJSONOutput(asset)
}

func fixtureChangeAssets(state *publisherState, stage string) {
	change, ok := strings.CutPrefix(state.Mode, stage+"-")
	if !ok {
		return
	}
	if change == "foreign" {
		state.Files["foreign.txt"] = storedAsset{ID: 999, Name: "foreign.txt", Content: []byte("foreign")}
		state.Changes++
		return
	}
	for name, a := range state.Files {
		// The first upload has already passed its initial byte comparison.
		if a.ID != 101 {
			continue
		}
		switch change {
		case "replaced-id":
			a.ID = 999
		case "changed-bytes":
			a.Content = []byte("changed after readback")
		default:
			return
		}
		state.Files[name] = a
		state.Changes++
		return
	}
}

func TestRuntimePublisherChecksAssetsBeforeTagAndPublication(t *testing.T) {
	t.Parallel()
	for _, stage := range []string{"upload", "tag"} {
		for _, change := range []string{"foreign", "replaced-id", "changed-bytes"} {
			t.Run(stage+"-"+change, func(t *testing.T) {
				t.Parallel()
				publisherAssetChangeCase(t, stage, change)
			})
		}
	}
}

func publisherAssetChangeCase(t *testing.T, stage, change string) {
	t.Helper()
	f := nativeFixture(t)
	assets, err := f.verify()
	if err != nil {
		t.Fatal(err)
	}
	state := publisherState{Mode: stage + "-" + change, Draft: true, Files: map[string]storedAsset{}}
	err = runPublisher(t, f, assets, &state, t.TempDir())
	if state.Changes != 1 || state.Uploads != 6 {
		t.Fatalf("fixture did not change checked assets: %+v", state)
	}
	if failureCode(err) != "verifier-rejected" || !state.Draft || state.Publishes != 0 || state.TagCreated != (stage == "tag") {
		t.Fatalf("unsafe transition: tag=%t draft=%t publishes=%d error=%v", state.TagCreated, state.Draft, state.Publishes, err)
	}
}

type releaseFixture struct {
	dist, evidence string
	identity       releaseIdentity
}

func nativeFixture(t *testing.T) *releaseFixture {
	t.Helper()
	dir := t.TempDir()
	f := &releaseFixture{dist: filepath.Join(dir, "dist"), evidence: filepath.Join(dir, "evidence"), identity: admissionIdentity()}
	for _, d := range []string{f.dist, f.evidence} {
		if err := os.Mkdir(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	return f
}
func (f *releaseFixture) verify() ([]asset, error) {
	names, _ := expectedNames(releaseProfile{TagPrefix: "implementations/go/", Binary: "raes", Targets: []target{{OS: "linux", Arch: "amd64"}}}, f.identity.Tag)
	var assets []asset
	all := requiredEvidence(names)
	all[indexFilename] = true
	for _, n := range names {
		all[n] = true
	}
	for n := range all {
		d := f.dist
		if strings.HasSuffix(n, ".json") {
			d = f.evidence
		}
		data := []byte(n)
		if err := os.WriteFile(filepath.Join(d, n), data, 0600); err != nil {
			return nil, err
		}
		assets = append(assets, asset{Filename: n, Size: int64(len(data)), SHA256: digestBytes(data)})
	}
	return assets, nil
}
func runPublisher(t *testing.T, f *releaseFixture, assets []asset, state *publisherState, dir string) error {
	t.Helper()
	statePath := filepath.Join(dir, "service.json")
	data, marshalErr := json.Marshal(state)
	if marshalErr != nil {
		t.Fatal(marshalErr)
	}
	writeFixture(t, statePath, data)
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	gh := filepath.Join(dir, "gh")
	if _, statErr := os.Lstat(gh); os.IsNotExist(statErr) {
		if checkErr := os.Link(binary, gh); checkErr != nil {
			t.Fatal(checkErr)
		}
	}
	handoff, err := json.Marshal(assets)
	if err != nil {
		t.Fatal(err)
	}
	env := []string{"GORACE=atexit_sleep_ms=0", "PATH=" + dir + ":/usr/bin:/bin", "RUNNER_TEMP=" + dir, "GITHUB_OUTPUT=" + filepath.Join(dir, "github-output"), "GITHUB_REPOSITORY=OpenRAE/runtime", "EXPECTED_SHA=" + f.identity.SourceSHA, "EXPECTED_TAG=" + f.identity.Tag, "EXPECTED_RELEASE_ID=123", "EXPECTED_DRAFT=" + strconv.FormatBool(state.Draft && state.Mode != "wrong-draft"), "ADMITTED_ASSETS=" + string(handoff), "RAES_NATIVE_GH_FIXTURE=" + statePath}
	runErr := executePublication(t.Context(), filepath.Dir(f.dist), env)
	data, err = publisherFixtureRead(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if checkErr := json.Unmarshal(data, state); checkErr != nil {
		t.Fatal(checkErr)
	}
	return runErr
}

func TestNativePublisherPreservesSameBytesAndRefusesUncertainty(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"fresh", "annotated", "already-public", "partial", "conflict", "listing-error", "tag-moved", "release-changed", "response-changed", "local-evidence-tamper", "uncertain-upload", "tag-cycle", "tag-list-error", "final-tamper", "output-oversized", "wrong-draft", "release-target-changed"} {
		t.Run(mode, func(t *testing.T) { t.Parallel(); publisherCase(t, mode) })
	}
}

func publisherCase(t *testing.T, mode string) {
	t.Helper()
	f := nativeFixture(t)
	assets, err := f.verify()
	if err != nil {
		t.Fatal(err)
	}
	state := publisherState{Draft: true, Files: map[string]storedAsset{}, TagCreated: mode != "fresh" && mode != "uncertain-upload"}
	if mode == "already-public" || mode == "partial" || mode == "conflict" {
		seedPublisher(t, f, assets, &state, mode)
	} else {
		state.Mode = mode
	}
	if mode == "local-evidence-tamper" {
		writeFixture(t, filepath.Join(f.evidence, "build-inventory.json"), []byte("changed"))
	}
	dir := t.TempDir()
	err = runPublisher(t, f, assets, &state, dir)
	wantSuccess := mode == "fresh" || mode == "annotated" || mode == "already-public" || mode == "partial"
	checkPublisherResult(t, &state, err, wantSuccess)
	if mode == "uncertain-upload" {
		checkPublisherRetry(t, f, assets, &state, dir)
	}
}

func checkPublisherResult(t *testing.T, state *publisherState, err error, wantSuccess bool) {
	t.Helper()
	if !wantSuccess {
		want := "verifier-rejected"
		if state.Mode == "output-oversized" {
			want = "verifier-output-oversized"
		}
		if failureCode(err) != want {
			t.Fatal("wrong publication refusal", err)
		}
		return
	}
	if err != nil || state.Draft || len(state.Files) != 6 || !state.TagCreated {
		t.Fatalf("publication draft=%t, assets=%d, tag=%t, error=%v", state.Draft, len(state.Files), state.TagCreated, err)
	}
}

func checkPublisherRetry(t *testing.T, f *releaseFixture, assets []asset, state *publisherState, dir string) {
	t.Helper()
	if !state.Draft || len(state.Files) != 1 {
		t.Fatal("uncertain upload did not stop before finalization")
	}
	state.Mode = ""
	if checkErr := runPublisher(t, f, assets, state, dir); checkErr != nil || state.Draft || state.Uploads != 6 {
		t.Errorf("retry rebuilt or replaced assets: uploads=%d, error=%v", state.Uploads, checkErr)
	}
}

func seedPublisher(t *testing.T, f *releaseFixture, assets []asset, state *publisherState, mode string) {
	t.Helper()
	for i, record := range assets {
		dir := f.dist
		if strings.HasSuffix(record.Filename, ".json") {
			dir = f.evidence
		}
		data, err := publisherFixtureRead(filepath.Join(dir, record.Filename))
		if err != nil {
			t.Fatal(err)
		}
		if mode == "conflict" {
			data = []byte("different retained bytes")
		}
		state.Files[record.Filename] = storedAsset{ID: i + 1, Name: record.Filename, Content: data}
		if mode != "already-public" {
			break
		}
	}
	if mode == "already-public" {
		state.Draft = false
	}
}

func TestRuntimeRetry(t *testing.T) { t.Parallel(); publisherCase(t, "uncertain-upload") }
func TestRuntimeResume(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"partial", "already-public"} {
		t.Run(mode, func(t *testing.T) { t.Parallel(); publisherCase(t, mode) })
	}
}
func TestNativeCommandRefusesInvalidAuthorityBeforePublication(t *testing.T) {
	var out, diagnostics strings.Builder
	if code := runCommand(context.Background(), []string{"publish"}, &out, &diagnostics); code != 2 {
		t.Fatalf("missing authority: %d", code)
	}
}

func publisherFixtureRead(name string) ([]byte, error) {
	root, err := os.OpenRoot(filepath.Dir(name))
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	return root.ReadFile(filepath.Base(name))
}
func publisherFixtureWrite(name string, data []byte) error {
	root, err := os.OpenRoot(filepath.Dir(name))
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	return root.WriteFile(filepath.Base(name), data, 0600)
}
