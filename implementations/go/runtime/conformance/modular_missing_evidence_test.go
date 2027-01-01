package conformance

import (
	"encoding/json"
	"testing"

	portable "github.com/OpenRAE/rae/implementations/go/conformance"
)

func TestModularEvidenceRequiresEverySelectedObligation(t *testing.T) {
	selection := map[string]any{"obligations": []any{map[string]any{"obligation_id": "one"}}}
	complete := map[string]any{"selection": selection, "applicability": map[string]any{"coverage": []any{map[string]any{"obligation_id": "one", "status": "resolved"}}}}
	missing := map[string]any{"selection": selection}
	if coverageMissing(complete) || !coverageMissing(missing) {
		t.Fatal("coverage did not distinguish a resolved obligation from a missing one")
	}
	if modularNegativeCause(ModularCase{Obligation: "unknown"}, newModularMeasurement()) {
		t.Fatal("unknown obligation acquired a negative cause")
	}
	if !mapHasValue(map[string]string{"effect": "applied"}, "applied") {
		t.Fatal("applied effect was lost")
	}
	if evaluationObligationHolds("unknown", nil, nil) || evaluationObligationHolds(modularNonIFC, map[string]any{"results": []any{map[string]any{"payload": map[string]any{"kind": "ifc-fact"}}}}, nil) {
		t.Fatal("unrelated evidence proved a non-IFC obligation")
	}
	if stringNumber(json.Number("1.5")) != 0 {
		t.Fatal("fractional evidence acquired an integer count")
	}
	for _, m := range []*modularMeasurement{newModularMeasurement(), {parentStates: []string{stateFailed}}} {
		if modularObligationOptionalFailure("", m) {
			t.Fatal("failed parent acquired optional-failure proof")
		}
	}
}

func TestModularParentEvidenceRequiresOwnedCompletion(t *testing.T) {
	missing := map[string]any{"selection": map[string]any{"obligations": []any{map[string]any{"obligation_id": "one"}}}}
	m := newModularMeasurement()
	if modularChecks(ModularCase{}, m) {
		t.Fatal("no executable step proved an obligation")
	}
	m.parentIDs = []string{"parent"}
	m.evaluations = []map[string]any{{"commit": map[string]any{"receipt": map[string]any{"ref": "parent"}}, "composition": map[string]any{"disposition": compositionEligible}}}
	if modularChecks(ModularCase{ExpectedCompositions: []string{compositionEligible}}, m) {
		t.Fatal("eligible composition concealed an unconfirmed parent")
	}
	m.resolutions = []modularResolution{{parent: "unrelated", request: missing}}
	if modularNegativeMandatoryCoverage(ModularCase{}, m) {
		t.Fatal("foreign parent proved a coverage failure")
	}
	m.evaluations[0]["composition"] = map[string]any{"disposition": modularConflict}
	if !modularNegativeConflict(ModularCase{}, m) {
		t.Fatal("owned composition conflict was lost")
	}
	if modularNegativeStrictDenial(ModularCase{}, newModularMeasurement()) {
		t.Fatal("missing denial supplied a negative cause")
	}
	if modularFinalSinkEvidence(&modularMeasurement{refusals: 1}, nil) {
		t.Fatal("missing sink evidence proved refusal")
	}
	broken := map[string]any{"request": map[string]any{"context": map[string]any{"invalid": json.RawMessage(`{`)}}}
	if modularIntegrityFailed(broken, nil) {
		t.Fatal("unreadable context supplied an integrity proof")
	}
}

func TestModularOwnerEvidenceRequiresAnExactSuccessfulNativeClaim(t *testing.T) {
	observed := portable.ModularOwnerObservation{EffectID: "effect", Disposition: "applied", ReceiptRef: "receipt", EvidenceRefs: []string{"evidence:one"}}
	for _, records := range []map[string]modularOwnerRecord{
		{},
		{"receipt": {state: stateFailed}},
		{"receipt": {state: stateSucceeded, inject: false}},
		{"receipt": {state: stateSucceeded, inject: true}},
	} {
		if modularOwnerHolds("inject", "effect", "applied", observed, records) {
			t.Fatal("missing, failed or unlinked native owner established an effect")
		}
	}
	m := newModularMeasurement()
	if modularEffectEvidenceChecks("inject", m, nil) {
		t.Fatal("absent outcomes established effect evidence")
	}
	m.outcomes["effect"] = "applied"
	m.observations = []portable.ModularOwnerObservation{observed, observed}
	if modularEffectEvidenceChecks("inject", m, nil) {
		t.Fatal("duplicate owner observations were accepted")
	}
}
