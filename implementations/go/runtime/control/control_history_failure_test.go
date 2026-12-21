package control

import (
	"encoding/json"
	"testing"

	"github.com/OpenRAE/rae/implementations/go/contract/binding"
)

func TestProviderStateProposalsRefuseUnserializableStateWithoutAddingAnEdge(t *testing.T) {
	broken := json.RawMessage(`{`)
	for _, field := range []string{"before", "after"} {
		chains := controlProviderChains{}
		proposal := map[string]any{keyScope: map[string]any{"sharing": "run"}, "before": nil, "after": nil}
		proposal[field] = broken
		if err := chains.add(map[string]any{}, []any{proposal}); err == nil || len(chains) != 0 {
			t.Fatalf("unreadable %s state added a provider edge: %v", field, err)
		}
	}
	if _, err := controlProviderScopeKey(nil, map[string]any{"sharing": broken}); err == nil {
		t.Fatal("an unreadable provider scope acquired an identity")
	}
}

func TestRetainedProviderStatesRequireAnAdmittedSharingScope(t *testing.T) {
	request := map[string]any{
		keyContext:  map[string]any{"provider_states": []any{map[string]any{keyInstanceID: "provider", "state": nil}}},
		"selection": map[string]any{"bindings": []any{map[string]any{keyInstanceID: "provider", "state_scope": map[string]any{"sharing": "unknown"}}}},
	}
	if err := checkRetainedControlStates(binding.RuntimeSnapshotV1{}, request); err == nil {
		t.Fatal("an unknown sharing scope acquired retained provider state")
	}
}

func TestProviderStateExtensionRefusesUnreadableRetainedRequests(t *testing.T) {
	var snapshot binding.RuntimeSnapshotV1
	if err := setField(&snapshot.ParticipantControlEvaluationHistory, map[string][]map[string]json.RawMessage{
		"participants.agent": {{keySchemaVersion: json.RawMessage(`"` + controlEvaluationV2Wire + `"`), keyRequest: json.RawMessage(`[]`)}},
	}); err != nil {
		t.Fatal(err)
	}
	proposal := controlV2Record{document: map[string]any{"state_proposals": []any{map[string]any{}}}}
	if err := checkControlStateExtension(snapshot, nil, proposal); err == nil {
		t.Fatal("an extension ignored an unreadable retained request")
	}
}

func TestCausalHistoryRefusesUnreadableRequestsAndClaims(t *testing.T) {
	broken := json.RawMessage(`{`)
	newFold := func() controlCausalFold {
		return controlCausalFold{claims: map[string]map[string]any{}, firings: map[controlCausalKey]map[string]bool{}, admitted: map[string]bool{}}
	}
	for name, check := range map[string]func(*controlCausalFold) bool{
		"unreadable request": func(fold *controlCausalFold) bool {
			return fold.foldHistory([]map[string]json.RawMessage{{keyRequest: broken}}, nil)
		},
		"unreadable evaluation": func(fold *controlCausalFold) bool {
			return fold.foldHistory([]map[string]json.RawMessage{{keyRequest: json.RawMessage(`{}`), "invalid": broken}}, nil)
		},
		"unreadable prior claim": func(fold *controlCausalFold) bool {
			return fold.foldEvaluation(nil, map[string]any{"prior_effect_claims": []any{map[string]any{"key": broken}}})
		},
		"unreadable effect": func(fold *controlCausalFold) bool {
			return fold.recordEffect(broken, nil)
		},
		"unreadable declared claim": func(fold *controlCausalFold) bool {
			return fold.declaredBy(map[string]any{"attempt": json.Number("1"), "prior_effect_claims": []any{map[string]any{"key": broken}}})
		},
	} {
		t.Run(name, func(t *testing.T) {
			fold := newFold()
			if check(&fold) || len(fold.claims) != 0 || len(fold.admitted) != 0 {
				t.Fatal("unreadable causal evidence admitted a claim or effect")
			}
		})
	}
}

func TestOutcomeReadersRefuseMalformedHistoryRows(t *testing.T) {
	const participant, episode, outcome = "participants.agent", "episode", "outcome"
	badHistory := map[string]any{behaviorHistory: map[string]any{participant: []any{json.RawMessage(`{`)}}}
	if rows, err := behaviorEvents(badHistory, participant); err == nil || rows != nil {
		t.Fatalf("unreadable behavior acquired history evidence: %v", err)
	}
	for _, row := range []any{
		true,
		map[string]any{keyEpisodeID: episode, "outcome_id": outcome, "revision": "not a revision"},
	} {
		document := map[string]any{outcomeHistory: map[string]any{participant: []any{row}}}
		if head, err := outcomeHead(document, participant, episode, outcome); err == nil || head != nil {
			t.Fatalf("malformed outcome row supplied a history head: %v", err)
		}
	}
	snapshot := unreadableSnapshot(t)
	if report, _, _, err := interpretOutcomeCut(snapshot, outcomeRule{}, ParticipantOutcomeRequest{}); err == nil || report != nil {
		t.Fatalf("unreadable snapshot supplied an outcome projection: %v", err)
	}
	if report, _, err := currentParticipantOutcome(snapshot, participant, outcome); err == nil || report != nil {
		t.Fatalf("unreadable snapshot supplied a current outcome: %v", err)
	}
}
