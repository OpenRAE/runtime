package archive

import (
	"encoding/json"
	"testing"

	"github.com/OpenRAE/rae/implementations/go/sdl"
)

func TestArchiveRecordRefusesMalformedProvenanceAndRetainedInputs(t *testing.T) {
	archive, source := archiveFixture(t)
	scenario, err := sdl.ParseWithContext(t.Context(), source, sdl.DefaultParseOptions())
	if err != nil {
		t.Fatal(err)
	}
	provenance := mapValue(scenario.Document(), "materialization_provenance")
	semantic, err := sdl.CanonicalDigest(scenario)
	if err != nil {
		t.Fatal(err)
	}
	provenance["recorded_at"] = "invalid"
	if _, err = archive.state.archiveRecord(provenance, source, semantic); err == nil {
		t.Fatal("malformed timestamp acquired an archive record")
	}
	provenance["recorded_at"] = "2026-01-01T00:00:00.123456Z"
	provenance["inventory"] = json.RawMessage(`{`)
	if _, err = archive.state.archiveRecord(provenance, source, semantic); err == nil {
		t.Fatal("unreadable inventory acquired an archive record")
	}
	provenance["inventory"] = true
	if _, err = archive.state.archiveRecord(provenance, source, semantic); err == nil {
		t.Fatal("wrongly shaped inventory acquired an archive record")
	}
	if document(json.RawMessage(`{`)) != nil || document([]any{}) != nil {
		t.Fatal("unreadable or non-object input supplied an archive document")
	}
	if stringNumber(true) != 0 || stringNumber(json.Number("1.5")) != 0 {
		t.Fatal("non-integer archive value acquired a count")
	}
	if _, err = admittedBytes(make(chan int)); err == nil {
		t.Fatal("unencodable input acquired archive bytes")
	}
}
