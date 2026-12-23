package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	licensesOperation   = licensesKey
	toolingModuleDir    = "implementations/tooling/go"
	workflowDirectory   = ".github/workflows"
	licenseMaterialCode = "license-material-unresolved"
	licenseToolCode     = "license-tool-unresolved"
)

var toolReference = regexp.MustCompile(`(?m)^\s*(?:- )?uses:\s*([\w.-]+/[\w.-]+)|^\s*image:\s*([^@\s]+)|https://(github\.com/[\w.-]+/[\w.-]+)/releases/download/`)
var packageInstall = regexp.MustCompile(`(?m)apt-get install ([^\n&|;]+)`)

// runLicenses checks the current checkout. Build and check repeat the product part from Git objects.
func runLicenses(ctx context.Context, args []string, stdout, stderr io.Writer, source sdlSource) int {
	flags := flag.NewFlagSet(licensesOperation, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	repo := flags.String("repo-root", ".", "repository checkout")
	if flags.Parse(args) != nil || flags.NArg() != 0 {
		_, _ = fmt.Fprintln(stderr, "usage: releaseevidence licenses [--repo-root DIRECTORY]")
		return 2
	}
	if err := checkRepositoryLicenses(ctx, *repo, source); err != nil {
		return identityFailure(stderr, err)
	}
	_, _ = fmt.Fprintln(stdout, "licenses passed")
	return 0
}

func checkRepositoryLicenses(ctx context.Context, repo string, source sdlSource) error {
	root, err := openDirectory(repo)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	policy, err := loadLicensePolicy(root)
	if err != nil {
		return err
	}
	profile, err := loadProfile(root)
	if err != nil {
		return err
	}
	if err = policy.checkMaterials(ctx, repo); err != nil {
		return err
	}
	if err = policy.checkTools(root); err != nil {
		return err
	}
	return policy.checkModuleLocks(ctx, root, repo, profile.ModuleDir, source)
}

// checkModuleLocks requires each record to apply to the product lock or the tooling lock.
func (policy licensePolicy) checkModuleLocks(ctx context.Context, root *os.Root, repo, moduleDir string, source sdlSource) error {
	used := map[string]bool{}
	for _, directory := range []string{moduleDir, toolingModuleDir} {
		results, err := policy.checkModuleDirectory(ctx, root, repo, moduleDir, directory, source)
		if err != nil {
			return err
		}
		for _, result := range results {
			name := result.Path + "@" + result.Version
			// A copyleft tool must not share a module version with the product.
			if result.Isolation != "" && used[name] {
				return refuseLicense(licenseProhibitedCode, name)
			}
			used[name] = true
		}
	}
	for _, name := range sortedKeys(policy.records) {
		if !used[name] {
			return refuseLicense(licenseStaleCode, name)
		}
	}
	return nil
}

func (policy licensePolicy) checkModuleDirectory(ctx context.Context, root *os.Root, repo, moduleDir, directory string, source sdlSource) ([]licenseResult, error) {
	modData, err := readRegularBytes(root, directory+"/"+goModFilename, evidenceLimit)
	if err != nil {
		return nil, err
	}
	// Both locks can contain the same module. The product notices supply its missing terms.
	notices, err := readRegularBytes(root, moduleDir+"/"+noticesFilename, evidenceLimit)
	if err != nil {
		return nil, refuseLicense(licenseNoticeCode, moduleDir)
	}
	moduleRoot, err := filepath.Abs(filepath.Join(repo, directory))
	if err != nil {
		return nil, refuse(pathUnsafeCode)
	}
	return policy.inspectModules(ctx, source, repo, moduleRoot, modData, notices, directory != moduleDir)
}

// checkMaterials assigns each tracked file to its most specific record.
func (policy licensePolicy) checkMaterials(ctx context.Context, repo string) error {
	data, err := execute(ctx, "git", repo, []string{"ls-files", "-z"}, releaseEnvironment(false), evidenceLimit)
	if err != nil {
		return refuse(sourceUnavailableCode)
	}
	used, err := policy.materialPaths()
	if err != nil {
		return err
	}
	for file := range strings.SplitSeq(strings.TrimSuffix(string(data), "\x00"), "\x00") {
		owner := materialOwner(file, used)
		if owner == "" {
			return refuseLicense(licenseMaterialCode, file)
		}
		used[owner] = true
	}
	for _, name := range sortedKeys(used) {
		if !used[name] {
			return refuseLicense(licenseStaleCode, name)
		}
	}
	return nil
}

func (policy licensePolicy) materialPaths() (map[string]bool, error) {
	paths := map[string]bool{}
	for _, material := range policy.grants.Materials {
		if material.Kind == "" || material.Origin == "" || !policy.permits(material.License, "") {
			return nil, refuseLicense(licenseMaterialCode, material.Kind)
		}
		for _, name := range material.Paths {
			if _, duplicate := paths[name]; duplicate || !fs.ValidPath(name) || name == "." {
				return nil, refuseLicense(licenseMaterialCode, name)
			}
			paths[name] = false
		}
	}
	return paths, nil
}

func materialOwner(file string, paths map[string]bool) string {
	owner := ""
	for name := range paths {
		if (file == name || strings.HasPrefix(file, name+"/")) && len(name) > len(owner) {
			owner = name
		}
	}
	return owner
}

// checkTools requires a record for each action, image, download and package that CI selects.
func (policy licensePolicy) checkTools(root *os.Root) error {
	records := map[string]bool{}
	for _, tool := range policy.grants.Tools {
		if records[tool.Name] || tool.Name == "" || tool.License == "" || tool.Use == "" || !policy.permits(tool.License, "") && tool.Isolation == "" {
			return refuseLicense(licenseToolCode, tool.Name)
		}
		records[tool.Name] = true
	}
	names, err := selectedTools(root)
	if err != nil {
		return err
	}
	for _, name := range names {
		if !records[name] {
			return refuseLicense(licenseToolCode, name)
		}
	}
	return nil
}

func selectedTools(root *os.Root) ([]string, error) {
	entries, err := fs.ReadDir(root.FS(), workflowDirectory)
	if err != nil {
		return nil, refuseLicense(licenseToolCode, workflowDirectory)
	}
	names := map[string]bool{}
	for _, entry := range entries {
		data, readErr := readRegularBytes(root, workflowDirectory+"/"+entry.Name(), evidenceLimit)
		if readErr != nil {
			return nil, readErr
		}
		workflowTools(data, names)
	}
	data, err := readRegularBytes(root, "implementations/tooling/release/toolchain-lock.json", evidenceLimit)
	if err != nil {
		return nil, err
	}
	var lock struct {
		Modules map[string]struct {
			Path string `json:"path"`
		} `json:"modules"`
	}
	if json.Unmarshal(data, &lock) != nil {
		return nil, refuse(toolchainUnavailableCode)
	}
	for _, module := range lock.Modules {
		names[module.Path] = true
	}
	return sortedKeys(names), nil
}

func workflowTools(data []byte, names map[string]bool) {
	for _, match := range toolReference.FindAllSubmatch(data, -1) {
		name := string(bytes.Join(match[1:], nil))
		// A reference that starts with a dot is a workflow in this repository.
		if !strings.HasPrefix(name, ".") {
			names[name] = true
		}
	}
	for _, match := range packageInstall.FindAllSubmatch(data, -1) {
		for word := range strings.FieldsSeq(string(match[1])) {
			if !strings.HasPrefix(word, "-") {
				names[word] = true
			}
		}
	}
}
