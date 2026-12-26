package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"path/filepath"
	"runtime/debug"
	"strings"

	"golang.org/x/mod/modfile"
)

func buildSettings(info *debug.BuildInfo, role string) error {
	settings := map[string]string{}
	for _, setting := range info.Settings {
		settings[setting.Key] = setting.Value
	}
	if settings["CGO_ENABLED"] != "0" || settings["GOOS"]+"-"+settings["GOARCH"] != role || !strings.HasPrefix(info.GoVersion, "go1.") {
		return refuse("release-build-settings-invalid")
	}
	return nil
}

func checkLockedModules(info *debug.BuildInfo, modData, sumData []byte) error {
	mod, err := modfile.Parse(goModFilename, modData, nil)
	if err != nil || mod.Module == nil || mod.Module.Mod.Path != info.Main.Path || len(mod.Replace) > 0 {
		return refuse("runtime-dependency-unlocked")
	}
	versions := map[string]string{}
	for _, entry := range mod.Require {
		versions[entry.Mod.Path] = entry.Mod.Version
	}
	sums := map[string]string{}
	for line := range strings.SplitSeq(string(sumData), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 3 {
			sums[fields[0]+" "+fields[1]] = fields[2]
		}
	}
	seen := map[string]bool{}
	for _, dependency := range info.Deps {
		if dependency.Replace != nil || seen[dependency.Path] || dependency.Version == "" || versions[dependency.Path] != dependency.Version {
			return refuse("runtime-dependency-unlocked")
		}
		seen[dependency.Path] = true
		if !moduleSum(dependency.Sum) || sums[dependency.Path+" "+dependency.Version] != dependency.Sum {
			return refuse("runtime-dependency-version-mismatch")
		}
	}
	return nil
}

func moduleSum(value string) bool {
	raw, ok := strings.CutPrefix(value, "h1:")
	if !ok {
		return false
	}
	data, err := base64.StdEncoding.DecodeString(raw)
	return err == nil && len(data) == 32
}

// scanSBOM runs Syft. The independent check compares bytes, thus it omits the random and time values.
func scanSBOM(ctx context.Context, repo, scheme, target string, record subject) ([]byte, error) {
	config, err := filepath.Abs(filepath.Join(repo, "implementations/tooling/release/syft.yaml"))
	if err != nil {
		return nil, refuse(pathUnsafeCode)
	}
	// Syft makes identifiers from the target path, thus the path must be relative.
	directory, name := filepath.Split(target)
	cache, err := goCommand(ctx, directory, "env", "GOMODCACHE")
	if err != nil {
		return nil, err
	}
	args := []string{"scan", scheme + ":" + name, "--config", config, "--quiet", "--output", "cyclonedx-json", "--source-name", record.File.Filename, "--source-version", "sha256:" + record.File.SHA256}
	data, err := execute(ctx, "syft", directory, args, append(releaseEnvironment(false), "SYFT_GOLANG_LOCAL_MOD_CACHE_DIR="+strings.TrimSpace(string(cache))), evidenceLimit)
	if err != nil {
		return nil, err
	}
	var document map[string]any
	if json.Unmarshal(data, &document) != nil {
		return nil, refuse("release-sbom-invalid")
	}
	metadata, ok := document["metadata"].(map[string]any)
	if !ok {
		return nil, refuse("release-sbom-invalid")
	}
	delete(document, "serialNumber")
	delete(metadata, "timestamp")
	return json.MarshalIndent(document, "", "  ")
}
