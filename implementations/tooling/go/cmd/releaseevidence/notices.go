package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/mod/module"
)

func noticeName(name string) bool {
	upper := strings.ToUpper(name)
	return !strings.HasSuffix(name, ".go") && (strings.HasPrefix(upper, "LICENSE") || strings.HasPrefix(upper, "COPYING") || strings.HasPrefix(upper, "NOTICE") || upper == "COPYRIGHT" || upper == "AUTHORS" || upper == "PATENTS")
}

// moduleNotices collects the notices of a module. Copied code can have its notices in a nested folder.
func moduleNotices(directory, label string, nested bool) ([]byte, error) {
	root, err := openDirectory(directory)
	if err != nil {
		return nil, refuse(licenseUnavailableCode)
	}
	defer func() { _ = root.Close() }()
	names, err := noticeFiles(root, nested)
	if err != nil {
		return nil, err
	}
	var output bytes.Buffer
	_, _ = output.WriteString("\n\n## " + label + "\n")
	for _, name := range names {
		data, err := readRegularBytes(root, name, evidenceLimit)
		if err != nil || !utf8.Valid(data) {
			return nil, refuse(licenseUnavailableCode)
		}
		if output.Len()+len(data)+len(name)+16 > evidenceLimit {
			return nil, refuse(licenseUnavailableCode)
		}
		_, _ = output.WriteString("\n### " + name + "\n\n")
		_, _ = output.Write(data)
		_ = output.WriteByte('\n')
	}
	return output.Bytes(), nil
}

func compiledNotices(ctx context.Context, moduleRoot string, info *debug.BuildInfo, original []byte) ([]byte, error) {
	data, err := goCommand(ctx, moduleRoot, "env", "-json", "GOROOT", "GOMODCACHE")
	if err != nil {
		return nil, err
	}
	var locations struct {
		GoRoot      string `json:"GOROOT"`
		ModuleCache string `json:"GOMODCACHE"`
	}
	if json.Unmarshal(data, &locations) != nil || !filepath.IsAbs(locations.GoRoot) || !filepath.IsAbs(locations.ModuleCache) {
		return nil, refuse(licenseUnavailableCode)
	}
	standard, err := moduleNotices(locations.GoRoot, "Go standard library "+info.GoVersion, false)
	if err != nil {
		return nil, err
	}
	output := append(append([]byte{}, original...), standard...)
	modules := slices.Clone(info.Deps)
	slices.SortFunc(modules, func(a, b *debug.Module) int { return strings.Compare(a.Path, b.Path) })
	for _, dependency := range modules {
		modulePath, err := module.EscapePath(dependency.Path)
		if err != nil {
			return nil, refuse(licenseUnavailableCode)
		}
		version, err := module.EscapeVersion(dependency.Version)
		if err != nil {
			return nil, refuse(licenseUnavailableCode)
		}
		document, err := moduleNotices(filepath.Join(locations.ModuleCache, modulePath+"@"+version), dependency.Path+"@"+dependency.Version, true)
		if err != nil {
			return nil, err
		}
		if len(output)+len(document) > evidenceLimit {
			return nil, refuse(licenseUnavailableCode)
		}
		output = append(output, document...)
	}
	return output, nil
}

func noticeFiles(root *os.Root, nested bool) ([]string, error) {
	names := []string{}
	hasLicense := false
	err := fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if name != "." && !nested {
				return fs.SkipDir
			}
			return nil
		}
		if noticeName(entry.Name()) {
			names = append(names, name)
			upper := strings.ToUpper(name)
			// Only a file in the top folder licenses the module itself.
			hasLicense = hasLicense || !strings.Contains(name, "/") && (strings.HasPrefix(upper, "LICENSE") || strings.HasPrefix(upper, "COPYING"))
		}
		return nil
	})
	if err != nil {
		return nil, refuse(licenseUnavailableCode)
	}
	if !hasLicense {
		return nil, refuse("release-license-missing")
	}
	return names, nil
}
