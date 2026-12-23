package main

import (
	"encoding/base64"
	"os"
	"regexp"
	"strings"

	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
)

const profilePath = "implementations/tooling/release/profile.json"
const nativeWorkflow = ".github/workflows/go-release.yml"
const sdlModule = "github.com/OpenRAE/rae/implementations/go"

const releaseOS = "linux"

func releaseVersion(tag string, p releaseProfile) (string, error) {
	v, ok := strings.CutPrefix(tag, p.TagPrefix)
	if !ok || len(v) > 128 || !regexp.MustCompile(`^v(0|1)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`).MatchString(v) {
		return "", refuse("admission-release-tag-malformed")
	}
	return v[1:], nil
}
func loadProfile(root *os.Root) (releaseProfile, error) {
	data, err := readDocument(root, profilePath, profileInvalidCode, profileInvalidCode)
	if err != nil {
		return releaseProfile{}, err
	}
	var p releaseProfile
	if decodeDocument(data, &p) != nil || p.Schema != "raes-go-release-profile/v1" || p.Repository != runtimeRepository || p.ModulePath != "github.com/OpenRAE/runtime/implementations/go" || p.ModuleDir != "implementations/go" || p.TagPrefix != "implementations/go/" || p.Binary != "raes" || len(p.Targets) != 1 || p.Targets[0] != (target{OS: releaseOS, Arch: publicationArch}) || len(p.Producers) == 0 || !validSDL(p.SDL) {
		return releaseProfile{}, refuse(profileInvalidCode)
	}
	seen := map[string]bool{}
	for _, v := range p.Producers {
		if seen[v.WorkflowRef] || v.Issuer != githubIssuer || v.Repository != p.Repository || v.WorkflowRef != p.Repository+"/"+nativeWorkflow+"@refs/heads/main" && v.WorkflowRef != p.Repository+"/"+nativeWorkflow+"@refs/heads/dev" {
			return releaseProfile{}, refuse(profileInvalidCode)
		}
		seen[v.WorkflowRef] = true
	}
	return p, nil
}
func validSum(s string) bool {
	v, ok := strings.CutPrefix(s, "h1:")
	b, err := base64.StdEncoding.DecodeString(v)
	return ok && err == nil && len(b) == 32 && base64.StdEncoding.EncodeToString(b) == v
}
func validSDL(s sdlIdentity) bool {
	return s.Module == sdlModule && module.Check(s.Module, s.Version) == nil && semver.Canonical(s.Version) == s.Version && regexp.MustCompile(`^[0-9a-f]{40}$`).MatchString(s.Revision) && validSum(s.Sum) && validSum(s.GoModSum) && digestPattern.MatchString(s.CorpusSHA256) && digestPattern.MatchString(s.SchemaSHA256) && s.ContractID == "sdl-authoring-input-v1" && s.SchemaPath == "schemas/sdl/sdl-authoring-input-v1.json"
}
