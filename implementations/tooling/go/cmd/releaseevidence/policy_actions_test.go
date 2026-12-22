package main

import (
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRuntimeWorkflowActionPins(t *testing.T) {
	workflows := []string{".github/workflows/ci.yml", ".github/workflows/release-build.yml", nativeWorkflow}
	for _, workflow := range workflows {
		for _, ref := range []string{"actions/checkout@v7", "actions/checkout@main"} {
			t.Run(filepath.Base(workflow)+"/"+ref, func(t *testing.T) {
				root := t.TempDir()
				writeWorkflowActionFixture(t, root, workflow, ref)
				if _, err := workflowActions(root); failureCode(err) != "workflow-input-invalid" {
					t.Fatalf("mutable action result: %v", err)
				}
			})
		}
	}
}

func TestRuntimeWorkflowActionInventory(t *testing.T) {
	root := t.TempDir()
	pin := strings.Repeat("a", 40)
	writeFixture(t, filepath.Join(root, ".github/workflows/ci.yml"), []byte("jobs:\n  build:\n    uses: ./.github/workflows/release-build.yml\n  release:\n    uses: ./"+nativeWorkflow+"\n  check:\n    steps:\n      - uses: actions/setup-python@"+pin+"\n"))
	writeFixture(t, filepath.Join(root, ".github/workflows/release-build.yml"), []byte("jobs:\n  build:\n    steps:\n      - uses: actions/upload-artifact@"+pin+"\n      - uses: actions/checkout@"+pin+"\n"))
	writeFixture(t, filepath.Join(root, nativeWorkflow), []byte("jobs:\n  attest:\n    steps:\n      - uses: actions/checkout@"+pin+"\n"))
	got, err := workflowActions(root)
	want := []map[string]string{{"action": "actions/checkout", "commit": pin}, {"action": "actions/setup-python", "commit": pin}, {"action": "actions/upload-artifact", "commit": pin}}
	if err != nil || !slices.EqualFunc(got, want, maps.Equal) {
		t.Fatalf("inventory=%v error=%v; want %v", got, err, want)
	}
}

func TestRuntimeRealWorkflowActionInventory(t *testing.T) {
	root, err := filepath.Abs("../../../../..")
	if err != nil {
		t.Fatal(err)
	}
	got, err := workflowActions(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"SonarSource/sonarqube-scan-action", "actions/attest-build-provenance", "actions/checkout", "actions/download-artifact", "actions/setup-python", "actions/upload-artifact"}
	names := make([]string, 0, len(got))
	for _, action := range got {
		names = append(names, action["action"])
	}
	if !slices.Equal(names, want) {
		t.Fatalf("actions=%v; want %v", names, want)
	}
}

func writeWorkflowActionFixture(t *testing.T, root, workflow, ref string) {
	t.Helper()
	for _, name := range []string{".github/workflows/ci.yml", ".github/workflows/release-build.yml", nativeWorkflow} {
		reference := "actions/checkout@" + strings.Repeat("a", 40)
		if name == workflow {
			reference = ref
		}
		writeFixture(t, filepath.Join(root, name), []byte("jobs:\n  build:\n    steps:\n      - uses: "+reference+"\n"))
	}
}
