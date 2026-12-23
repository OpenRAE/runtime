package main

import (
	"context"
	_ "embed"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
	"golang.org/x/mod/sumdb/dirhash"
	modzip "golang.org/x/mod/zip"
)

const consumerFailedCode = "release-consumer-failed"

//go:embed consumer/main.go.txt
var consumerSource []byte

// checkConsumer builds another Go project from the released source and runs it with the installed command.
// Both processes use the same ledger and have no network access.
func (build *artifactBuild) checkConsumer(ctx context.Context, installed string) error {
	proxy, sum, err := build.moduleProxy(ctx)
	if err != nil {
		return err
	}
	build.result.licenses.Module["sum"] = sum
	project := filepath.Join(build.workspace, "consumer")
	if err = build.writeConsumer(project, sum); err != nil {
		return err
	}
	binary := filepath.Join(build.workspace, "consumer-binary")
	if err = build.compileConsumer(ctx, project, proxy, binary); err != nil {
		return err
	}
	state := filepath.Join(build.workspace, "consumer-state")
	if os.Mkdir(state, 0o700) != nil {
		return refuse(outputUnavailableCode)
	}
	output, err := sandboxRunState(ctx, binary, state, sandboxState)
	if err != nil || string(output) != "snapshot read\n" {
		return refuse(consumerFailedCode)
	}
	output, err = sandboxRunState(ctx, installed, state, "runtime", "store", "check", sandboxState, "--target", "consumer", "--run-scope", "run:consumer")
	if err != nil || string(output) != "control-plane-store-check-succeeded\n" {
		return refuse(consumerFailedCode)
	}
	return nil
}

// moduleProxy makes the module ZIP that Go makes for a tag.
func (build *artifactBuild) moduleProxy(ctx context.Context) (directory, sum string, err error) {
	source, err := build.moduleSource(ctx)
	if err != nil {
		return "", "", err
	}
	version := module.Version{Path: build.profile.ModulePath, Version: "v" + build.version}
	escaped, err := module.EscapePath(version.Path)
	if err != nil {
		return "", "", refuse(consumerFailedCode)
	}
	directory = filepath.Join(build.workspace, "module-proxy")
	versions := filepath.Join(directory, escaped, "@v")
	if os.MkdirAll(versions, 0o700) != nil {
		return "", "", refuse(outputUnavailableCode)
	}
	output, err := openDirectory(versions)
	if err != nil {
		return "", "", err
	}
	defer func() { _ = output.Close() }()
	if err = writeModuleArchive(output, version, source); err != nil {
		return "", "", err
	}
	for name, data := range map[string][]byte{".mod": build.result.mod, ".info": []byte(`{"Version":"` + version.Version + `"}`)} {
		if err = writeNew(output, version.Version+name, data); err != nil {
			return "", "", err
		}
	}
	sum, err = checkModuleArchive(filepath.Join(versions, version.Version+".zip"), version)
	return directory, sum, err
}

// moduleSource adds the repository licence to the module directory, as Go does for a module in a subdirectory.
func (build *artifactBuild) moduleSource(ctx context.Context) (string, error) {
	source := filepath.Join(build.workspace, "module-source")
	if err := extractArchive(ctx, build.source, source); err != nil {
		return "", err
	}
	root, err := openDirectory(source)
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()
	license, err := readRegularBytes(root, licenseName, evidenceLimit)
	if err != nil {
		return "", err
	}
	directory := filepath.Join(source, build.profile.ModuleDir)
	moduleRoot, err := openDirectory(directory)
	if err != nil {
		return "", err
	}
	defer func() { _ = moduleRoot.Close() }()
	if _, statErr := moduleRoot.Lstat(licenseName); os.IsNotExist(statErr) {
		err = writeNew(moduleRoot, licenseName, license)
	}
	return directory, err
}

func writeModuleArchive(output *os.Root, version module.Version, source string) error {
	archive, err := output.OpenFile(version.Version+".zip", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return refuse(outputUnavailableCode)
	}
	createErr := modzip.CreateFromDir(archive, version, source)
	if archive.Close() != nil || createErr != nil {
		return refuse(consumerFailedCode)
	}
	return nil
}

// checkModuleArchive requires the licence and the notices inside the module that consumers download.
func checkModuleArchive(name string, version module.Version) (string, error) {
	checked, err := modzip.CheckZip(version, name)
	if err != nil {
		return "", refuse(consumerFailedCode)
	}
	found := map[string]bool{}
	for _, file := range checked.Valid {
		found[strings.TrimPrefix(file, version.String()+"/")] = true
	}
	if !found[licenseName] || !found[noticesFilename] {
		return "", refuseLicense(licenseNoticeCode, version.Path)
	}
	sum, err := dirhash.HashZip(name, dirhash.Hash1)
	if err != nil {
		return "", refuse(consumerFailedCode)
	}
	return sum, nil
}

func (build *artifactBuild) writeConsumer(project, sum string) error {
	lock, err := modfile.Parse(goModFilename, build.result.mod, nil)
	if err != nil {
		return refuse(consumerFailedCode)
	}
	modSum, err := dirhash.Hash1([]string{goModFilename}, func(string) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader(string(build.result.mod))), nil
	})
	if err != nil {
		return refuse(consumerFailedCode)
	}
	path, version := build.profile.ModulePath, "v"+build.version
	var definition strings.Builder
	definition.WriteString("module example.org/consumer\n\ngo " + build.result.toolchain + "\n\nrequire (\n\t" + path + " " + version + "\n")
	for _, entry := range lock.Require {
		definition.WriteString("\t" + entry.Mod.Path + " " + entry.Mod.Version + " // indirect\n")
	}
	definition.WriteString(")\n")
	sums := string(build.result.sum) + path + " " + version + " " + sum + "\n" + path + " " + version + "/go.mod " + modSum + "\n"
	root, err := createOutput(project)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	for name, data := range map[string][]byte{goModFilename: []byte(definition.String()), "go.sum": []byte(sums), "main.go": consumerSource} {
		if err = writeNew(root, name, data); err != nil {
			return err
		}
	}
	return nil
}

// compileConsumer uses a new module cache. Both module sources are local directories.
func (build *artifactBuild) compileConsumer(ctx context.Context, project, proxy, binary string) error {
	cache, err := goCommand(ctx, project, "env", "GOMODCACHE")
	if err != nil {
		return err
	}
	downloads := filepath.Join(strings.TrimSpace(string(cache)), "cache", "download")
	child, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	environment := append(releaseEnvironment(false), "GOOS="+releaseOS, "GOARCH="+publicationArch, "GOSUMDB=off", "GOFLAGS=-mod=readonly -modcacherw",
		"GOMODCACHE="+filepath.Join(build.workspace, "consumer-modules"), "GOPROXY=file://"+proxy+",file://"+downloads)
	if _, err = execute(child, "go", project, []string{buildOperation, trimPaths, noVCSStamp, "-o", binary, "."}, environment, evidenceLimit); err != nil {
		return refuse(consumerFailedCode)
	}
	return nil
}
