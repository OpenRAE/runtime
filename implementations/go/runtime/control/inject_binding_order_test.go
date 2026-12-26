package control

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/OpenRAE/rae/implementations/go/contract/binding"
	"github.com/OpenRAE/runtime/implementations/go/runtime/provider"
)

type failingInjectResolver struct {
	err   error
	calls int
}

func (r *failingInjectResolver) Admit(_ context.Context, _ binding.InjectTriggerRequestV1,
	_ provider.OperationAdmissionContext, _ string, _ int64, _ binding.RuntimeSnapshotV1) (InjectAdmission, error) {
	r.calls++
	return InjectAdmission{}, r.err
}

func (r *failingInjectResolver) Revalidate(context.Context, binding.InjectOccurrenceV1, binding.RuntimeSnapshotV1) error {
	return nil
}

func (r *failingInjectResolver) ResolveOutcome(context.Context, binding.InjectOccurrenceV1,
	binding.BackendOperationRequestV1, binding.BackendOperationResponseV1) (ResolvedInjectOutcome, error) {
	return ResolvedInjectOutcome{}, nil
}

func TestRuntimeInjectRefusesUnrecordedBinding(t *testing.T) {
	const (
		absentBinding    = "orchestration.inject-binding.ghost.release"
		absentNode       = "provision.node.ghost"
		secondAbsentBind = "orchestration.inject-binding.phantom.release"
		secondAbsentNode = "provision.node.phantom"
		validBinding     = "orchestration.inject-binding.host.release"
		validNode        = "provision.node.host"
		genericAddress   = "/runtime.control-plane.inject"
		sentinelKey      = "sentinel-key-not-in-diagnostic"
		sentinelErrText  = "sentinel-resolver-secret"
	)

	cases := []struct {
		name        string
		mutate      func(map[string]any)
		setup       func(*runtimeOwner, binding.InjectTriggerRequestV1) *failingInjectResolver
		wantAddress string
		forbidden   []string
	}{
		{
			name: "absent binding",
			mutate: func(raw map[string]any) {
				raw["request_key"] = sentinelKey
				raw["bindings"] = []map[string]any{{
					"binding": absentBinding, "node": absentNode, "instance": "ghost-1", "revision": "realization-r1",
				}}
			},
			wantAddress: pointerAddress(absentBinding),
			forbidden:   []string{sentinelKey, sentinelErrText},
		},
		{
			name: "mixed valid and absent bindings",
			mutate: func(raw map[string]any) {
				raw["bindings"] = []map[string]any{
					{"binding": validBinding, "node": validNode, "instance": "host-1", "revision": "realization-r1"},
					{"binding": absentBinding, "node": absentNode, "instance": "ghost-1", "revision": "realization-r1"},
				}
			},
			wantAddress: pointerAddress(absentBinding),
			forbidden:   []string{sentinelKey, sentinelErrText},
		},
		{
			name: "multiple absent bindings follow request order",
			mutate: func(raw map[string]any) {
				raw["bindings"] = []map[string]any{
					{"binding": secondAbsentBind, "node": secondAbsentNode, "instance": "phantom-1", "revision": "realization-r1"},
					{"binding": absentBinding, "node": absentNode, "instance": "ghost-1", "revision": "realization-r1"},
				}
			},
			wantAddress: pointerAddress(secondAbsentBind),
			forbidden:   []string{sentinelKey, sentinelErrText},
		},
		{
			name: "resolver error cannot mask unrecorded binding",
			mutate: func(raw map[string]any) {
				raw["bindings"] = []map[string]any{{
					"binding": absentBinding, "node": absentNode, "instance": "ghost-1", "revision": "realization-r1",
				}}
			},
			setup: func(owner *runtimeOwner, _ binding.InjectTriggerRequestV1) *failingInjectResolver {
				failing := &failingInjectResolver{err: errors.New(sentinelErrText)}
				owner.inject = failing
				return failing
			},
			wantAddress: pointerAddress(absentBinding),
			forbidden:   []string{sentinelKey, sentinelErrText},
		},
		{
			name: "unavailable plan keeps generic diagnostic",
			mutate: func(raw map[string]any) {
				raw["bindings"] = []map[string]any{{
					"binding": absentBinding, "node": absentNode, "instance": "ghost-1", "revision": "realization-r1",
				}}
			},
			setup: func(owner *runtimeOwner, base binding.InjectTriggerRequestV1) *failingInjectResolver {
				pin, _ := base.Plan.Value()
				digest, _ := pin.Digest.Value()
				owner.injectPlans.Delete(digest)
				return nil
			},
			wantAddress: genericAddress,
			forbidden:   []string{absentBinding, sentinelErrText},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runRefusedBindingCase(t, tc.mutate, tc.setup, tc.wantAddress, tc.forbidden)
		})
	}
}

func runRefusedBindingCase(
	t *testing.T,
	mutate func(map[string]any),
	setup func(*runtimeOwner, binding.InjectTriggerRequestV1) *failingInjectResolver,
	wantAddress string,
	forbidden []string,
) {
	t.Helper()
	owner, store, plan := plannerRuntimeSource(t, releaseFixtureSource)
	fixture, base := prepareReleaseFixture(t, owner, plan)
	installReleaseFixture(t, owner, store, fixture)
	var failing *failingInjectResolver
	if setup != nil {
		failing = setup(owner, base)
	}
	revision := store.snapshot.Revision
	providerFixture, ok := owner.target.components.Operations.(*releaseProviderFixture)
	if !ok {
		t.Fatal("release provider fixture is not installed")
	}

	req := cloneInjectRequest(t, base, mutate)
	receipt, err := owner.SubmitInject(t.Context(), startupIdentity("operator"), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	assertRefusedInjectDiagnostic(t, receipt, wantAddress, forbidden...)
	assertNoInjectDispatchOrMutation(t, fixture, failing, providerFixture, store, revision)
}

func assertNoInjectDispatchOrMutation(
	t *testing.T,
	fixture *releaseResolverFixture,
	failing *failingInjectResolver,
	providerFixture *releaseProviderFixture,
	store *startupStore,
	revision int64,
) {
	t.Helper()
	failingCalls := 0
	if failing != nil {
		failingCalls = failing.calls
	}
	if fixture.admitted != 0 || failingCalls != 0 || providerFixture.starts != 0 ||
		store.snapshot.Revision != revision || len(store.records) != 0 || len(store.events) != 0 {
		t.Fatalf("refused binding mutated state or dispatched: admitted=%d failing=%d starts=%d rev=%d records=%d events=%d",
			fixture.admitted, failingCalls, providerFixture.starts, store.snapshot.Revision, len(store.records), len(store.events))
	}
}

// orderHeadFixture holds a runtime with one admitted inject claim.
type orderHeadFixture struct {
	owner              *runtimeOwner
	store              *startupStore
	resolver           *releaseResolverFixture
	operations         *releaseProviderFixture
	actor              Identity
	base               binding.InjectTriggerRequestV1
	firstID            string
	firstRecordJSON    []byte
	revisionAfterFirst int64
}

// orderHeadClaim identifies a later claim and the head that it expects.
type orderHeadClaim struct {
	requestKey  string
	occurrence  string
	slot        string
	predecessor string
}

func TestRuntimeInjectRejectsStaleOrForkedHead(t *testing.T) {
	owner, store, plan := plannerRuntimeSource(t, releaseFixtureSource)
	fixture, firstReq := prepareReleaseFixture(t, owner, plan)
	installReleaseFixture(t, owner, store, fixture)
	actor := startupIdentity("operator")
	providerFixture, ok := owner.target.components.Operations.(*releaseProviderFixture)
	if !ok {
		t.Fatal("release provider fixture is not installed")
	}

	firstID, firstRecordJSON := admitFirstInjectClaim(t, owner, store, actor, providerFixture, firstReq)
	claims := orderHeadFixture{
		owner: owner, store: store, resolver: fixture, operations: providerFixture, actor: actor, base: firstReq,
		firstID: firstID, firstRecordJSON: firstRecordJSON, revisionAfterFirst: store.snapshot.Revision,
	}
	headAfterFirst := expectedInjectOrderHead(t, firstReq, 1)

	for _, tc := range []struct {
		name  string
		claim orderHeadClaim
	}{
		{
			name: "unrelated opaque predecessor at next position",
			claim: orderHeadClaim{
				requestKey:  "stale-head-request",
				occurrence:  "stale-head-occurrence",
				slot:        "notice-slot-stale",
				predecessor: "sha256:0000000000000000000000000000000000000000000000000000000000000000",
			},
		},
		{
			name: "forked claim reusing consumed genesis head",
			claim: orderHeadClaim{
				requestKey:  "forked-genesis-request",
				occurrence:  "forked-genesis-occurrence",
				slot:        "notice-slot-fork",
				predecessor: injectOrderGenesis,
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			claims.assertRejected(t, tc.claim)
		})
	}

	t.Run("valid successor succeeds after rejected heads", func(t *testing.T) {
		claims.assertValidSuccessor(t, headAfterFirst)
	})
}

func admitFirstInjectClaim(
	t *testing.T,
	owner *runtimeOwner,
	store *startupStore,
	actor Identity,
	providerFixture *releaseProviderFixture,
	firstReq binding.InjectTriggerRequestV1,
) (string, []byte) {
	t.Helper()
	firstReceipt, err := owner.SubmitInject(t.Context(), actor, firstReq)
	if err != nil {
		t.Fatalf("first valid inject failed: %v", err)
	}
	if accepted, _ := firstReceipt.Accepted.Value(); !accepted {
		t.Fatalf("first valid inject was refused: %+v", firstReceipt)
	}
	firstID, _ := firstReceipt.OperationId.Value()
	if store.records[firstID] == nil || providerFixture.starts != 1 {
		t.Fatalf("first claim was not persisted and dispatched: starts=%d records=%d", providerFixture.starts, len(store.records))
	}
	return firstID, append([]byte(nil), store.records[firstID].JSON()...)
}

func (f orderHeadFixture) assertRejected(t *testing.T, claim orderHeadClaim) {
	t.Helper()
	f.resolver.cut["order"] = map[string]any{"predecessor": claim.predecessor, "position": 2}
	req := nextOrderInjectRequest(t, f.base, claim)
	_, err := f.owner.SubmitInject(t.Context(), f.actor, req)
	if !errors.Is(err, provider.ErrConflict) {
		t.Fatalf("got err=%v, want provider.ErrConflict", err)
	}
	if len(f.store.records) != 1 || !bytes.Equal(f.store.records[f.firstID].JSON(), f.firstRecordJSON) ||
		f.store.snapshot.Revision != f.revisionAfterFirst || f.operations.starts != 1 {
		t.Fatalf("rejected head claim altered state or dispatched: records=%d rev=%d starts=%d",
			len(f.store.records), f.store.snapshot.Revision, f.operations.starts)
	}
}

func (f orderHeadFixture) assertValidSuccessor(t *testing.T, headAfterFirst string) {
	t.Helper()
	f.resolver.cut["order"] = map[string]any{"predecessor": headAfterFirst, "position": 2}
	nextReq := nextOrderInjectRequest(t, f.base, orderHeadClaim{
		requestKey: "valid-second-request", occurrence: "valid-second-occurrence", slot: "notice-slot-2", predecessor: headAfterFirst,
	})
	secondReceipt, err := f.owner.SubmitInject(t.Context(), f.actor, nextReq)
	if err != nil {
		t.Fatalf("valid successor failed: %v", err)
	}
	if accepted, _ := secondReceipt.Accepted.Value(); !accepted {
		t.Fatalf("valid successor was refused: %+v", secondReceipt)
	}
	secondID, _ := secondReceipt.OperationId.Value()
	if secondID == "" || secondID == f.firstID || len(f.store.records) != 2 || f.operations.starts != 2 {
		t.Fatalf("valid successor did not persist and dispatch cleanly: id=%q records=%d starts=%d",
			secondID, len(f.store.records), f.operations.starts)
	}
	if !bytes.Equal(f.store.records[f.firstID].JSON(), f.firstRecordJSON) {
		t.Fatal("valid successor altered the first retained record")
	}
	state, _ := f.store.records[secondID].Status().State.Value()
	if state != stateSucceeded {
		t.Fatalf("valid successor state=%q, want %q", state, stateSucceeded)
	}
}

func nextOrderInjectRequest(t *testing.T, base binding.InjectTriggerRequestV1, claim orderHeadClaim) binding.InjectTriggerRequestV1 {
	t.Helper()
	return cloneInjectRequest(t, base, func(raw map[string]any) {
		raw["request_key"] = claim.requestKey
		raw["occurrence_id"] = claim.occurrence
		raw["expected_head"] = claim.predecessor
		placement, _ := raw["placement"].(map[string]any)
		placement["slot"] = claim.slot
	})
}

func cloneInjectRequest(t *testing.T, base binding.InjectTriggerRequestV1, mutate func(map[string]any)) binding.InjectTriggerRequestV1 {
	t.Helper()
	rawBytes, err := json.Marshal(base)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(rawBytes, &raw); err != nil {
		t.Fatal(err)
	}
	mutate(raw)
	var out binding.InjectTriggerRequestV1
	if err := encodeTo(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func assertRefusedInjectDiagnostic(t *testing.T, receipt binding.OperationReceiptV1, wantAddress string, forbidden ...string) {
	t.Helper()
	accepted, present := receipt.Accepted.Value()
	if !present || accepted {
		t.Fatalf("receipt was not refused: accepted=%v present=%v", accepted, present)
	}
	rawDiagnostics, present := receipt.Diagnostics.Value()
	if !present {
		t.Fatal("refused receipt omitted diagnostics")
	}
	encodedDiagnostics, err := json.Marshal(rawDiagnostics)
	if err != nil {
		t.Fatalf("failed to encode diagnostics: %v", err)
	}
	var diagnostics []portableDiagnostic
	if err := json.Unmarshal(encodedDiagnostics, &diagnostics); err != nil {
		t.Fatalf("failed to decode diagnostics: %v", err)
	}
	if len(diagnostics) != 1 {
		t.Fatalf("got %d diagnostics, want 1: %+v", len(diagnostics), diagnostics)
	}
	got := diagnostics[0]
	const wantMessage = "The authored inject, target, admission or execution contract could not be admitted."
	if got.Code != "runtime.inject.admission-refused" || got.Domain != runtimeDomain ||
		got.Severity != severityError || got.Address != wantAddress || got.Message != wantMessage {
		t.Fatalf("unexpected diagnostic: got %+v, want address %q", got, wantAddress)
	}
	assertNoSentinelLeak(t, encodedDiagnostics, forbidden)
}

func assertNoSentinelLeak(t *testing.T, encoded []byte, forbidden []string) {
	t.Helper()
	text := string(encoded)
	for _, secret := range forbidden {
		if secret != "" && strings.Contains(text, secret) {
			t.Fatalf("diagnostic disclosed forbidden sentinel %q: %s", secret, text)
		}
	}
}

func expectedInjectOrderHead(t *testing.T, request binding.InjectTriggerRequestV1, position int64) string {
	t.Helper()
	schemas, err := supervisionSchemas()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	defaulted, err := schemas.Defaulted("inject-trigger-request-v1", raw, snapshotLimits())
	if err != nil {
		t.Fatal(err)
	}
	requestDigest, err := commitmentOf(defaulted)
	if err != nil {
		t.Fatal(err)
	}
	head, err := commitmentOf(map[string]any{
		"domain":   "raes.inject-order-head/v1",
		"request":  requestDigest,
		"position": position,
	})
	if err != nil {
		t.Fatal(err)
	}
	return head
}

func TestInjectPlanBindingResolution(t *testing.T) {
	const (
		injectAddr  = "orchestration.inject.release"
		bindingAddr = "orchestration.inject-binding.host.release"
	)
	owner, _, plan := plannerRuntimeSource(t, releaseFixtureSource)
	_, baseReq := prepareReleaseFixture(t, owner, plan)
	basePlan := plan.Orchestration()

	cases := []struct {
		name           string
		targetAddress  string
		mutateOp       func(map[string]any)
		wantOK         bool
		wantUnresolved string
	}{
		{
			name:   "valid plan resolves binding",
			wantOK: true,
		},
		{
			name:          "wrong resource type reports unresolved binding",
			targetAddress: bindingAddr,
			mutateOp: func(op map[string]any) {
				op["resource_type"] = "other-resource"
			},
			wantUnresolved: bindingAddr,
		},
		{
			name:          "mismatched node_address reports unresolved binding",
			targetAddress: bindingAddr,
			mutateOp: func(op map[string]any) {
				payload, _ := op["payload"].(map[string]any)
				payload["node_address"] = "provision.node.other"
			},
			wantUnresolved: bindingAddr,
		},
		{
			name:          "mismatched spec.inject_address reports unresolved binding",
			targetAddress: bindingAddr,
			mutateOp: func(op map[string]any) {
				payload, _ := op["payload"].(map[string]any)
				spec, _ := payload["spec"].(map[string]any)
				spec["inject_address"] = "orchestration.inject.other"
			},
			wantUnresolved: bindingAddr,
		},
		{
			name:          "missing inject source stays generic",
			targetAddress: injectAddr,
			mutateOp: func(op map[string]any) {
				payload, _ := op["payload"].(map[string]any)
				spec, _ := payload["spec"].(map[string]any)
				spec["source"] = nil
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			candidate := basePlan
			if tc.mutateOp != nil {
				candidate = clonePlanWithOpMutation(t, basePlan, tc.targetAddress, tc.mutateOp)
			}
			ok, unresolved := resolveInjectPlanTargets(candidate, baseReq)
			if ok != tc.wantOK || unresolved != tc.wantUnresolved {
				t.Fatalf("got (%v, %q), want (%v, %q)", ok, unresolved, tc.wantOK, tc.wantUnresolved)
			}
		})
	}
}

func clonePlanWithOpMutation(
	t *testing.T,
	base binding.OrchestrationPlanV1,
	targetAddress string,
	mutate func(map[string]any),
) binding.OrchestrationPlanV1 {
	t.Helper()
	rawBytes, err := json.Marshal(base)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(rawBytes, &doc); err != nil {
		t.Fatal(err)
	}
	rawOps, _ := doc["operations"].([]any)
	mutated := false
	for _, item := range rawOps {
		op, _ := item.(map[string]any)
		if op["address"] == targetAddress {
			mutate(op)
			mutated = true
		}
	}
	if !mutated {
		t.Fatalf("no plan operation with address %q to mutate", targetAddress)
	}
	var out binding.OrchestrationPlanV1
	if err := encodeTo(doc, &out); err != nil {
		t.Fatal(err)
	}
	return out
}
