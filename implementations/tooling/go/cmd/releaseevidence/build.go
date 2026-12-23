package main

import (
	"context"
	"debug/buildinfo"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"golang.org/x/mod/modfile"
)

type buildResult struct {
	subjects  []subject
	info      *debug.BuildInfo
	mod, sum  []byte
	graph     []string
	toolchain string
	licenses  licenseReport
}

type outputDirectory struct {
	root, parent *os.Root
	name         string
}

const buildInfoInvalidCode = "release-build-info-invalid"

func reserveOutput(name string) (*outputDirectory, error) {
	parent, err := openDirectory(filepath.Dir(name))
	if err != nil {
		return nil, err
	}
	base := filepath.Base(name)
	if !safeName(base) {
		_ = parent.Close()
		return nil, refuse(pathUnsafeCode)
	}
	if err = parent.Mkdir(base, 0o700); err != nil {
		_ = parent.Close()
		return nil, refuse(outputUnavailableCode)
	}
	root, err := parent.OpenRoot(base)
	if err != nil {
		_ = parent.RemoveAll(base)
		_ = parent.Close()
		return nil, refuse(outputUnavailableCode)
	}
	return &outputDirectory{root: root, parent: parent, name: base}, nil
}

func (output *outputDirectory) close() {
	_ = output.root.Close()
	_ = output.parent.Close()
}
func (output *outputDirectory) discard() error { return output.parent.RemoveAll(output.name) }

func createOutput(name string) (*os.Root, error) {
	output, err := reserveOutput(name)
	if err != nil {
		return nil, err
	}
	_ = output.parent.Close()
	return output.root, nil
}

func buildRelease(ctx context.Context, opts options, identity releaseIdentity, profile releaseProfile, policy map[string]string) error {
	distOutput, err := reserveOutput(opts.dist)
	if err != nil {
		return err
	}
	defer distOutput.close()
	dist := distOutput.root
	ok := false
	defer func() {
		if !ok {
			_ = distOutput.discard()
		}
	}()
	evidenceOutput, err := reserveOutput(opts.evidence)
	if err != nil {
		return err
	}
	defer evidenceOutput.close()
	evidence := evidenceOutput.root
	defer func() {
		if !ok {
			_ = evidenceOutput.discard()
		}
	}()
	workspace, err := os.MkdirTemp("", "rae-release-*")
	if err != nil {
		return refuse(outputUnavailableCode)
	}
	defer func() { _ = os.RemoveAll(workspace) }()
	result, err := constructArtifacts(ctx, opts, identity, profile, dist, workspace)
	if err != nil {
		return err
	}
	if err = writeReleaseEvidence(opts, identity, profile, policy, evidence, result); err != nil {
		return err
	}
	ok = true
	return nil
}

func writeReleaseEvidence(opts options, identity releaseIdentity, profile releaseProfile, policy map[string]string, evidence *os.Root, result buildResult) error {
	index := releaseIndex{Schema: indexSchema, Release: identity, Policy: policy, Subjects: result.subjects}
	version, err := releaseVersion(identity.Tag, profile)
	if err != nil {
		return err
	}
	if err = writeSubjectSBOMs(evidence, result, version); err != nil {
		return err
	}
	actions, err := workflowActions(opts.repo)
	if err != nil {
		return err
	}
	toolchain, err := toolchainInput(opts.repo)
	if err != nil {
		return err
	}
	inventory := buildInventory{Schema: "raes-go-build-inventory/v1", Release: identity, Policy: policy, Subjects: result.subjects, Smokes: map[string]string{"source-rebuild": passedStatus, "cli-version": passedStatus, "cli-help": passedStatus, "runtime-help": passedStatus, "module-consumer": passedStatus, "store-check": passedStatus}, BuildInputs: map[string]any{"sdl": profile.SDL, "go_version": result.toolchain, "go_toolchain": toolchain, "goos": releaseOS, "goarch": publicationArch, "cgo_enabled": false, "flags": []string{trimPaths, noVCSStamp, "-mod=readonly"}, "ldflags": "-X " + profile.ModulePath + "/runtime/release.version=" + version, "module_locks": map[string]string{"go_mod_sha256": digestBytes(result.mod), "go_sum_sha256": digestBytes(result.sum)}, "actions": actions, "native_inputs": []string{}, licensesKey: result.licenses, "runner": map[string]any{"selected": "ubuntu-24.04", "observed": false}}}
	if checkErr := writeNewJSON(evidence, inventoryFilename, inventory); checkErr != nil {
		return checkErr
	}
	names, err := expectedNames(profile, identity.Tag)
	if err != nil {
		return err
	}
	for name := range requiredEvidence(names) {
		record, err := fileIdentity(evidence, name)
		if err != nil {
			return err
		}
		index.Evidence = append(index.Evidence, record)
	}
	sortAssets(index.Evidence)
	if checkErr := writeNewJSON(evidence, indexFilename, index); checkErr != nil {
		return checkErr
	}
	if checkErr := validateIndex(index, profile); checkErr != nil {
		return checkErr
	}
	return nil
}

func writeSubjectSBOMs(evidence *os.Root, result buildResult, version string) error {
	var err error
	for _, record := range result.subjects {
		info := result.info
		if record.Role == sourceRole {
			info, err = sourceModuleInfo(info, result.mod, result.sum)
			if err != nil {
				return err
			}
		}
		data, err := renderSBOM(record, version, info, result.mod, result.sum, result.graph, result.licenses.expressions(record.Role))
		if err != nil {
			return err
		}
		if checkErr := writeNew(evidence, record.File.Filename+".cdx.json", append(data, '\n')); checkErr != nil {
			return checkErr
		}
	}
	return nil
}

type artifactBuild struct {
	opts                        options
	identity                    releaseIdentity
	profile                     releaseProfile
	dist                        *os.Root
	workspace                   string
	result                      buildResult
	source                      []byte
	sourceRoot, binary, version string
	names                       map[string]string
	args                        []string
}

func constructArtifacts(ctx context.Context, opts options, identity releaseIdentity, profile releaseProfile, dist *os.Root, workspace string) (buildResult, error) {
	build := artifactBuild{opts: opts, identity: identity, profile: profile, dist: dist, workspace: workspace}
	if err := build.prepare(ctx); err != nil {
		return buildResult{}, err
	}
	if err := build.compile(ctx); err != nil {
		return buildResult{}, err
	}
	if err := build.packageAndSmoke(ctx); err != nil {
		return buildResult{}, err
	}
	return build.result, nil
}

func (build *artifactBuild) prepare(ctx context.Context) error {
	version, err := releaseVersion(build.identity.Tag, build.profile)
	if err != nil {
		return err
	}
	names, err := expectedNames(build.profile, build.identity.Tag)
	if err != nil {
		return err
	}
	source, err := sourceArchive(ctx, build.opts.candidate, build.identity.SourceSHA, build.profile)
	if err != nil {
		return err
	}
	if checkErr := writeNew(build.dist, names[sourceRole], source); checkErr != nil {
		return checkErr
	}
	sourceRoot := filepath.Join(build.workspace, sourceRole)
	if checkErr := extractArchive(ctx, source, sourceRoot); checkErr != nil {
		return checkErr
	}
	build.version = version
	build.names = names
	build.source = source
	build.sourceRoot = sourceRoot
	return nil
}

func (build *artifactBuild) compile(ctx context.Context) error {
	if _, err := deriveSDL(ctx, build.sourceRoot, build.profile.SDL, false, build.opts.sdlSource); err != nil {
		return err
	}
	moduleRoot := filepath.Join(build.sourceRoot, build.profile.ModuleDir)
	modRoot, err := openDirectory(moduleRoot)
	if err != nil {
		return err
	}
	defer func() { _ = modRoot.Close() }()
	build.result.mod, build.result.sum, err = sourceMetadata(modRoot, build.profile)
	if err != nil {
		return err
	}
	if _, checkErr := build.opts.sdlSource.goCommand(ctx, moduleRoot, "mod", "download"); checkErr != nil {
		return checkErr
	}
	if _, checkErr := build.opts.sdlSource.goCommand(ctx, moduleRoot, "mod", "verify"); checkErr != nil {
		return checkErr
	}
	graph, err := build.opts.sdlSource.goCommand(ctx, moduleRoot, "mod", "graph")
	if err != nil {
		return err
	}
	build.result.graph = strings.Split(strings.TrimSpace(string(graph)), "\n")
	if build.result.licenses, err = reviewLicenses(ctx, build.opts, build.profile, moduleRoot, build.result.mod); err != nil {
		return err
	}
	binary := filepath.Join(build.workspace, build.profile.Binary)
	linker := "-X " + build.profile.ModulePath + "/runtime/release.version=" + build.version
	args := []string{buildOperation, "-mod=readonly", trimPaths, noVCSStamp, "-ldflags", linker, "-o", binary, "./cmd/" + build.profile.Binary}
	if _, checkErr := build.opts.sdlSource.goCommand(ctx, moduleRoot, args...); checkErr != nil {
		return checkErr
	}
	build.binary = binary
	build.args = args
	return build.inspect()
}

func (build *artifactBuild) inspect() error {
	var err error
	build.result.info, err = buildinfo.ReadFile(build.binary)
	if err != nil {
		return refuse(buildInfoInvalidCode)
	}
	if build.result.info.Path != build.profile.ModulePath+"/cmd/"+build.profile.Binary {
		return refuse(buildInfoInvalidCode)
	}
	lock, err := toolchainInput(build.opts.repo)
	if err != nil {
		return err
	}
	build.result.toolchain = strings.TrimPrefix(lock.Version, "go")
	if build.result.info.Main.Path != build.profile.ModulePath {
		return refuse(buildInfoInvalidCode)
	}
	found := false
	for _, dep := range build.result.info.Deps {
		if dep.Path == build.profile.SDL.Module {
			found = dep.Version == build.profile.SDL.Version && dep.Sum == build.profile.SDL.Sum
		}
	}
	if !found {
		return refuse(buildInfoInvalidCode)
	}
	if build.result.info.GoVersion != "go"+build.result.toolchain {
		return refuse(toolchainUnavailableCode)
	}
	if _, checkErr := lockedModules(build.result.info, build.result.mod, build.result.sum); checkErr != nil {
		return checkErr
	}
	if checkErr := buildSettings(build.result.info, linuxAMD64Role); checkErr != nil {
		return checkErr
	}
	return nil
}

func (build *artifactBuild) packageAndSmoke(ctx context.Context) error {
	if checkErr := rebuildSource(ctx, build.source, build.workspace, build.profile, build.opts.sdlSource, build.args, build.binary); checkErr != nil {
		return checkErr
	}
	archive, executable, err := packageExecutable(ctx, build.binary, build.sourceRoot, build.profile, build.result.info, build.result.licenses.Modules)
	if err != nil {
		return err
	}
	if checkErr := writeNew(build.dist, build.names[linuxAMD64Role], archive); checkErr != nil {
		return checkErr
	}
	extracted := filepath.Join(build.workspace, "installed")
	if checkErr := extractArchive(ctx, archive, extracted); checkErr != nil {
		return checkErr
	}
	if checkErr := checkDeliveredNotices(extracted, build.profile, build.result.info, build.result.licenses.Modules); checkErr != nil {
		return checkErr
	}
	if checkErr := smokeCLI(ctx, filepath.Join(extracted, build.profile.Binary), build.version); checkErr != nil {
		return checkErr
	}
	if checkErr := build.checkConsumer(ctx, filepath.Join(extracted, build.profile.Binary)); checkErr != nil {
		return checkErr
	}
	expected := []subject{
		{Role: sourceRole, File: asset{Filename: build.names[sourceRole], Size: int64(len(build.source)), SHA256: digestBytes(build.source)}},
		{Role: linuxAMD64Role, File: asset{Filename: build.names[linuxAMD64Role], Size: int64(len(archive)), SHA256: digestBytes(archive)}, Executable: &executable},
	}
	installed, err := openDirectory(extracted)
	if err != nil {
		return err
	}
	defer func() { _ = installed.Close() }()
	if err = matchAsset(installed, executable, "admission-subject-missing", "admission-executable-digest-mismatch"); err != nil {
		return err
	}
	build.result.subjects = expected

	return nil
}

func rebuildSource(ctx context.Context, source []byte, workspace string, profile releaseProfile, sourceAdapter sdlSource, args []string, binary string) error {
	rebuild := filepath.Join(workspace, "rebuilt-source")
	if checkErr := extractArchive(ctx, source, rebuild); checkErr != nil {
		return checkErr
	}
	rebuilt := filepath.Join(workspace, "rebuilt-"+profile.Binary)
	args = append([]string{}, args...)
	args[len(args)-2] = rebuilt
	if _, checkErr := sourceAdapter.goCommand(ctx, filepath.Join(rebuild, profile.ModuleDir), args...); checkErr != nil {
		return checkErr
	}
	root, err := openDirectory(workspace)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	first, err := fileIdentity(root, filepath.Base(binary))
	if err != nil {
		return err
	}
	second, err := fileIdentity(root, filepath.Base(rebuilt))
	if err != nil {
		return err
	}
	if first.Size != second.Size || first.SHA256 != second.SHA256 {
		return refuse("release-source-rebuild-mismatch")
	}
	return nil
}

func sourceModuleInfo(binary *debug.BuildInfo, modData, sumData []byte) (*debug.BuildInfo, error) {
	mod, err := modfile.Parse(goModFilename, modData, nil)
	if err != nil || mod.Module == nil {
		return nil, refuse("runtime-dependency-unlocked")
	}
	sums := map[string]string{}
	for line := range strings.SplitSeq(string(sumData), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 3 {
			sums[fields[0]+" "+fields[1]] = fields[2]
		}
	}
	info := &debug.BuildInfo{GoVersion: binary.GoVersion, Main: binary.Main}
	for _, entry := range mod.Require {
		info.Deps = append(info.Deps, &debug.Module{Path: entry.Mod.Path, Version: entry.Mod.Version, Sum: sums[entry.Mod.Path+" "+entry.Mod.Version]})
	}
	return info, nil
}

func sourceMetadata(root *os.Root, profile releaseProfile) ([]byte, []byte, error) {
	modData, err := readRegularBytes(root, goModFilename, evidenceLimit)
	if err != nil {
		return nil, nil, err
	}
	sumData, err := readRegularBytes(root, "go.sum", evidenceLimit)
	if err != nil {
		return nil, nil, err
	}
	mod, err := modfile.Parse(goModFilename, modData, nil)
	if err != nil || mod.Module == nil || mod.Module.Mod.Path != profile.ModulePath || len(mod.Replace) > 0 {
		return nil, nil, refuse("runtime-dependency-unlocked")
	}
	return modData, sumData, nil
}

func sortAssets(assets []asset) {
	slices.SortFunc(assets, func(a, build asset) int { return strings.Compare(a.Filename, build.Filename) })
}

func goCommand(ctx context.Context, root string, args ...string) ([]byte, error) {
	return (sdlSource{Proxy: moduleProxy}).goCommand(ctx, root, args...)
}

func (source sdlSource) goCommand(ctx context.Context, root string, args ...string) ([]byte, error) {
	return source.goCommandFor(ctx, root, target{OS: releaseOS, Arch: publicationArch}, args...)
}

func (source sdlSource) goCommandFor(ctx context.Context, root string, platform target, args ...string) ([]byte, error) {
	child, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	data, err := execute(child, "go", root, args, append(releaseEnvironment(false), "GOOS="+platform.OS, "GOARCH="+platform.Arch, "GOPROXY="+source.Proxy), evidenceLimit)
	if err != nil {
		return nil, refuse("release-build-failed")
	}
	return data, nil
}
