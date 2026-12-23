package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/github/go-spdx/v2/spdxexp"
	"golang.org/x/mod/modfile"
)

const (
	licenseListPath   = "implementations/tooling/release/blue-oak-v16.json"
	licenseGrantsPath = "implementations/tooling/release/license-grants.json"
	// A list update needs a review of this digest and of each grant record.
	licenseListSHA256 = "297781e229eb912a48ace40e4643cda6b3f683ac0e3124fa998d35891e63f1c4"
	licenseListID     = "16"

	licensePolicyCode     = "license-policy-invalid"
	licenseMissingCode    = "license-grant-missing"
	licenseProhibitedCode = "license-grant-prohibited"
	licenseUnresolvedCode = "license-term-unresolved"
	licenseNoticeCode     = "license-notice-missing"
	licenseStaleCode      = "license-record-stale"

	standardLibrary = "std"
)

// copyleftTerms finds the names of licences that the pinned list does not contain.
// It finds text, not obligations. A reviewer must resolve each match.
var copyleftTerms = regexp.MustCompile(`GNU[\s*/#;]+(?:Lesser|Library|Affero|General)\b|\b[AL]?GPL(?:[- ]?v?[123]\b|\b)|\bMPL[- ]?v?[12]\b|Mozilla Public License|Eclipse Public License|\bEPL-[12]|\bCDDL\b|Common Development and Distribution License|\bEUPL\b|\bBUSL-|\bSSPL\b`)
var noticeStem = regexp.MustCompile(`(?i)^(?:un)?(?:licen[sc]e|copying|notice|copyright|patents|authors)(?:[.-].*)?$`)

// licenseComponent records part of a module that has its own origin or terms.
// Notice names a section of the module notices when the part has no notice file.
type licenseComponent struct {
	Path     string `json:"path"`
	License  string `json:"license"`
	Selected string `json:"selected,omitempty"`
	Origin   string `json:"origin"`
	Notice   string `json:"notice,omitempty"`
}

// noGrant shows that a finding is a mention or a test input and not a separate grant.
const noGrant = "NONE"

// licenseFinding resolves a match in a file that no supported build compiles.
// License is the grant of the file. A prohibited grant has no exception, because consumers get the complete module.
type licenseFinding struct {
	Path    string `json:"path"`
	License string `json:"license"`
	Reason  string `json:"reason"`
}

// licenseRecord applies only to the module bytes that its sum identifies.
type licenseRecord struct {
	Path       string             `json:"path"`
	Version    string             `json:"version"`
	Sum        string             `json:"sum"`
	License    string             `json:"license"`
	Selected   string             `json:"selected,omitempty"`
	Isolation  string             `json:"isolation,omitempty"`
	Components []licenseComponent `json:"components,omitempty"`
	Findings   []licenseFinding   `json:"findings,omitempty"`
}
type licenseMaterial struct {
	Kind    string   `json:"kind"`
	Paths   []string `json:"paths"`
	License string   `json:"license"`
	Origin  string   `json:"origin"`
}
type licenseTool struct {
	Name      string `json:"name"`
	License   string `json:"license"`
	Use       string `json:"use"`
	Isolation string `json:"isolation,omitempty"`
}
type licenseGrants struct {
	Schema    string            `json:"schema_version"`
	Modules   []licenseRecord   `json:"modules"`
	Materials []licenseMaterial `json:"materials"`
	Tools     []licenseTool     `json:"tools"`
}
type licensePolicy struct {
	allowed []string
	grants  licenseGrants
	records map[string]licenseRecord
}

type licensedModule struct {
	Path    string `json:"Path"`
	Version string `json:"Version"`
	Sum     string `json:"Sum"`
	Dir     string `json:"Dir"`
}

type noticeIdentity struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	text   []byte
}

// licenseResult is the decision and the evidence for one module.
type licenseResult struct {
	licenseRecord

	// Distributed covers the complete module. Compiled covers only the parts that a supported build selects.
	Distributed string           `json:"distributed_license"`
	Compiled    string           `json:"compiled_license"`
	Notices     []noticeIdentity `json:"notices"`
}

// licenseReport is the evidence that the build inventory keeps for the exact source and archives.
type licenseReport struct {
	List      map[string]string `json:"list"`
	Module    map[string]string `json:"module"`
	Modules   []licenseResult   `json:"modules"`
	Materials []licenseMaterial `json:"materials"`
	Tools     []licenseTool     `json:"tools"`
	Result    string            `json:"result"`
}

func refuseLicense(code, name string) error { return &releaseError{Code: code, Subject: name} }

func loadLicensePolicy(root *os.Root) (licensePolicy, error) {
	policy := licensePolicy{records: map[string]licenseRecord{}}
	data, err := readDocument(root, licenseListPath, licensePolicyCode, licensePolicyCode)
	if err != nil {
		return policy, err
	}
	var list struct {
		Version string `json:"version"`
		Ratings []struct {
			Licenses []struct {
				ID string `json:"id"`
			} `json:"licenses"`
		} `json:"ratings"`
	}
	if digestBytes(data) != licenseListSHA256 || json.Unmarshal(data, &list) != nil || list.Version != licenseListID {
		return policy, refuseLicense(licensePolicyCode, licenseListPath)
	}
	for _, rating := range list.Ratings {
		for _, license := range rating.Licenses {
			policy.allowed = append(policy.allowed, license.ID)
		}
	}
	data, err = readDocument(root, licenseGrantsPath, licensePolicyCode, licensePolicyCode)
	if err != nil {
		return policy, err
	}
	if decodeDocument(data, &policy.grants) != nil || policy.grants.Schema != "raes-license-grants/v1" {
		return policy, refuseLicense(licensePolicyCode, licenseGrantsPath)
	}
	for _, record := range policy.grants.Modules {
		key := record.Path + "@" + record.Version
		if _, duplicate := policy.records[key]; duplicate || record.Path == "" || record.Version == "" || record.Sum == "" {
			return policy, refuseLicense(licensePolicyCode, key)
		}
		policy.records[key] = record
	}
	return policy, nil
}

// permits accepts only complete expressions of listed identifiers.
// A choice between licences needs an explicit selection.
func (policy licensePolicy) permits(expression, selected string) bool {
	if strings.ContainsAny(expression+selected, "+:") || strings.Contains(expression, "LicenseRef") {
		return false
	}
	if valid, _ := spdxexp.ValidateLicenses([]string{expression}); !valid {
		return false
	}
	choice := slices.Contains(strings.Fields(strings.ToUpper(expression)), "OR")
	if choice != (selected != "") {
		return false
	}
	if choice {
		terms, err := spdxexp.ExtractLicenses(selected)
		if err != nil || slices.Contains(strings.Fields(strings.ToUpper(selected)), "OR") {
			return false
		}
		if offered, offerErr := spdxexp.Satisfies(expression, terms); offerErr != nil || !offered {
			return false
		}
		expression = selected
	}
	permitted, err := spdxexp.Satisfies(expression, policy.allowed)
	return err == nil && permitted
}

// inspect compares one module with its record. Compiled contains the files of each supported build.
func (policy licensePolicy) inspect(module licensedModule, compiled map[string]bool, notices []byte, tool bool) (licenseResult, error) {
	name := module.Path + "@" + module.Version
	record, ok := policy.records[name]
	if !ok || record.Sum != module.Sum {
		return licenseResult{}, refuseLicense(licenseMissingCode, name)
	}
	if record.Isolation != "" && !tool {
		return licenseResult{}, refuseLicense(licenseProhibitedCode, name)
	}
	if !policy.permits(record.License, record.Selected) && record.Isolation == "" {
		return licenseResult{}, refuseLicense(licenseProhibitedCode, name)
	}
	contents, err := scanLicenses(module.Dir, module.Path == standardLibrary)
	if err != nil {
		return licenseResult{}, err
	}
	if checkErr := policy.resolveFindings(record, contents.findings, module.Dir, compiled, name); checkErr != nil {
		return licenseResult{}, checkErr
	}
	if checkErr := policy.checkComponents(record, contents.notices, notices, name); checkErr != nil {
		return licenseResult{}, checkErr
	}
	result := licenseResult{licenseRecord: record, Distributed: distributedLicense(record), Compiled: combineLicenses(record, compiledComponents(record, module.Dir, compiled))}
	for _, file := range contents.notices {
		result.Notices = append(result.Notices, noticeIdentity{Path: file, SHA256: digestBytes(contents.texts[file]), text: contents.texts[file]})
	}
	return result, nil
}

func (policy licensePolicy) resolveFindings(record licenseRecord, found []string, directory string, compiled map[string]bool, name string) error {
	reviewed := map[string]bool{}
	for _, finding := range record.Findings {
		if finding.Reason == "" || reviewed[finding.Path] {
			return refuseLicense(licensePolicyCode, name)
		}
		if finding.License != noGrant && !policy.permits(finding.License, "") && record.Isolation == "" {
			return refuseLicense(licenseProhibitedCode, name+"/"+finding.Path)
		}
		reviewed[finding.Path] = true
	}
	for _, file := range found {
		// A copyleft term in compiled source has no exception.
		if record.Isolation == "" && (!reviewed[file] || compiled[filepath.Join(directory, file)]) {
			return refuseLicense(licenseUnresolvedCode, name+"/"+file)
		}
		delete(reviewed, file)
	}
	if len(reviewed) != 0 {
		return refuseLicense(licenseStaleCode, name)
	}
	return nil
}

func (policy licensePolicy) checkComponents(record licenseRecord, files []string, notices []byte, name string) error {
	covered := map[string]bool{}
	for _, component := range record.Components {
		if component.Origin == "" || !fs.ValidPath(component.Path) {
			return refuseLicense(licensePolicyCode, name)
		}
		if !policy.permits(component.License, component.Selected) && record.Isolation == "" {
			return refuseLicense(licenseProhibitedCode, name+"/"+component.Path)
		}
		if !component.hasNotice(files, notices, covered) {
			return refuseLicense(licenseNoticeCode, name+"/"+component.Path)
		}
	}
	for _, file := range files {
		// Root notices apply to the module grant. A nested notice needs a component record.
		if strings.Contains(file, "/") && !covered[file] && record.Isolation == "" {
			return refuseLicense(licenseMissingCode, name+"/"+file)
		}
	}
	return nil
}

// hasNotice finds a supplied section or the notice files in the component, and marks those files as covered.
func (component licenseComponent) hasNotice(files []string, notices []byte, covered map[string]bool) bool {
	if component.Notice != "" {
		return hasNoticeSection(notices, component.Notice)
	}
	found := false
	for _, file := range files {
		if strings.HasPrefix(file, component.Path+"/") {
			covered[file], found = true, true
		}
	}
	return found
}

func hasNoticeSection(notices []byte, title string) bool {
	return bytes.Contains(notices, []byte("\n## "+title+"\n"))
}

func compiledComponents(record licenseRecord, directory string, compiled map[string]bool) []licenseComponent {
	return slices.DeleteFunc(slices.Clone(record.Components), func(component licenseComponent) bool {
		name := filepath.Join(directory, component.Path)
		for file := range compiled {
			if file == name || strings.HasPrefix(file, name+"/") {
				return false
			}
		}
		return true
	})
}

func distributedLicense(record licenseRecord) string {
	components := slices.Clone(record.Components)
	for _, finding := range record.Findings {
		if finding.License != noGrant {
			components = append(components, licenseComponent{Path: finding.Path, License: finding.License})
		}
	}
	return combineLicenses(record, components)
}

func combineLicenses(record licenseRecord, components []licenseComponent) string {
	terms := []string{cmp.Or(record.Selected, record.License)}
	for _, component := range components {
		terms = append(terms, cmp.Or(component.Selected, component.License))
	}
	unique := []string{}
	for _, term := range terms {
		for part := range strings.SplitSeq(term, " AND ") {
			if !slices.Contains(unique, part) {
				unique = append(unique, part)
			}
		}
	}
	return strings.Join(unique, " AND ")
}

type licenseContents struct {
	findings, notices []string
	texts             map[string][]byte
}

// scanLicenses reads each file of a distributed module, not only the compiled files.
func scanLicenses(directory string, standard bool) (licenseContents, error) {
	contents := licenseContents{texts: map[string][]byte{}}
	root, err := openDirectory(directory)
	if err != nil {
		return contents, refuseLicense(licenseUnavailableCode, directory)
	}
	defer func() { _ = root.Close() }()
	err = fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		// The Go commands are tools. The source of the library is in the other directories.
		if standard && entry.IsDir() && name == "cmd" {
			return fs.SkipDir
		}
		if entry.IsDir() {
			return nil
		}
		return contents.add(root, name, entry)
	})
	if err != nil {
		return contents, refuseLicense(licenseUnavailableCode, directory)
	}
	return contents, nil
}

func (contents *licenseContents) add(root *os.Root, name string, entry fs.DirEntry) error {
	info, err := entry.Info()
	if err != nil || !info.Mode().IsRegular() || info.Size() > artifactLimit {
		return refuse(licenseUnavailableCode)
	}
	data, err := root.ReadFile(name)
	if err != nil {
		return err
	}
	if noticeFile(name) {
		contents.notices = append(contents.notices, name)
		contents.texts[name] = data
	}
	if nativeCode(name) || hasCopyleftTerm(data) {
		contents.findings = append(contents.findings, name)
	}
	return nil
}

func noticeFile(name string) bool {
	base := path.Base(name)
	if strings.HasPrefix(name, ".") || slices.Contains([]string{".go", ".json", ".yml", ".yaml"}, path.Ext(base)) {
		return false
	}
	return noticeStem.MatchString(base)
}

func nativeCode(name string) bool {
	return slices.Contains([]string{".a", ".so", ".syso", ".o", ".dll", ".dylib", ".lib", ".exe", ".wasm", ".jar", ".class"}, strings.ToLower(path.Ext(name)))
}

// hasCopyleftTerm searches for fixed words first, because the modules are large.
func hasCopyleftTerm(data []byte) bool {
	const before, after = 2, 64
	for _, word := range [][]byte{
		[]byte("GNU"), []byte("GPL"), []byte("MPL"), []byte("EPL-"), []byte("CDDL"), []byte("EUPL"), []byte("BUSL-"), []byte("SSPL"),
		[]byte("Mozilla Public"), []byte("Eclipse Public"), []byte("Common Development"),
	} {
		for start := 0; ; {
			next := bytes.Index(data[start:], word)
			if next < 0 {
				break
			}
			next += start
			if copyleftTerms.Match(data[max(0, next-before):min(len(data), next+after)]) {
				return true
			}
			start = next + len(word)
		}
	}
	return false
}

// lockedLicenseModules downloads each module in a lock and returns the checked cache directories.
func lockedLicenseModules(ctx context.Context, source sdlSource, moduleRoot string, modData []byte) ([]licensedModule, error) {
	mod, err := modfile.Parse(goModFilename, modData, nil)
	if err != nil || len(mod.Replace) > 0 {
		return nil, refuseLicense(licensePolicyCode, moduleRoot)
	}
	args := []string{"mod", "download", "-json"}
	for _, entry := range mod.Require {
		args = append(args, entry.Mod.Path)
	}
	modules := []licensedModule{}
	if len(mod.Require) == 0 {
		return modules, nil
	}
	data, err := source.goCommand(ctx, moduleRoot, args...)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	for range mod.Require {
		var module licensedModule
		if decoder.Decode(&module) != nil || !moduleSum(module.Sum) || !filepath.IsAbs(module.Dir) {
			return nil, refuseLicense(licenseUnavailableCode, module.Path)
		}
		modules = append(modules, module)
	}
	return modules, nil
}

// compiledFiles lists the package files for the released platform and the other supported source builds.
func compiledFiles(ctx context.Context, source sdlSource, moduleRoot string) (map[string]bool, error) {
	const files = `{{$d := .Dir}}{{range .GoFiles}}{{$d}}/{{.}}{{"\n"}}{{end}}{{range .CgoFiles}}{{$d}}/{{.}}{{"\n"}}{{end}}{{range .SFiles}}{{$d}}/{{.}}{{"\n"}}{{end}}{{range .HFiles}}{{$d}}/{{.}}{{"\n"}}{{end}}{{range .SysoFiles}}{{$d}}/{{.}}{{"\n"}}{{end}}{{range .EmbedFiles}}{{$d}}/{{.}}{{"\n"}}{{end}}`
	compiled := map[string]bool{}
	for _, platform := range []target{{releaseOS, publicationArch}, {releaseOS, "arm64"}, {"darwin", "arm64"}, {"windows", publicationArch}} {
		data, err := source.goCommandFor(ctx, moduleRoot, platform, "list", noVCSStamp, "-deps", "-f", files, "./...")
		if err != nil {
			return nil, err
		}
		for name := range strings.SplitSeq(string(data), "\n") {
			compiled[name] = true
		}
	}
	delete(compiled, "")
	return compiled, nil
}

// inspectModules checks one module lock and the Go standard library.
func (policy licensePolicy) inspectModules(ctx context.Context, source sdlSource, repo, moduleRoot string, modData, notices []byte, tool bool) ([]licenseResult, error) {
	modules, err := lockedLicenseModules(ctx, source, moduleRoot, modData)
	if err != nil {
		return nil, err
	}
	toolchain, err := toolchainInput(repo)
	if err != nil {
		return nil, err
	}
	goRoot, err := source.goCommand(ctx, moduleRoot, "env", "GOROOT")
	if err != nil {
		return nil, err
	}
	modules = append(modules, licensedModule{Path: standardLibrary, Version: toolchain.Version, Sum: toolchain.SHA256, Dir: filepath.Join(strings.TrimSpace(string(goRoot)), "src")})
	compiled, err := compiledFiles(ctx, source, moduleRoot)
	if err != nil {
		return nil, err
	}
	results := []licenseResult{}
	for _, module := range modules {
		result, checkErr := policy.inspect(module, compiled, notices, tool)
		if checkErr != nil {
			return nil, checkErr
		}
		results = append(results, result)
	}
	if tool {
		return results, nil
	}
	return results, checkOwnSource(moduleRoot)
}

// checkOwnSource refuses copyleft terms, native code and nested terms in the module itself.
func checkOwnSource(moduleRoot string) error {
	contents, err := scanLicenses(moduleRoot, false)
	if err != nil {
		return err
	}
	for _, name := range contents.findings {
		return refuseLicense(licenseUnresolvedCode, name)
	}
	for _, name := range contents.notices {
		if strings.Contains(name, "/") {
			return refuseLicense(licenseMissingCode, name)
		}
	}
	return nil
}

// reviewLicenses applies the trusted policy to the extracted candidate source.
func reviewLicenses(ctx context.Context, opts options, profile releaseProfile, moduleRoot string, modData []byte) (licenseReport, error) {
	trusted, err := openDirectory(opts.repo)
	if err != nil {
		return licenseReport{}, err
	}
	defer func() { _ = trusted.Close() }()
	policy, err := loadLicensePolicy(trusted)
	if err != nil {
		return licenseReport{}, err
	}
	root, err := openDirectory(moduleRoot)
	if err != nil {
		return licenseReport{}, err
	}
	defer func() { _ = root.Close() }()
	notices, err := readRegularBytes(root, noticesFilename, evidenceLimit)
	if err != nil {
		return licenseReport{}, refuseLicense(licenseNoticeCode, profile.ModuleDir)
	}
	modules, err := policy.inspectModules(ctx, opts.sdlSource, opts.repo, moduleRoot, modData, notices, false)
	if err != nil {
		return licenseReport{}, err
	}
	return licenseReport{
		List:      map[string]string{versionKey: licenseListID, "sha256": licenseListSHA256},
		Module:    map[string]string{nameKey: profile.ModulePath, "license": projectLicense},
		Modules:   modules,
		Materials: policy.grants.Materials,
		Tools:     policy.grants.Tools,
		Result:    passedStatus,
	}, nil
}

func (report licenseReport) expressions(role string) map[string]string {
	licenses := map[string]string{}
	for _, result := range report.Modules {
		licenses[result.Path] = result.Compiled
		if role == sourceRole {
			licenses[result.Path] = result.Distributed
		}
	}
	return licenses
}

func sortedKeys[V any](values map[string]V) []string { return slices.Sorted(maps.Keys(values)) }
