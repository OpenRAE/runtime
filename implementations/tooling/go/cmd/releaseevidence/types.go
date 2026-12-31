// Package main checks runtime release inputs and evidence.
package main

import "github.com/OpenRAE/rae/implementations/go/base/fault"

const (
	verifyOperation         = "verify"
	runtimeRepository       = "OpenRAE/runtime"
	githubIssuer            = "https://token.actions.githubusercontent.com"
	predicateOperation      = "predicate"
	gitBlob                 = "blob"
	gitMetadataName         = ".git"
	evidenceLimit           = 4_194_304   // 4 MiB.
	verifierLimit           = 1_048_576   // 1 MiB.
	artifactLimit           = 536_870_912 // 512 MiB.
	pathUnsafeCode          = "release-path-unsafe"
	profileInvalidCode      = "release-profile-invalid"
	indexUnsupportedCode    = "admission-index-unsupported"
	outputUnavailableCode   = "release-output-unavailable"
	verifierUnavailableCode = "verifier-unavailable"
)

type releaseError struct{ Code string }

func (e *releaseError) Error() string { return "release evidence refused [" + e.Code + "]" }
func (e *releaseError) Category() fault.Category {
	if e.Code == verifierUnavailableCode || e.Code == outputUnavailableCode {
		return fault.Operational
	}
	return fault.EvidenceIntegrity
}
func refuse(code string) error { return &releaseError{Code: code} }

type target struct {
	OS   string `json:"goos"`
	Arch string `json:"goarch"`
}
type producer struct {
	Issuer      string `json:"issuer"`
	Repository  string `json:"repository"`
	WorkflowRef string `json:"workflow_ref"`
}
type releaseProfile struct {
	Schema     string      `json:"schema_version"`
	Repository string      `json:"repository"`
	ModulePath string      `json:"module_path"`
	ModuleDir  string      `json:"module_dir"`
	TagPrefix  string      `json:"tag_prefix"`
	Binary     string      `json:"binary"`
	Targets    []target    `json:"targets"`
	Producers  []producer  `json:"producers"`
	SDL        sdlIdentity `json:"sdl"`
}
type sdlIdentity struct {
	Module       string `json:"module"`
	Version      string `json:"version"`
	Revision     string `json:"revision"`
	Sum          string `json:"sum"`
	GoModSum     string `json:"go_mod_sum"`
	CorpusSHA256 string `json:"corpus_sha256"`
	ContractID   string `json:"contract_id"`
	SchemaPath   string `json:"schema_path"`
	SchemaSHA256 string `json:"schema_sha256"`
}
