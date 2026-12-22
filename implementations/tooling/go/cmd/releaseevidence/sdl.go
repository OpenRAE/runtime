package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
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

const moduleProxy = "https://proxy.golang.org"
const raeGitURL = "https://github.com/OpenRAE/rae.git"

type sdlSource struct{ Proxy, GitURL string }

const (
	sdlLocksInvalidCode = "release-sdl-locks-invalid"
	sdlSumMismatchCode  = "release-sdl-sum-mismatch"
)

func deriveSDL(ctx context.Context, candidate string, p sdlIdentity, launch bool, source sdlSource) (identity sdlIdentity, err error) {
	if !validSDL(p) || launch && module.IsPseudoVersion(p.Version) {
		return sdlIdentity{}, refuse("release-sdl-ineligible")
	}
	root, err := openDirectory(candidate)
	if err != nil {
		return sdlIdentity{}, err
	}
	defer func() { _ = root.Close() }()
	if checkErr := checkProductLocks(root, p); checkErr != nil {
		return sdlIdentity{}, checkErr
	}
	scratch, err := os.MkdirTemp("", "runtime-sdl-")
	if err != nil {
		return sdlIdentity{}, refuse(outputUnavailableCode)
	}
	defer func() {
		cleanupContext, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer stop()
		env := append(releaseEnvironment(false), "GOMODCACHE="+filepath.Join(scratch, "cache"), "GOPROXY=off")
		if _, cleanupErr := execute(cleanupContext, "go", scratch, []string{"clean", "-modcache"}, env, verifierLimit); cleanupErr != nil {
			identity = sdlIdentity{}
			err = refuse(outputUnavailableCode)
			return
		}
		if os.RemoveAll(scratch) != nil {
			identity = sdlIdentity{}
			err = refuse(outputUnavailableCode)
		}
	}()
	child, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	if checkErr := downloadSDL(child, scratch, p, source.Proxy); checkErr != nil {
		return sdlIdentity{}, checkErr
	}
	if checkErr := verifySDLRevision(child, scratch, p, source.GitURL); checkErr != nil {
		return sdlIdentity{}, checkErr
	}
	return p, nil
}
func checkProductLocks(root *os.Root, p sdlIdentity) error {
	for _, name := range []string{"go.work", "implementations/go/go.work"} {
		if _, err := root.Lstat(name); !os.IsNotExist(err) {
			return refuse("release-sdl-workspace")
		}
	}
	data, err := readRegularBytes(root, "implementations/go/go.mod", evidenceLimit)
	if err != nil {
		return err
	}
	m, err := modfile.Parse("go.mod", data, nil)
	if err != nil || m.Module == nil || m.Module.Mod.Path != "github.com/OpenRAE/runtime/implementations/go" || len(m.Replace) != 0 || len(m.Exclude) != 0 {
		return refuse(sdlLocksInvalidCode)
	}
	if checkErr := checkSDLRequirement(m, p); checkErr != nil {
		return checkErr
	}
	sums, err := readRegularBytes(root, "implementations/go/go.sum", evidenceLimit)
	if err != nil {
		return err
	}
	return checkSDLSums(sums, p)
}
func checkSDLRequirement(m *modfile.File, p sdlIdentity) error {
	count := 0
	for _, r := range m.Require {
		if r.Mod.Path == p.Module {
			count++
			if r.Indirect || r.Mod.Version != p.Version {
				return refuse(sdlLocksInvalidCode)
			}
		}
	}
	if count != 1 {
		return refuse(sdlLocksInvalidCode)
	}
	return nil
}
func checkSDLSums(sums []byte, p sdlIdentity) error {
	found := map[string]bool{}
	for line := range strings.SplitSeq(string(sums), "\n") {
		v := strings.Fields(line)
		if len(v) == 0 {
			continue
		}
		if len(v) != 3 {
			return refuse(sdlLocksInvalidCode)
		}
		if v[0] == p.Module && (v[1] == p.Version || v[1] == p.Version+"/go.mod") {
			expected := expectedSDLSum(v[1], p)
			if found[v[1]] || v[2] != expected {
				return refuse(sdlLocksInvalidCode)
			}
			found[v[1]] = true
		}
	}
	if len(found) != 2 {
		return refuse(sdlLocksInvalidCode)
	}
	return nil
}
func downloadSDL(ctx context.Context, scratch string, p sdlIdentity, proxy string) error {
	env := append(releaseEnvironment(false), "GOMODCACHE="+filepath.Join(scratch, "cache"), "GOPROXY="+proxy, "GOSUMDB=off")
	data, err := execute(ctx, "go", scratch, []string{"mod", "download", "-json", p.Module + "@" + p.Version}, env, verifierLimit)
	if err != nil {
		return err
	}
	var d struct {
		Path     string `json:"Path"`
		Version  string `json:"Version"`
		Sum      string `json:"Sum"`
		GoModSum string `json:"GoModSum"`
		Zip      string `json:"Zip"`
		GoMod    string `json:"GoMod"`
		Error    string `json:"Error"`
	}
	if json.Unmarshal(data, &d) != nil || d.Error != "" || d.Path != p.Module || d.Version != p.Version || d.Sum != p.Sum || d.GoModSum != p.GoModSum {
		return refuse(sdlSumMismatchCode)
	}
	escaped, err := module.EscapePath(p.Module)
	if err != nil {
		return refuse(sdlLocksInvalidCode)
	}
	base := filepath.Join(scratch, "cache/cache/download", escaped, "@v", p.Version)
	if d.Zip != base+".zip" || d.GoMod != base+".mod" {
		return refuse(pathUnsafeCode)
	}
	if _, checkErr := modzip.CheckZip(module.Version{Path: p.Module, Version: p.Version}, d.Zip); checkErr != nil {
		return refuse("release-sdl-zip-invalid")
	}
	sum, err := dirhash.HashZip(d.Zip, dirhash.Hash1)
	if err != nil || sum != p.Sum {
		return refuse(sdlSumMismatchCode)
	}
	root, err := openDirectory(filepath.Dir(base))
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	mod, err := readRegularBytes(root, filepath.Base(d.GoMod), evidenceLimit)
	if err != nil {
		return err
	}
	sum, err = hashMod(mod)
	if err != nil || sum != p.GoModSum {
		return refuse(sdlSumMismatchCode)
	}
	r, err := zip.OpenReader(d.Zip)
	if err != nil {
		return refuse("release-sdl-zip-invalid")
	}
	defer func() { _ = r.Close() }()
	return checkCorpus(&r.Reader, p.Module+"@"+p.Version+"/", p)
}
func hashMod(data []byte) (string, error) {
	return dirhash.Hash1([]string{"go.mod"}, func(string) (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(data)), nil })
}

func expectedSDLSum(version string, p sdlIdentity) string {
	if strings.HasSuffix(version, "/go.mod") {
		return p.GoModSum
	}
	return p.Sum
}
