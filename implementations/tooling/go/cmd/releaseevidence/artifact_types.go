package main

const (
	versionKey               = "version"
	valueKey                 = "value"
	bomReferenceKey          = "bom-ref"
	licensesKey              = "licenses"
	trimPaths                = "-trimpath"
	typeKey                  = "type"
	noVCSStamp               = "-buildvcs=false"
	nameKey                  = "name"
	sourceRole               = "source"
	linuxAMD64Role           = "linux-amd64"
	indexSchema              = "raes-go-release-evidence/v1"
	passedStatus             = "passed"
	buildOperation           = "build"
	indexFilename            = "release-evidence-index.json"
	inventoryFilename        = "build-inventory.json"
	goModFilename            = "go.mod"
	archiveInvalidCode       = "admission-archive-invalid"
	toolchainUnavailableCode = "release-toolchain-unavailable"
	licenseUnavailableCode   = "release-license-unavailable"
	smokeFailedCode          = "release-smoke-failed"
)

type releaseIdentity struct {
	Repository  string `json:"repository"`
	SourceSHA   string `json:"source_sha"`
	WorkflowRef string `json:"workflow_ref"`
	WorkflowSHA string `json:"workflow_sha"`
	RunID       string `json:"run_id"`
	RunAttempt  string `json:"run_attempt"`
	Tag         string `json:"tag"`
	ReleaseID   string `json:"release_id,omitempty"`
}
type asset struct {
	Filename string `json:"filename"`
	Size     int64  `json:"size"`
	SHA256   string `json:"sha256"`
}
type subject struct {
	Role       string `json:"role"`
	File       asset  `json:"file"`
	Executable *asset `json:"executable,omitempty"`
}
type releaseIndex struct {
	Schema   string            `json:"schema_version"`
	Release  releaseIdentity   `json:"release"`
	Policy   map[string]string `json:"policy"`
	Subjects []subject         `json:"subjects"`
	Evidence []asset           `json:"evidence"`
}
type buildInventory struct {
	Schema      string            `json:"schema_version"`
	Release     releaseIdentity   `json:"release"`
	Policy      map[string]string `json:"policy"`
	Subjects    []subject         `json:"subjects"`
	Smokes      map[string]string `json:"smokes"`
	BuildInputs map[string]any    `json:"build_inputs"`
}
