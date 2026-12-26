package main

import (
	"encoding/json"
	"os"
	"slices"
	"strings"

	"github.com/OpenRAE/rae/implementations/tooling/go/governance"
)

type goToolchain struct {
	Version  string `json:"version"`
	Filename string `json:"filename"`
	Size     int64  `json:"size"`
	SHA256   string `json:"sha256"`
	Source   string `json:"source"`
}

func toolchainInput(repo string) (goToolchain, error) {
	r, e := openDirectory(repo)
	if e != nil {
		return goToolchain{}, e
	}
	defer func() { _ = r.Close() }()
	data, e := readRegularBytes(r, "implementations/tooling/release/toolchain-lock.json", evidenceLimit)
	if e != nil {
		return goToolchain{}, e
	}
	var lock struct {
		Go goToolchain `json:"go"`
	}
	if json.Unmarshal(data, &lock) != nil || lock.Go.Version != "go1.27.5" || !digestPattern.MatchString(lock.Go.SHA256) || lock.Go.Size <= 0 {
		return goToolchain{}, refuse(toolchainUnavailableCode)
	}
	return lock.Go, nil
}
func workflowActions(repo string) ([]map[string]string, error) {
	actions := []map[string]string{}
	seen := map[string]bool{}
	for _, workflow := range []string{".github/workflows/ci.yml", ".github/workflows/release-build.yml", nativeWorkflow} {
		found, err := governance.ReleaseWorkflowActions(repo, workflow)
		if err != nil {
			return nil, refuse("workflow-input-invalid")
		}
		for _, action := range found {
			key := action["action"] + "@" + action["commit"]
			if !seen[key] {
				seen[key] = true
				actions = append(actions, action)
			}
		}
	}
	slices.SortFunc(actions, func(a, b map[string]string) int {
		return strings.Compare(a["action"]+"@"+a["commit"], b["action"]+"@"+b["commit"])
	})
	return actions, nil
}
func policyIdentity(root *os.Root) (map[string]string, error) {
	p := map[string]string{}
	for _, name := range []string{profilePath, "implementations/tooling/release/toolchain-lock.json", "implementations/tooling/release/grant.yaml", "implementations/tooling/release/syft.yaml", "implementations/tooling/go/go.mod", "implementations/tooling/go/go.sum", "tools/build-release.sh", "tools/build-checks.sh", ".github/workflows/ci.yml", ".github/workflows/release-build.yml", nativeWorkflow} {
		data, e := readRegularBytes(root, name, evidenceLimit)
		if e != nil {
			return nil, e
		}
		p[name] = digestBytes(data)
	}
	names := make([]string, 0, len(p))
	for name := range p {
		names = append(names, name)
	}
	slices.Sort(names)
	var text strings.Builder
	for _, name := range names {
		text.WriteString(p[name] + "  " + name + "\n")
	}
	p["tooling_sha256"] = digestBytes([]byte(text.String()))
	return p, nil
}
