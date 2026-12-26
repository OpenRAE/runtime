package control

import (
	"encoding/json"
	"maps"
	"slices"

	"github.com/OpenRAE/rae/implementations/go/base/fault"
	"github.com/OpenRAE/rae/implementations/go/contract/binding"
	runtimecontract "github.com/OpenRAE/rae/implementations/go/contract/runtime"
	"github.com/OpenRAE/runtime/implementations/go/runtime/provider"
)

const (
	realizationEnvelopeKey       = "realization_envelope"
	teardownEnvelopeMismatchCode = "teardown-realization-envelope-mismatch"
)

type planResultAuthority struct {
	domain     string
	envelope   any
	operations map[string]any
	reported   map[string]bool
	success    bool
}

func planResultMatches(plan any, prior binding.RuntimeSnapshotV1, result runtimecontract.ApplyResult) bool {
	var domain string
	switch plan.(type) {
	case binding.ProvisioningPlanV1:
		domain = provisioningDomain
	case binding.OrchestrationPlanV1:
		domain = orchestrationDomain
	case binding.EvaluationPlanV1:
		domain = evaluationDomain
	default:
		return true
	}
	submitted, planErr := transportObject(plan)
	previous, priorErr := transportObject(prior)
	next, resultErr := transportObject(result.Snapshot)
	if planErr != nil || priorErr != nil || resultErr != nil {
		return false
	}
	authority := planResultAuthority{domain: domain, envelope: submitted[realizationEnvelopeKey], operations: make(map[string]any),
		reported: addressSet(result.ChangedAddresses), success: result.Success}
	operations, _ := submitted["operations"].([]any)
	for _, raw := range operations {
		operation, _ := raw.(map[string]any)
		address, _ := operation["address"].(string)
		authority.operations[address] = operation
	}
	return authority.admits(previous, next)
}

// refusedEffect names the reason for a result that resultMatches refused. A
// teardown with a different envelope has its own reason.
func (effect effectRequest) refusedEffect(previous binding.RuntimeSnapshotV1, result runtimecontract.ApplyResult, refused settlement) settlement {
	plan, ok := effect.teardownPlan()
	if !ok || len(effect.plannedDeletions()) == 0 || !envelopeRefused(plan, previous, result.Snapshot) {
		return refused
	}
	return effectRefusal(stateIndeterminate, teardownEnvelopeMismatchCode,
		"The teardown result names a realization envelope that the plan did not select. The state of the planned deletions is unknown.")
}

// recordUncertainDeletions applies to each terminal commit of an operation
// without an admitted result. The backend can already have made the planned
// deletions, so the snapshot must not record these resources as live. The
// record supplies the addresses, thus the rule also applies after a restart.
func recordUncertainDeletions(previous binding.RuntimeSnapshotV1, original provider.OperationRecord, outcome settlement) (settlement, error) {
	if outcome.state != stateIndeterminate || outcome.applied != nil {
		return outcome, nil
	}
	uncertain, marked, err := uncertainTeardown(provider.OperationData(original).PlannedDeletions, previous)
	if err != nil {
		return settlement{}, err
	}
	if len(marked) != 0 {
		outcome.applied = &runtimecontract.ApplyResult{Snapshot: uncertain, ChangedAddresses: marked}
	}
	return outcome, nil
}

func (effect effectRequest) teardownPlan() (binding.ProvisioningPlanV1, bool) {
	plan, ok := effect.plan.(binding.ProvisioningPlanV1)
	return plan, ok && !effect.isInventoryRefresh()
}

func envelopeRefused(plan binding.ProvisioningPlanV1, previous, next binding.RuntimeSnapshotV1) bool {
	submitted, planErr := transportObject(plan)
	before, priorErr := transportObject(previous)
	after, resultErr := transportObject(next)
	if planErr != nil || priorErr != nil || resultErr != nil {
		return false
	}
	authority := planResultAuthority{domain: provisioningDomain, envelope: submitted[realizationEnvelopeKey]}
	return !sameSnapshotField(before[realizationEnvelopeKey], after[realizationEnvelopeKey]) &&
		!authority.admitsField(realizationEnvelopeKey, before[realizationEnvelopeKey], after[realizationEnvelopeKey])
}

// plannedDeletions gives the addresses that the plan deletes, in ascending order.
func (effect effectRequest) plannedDeletions() []string {
	plan, ok := effect.teardownPlan()
	if !ok {
		return nil
	}
	operations, _ := plan.Operations.Value()
	var addresses []string
	for _, operation := range operations {
		if action, _ := operation.Action.Value(); action == actionDelete {
			address, _ := operation.Address.Value()
			addresses = append(addresses, address)
		}
	}
	slices.Sort(addresses)
	return slices.Compact(addresses)
}

// withPlannedDeletions keeps the planned deletions in the claim before dispatch.
//
//nolint:ireturn // Store records use the provider-owned sealed interface.
func (effect effectRequest) withPlannedDeletions(candidate provider.OperationRecord) (provider.OperationRecord, error) {
	addresses := effect.plannedDeletions()
	if len(addresses) == 0 {
		return candidate, nil
	}
	data := provider.OperationData(candidate)
	data.PlannedDeletions = addresses
	return provider.NewOperationRecord(data)
}

// uncertainTeardown gives the predecessor with an indeterminate status on each
// entry at the planned addresses. It also gives the addresses of these entries.
func uncertainTeardown(planned []string, previous binding.RuntimeSnapshotV1) (binding.RuntimeSnapshotV1, []string, error) {
	accepted, _ := previous.Entries.Value()
	var addresses []string
	for _, address := range planned {
		if accepted[address] != nil {
			addresses = append(addresses, address)
		}
	}
	if len(addresses) == 0 {
		return previous, nil, nil
	}
	next, err := isolatedSnapshot(previous)
	if err != nil {
		return binding.RuntimeSnapshotV1{}, nil, err
	}
	entries, _ := next.Entries.Value()
	for _, address := range addresses {
		entries[address], err = indeterminateEntry(entries[address])
		if err != nil {
			return binding.RuntimeSnapshotV1{}, nil, err
		}
	}
	return next, addresses, setField(&next.Entries, entries)
}

func indeterminateEntry(raw json.RawMessage) (json.RawMessage, error) {
	var entry map[string]json.RawMessage
	if err := json.Unmarshal(raw, &entry); err != nil {
		return nil, err
	}
	entry[keyStatus] = json.RawMessage(`"` + stateIndeterminate + `"`)
	return json.Marshal(entry)
}

// checkTeardownRecord runs before the claim is durable, so that recovery can
// always settle the claim. It makes sure that the store can record a refusal of the
// teardown. The marked predecessor can be larger than the accepted one.
func (p *runtimeOwner) checkTeardownRecord(effect effectRequest, baseline binding.RuntimeSnapshotV1) error {
	uncertain, addresses, err := uncertainTeardown(effect.plannedDeletions(), baseline)
	if err == nil && len(addresses) != 0 {
		_, err = p.checkedSnapshot(uncertain)
	}
	if err != nil {
		return fault.New(fault.Conflict, "runtime-teardown-record-unavailable", nil)
	}
	return nil
}

// establishedAddresses gives the entries whose state the result establishes. A
// reported address is only a claim. The provisioning plan must also change it.
func (effect effectRequest) establishedAddresses(result runtimecontract.ApplyResult) []string {
	plan, ok := effect.teardownPlan()
	if !ok {
		return nil
	}
	var established []string
	reported := addressSet(result.ChangedAddresses)
	operations, _ := plan.Operations.Value()
	for _, operation := range operations {
		action, _ := operation.Action.Value()
		address, _ := operation.Address.Value()
		if action != actionUnchanged && reported[address] {
			established = append(established, address)
		}
	}
	return established
}

// keepUncertainEntries keeps the indeterminate status of each provisioning entry
// that the result does not establish. It refuses a result that removes such an
// entry or replaces it with a different resource. Other domains own their status.
// The second value tells if the result lost a status.
func (p *runtimeOwner) keepUncertainEntries(previous, next binding.RuntimeSnapshotV1, established []string) (binding.RuntimeSnapshotV1, bool, error) {
	before, _ := previous.Entries.Value()
	after, _ := next.Entries.Value()
	authorized := addressSet(established)
	kept := make(map[string]json.RawMessage)
	for address, raw := range before {
		resource := uncertainResourceOf(raw)
		if authorized[address] || !resource.uncertain() {
			continue
		}
		proposed := uncertainResourceOf(after[address])
		if proposed.Domain != resource.Domain || proposed.ResourceType != resource.ResourceType {
			return binding.RuntimeSnapshotV1{}, true, invalidCommand()
		}
		if proposed.uncertain() {
			continue
		}
		entry, err := indeterminateEntry(after[address])
		if err != nil {
			return binding.RuntimeSnapshotV1{}, true, err
		}
		kept[address] = entry
	}
	if len(kept) == 0 {
		return next, false, nil
	}
	entries := maps.Clone(after)
	maps.Copy(entries, kept)
	if err := setField(&next.Entries, entries); err != nil {
		return binding.RuntimeSnapshotV1{}, true, err
	}
	_, err := p.checkedSnapshot(next)
	return next, true, err
}

// checkUncertainEntries is the last check before each terminal commit. Admission
// must already have kept the indeterminate entries, so a loss here is a fault.
func (p *runtimeOwner) checkUncertainEntries(previous binding.RuntimeSnapshotV1, outcome settlement) error {
	if outcome.applied == nil {
		return nil
	}
	_, lost, err := p.keepUncertainEntries(previous, outcome.applied.Snapshot, outcome.established)
	if err != nil || lost {
		return executionEvidenceMismatch()
	}
	return nil
}

func addressSet(addresses []string) map[string]bool {
	set := make(map[string]bool, len(addresses))
	for _, address := range addresses {
		set[address] = true
	}
	return set
}

// uncertainResource has the identity and the status of a snapshot entry. An
// absent entry has no identity.
type uncertainResource struct {
	Domain       string `json:"domain"`
	ResourceType string `json:"resource_type"`
	Status       string `json:"status"`
}

func uncertainResourceOf(raw json.RawMessage) uncertainResource {
	var resource uncertainResource
	if json.Unmarshal(raw, &resource) != nil {
		return uncertainResource{}
	}
	return resource
}

func (resource uncertainResource) uncertain() bool {
	return resource.Domain == provisioningDomain && resource.Status == stateIndeterminate
}

func (authority planResultAuthority) admits(before, after map[string]any) bool {
	previous, _ := before["entries"].(map[string]any)
	next, _ := after["entries"].(map[string]any)
	for address := range planResultKeys(previous, next, authority.operations) {
		old, _ := previous[address].(map[string]any)
		newEntry, _ := next[address].(map[string]any)
		if !authority.admitsEntry(address, old, newEntry) {
			return false
		}
	}
	for field := range planResultKeys(before, after) {
		if field != "entries" && !sameSnapshotField(before[field], after[field]) && !authority.admitsField(field, before[field], after[field]) {
			return false
		}
	}
	for address := range authority.reported {
		if !authority.changesAddress(address) {
			return false
		}
	}
	return true
}

func (authority planResultAuthority) admitsEntry(address string, before, after map[string]any) bool {
	operation, _ := authority.operations[address].(map[string]any)
	action, _ := operation["action"].(string)
	changed := !sameResourceEntry(before, after)
	if action == "" {
		return !changed && !authority.reported[address]
	}
	if after != nil && !plannedEntryMatches(address, authority.domain, operation, after) {
		return false
	}
	if action == actionUnchanged {
		return (!authority.success || before != nil) && !changed && !authority.reported[address]
	}
	if authority.success && !completesPlannedEntry(action, before != nil, after != nil) {
		return false
	}
	return authority.reported[address] == (changed || authority.success)
}

func sameResourceEntry(before, after map[string]any) bool {
	if before == nil || after == nil {
		return before == nil && after == nil
	}
	for field := range planResultKeys(before, after) {
		if field != keyStatus && !sameSnapshotField(before[field], after[field]) {
			return false
		}
	}
	return true
}

func plannedEntryMatches(address, domain string, operation, entry map[string]any) bool {
	if entry["address"] != address || entry[keyDomain] != domain || entry["resource_type"] != operation["resource_type"] {
		return false
	}
	for _, field := range []string{keyOrderingDependencies, keyRefreshDependencies, "profile_bindings"} {
		if !sameSnapshotField(operation[field], entry[field]) {
			return false
		}
	}
	planned, _ := operation[keyPayload].(map[string]any)
	actual, _ := entry[keyPayload].(map[string]any)
	return sameWire(planned["name"], actual["name"])
}

func completesPlannedEntry(action string, existed, exists bool) bool {
	switch action {
	case "create":
		return !existed && exists
	case "update":
		return existed && exists
	case actionDelete:
		return existed && !exists
	default:
		return false
	}
}

func (authority planResultAuthority) admitsField(field string, before, after any) bool {
	switch field {
	case realizationEnvelopeKey:
		// A plan without an envelope lets the backend record its declared identity.
		return authority.domain == provisioningDomain && (authority.envelope == nil || sameWire(authority.envelope, after))
	case "realization_observations":
		return authority.domain == provisioningDomain
	case evaluationResultsKey, evaluationHistoryKey, propositionTruthResultsKey:
		if authority.domain != evaluationDomain {
			return false
		}
	case orchestrationResultsKey, orchestrationHistoryKey:
		if authority.domain != orchestrationDomain {
			return false
		}
	default:
		return false
	}
	previous, _ := before.(map[string]any)
	next, _ := after.(map[string]any)
	for address := range planResultKeys(previous, next) {
		if !sameWire(previous[address], next[address]) && (!authority.changesAddress(address) || !authority.reported[address]) {
			return false
		}
	}
	return true
}

func (authority planResultAuthority) changesAddress(address string) bool {
	operation, _ := authority.operations[address].(map[string]any)
	action, _ := operation["action"].(string)
	return action != "" && action != actionUnchanged
}

func planResultKeys(sets ...map[string]any) map[string]struct{} {
	keys := make(map[string]struct{})
	for _, set := range sets {
		for key := range set {
			keys[key] = struct{}{}
		}
	}
	return keys
}

func sameSnapshotField(before, after any) bool {
	return sameWire(before, after) || before == nil && emptySnapshotCollection(after) || after == nil && emptySnapshotCollection(before)
}

func emptySnapshotCollection(value any) bool {
	switch collection := value.(type) {
	case []any:
		return len(collection) == 0
	case map[string]any:
		return len(collection) == 0
	default:
		return false
	}
}
