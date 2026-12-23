package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	fixtureModule = "example.org/dep"
	fixtureSum    = "h1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	lgplNotice    = "/* This library is free software under the GNU Lesser\n * General Public License. */\n"
)

// writeLicenseFixture gives a fixture build the reviewed list and records for its own modules.
func writeLicenseFixture(t *testing.T, root, trusted string, sdl sdlIdentity) {
	t.Helper()
	list, err := readTestFile(t, root, licenseListPath)
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(trusted, licenseListPath), list)
	grants := reviewedGrants(t)
	grants.Modules = slices.DeleteFunc(grants.Modules, func(record licenseRecord) bool { return record.Path != standardLibrary })
	// The fixture has no supplemental notices. The repository check tests the real ones.
	grants.Modules[0].Components = slices.DeleteFunc(grants.Modules[0].Components, func(component licenseComponent) bool { return component.Notice != "" })
	grants.Modules = append(grants.Modules, licenseRecord{Path: sdl.Module, Version: sdl.Version, Sum: sdl.Sum, License: "MIT"})
	writeGrants(t, trusted, grants)
}

func reviewedGrants(t *testing.T) licenseGrants {
	t.Helper()
	return reviewedPolicy(t).grants
}

func reviewedPolicy(t *testing.T) licensePolicy {
	t.Helper()
	root, err := openDirectory("../../../../..")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	policy, err := loadLicensePolicy(root)
	if err != nil {
		t.Fatal(err)
	}
	return policy
}

func writeGrants(t *testing.T, directory string, grants licenseGrants) {
	t.Helper()
	data, err := json.Marshal(grants)
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(directory, licenseGrantsPath), data)
}

func TestLicenseExpressions(t *testing.T) {
	policy := reviewedPolicy(t)
	for _, test := range []struct {
		expression, selected string
		want                 bool
	}{
		{"MIT", "", true},
		{"blessing", "", true},
		{"MIT AND Apache-2.0", "", true},
		{"MIT OR LGPL-2.1-only", "MIT", true},
		{"MIT AND (Apache-2.0 OR GPL-3.0-only)", "MIT AND Apache-2.0", true},
		{"MIT OR LGPL-2.1-only", "", false},
		{"MIT OR LGPL-2.1-only", "LGPL-2.1-only", false},
		{"MIT OR LGPL-2.1-only", "ISC", false},
		{"MIT OR ISC", "MIT OR ISC", false},
		{"MIT", "MIT", false},
		{"MIT AND LGPL-2.1-only", "", false},
		{"LGPL-2.1-or-later", "", false},
		{"GPL-3.0-only", "", false},
		{"AGPL-3.0-only", "", false},
		{"MPL-2.0", "", false},
		{"Apache-2.0 WITH LLVM-exception", "", false},
		{"GPL-2.0-only WITH Classpath-exception-2.0", "", false},
		{"Apache-1.0+", "", false},
		{"MIT OR LicenseRef-Private", "MIT", false},
		{"MIT OR UNKNOWN", "MIT", false},
		{"NOASSERTION", "", false},
		{"NONE", "", false},
		{"MIT/Apache-2.0", "", false},
		{"(MIT", "", false},
		{"", "", false},
	} {
		if got := policy.permits(test.expression, test.selected); got != test.want {
			t.Errorf("%q with %q = %t; want %t", test.expression, test.selected, got, test.want)
		}
	}
}

func TestLicensePolicyRefusesChangedInputs(t *testing.T) {
	list, err := readTestFile(t, "../../../../..", licenseListPath)
	if err != nil {
		t.Fatal(err)
	}
	valid := `{"schema_version":"raes-license-grants/v1","modules":[],"materials":[],"tools":[]}`
	record := `{"path":"a","version":"v1.0.0","sum":"s","license":"MIT"}`
	for name, test := range map[string]struct{ list, grants string }{
		"valid":            {string(list), valid},
		"changed list":     {strings.Replace(string(list), `"MIT"`, `"LGPL-2.1-only"`, 1), valid},
		"added space":      {string(list) + " ", valid},
		"unknown field":    {string(list), strings.Replace(valid, `"tools"`, `"exceptions":[],"tools"`, 1)},
		"duplicate key":    {string(list), strings.Replace(valid, `"tools"`, `"modules":[],"tools"`, 1)},
		"schema":           {string(list), strings.Replace(valid, "/v1", "/v2", 1)},
		"duplicate record": {string(list), strings.Replace(valid, `"modules":[]`, `"modules":[`+record+","+record+"]", 1)},
		"record sum":       {string(list), strings.Replace(valid, `"modules":[]`, `"modules":[`+strings.Replace(record, `"s"`, `""`, 1)+"]", 1)},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeFixture(t, filepath.Join(dir, licenseListPath), []byte(test.list))
			writeFixture(t, filepath.Join(dir, licenseGrantsPath), []byte(test.grants))
			root, openErr := openDirectory(dir)
			if openErr != nil {
				t.Fatal(openErr)
			}
			defer func() { _ = root.Close() }()
			_, loadErr := loadLicensePolicy(root)
			if want := map[bool]string{true: "", false: licensePolicyCode}[name == "valid"]; want == "" && loadErr != nil || want != "" && failureCode(loadErr) != want {
				t.Fatal("wrong policy result", loadErr)
			}
		})
	}
}

func TestLicenseEvidenceSeparatesCompiledParts(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{"LICENSE": "MIT", "a/LICENSE": "ISC", "b/LICENSE": "Zlib"} {
		writeFixture(t, filepath.Join(dir, name), []byte(text))
	}
	writeFixture(t, filepath.Join(dir, "gen/lib.a"), []byte("object"))
	record := licenseRecord{Path: fixtureModule, Version: "v1.0.0", Sum: fixtureSum, License: "MIT", Findings: []licenseFinding{{Path: "gen/lib.a", License: "Apache-2.0", Reason: "optional object"}}, Components: []licenseComponent{
		{Path: "a", License: "ISC", Origin: "fixture"}, {Path: "b", License: "Zlib OR GPL-2.0-only", Selected: "Zlib", Origin: "fixture"},
	}}
	policy := licensePolicy{allowed: []string{"MIT", "ISC", "Zlib", "Apache-2.0"}, records: map[string]licenseRecord{fixtureModule + "@v1.0.0": record}}
	result, err := policy.inspect(licensedModule{Path: fixtureModule, Version: "v1.0.0", Sum: fixtureSum, Dir: dir}, map[string]bool{filepath.Join(dir, "a/a.go"): true, filepath.Join(dir, "bc/c.go"): true}, nil, false)
	if err != nil || result.Distributed != "MIT AND ISC AND Zlib AND Apache-2.0" || result.Compiled != "MIT AND ISC" {
		t.Fatal(result, err)
	}
}

func TestLicenseModuleInspection(t *testing.T) {
	const nested = "third_party/part/LICENSE"
	component := licenseComponent{Path: "third_party/part", License: "ISC", Origin: "fixture"}
	for _, test := range []struct {
		name, want string
		files      map[string]string
		change     func(*licenseRecord)
		module     func(*licensedModule)
		compiled   []string
		tool       bool
	}{
		{name: "permissive"},
		{name: "direct LGPL", want: licenseProhibitedCode, change: func(r *licenseRecord) { r.License = "LGPL-3.0-only" }},
		{name: "unknown grant", want: licenseProhibitedCode, change: func(r *licenseRecord) { r.License = "NOASSERTION" }},
		{name: "absent record", want: licenseMissingCode, module: func(m *licensedModule) { m.Path = "example.org/other" }},
		{name: "new version", want: licenseMissingCode, module: func(m *licensedModule) { m.Version = "v1.0.1" }},
		{name: "changed bytes", want: licenseMissingCode, module: func(m *licensedModule) { m.Sum = "h1:other" }},
		{name: "LGPL file below a permissive root", want: licenseUnresolvedCode, files: map[string]string{"sys/types.go": lgplNotice}},
		{name: "GPL file in test data", want: licenseUnresolvedCode, files: map[string]string{"testdata/a.txt": "SPDX-License-Identifier: GPL-2.0-only"}},
		{name: "native library", want: licenseUnresolvedCode, files: map[string]string{"lib/a.so": "bytes"}},
		{name: "reviewed mention", files: map[string]string{"gen/a.yaml": "GPL 2.0"}, change: func(r *licenseRecord) {
			r.Findings = []licenseFinding{{Path: "gen/a.yaml", License: noGrant, Reason: "names a licence"}}
		}},
		{name: "uncompiled file with a GPL grant", want: licenseProhibitedCode, files: map[string]string{"gen/a.yaml": "GPL 2.0"}, change: func(r *licenseRecord) {
			r.Findings = []licenseFinding{{Path: "gen/a.yaml", License: "GPL-2.0-only", Reason: "generator input"}}
		}},
		{name: "finding without a grant", want: licenseProhibitedCode, files: map[string]string{"gen/a.yaml": "GPL 2.0"}, change: func(r *licenseRecord) {
			r.Findings = []licenseFinding{{Path: "gen/a.yaml", Reason: "generator input"}}
		}},
		{name: "reviewed file is compiled", want: licenseUnresolvedCode, files: map[string]string{"a.go": lgplNotice}, compiled: []string{"a.go"}, change: func(r *licenseRecord) {
			r.Findings = []licenseFinding{{Path: "a.go", License: noGrant, Reason: "claimed unused"}}
		}},
		{name: "obsolete finding", want: licenseStaleCode, change: func(r *licenseRecord) {
			r.Findings = []licenseFinding{{Path: "gone.go", License: noGrant, Reason: "removed"}}
		}},
		{name: "finding without a reason", want: licensePolicyCode, files: map[string]string{"a.yaml": "GPL 2.0"}, change: func(r *licenseRecord) {
			r.Findings = []licenseFinding{{Path: "a.yaml", License: noGrant}}
		}},
		{name: "nested notice without a record", want: licenseMissingCode, files: map[string]string{nested: "ISC License"}},
		{name: "nested notice with a record", files: map[string]string{nested: "ISC License"}, change: func(r *licenseRecord) { r.Components = []licenseComponent{component} }},
		{name: "nested LGPL grant", want: licenseProhibitedCode, files: map[string]string{nested: "terms"}, change: func(r *licenseRecord) {
			bad := component
			bad.License = "LGPL-2.1-only"
			r.Components = []licenseComponent{bad}
		}},
		{name: "component notice absent", want: licenseNoticeCode, change: func(r *licenseRecord) { r.Components = []licenseComponent{component} }},
		{name: "supplied notice absent", want: licenseNoticeCode, change: func(r *licenseRecord) {
			r.Components = []licenseComponent{{Path: "a", License: "MIT", Origin: "fixture", Notice: "Absent"}}
		}},
		{name: "supplied notice", change: func(r *licenseRecord) {
			r.Components = []licenseComponent{{Path: "a", License: "MIT", Origin: "fixture", Notice: "Supplied"}}
		}},
		{name: "isolated tool", tool: true, files: map[string]string{"a.go": lgplNotice}, change: func(r *licenseRecord) { r.License, r.Isolation = "GPL-3.0-only", "separate process" }},
		{name: "isolation in the product", want: licenseProhibitedCode, change: func(r *licenseRecord) { r.Isolation = "separate process" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			record := licenseRecord{Path: fixtureModule, Version: "v1.0.0", Sum: fixtureSum, License: "MIT"}
			if test.change != nil {
				test.change(&record)
			}
			module := licensedModule{Path: fixtureModule, Version: "v1.0.0", Sum: fixtureSum, Dir: moduleFixture(t, test.files)}
			if test.module != nil {
				test.module(&module)
			}
			compiled := map[string]bool{}
			for _, name := range test.compiled {
				compiled[filepath.Join(module.Dir, name)] = true
			}
			policy := licensePolicy{allowed: []string{"MIT", "ISC"}, records: map[string]licenseRecord{fixtureModule + "@v1.0.0": record}}
			_, err := policy.inspect(module, compiled, []byte("# Notices\n\n## Supplied\n\ntext\n"), test.tool)
			checkLicenseResult(t, err, test.want)
		})
	}
}

func moduleFixture(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	writeFixture(t, filepath.Join(dir, "LICENSE"), []byte("MIT License\n"))
	for name, data := range files {
		writeFixture(t, filepath.Join(dir, name), []byte(data))
	}
	return dir
}

func checkLicenseResult(t *testing.T, err error, want string) {
	t.Helper()
	if want == "" && err != nil || want != "" && failureCode(err) != want {
		t.Fatalf("result = %v; want %q", err, want)
	}
}

// A transitive module has no import in the product source. Its lock entry still needs a grant.
func TestLicenseTransitiveModule(t *testing.T) {
	candidate, sdl, source := sdlFixture(t, true)
	trusted := t.TempDir()
	repository, err := filepath.Abs("../../../../..")
	if err != nil {
		t.Fatal(err)
	}
	lock, err := readTestFile(t, repository, "implementations/tooling/release/toolchain-lock.json")
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(trusted, "implementations/tooling/release/toolchain-lock.json"), lock)
	moduleRoot := filepath.Join(candidate, "implementations/go")
	modData := []byte("module github.com/OpenRAE/runtime/implementations/go\n\ngo 1.27.5\nrequire " + sdlModule + " " + sdl.Version + " // indirect\n")
	writeFixture(t, filepath.Join(moduleRoot, "go.mod"), modData)
	writeFixture(t, filepath.Join(moduleRoot, noticesFilename), []byte("notices\n"))
	writeFixture(t, filepath.Join(moduleRoot, "main.go"), []byte("package runtime\n"))
	writeLicenseFixture(t, repository, trusted, sdl)
	opts := options{repo: trusted, sdlSource: source}
	review := func() error {
		_, reviewErr := reviewLicenses(t.Context(), opts, reviewedProfile(t), moduleRoot, modData)
		return reviewErr
	}
	if err = review(); err != nil {
		t.Fatal(err)
	}
	grants := licenseGrants{}
	data, err := readTestFile(t, trusted, licenseGrantsPath)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(data, &grants); err != nil {
		t.Fatal(err)
	}
	last := len(grants.Modules) - 1
	grants.Modules[last].License = "LGPL-2.1-or-later"
	writeGrants(t, trusted, grants)
	if err = review(); failureCode(err) != licenseProhibitedCode {
		t.Fatal("transitive LGPL result", err)
	}
	grants.Modules = grants.Modules[:last]
	writeGrants(t, trusted, grants)
	if err = review(); failureCode(err) != licenseMissingCode {
		t.Fatal("transitive unknown result", err)
	}
	writeLicenseFixture(t, repository, trusted, sdl)
	writeFixture(t, filepath.Join(moduleRoot, "copied.go"), []byte(lgplNotice+"package runtime\n"))
	if err = review(); failureCode(err) != licenseUnresolvedCode {
		t.Fatal("copied LGPL result", err)
	}
	if err = os.Remove(filepath.Join(moduleRoot, noticesFilename)); err != nil {
		t.Fatal(err)
	}
	if err = review(); failureCode(err) != licenseNoticeCode {
		t.Fatal("absent module notices result", err)
	}
}

func TestLicenseRepositoryRecords(t *testing.T) {
	policy := reviewedPolicy(t)
	root, err := openDirectory("../../../../..")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if err = policy.checkTools(root); err != nil {
		t.Fatal(err)
	}
	if err = policy.checkMaterials(t.Context(), "../../../../.."); err != nil {
		t.Fatal(err)
	}
	// These adapters are optional. The lock must not lose their records.
	for _, optional := range []string{"github.com/jackc/pgx/v5", "go.temporal.io/sdk", "github.com/ncruces/go-sqlite3"} {
		if !slices.ContainsFunc(policy.grants.Modules, func(record licenseRecord) bool { return record.Path == optional }) {
			t.Errorf("no record for %s", optional)
		}
	}
	for name, test := range map[string]struct {
		want   string
		change func(*licensePolicy)
	}{
		"unknown tool":        {licenseToolCode, func(p *licensePolicy) { p.grants.Tools = p.grants.Tools[2:] }},
		"tool not isolated":   {licenseToolCode, func(p *licensePolicy) { p.grants.Tools[0].License = "GPL-3.0-only" }},
		"material absent":     {licenseMaterialCode, func(p *licensePolicy) { p.grants.Materials = p.grants.Materials[1:] }},
		"material prohibited": {licenseMaterialCode, func(p *licensePolicy) { p.grants.Materials[0].License = "GPL-3.0-only" }},
		"material obsolete": {licenseStaleCode, func(p *licensePolicy) {
			p.grants.Materials[0].Paths = append(p.grants.Materials[0].Paths, "removed")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			changed := reviewedPolicy(t)
			test.change(&changed)
			checkErr := changed.checkTools(root)
			if checkErr == nil {
				checkErr = changed.checkMaterials(t.Context(), "../../../../..")
			}
			if failureCode(checkErr) != test.want {
				t.Fatalf("result = %v; want %s", checkErr, test.want)
			}
		})
	}
}

func TestLicenseCommandOptions(t *testing.T) {
	var out, diagnostics strings.Builder
	for _, args := range [][]string{{"licenses", "--unknown"}, {"licenses", "extra"}} {
		if status := runCommand(t.Context(), args, &out, &diagnostics); status != 2 {
			t.Errorf("%v = %d; want 2", args, status)
		}
	}
	if status := runCommand(t.Context(), []string{"licenses", "--repo-root", t.TempDir()}, &out, &diagnostics); status != 1 || out.Len() != 0 {
		t.Errorf("empty repository = %d %q; want 1", status, out.String())
	}
}

func TestLicenseSBOMAndNoticesMatchTheArchive(t *testing.T) {
	opts, identity, profile, _ := releaseBuildFixture(t)
	workspace := t.TempDir()
	dist, err := createOutput(filepath.Join(workspace, "dist"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dist.Close() }()
	build := artifactBuild{opts: opts, identity: identity, profile: profile, dist: dist, workspace: workspace}
	if err = build.prepare(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = build.compile(t.Context()); err != nil {
		t.Fatal(err)
	}
	packageFixtureBinary(t, build)
	installed := filepath.Join(workspace, "installed")
	modules := build.result.licenses.Modules
	if err = checkDeliveredNotices(installed, profile, build.result.info, modules); err != nil {
		t.Fatal(err)
	}
	if err = checkDeliveredNotices(installed, profile, build.result.info, nil); failureCode(err) != licenseMissingCode {
		t.Fatal("absent decision result", err)
	}
	writeFixture(t, filepath.Join(installed, noticesFilename), []byte("notices without the dependency terms\n"))
	if err = checkDeliveredNotices(installed, profile, build.result.info, modules); failureCode(err) != licenseNoticeCode {
		t.Fatal("omitted notice result", err)
	}
	writeFixture(t, filepath.Join(installed, "extra"), []byte("member"))
	if err = checkDeliveredNotices(installed, profile, build.result.info, modules); failureCode(err) != archiveInvalidCode {
		t.Fatal("extra member result", err)
	}
	record := subject{Role: sourceRole, File: asset{Filename: "source", SHA256: strings.Repeat("a", 64)}}
	if _, err = renderSBOM(record, build.version, build.result.info, build.result.mod, build.result.sum, nil, nil); failureCode(err) != licenseMissingCode {
		t.Fatal("SBOM without grants result", err)
	}
	data, err := renderSBOM(record, build.version, build.result.info, build.result.mod, build.result.sum, nil, build.result.licenses.expressions(record.Role))
	if err != nil || strings.Count(string(data), `"expression": "MIT"`) != 2 || !strings.Contains(string(data), `"pkg:golang/std@`) {
		t.Fatalf("SBOM grants: %s %v", data, err)
	}
}

func TestLicenseConsumerUsesTheReleasedModule(t *testing.T) {
	requireReleaseIntegration(t)
	opts, identity, profile, _ := releaseBuildFixture(t)
	for _, test := range []struct{ name, file, old, changed, want string }{
		{name: "complete"},
		{"revision lost", "runtime/store/store.go", "int64(len(data))", "int64(0 * len(data))", consumerFailedCode},
		{"command refuses the ledger", "runtime/store/store.go", `target == "consumer"`, `target == "other"`, consumerFailedCode},
		{"public package absent", "runtime/temporal/temporal.go", "package temporal", "package temporal\nimport _ \"example.org/absent\"", "release-build-failed"},
	} {
		t.Run(test.name, func(t *testing.T) {
			changed, release := opts, identity
			changed.candidate, release.SourceSHA = consumerCandidate(t, opts, identity, profile, test.file, test.old, test.changed)
			workspace := t.TempDir()
			dist, err := createOutput(filepath.Join(workspace, "dist"))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = dist.Close() }()
			result, err := constructArtifacts(t.Context(), changed, release, profile, dist, workspace)
			checkLicenseResult(t, err, test.want)
			if err == nil && (!moduleSum(result.licenses.Module["sum"]) || result.licenses.Result != passedStatus) {
				t.Fatal("incomplete licence evidence", result.licenses)
			}
		})
	}
}

// consumerCandidate commits a copy of the fixture source with one optional change.
func consumerCandidate(t *testing.T, opts options, identity releaseIdentity, profile releaseProfile, file, old, changed string) (directory, revision string) {
	t.Helper()
	directory = filepath.Join(t.TempDir(), "candidate")
	source, err := sourceArchive(t.Context(), opts.candidate, identity.SourceSHA, profile)
	if err != nil {
		t.Fatal(err)
	}
	if err = extractArchive(t.Context(), source, directory); err != nil {
		t.Fatal(err)
	}
	if file != "" {
		name := filepath.Join(profile.ModuleDir, file)
		data, readErr := readTestFile(t, directory, name)
		if readErr != nil || !strings.Contains(string(data), old) {
			t.Fatal("fixture text is absent", readErr)
		}
		writeFixture(t, filepath.Join(directory, name), []byte(strings.Replace(string(data), old, changed, 1)))
	}
	gitFixture(t, directory, "init", "-q")
	gitFixture(t, directory, "add", ".")
	gitFixture(t, directory, "commit", "-qm", "fixture")
	return directory, gitFixture(t, directory, "rev-parse", "HEAD")
}
