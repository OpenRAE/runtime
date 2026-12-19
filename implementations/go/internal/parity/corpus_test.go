package parity

import (
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
)

// TestCorpus checks all recorded runtime cases after validating the full input inventory.
func TestCorpus(t *testing.T) {
	cases, err := loadTestCases()
	if err != nil {
		t.Fatalf("Load(testdata) error = %v", err)
	}
	if err = checkCorpusInventory(os.DirFS(corpusPath), cases); err != nil {
		t.Fatal(err)
	}
	cases = slices.DeleteFunc(cases, func(c Case) bool {
		switch c.Surface {
		case "http":
			// The RAE runner inventory covers registered routes only.
			return c.Command == "GET unmatched" || c.Command == "POST unmatched" || c.Command == "HEAD unmatched"
		case "http-trace", "http-schema", "cli-schema":
			return false
		default:
			return c.Key() != "cli conformance backend" && !strings.HasPrefix(c.Key(), "cli runtime store ")
		}
	})
	byKey := map[string][]Case{}
	for _, c := range cases {
		byKey[c.Key()] = append(byKey[c.Key()], c)
	}
	registered := runners()
	var inventory struct {
		Implemented []string `json:"implemented"`
	}
	if err = decodeFile(os.DirFS("."), "runner-inventory.json", &inventory); err != nil {
		t.Fatalf("read implemented inventory: %v", err)
	}
	if err := checkCoverage(cases, registered, inventory.Implemented, true); err != nil {
		t.Fatal(err)
	}
	for _, key := range slices.Sorted(maps.Keys(byKey)) {
		t.Run(key, func(t *testing.T) {
			t.Parallel()
			run, ok := registered[key]
			if !ok {
				t.Fatalf("no Go runner covers %q (%d cases)", key, len(byKey[key]))
			}
			checkCases(t, run, byKey[key])
		})
	}
}

// checkCases runs each case in parallel and compares its result with the
// recorded result. A runner must be safe for concurrent cases.
func checkCases(t *testing.T, run Runner, cases []Case) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			t.Parallel()
			got, err := run(t.Context(), c)
			if err != nil {
				t.Fatalf("run(%s) error = %v", c.Name, err)
			}
			diff, err := compareCaseResults(c, c.Result, got)
			if err != nil {
				t.Fatalf("compareResults() error = %v", err)
			}
			if diff != "" {
				t.Errorf("run(%s) result mismatch (-want +got):\n%s", c.Name, diff)
			}
		})
	}
}
