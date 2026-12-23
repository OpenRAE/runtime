package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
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
	return strings.HasPrefix(upper, "LICENSE") || strings.HasPrefix(upper, "COPYING") || strings.HasPrefix(upper, "NOTICE") || upper == "COPYRIGHT" || upper == "AUTHORS" || upper == "PATENTS"
}

// moduleNotices returns the root notices and the nested notices that the licence check found.
func moduleNotices(directory, label string, nested ...string) ([]byte, error) {
	root, err := openDirectory(directory)
	if err != nil {
		return nil, refuse(licenseUnavailableCode)
	}
	defer func() { _ = root.Close() }()
	file, err := root.Open(".")
	if err != nil {
		return nil, refuse(licenseUnavailableCode)
	}
	defer func() { _ = file.Close() }()
	entries, err := file.ReadDir(16385)
	if err != nil && !errors.Is(err, io.EOF) || len(entries) > 16384 {
		return nil, refuse(licenseUnavailableCode)
	}
	names, err := noticeFiles(entries)
	if err != nil {
		return nil, err
	}
	names = append(names, nested...)
	slices.Sort(names)
	names = slices.Compact(names)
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

func compiledNotices(ctx context.Context, moduleRoot string, info *debug.BuildInfo, original []byte, licenses []licenseResult) ([]byte, error) {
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
	standard, err := moduleNotices(locations.GoRoot, "Go standard library "+info.GoVersion)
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
		document, err := moduleNotices(filepath.Join(locations.ModuleCache, modulePath+"@"+version), dependency.Path+"@"+dependency.Version, noticeNames(licenses, dependency.Path)...)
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

func noticeFiles(entries []os.DirEntry) ([]string, error) {
	names := []string{}
	hasLicense := false
	for _, entry := range entries {
		if noticeName(entry.Name()) {
			names = append(names, entry.Name())
			upper := strings.ToUpper(entry.Name())
			hasLicense = hasLicense || strings.HasPrefix(upper, "LICENSE") || strings.HasPrefix(upper, "COPYING")
		}
	}
	if !hasLicense {
		return nil, refuse("release-license-missing")
	}
	slices.Sort(names)
	return names, nil
}

func noticeNames(licenses []licenseResult, module string) []string {
	names := []string{}
	for _, result := range licenses {
		if result.Path == module {
			for _, notice := range result.Notices {
				names = append(names, notice.Path)
			}
		}
	}
	return names
}

// checkDeliveredNotices reads the extracted archive. It does not use the bytes that packaging made.
func checkDeliveredNotices(installed string, profile releaseProfile, info *debug.BuildInfo, licenses []licenseResult) error {
	root, err := openDirectory(installed)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	want := map[string]bool{profile.Binary: true, licenseName: true, noticesFilename: true}
	if err = exactDirectory(root, want, archiveInvalidCode); err != nil {
		return err
	}
	delivered, err := readRegularBytes(root, noticesFilename, evidenceLimit)
	if err != nil {
		return err
	}
	for _, dependency := range info.Deps {
		index := slices.IndexFunc(licenses, func(result licenseResult) bool { return result.Path == dependency.Path })
		if index < 0 {
			return refuseLicense(licenseMissingCode, dependency.Path)
		}
		if err = licenses[index].checkDelivered(delivered); err != nil {
			return err
		}
	}
	return nil
}

func (result licenseResult) checkDelivered(delivered []byte) error {
	for _, notice := range result.Notices {
		if notice.text == nil || !bytes.Contains(delivered, notice.text) {
			return refuseLicense(licenseNoticeCode, result.Path+"/"+notice.Path)
		}
	}
	for _, component := range result.Components {
		if component.Notice != "" && !hasNoticeSection(delivered, component.Notice) {
			return refuseLicense(licenseNoticeCode, result.Path+"/"+component.Path)
		}
	}
	return nil
}
