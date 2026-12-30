package parity

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/google/go-cmp/cmp"

	portable "github.com/OpenRAE/rae/implementations/go/conformance"
	"github.com/OpenRAE/runtime/implementations/go/runtime/httpapi"
	"github.com/OpenRAE/runtime/implementations/go/runtime/provider"
	"github.com/OpenRAE/runtime/implementations/go/runtime/store"
)

const snapshotParticipant = "participant.parity"

// snapshotEpisodes is the episode evidence that the public snapshot publishes.
type snapshotEpisodes struct {
	History map[string][]struct {
		EpisodeID      string `json:"episode_id"`
		EventType      string `json:"event_type"`
		TerminalReason string `json:"terminal_reason"`
	} `json:"participant_episode_history"`
	Results map[string]struct {
		EpisodeID         string `json:"episode_id"`
		PreviousEpisodeID string `json:"previous_episode_id"`
		Status            string `json:"status"`
		TerminalReason    string `json:"terminal_reason"`
	} `json:"participant_episode_results"`
}

type snapshotRoute struct {
	handler *httpapi.Handler
	ledger  provider.AtomicStore
}

func openSnapshotRoute(t *testing.T) snapshotRoute {
	t.Helper()
	ledger := store.NewMemory()
	fixture, err := openParticipantFixtureWithStore(t.Context(), ledger)
	if err != nil {
		t.Fatal(err)
	}
	security := httpapi.DefaultSecurity()
	security.BearerTokens = map[string]httpapi.Principal{"operator": {Identity: "operator", TargetName: fixtureTargetName, Roles: []httpapi.Role{httpapi.Operator}}}
	handler, err := httpapi.New(fixture.plane, httpapi.Options{Security: &security})
	if err != nil {
		t.Fatal(errors.Join(err, fixture.plane.Close()))
	}
	t.Cleanup(func() {
		if closeErr := handler.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return snapshotRoute{handler: handler, ledger: ledger}
}

func (r snapshotRoute) call(t *testing.T, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer operator")
	response := httptest.NewRecorder()
	r.handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("%s %s returned status %d", method, path, response.Code)
	}
	return response
}

func (r snapshotRoute) episode(t *testing.T, action, body string) {
	t.Helper()
	r.call(t, http.MethodPost, "/participants/"+snapshotParticipant+"/episodes/"+action, body)
}

func (r snapshotRoute) stored(t *testing.T) provider.SnapshotState {
	t.Helper()
	state, err := r.ledger.LoadSnapshotState(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return state
}

// read returns the public payload and checks that it is the stored revision.
func (r snapshotRoute) read(t *testing.T) []byte {
	t.Helper()
	response := r.call(t, http.MethodGet, "/snapshot", "")
	if got, want := response.Header().Get("X-Raes-Snapshot-Revision"), strconv.FormatInt(r.stored(t).Revision, 10); got != want {
		t.Fatalf("snapshot revision = %q, want %q", got, want)
	}
	return response.Body.Bytes()
}

func decodeSnapshotEpisodes(t *testing.T, payload []byte) snapshotEpisodes {
	t.Helper()
	var episodes snapshotEpisodes
	if err := json.Unmarshal(payload, &episodes); err != nil {
		t.Fatal(err)
	}
	return episodes
}

// snapshotCorpus holds snapshot payloads as conformance fixtures. The canonical
// SEM-222 rules must accept each valid payload and refuse each invalid payload.
type snapshotCorpus fstest.MapFS

func (c snapshotCorpus) add(kind, name string, payload []byte) {
	c["runtime-snapshot-v1/"+kind+"/"+name+".json"] = &fstest.MapFile{Data: payload}
}

func (c snapshotCorpus) check(t *testing.T) {
	t.Helper()
	checker, err := portable.NewChecker(recordedReleaseVersion)
	if err != nil {
		t.Fatal(err)
	}
	report, err := checker.CheckFixtures(portable.Fixtures{
		Profile:  "snapshot",
		Profiles: fstest.MapFS{"snapshot.json": {Data: []byte(`{"schema_version":"backend-profile/v1","profile":"snapshot","required_contracts":["runtime-snapshot-v1"]}`)}},
		Fixtures: fstest.MapFS(c),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Cases) != len(c) {
		t.Fatalf("semantic check ran %d of %d snapshots", len(report.Cases), len(c))
	}
	for _, item := range report.Cases {
		if !item.Passed {
			t.Errorf("%s: valid=%t with diagnostics %v", item.Name, item.Valid, item.Diagnostics)
		}
		for _, diagnostic := range item.Diagnostics {
			if diagnostic.Code != portable.CodeSemanticInvalid {
				t.Errorf("%s: snapshot failed before its semantic check: %s", item.Name, diagnostic.Code)
			}
		}
	}
}

func TestHTTPSnapshotEpisodeTerminationSemantics(t *testing.T) {
	corpus := snapshotCorpus{}
	for reason, event := range map[string]string{
		"completed": "episode_completed", "timed_out": "episode_timed_out", "truncated": "episode_truncated", "interrupted": "episode_interrupted",
	} {
		t.Run(reason, func(t *testing.T) {
			route := openSnapshotRoute(t)
			route.episode(t, "initialize", `{"episode_id":"ended-episode"}`)
			route.episode(t, "terminate", `{"terminal_reason":"`+reason+`"}`)
			payload := route.read(t)
			corpus.add("valid", reason+"-terminated", payload)
			corpus.addChangedResults(t, reason, payload)
			requireTerminalEvent(t, payload, event, reason)
			if result := decodeSnapshotEpisodes(t, payload).Results[snapshotParticipant]; result.EpisodeID != "ended-episode" || result.Status != "terminated" || result.TerminalReason != reason {
				t.Fatalf("terminated result = %+v", result)
			}

			route.episode(t, "restart", `{}`)
			payload = route.read(t)
			corpus.add("valid", reason+"-restarted", payload)
			requireTerminalEvent(t, payload, event, reason)
			if result := decodeSnapshotEpisodes(t, payload).Results[snapshotParticipant]; result.PreviousEpisodeID != "ended-episode" || result.EpisodeID == "ended-episode" || result.Status != "running" || result.TerminalReason != "" {
				t.Fatalf("restarted result = %+v", result)
			}
		})
	}
	corpus.check(t)
}

func requireTerminalEvent(t *testing.T, payload []byte, event, reason string) {
	t.Helper()
	terminal := 0
	for _, record := range decodeSnapshotEpisodes(t, payload).History[snapshotParticipant] {
		if record.TerminalReason == "" {
			continue
		}
		terminal++
		if record.EpisodeID != "ended-episode" || record.EventType != event || record.TerminalReason != reason {
			t.Fatalf("terminal event = %+v", record)
		}
	}
	if terminal != 1 {
		t.Fatalf("snapshot has %d terminal events, want 1", terminal)
	}
}

// addChangedResults adds invalid copies of a public payload. In each copy, the
// episode result does not agree with the terminal event.
func (c snapshotCorpus) addChangedResults(t *testing.T, reason string, payload []byte) {
	t.Helper()
	other := "completed"
	if reason == other {
		other = "truncated"
	}
	for field, value := range map[string]string{"terminal_reason": other, "episode_id": "different-episode"} {
		var document map[string]any
		if err := json.Unmarshal(payload, &document); err != nil {
			t.Fatal(err)
		}
		results, _ := document["participant_episode_results"].(map[string]any)
		result, ok := results[snapshotParticipant].(map[string]any)
		if !ok {
			t.Fatal("snapshot has no episode result")
		}
		result[field] = value
		changed, err := json.Marshal(document)
		if err != nil {
			t.Fatal(err)
		}
		c.add("invalid", reason+"-changed-"+field, changed)
	}
}

// storeOnlySnapshotFields lists the fields that GET /snapshot always empties.
func storeOnlySnapshotFields() []string {
	return []string{"participant_episode_closure_records", "mixed_composition_states", "mixed_composition_history"}
}

func emptyJSONObject(raw json.RawMessage) bool {
	var object map[string]json.RawMessage
	return json.Unmarshal(raw, &object) == nil && object != nil && len(object) == 0
}

func snapshotFields(t *testing.T, value any) map[string]json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	return fields
}

// savePrivateTrialHistory stores a closure record for the ended episode and
// the reference mixed-composition state.
func (r snapshotRoute) savePrivateTrialHistory(t *testing.T) {
	t.Helper()
	raw, err := os.ReadFile("../../runtime/control/testdata/mixed-activation.json")
	if err != nil {
		t.Fatal(err)
	}
	var activation struct {
		After struct {
			States  json.RawMessage `json:"mixed_composition_states"`
			History json.RawMessage `json:"mixed_composition_history"`
		} `json:"after"`
	}
	if err = json.Unmarshal(raw, &activation); err != nil {
		t.Fatal(err)
	}
	closure := `{"` + snapshotParticipant + `":[{"participant_address":"` + snapshotParticipant + `","episode_id":"ended-episode","sequence_number":0,"source_signal":"rl_termination","mapped_terminal_reason":"completed","deriving_authority":"authority.synthetic","evidence_refs":["evidence:synthetic-closure"],"derived_at":"2026-01-01T00:00:00Z"}]}`
	state := r.stored(t)
	if err = errors.Join(
		json.Unmarshal([]byte(closure), &state.Snapshot.ParticipantEpisodeClosureRecords),
		json.Unmarshal(activation.After.States, &state.Snapshot.MixedCompositionStates),
		json.Unmarshal(activation.After.History, &state.Snapshot.MixedCompositionHistory),
	); err != nil {
		t.Fatal(err)
	}
	if _, err = r.ledger.SaveSnapshot(t.Context(), state.Snapshot, state.Revision); err != nil {
		t.Fatal(err)
	}
}

func TestHTTPSnapshotKeepsPrivateTrialHistoryInStore(t *testing.T) {
	route := openSnapshotRoute(t)
	route.episode(t, "initialize", `{"episode_id":"ended-episode"}`)
	route.episode(t, "terminate", `{"terminal_reason":"completed"}`)
	route.savePrivateTrialHistory(t)

	before := route.stored(t)
	stored := snapshotFields(t, before.Snapshot)
	complete, err := json.Marshal(before.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	corpus := snapshotCorpus{}
	corpus.add("valid", "stored", complete)
	corpus.check(t)
	payload := route.read(t)
	requireTerminalEvent(t, payload, "episode_completed", "completed")
	var published map[string]json.RawMessage
	if err = json.Unmarshal(payload, &published); err != nil {
		t.Fatal(err)
	}
	for _, field := range storeOnlySnapshotFields() {
		if len(stored[field]) == 0 || emptyJSONObject(stored[field]) {
			t.Fatalf("store has no %s to keep private", field)
		}
		if !emptyJSONObject(published[field]) {
			t.Errorf("GET /snapshot did not give an empty object for %s", field)
		}
	}
	after := route.stored(t)
	if after.Revision != before.Revision || !cmp.Equal(stored, snapshotFields(t, after.Snapshot)) {
		t.Fatal("the snapshot read changed the stored snapshot")
	}
}

func TestEmptyJSONObjectRefusesOtherValues(t *testing.T) {
	for _, raw := range []string{"", "null", "[]", `{"participant.parity":[]}`} {
		if emptyJSONObject(json.RawMessage(raw)) {
			t.Errorf("value %q was accepted as an empty object", raw)
		}
	}
}
