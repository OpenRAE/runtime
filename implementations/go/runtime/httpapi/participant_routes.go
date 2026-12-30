package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path"
	"strconv"
	"sync"

	"github.com/OpenRAE/rae/implementations/go/base/address"
	"github.com/OpenRAE/rae/implementations/go/base/fault"
	"github.com/OpenRAE/rae/implementations/go/base/ingress"
	"github.com/OpenRAE/rae/implementations/go/contract/admission"
	"github.com/OpenRAE/rae/implementations/go/contract/binding"
	runtimecontract "github.com/OpenRAE/rae/implementations/go/contract/runtime"
	"github.com/OpenRAE/runtime/implementations/go/runtime/control"
)

const participantPath = "/participants/{participant_address}"
const participantOperationPath = "/operations/{operation_id}"
const cancellationDispatchRoute = "POST " + participantOperationPath + "/participant-cancellation/dispatch"
const injectTriggerRoute = "POST /injects/trigger"
const executionPath = "/participant-executions/{execution_scope_ref}"
const executionControlRoute = "POST " + executionPath + "/control"
const resetAction = "reset"

type routeContext struct {
	plane         control.ControlPlane
	service       control.ParticipantService
	identity      requestIdentity
	governedViews bool
}
type routeFunc func(routeContext, *http.Request, []byte) (any, string, int, error)
type octetBody []byte

var httpValidator = sync.OnceValues(admission.New) //nolint:gochecknoglobals // Immutable compiled data or a synchronized process-level cache.

func participantRoutes() map[string]routeFunc {
	return map[string]routeFunc{
		"GET " + participantPath + "/status":                            participantRead("get_participant_status_view", readParticipantStatus),
		"GET " + participantPath + "/context":                           participantContext,
		"GET " + participantPath + "/episodes/{episode_id}/history":     participantRead("get_participant_history_view", readParticipantHistory),
		"POST " + participantPath + "/control-occurrences":              participantControl,
		"POST " + participantPath + "/episodes/initialize":              participantEpisode,
		"POST " + participantPath + "/episodes/reset":                   participantEpisode,
		"POST " + participantPath + "/episodes/restart":                 participantEpisode,
		"POST " + participantPath + "/episodes/terminate":               participantEpisode,
		"POST /injects/deliver":                                         injectSubmission("participant-inject-application-v1", deliveryKey, control.ControlPlane.DeliverParticipantInject, participantConflictStatus),
		"GET " + participantOperationPath + "/inject-delivery":          injectRead(control.ControlPlane.InjectDelivery),
		"GET " + participantOperationPath + "/participant-cancellation": participantCancellation(control.ControlPlane.ParticipantCancellationStatus),
		cancellationDispatchRoute:                                       participantCancellation(control.ControlPlane.DispatchParticipantCancellation),
	}
}

// refusalStatus maps a runtime error to its HTTP status. It returns an error
// that has no refusal category unchanged.
type refusalStatus func(error) (int, error)

// runtimeResult gives the response of one runtime call.
func runtimeResult(body any, err error, refusal refusalStatus) (any, string, int, error) {
	status, err := refusal(err)
	return body, "", status, err
}

// submit sends one command under the retry key of the request.
func (f routeContext) submit(r *http.Request, command control.Command) (binding.OperationReceiptV1, error) {
	return f.plane.Submit(r.Context(), f.identity, control.Request{Command: command, IdempotencyKey: r.Header.Get(idempotencyKeyHeader)})
}

// commandResult submits a built command. A build error is a refusal.
func (f routeContext) commandResult(r *http.Request, command control.Command, buildErr error, refusal refusalStatus) (any, string, int, error) {
	if buildErr != nil {
		return runtimeResult(nil, buildErr, refusal)
	}
	receipt, err := f.submit(r, command)
	return runtimeResult(receipt, err, refusal)
}

// auditRead records one permitted read.
func (f routeContext) auditRead(r *http.Request, action, operationID string) error {
	return control.RecordAdmissionAudit(r.Context(), f.plane, control.AdmissionAudit{Action: action, Identity: f.identity.ActorRef(), OperationID: operationID, Allowed: true})
}

func participantRuntimeStatus(err error, invalid int) (int, error) {
	if err == nil {
		return http.StatusOK, nil
	}
	category, classified := fault.CategoryOf(err)
	if !classified || budgetExpired(err) {
		return 0, err
	}
	switch category {
	case fault.Authorization:
		return http.StatusForbidden, nil
	case fault.NotFound:
		return http.StatusNotFound, nil
	case fault.Conflict:
		return http.StatusConflict, nil
	case fault.InvalidInput:
		return invalid, nil
	case fault.Operational:
		return http.StatusServiceUnavailable, nil
	case fault.EvidenceIntegrity:
		return http.StatusConflict, nil
	}
	return 0, err
}

func participantConflictStatus(err error) (int, error) {
	return participantRuntimeStatus(err, http.StatusConflict)
}

func participantReadResult[T any](view *T, revision int64, err error) (any, string, int, error) {
	status, err := participantRuntimeStatus(err, http.StatusUnprocessableEntity)
	if status != http.StatusOK {
		return nil, "", status, err
	}
	if view == nil {
		return nil, "", http.StatusNotFound, nil
	}
	return view, strconv.FormatInt(revision, 10), http.StatusOK, nil
}

type participantReader[T any] func(routeContext, *http.Request, string, control.ParticipantViewScope) (*T, int64, error)

// participantRead maps a participant view reader to its route.
func participantRead[T any](action string, read participantReader[T]) routeFunc {
	return func(f routeContext, r *http.Request, _ []byte) (any, string, int, error) {
		participant := r.PathValue("participant_address")
		scope, admissionStatus := f.participantScope(r, participant)
		if admissionStatus != http.StatusOK {
			return participantScopeRefusal(admissionStatus)
		}
		if !address.Valid(participant) {
			return nil, "", http.StatusNotFound, nil
		}
		view, revision, err := read(f, r, participant, scope)
		return auditedParticipantRead(f, r, action, view, revision, err)
	}
}

func readParticipantStatus(f routeContext, r *http.Request, participant string, scope control.ParticipantViewScope) (*binding.ParticipantStatusViewV1, int64, error) {
	return f.service.ReadStatus(r.Context(), f.identity, participant, scope)
}

func readParticipantHistory(f routeContext, r *http.Request, participant string, scope control.ParticipantViewScope) (*binding.ParticipantHistoryViewV1, int64, error) {
	return f.service.ReadHistory(r.Context(), f.identity, participant, r.PathValue("episode_id"), scope)
}

func readParticipantContext(f routeContext, r *http.Request, participant string, scope control.ParticipantViewScope) (*binding.ParticipantContextViewV1, int64, error) {
	query := r.URL.Query()
	request := control.ParticipantContextRequest{
		ViewRef: query.Get("view_ref"), EpisodeID: query.Get("episode_id"),
		DerivationBasisRef: query.Get("derivation_basis_ref"), PayloadRef: query.Get("payload_ref"),
	}
	return f.service.ReadContext(r.Context(), f.identity, participant, request, scope)
}

func participantContext(f routeContext, r *http.Request, raw []byte) (any, string, int, error) {
	if !r.URL.Query().Has("view_ref") {
		return nil, "", http.StatusUnprocessableEntity, nil
	}
	return participantRead("get_participant_context_view", readParticipantContext)(f, r, raw)
}

func (f routeContext) participantScope(r *http.Request, participant string) (control.ParticipantViewScope, int) {
	scope := control.ParticipantViewScope{IdempotencyKey: r.Header.Get(idempotencyKeyHeader)}
	if !f.governedViews {
		return scope, http.StatusOK
	}
	matches := 0
	for _, binding := range f.identity.principal.AudienceSubjects {
		if binding.ParticipantAddress == participant {
			matches++
		}
	}
	switch matches {
	case 0:
		return scope, http.StatusForbidden
	case 1:
		return scope, http.StatusOK
	default:
		return scope, http.StatusConflict
	}
}

func participantScopeRefusal(status int) (any, string, int, error) {
	if status == http.StatusConflict {
		return routeRefusal{detail: "participant audience binding is ambiguous"}, "", status, nil
	}
	return nil, "", status, nil
}

func auditedParticipantRead[T any](f routeContext, r *http.Request, action string, view *T, revision int64, readErr error) (any, string, int, error) {
	if readErr == nil && view != nil {
		if auditErr := f.auditRead(r, action, ""); auditErr != nil {
			return nil, "", 500, auditErr
		}
	}
	return participantReadResult(view, revision, readErr)
}

func participantControl(f routeContext, r *http.Request, raw []byte) (any, string, int, error) {
	limits := ingress.Limits{MaxBytes: 256 << 10, MaxDepth: 16}
	document, err := ingress.Parse(raw, limits, ingress.Object)
	if err != nil {
		var rejected *ingress.Error
		if errors.As(err, &rejected) && rejected.Code == ingress.TooLarge {
			return nil, "", http.StatusRequestEntityTooLarge, nil
		}
		return nil, "", http.StatusUnprocessableEntity, nil
	}
	validator, err := httpValidator()
	if err != nil {
		return nil, "", 0, err
	}
	intent, err := admission.AdmitFragment(validator, admission.ParticipantControlIntent, document, limits)
	if err != nil {
		return nil, "", http.StatusUnprocessableEntity, nil //nolint:nilerr // The HTTP result carries the body refusal.
	}
	receipt, err := f.plane.RecordParticipantControl(r.Context(), f.identity, r.PathValue("participant_address"), intent, nil, r.Header.Get(idempotencyKeyHeader))
	if category, _ := fault.CategoryOf(err); category == fault.Authorization && !budgetExpired(err) {
		return routeRefusal{detail: forbiddenDetail, audit: control.AdmissionAudit{Action: "record_participant_control", Identity: f.identity.ActorRef(), Reason: "forbidden-subject"}}, "", 403, nil
	}
	return runtimeResult(receipt, err, participantConflictStatus)
}

func participantEpisode(f routeContext, r *http.Request, raw []byte) (any, string, int, error) {
	body, err := decodeEpisodeHTTPBody(raw)
	if err != nil {
		return nil, "", http.StatusUnprocessableEntity, nil //nolint:nilerr // The HTTP result carries the body refusal.
	}
	input, status := participantEpisodeInput(path.Base(r.URL.Path), r.PathValue("participant_address"), body)
	if status != http.StatusOK {
		return nil, "", status, nil
	}
	command, err := control.ParticipantCommand(input)
	return f.commandResult(r, command, err, participantConflictStatus)
}

func decodeEpisodeHTTPBody(raw []byte) (map[string]json.RawMessage, error) {
	var body map[string]json.RawMessage
	if len(bytes.TrimSpace(raw)) == 0 {
		return map[string]json.RawMessage{}, nil
	}
	err := json.Unmarshal(raw, &body)
	return body, err
}

func participantEpisodeInput(action, participant string, body map[string]json.RawMessage) (control.ParticipantCommandInput, int) {
	var input control.ParticipantCommandInput
	switch action {
	case "initialize":
		id, valid := episodeID(body)
		if !valid || !episodeFields(body, "episode_id") {
			return input, http.StatusUnprocessableEntity
		}
		input.Initialize = &runtimecontract.EpisodeInitializeRequest{ParticipantAddress: participant, EpisodeID: id}
	case resetAction, "restart":
		return participantEpisodeReplacement(action, participant, body)
	case "terminate":
		reason, reasonValid := episodeString(body, "terminal_reason", "interrupted")
		detail, detailValid := episodeString(body, "detail", "terminated by operator")
		if !reasonValid || !detailValid || !episodeFields(body, "terminal_reason", "detail") {
			return input, http.StatusUnprocessableEntity
		}
		switch reason {
		case "completed", "timed_out", "truncated", "interrupted":
			input.Terminate = &runtimecontract.EpisodeTerminateRequest{ParticipantAddress: participant, TerminalReason: reason, Detail: detail}
		default:
			return input, http.StatusBadRequest
		}
	default:
		return input, http.StatusNotFound
	}
	return input, http.StatusOK
}

func participantEpisodeReplacement(action, participant string, body map[string]json.RawMessage) (control.ParticipantCommandInput, int) {
	var input control.ParticipantCommandInput
	id, idValid := episodeID(body)
	fallback := "reset by operator"
	if action == "restart" {
		fallback = "restarted by operator"
	}
	reason, reasonValid := episodeString(body, "reason", fallback)
	if !idValid || !reasonValid || !episodeFields(body, "episode_id", "reason") {
		return input, http.StatusUnprocessableEntity
	}
	if action == resetAction {
		input.Reset = &runtimecontract.EpisodeResetRequest{ParticipantAddress: participant, EpisodeID: id, Reason: reason}
	} else {
		input.Restart = &runtimecontract.EpisodeRestartRequest{ParticipantAddress: participant, EpisodeID: id, Reason: reason}
	}
	return input, http.StatusOK
}

func episodeFields(body map[string]json.RawMessage, allowed ...string) bool {
	for _, name := range allowed {
		delete(body, name)
	}
	return len(body) == 0
}

func episodeID(body map[string]json.RawMessage) (*string, bool) {
	raw, ok := body["episode_id"]
	if !ok {
		return nil, true
	}
	var id *string
	err := json.Unmarshal(raw, &id)
	return id, err == nil
}

func episodeString(body map[string]json.RawMessage, name, fallback string) (string, bool) {
	raw, ok := body[name]
	if !ok {
		return fallback, true
	}
	var value *string
	if err := json.Unmarshal(raw, &value); err != nil || value == nil {
		return "", false
	}
	return *value, true
}

func deliveryKey(application binding.ParticipantInjectApplicationV1) string {
	key, _ := application.RequestKey.Value()
	return key
}

func triggerKey(request binding.InjectTriggerRequestV1) string {
	key, _ := request.RequestKey.Value()
	return key
}

type injectSubmitter[T, R any] func(control.ControlPlane, context.Context, control.Identity, T) (R, error)

// injectSubmission maps an inject submission to its route. A retry key header
// must match the key in the body.
func injectSubmission[T, R any](contract string, bodyKey func(T) string, submit injectSubmitter[T, R], refusal refusalStatus) routeFunc {
	return func(f routeContext, r *http.Request, raw []byte) (any, string, int, error) {
		var body T
		if status, err := decodePortableBody(raw, contract, &body); status != http.StatusOK {
			return nil, "", status, err
		}
		if retryKeyConflict(r, bodyKey(body)) {
			return nil, "", http.StatusConflict, nil
		}
		receipt, err := submit(f.plane, r.Context(), f.identity, body)
		return runtimeResult(receipt, err, refusal)
	}
}

// decodePortableBody admits a bounded request body under its published
// contract. It returns the HTTP refusal status, or 200 when it admits the body.
func decodePortableBody(raw []byte, contract string, target any) (int, error) {
	limits := ingress.Limits{MaxBytes: 256 << 10, MaxDepth: 16}
	if len(raw) > limits.MaxBytes {
		return http.StatusRequestEntityTooLarge, nil
	}
	validator, err := httpValidator()
	if err != nil {
		return 0, err
	}
	if validator.CheckPortable(contract, raw, limits) != nil {
		return http.StatusUnprocessableEntity, nil //nolint:nilerr // The HTTP result carries the body refusal.
	}
	if err := json.Unmarshal(raw, target); err != nil {
		return 0, err
	}
	return http.StatusOK, nil
}

// retryKeyConflict reports a retry key header that differs from the body key.
func retryKeyConflict(r *http.Request, key string) bool {
	keys := r.Header.Values(idempotencyKeyHeader)
	return len(keys) != 0 && keys[0] != key
}

type operationReader[T any] func(control.ControlPlane, context.Context, control.Identity, string) (*T, error)

// injectRead maps an operation reader to its route. An absent record is 404.
func injectRead[T any](read operationReader[T]) routeFunc {
	return func(f routeContext, r *http.Request, _ []byte) (any, string, int, error) {
		record, err := read(f.plane, r.Context(), f.identity, r.PathValue("operation_id"))
		if err == nil && record == nil {
			return nil, "", http.StatusNotFound, nil
		}
		return runtimeResult(record, err, participantConflictStatus)
	}
}

type cancellationCall func(control.ControlPlane, context.Context, control.Identity, string) (control.ParticipantCancellationStatus, error)

// participantCancellation maps a participant cancellation call to its route.
func participantCancellation(call cancellationCall) routeFunc {
	return func(f routeContext, r *http.Request, _ []byte) (any, string, int, error) {
		result, err := call(f.plane, r.Context(), f.identity, r.PathValue("operation_id"))
		return runtimeResult(result, err, participantCancellationHTTPStatus)
	}
}

func participantCancellationHTTPStatus(err error) (int, error) {
	if category, _ := fault.CategoryOf(err); category == fault.Authorization && !budgetExpired(err) {
		return http.StatusNotFound, nil
	}
	return participantRefusalStatus(err)
}

// participantRefusalStatus maps a runtime refusal as the reference route
// refusal does. An operational refusal is 503. Other refusals are 409.
func participantRefusalStatus(err error) (int, error) {
	if category, _ := fault.CategoryOf(err); category == fault.Operational {
		return http.StatusServiceUnavailable, nil
	}
	return participantConflictStatus(err)
}

func injectRoutes() map[string]routeFunc {
	return map[string]routeFunc{
		injectTriggerRoute: injectSubmission("inject-trigger-request-v1", triggerKey, control.ControlPlane.SubmitInject, participantRefusalStatus),
		"GET " + participantOperationPath + "/inject-occurrence":              injectRead(control.ControlPlane.InjectOccurrence),
		"GET " + participantOperationPath + "/inject-outcome":                 injectRead(control.ControlPlane.InjectOutcome),
		"GET " + participantOperationPath + "/inject-correlation":             injectRead(control.ControlPlane.InjectCorrelation),
		"GET " + participantOperationPath + "/inject-result":                  injectRead(control.ControlPlane.InjectResult),
		"GET " + participantOperationPath + "/inject-capture":                 injectRead(control.ControlPlane.InjectCapture),
		"GET " + participantOperationPath + "/inject-artifacts/{artifact_id}": injectArtifact,
		"GET " + executionPath: executionState,
		executionControlRoute:  executionControl,
	}
}

func injectArtifact(f routeContext, r *http.Request, _ []byte) (any, string, int, error) {
	content, found, err := f.plane.InjectArtifact(r.Context(), f.identity, r.PathValue("operation_id"), r.PathValue("artifact_id"))
	if err == nil && !found {
		return nil, "", http.StatusNotFound, nil
	}
	return runtimeResult(octetBody(content), err, participantConflictStatus)
}

// executionState maps the reference read: an authorization or operational
// refusal keeps its status, and every other refusal is not found.
func executionState(f routeContext, r *http.Request, _ []byte) (any, string, int, error) {
	state, revision, err := f.plane.ParticipantExecutionState(r.Context(), f.identity, r.PathValue("execution_scope_ref"))
	switch category, _ := fault.CategoryOf(err); {
	case err == nil:
		return state, strconv.FormatInt(revision, 10), http.StatusOK, nil
	case budgetExpired(err):
		return nil, "", 0, err
	case category == fault.Authorization || category == fault.Operational:
		return runtimeResult(nil, err, participantRefusalStatus)
	default:
		return nil, "", http.StatusNotFound, nil
	}
}

func executionControl(f routeContext, r *http.Request, raw []byte) (any, string, int, error) {
	request, status, err := executionControlRequest(r.PathValue("execution_scope_ref"), raw)
	if status != http.StatusOK {
		return nil, "", status, err
	}
	command, err := control.ParticipantCommand(control.ParticipantCommandInput{ExecutionControl: &request})
	return f.commandResult(r, command, err, participantRefusalStatus)
}

type executionControlBody struct {
	Action             string `json:"action"`
	ExpectedGeneration any    `json:"expected_generation"`
	TimeoutSeconds     any    `json:"timeout_seconds"`
}

// executionControlRequest applies the reference body model. The body has no
// other members. The action is known. The generation is a natural number. A
// present timeout is a positive integer.
func executionControlRequest(scope string, raw []byte) (binding.ParticipantExecutionControlV1, int, error) {
	var request binding.ParticipantExecutionControlV1
	var body executionControlBody
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	decoder.UseNumber()
	if decoder.Decode(&body) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		return request, http.StatusUnprocessableEntity, nil //nolint:nilerr // The HTTP result carries the body refusal.
	}
	generation, validGeneration := executionInteger(body.ExpectedGeneration, 0)
	timeout, validTimeout := executionInteger(body.TimeoutSeconds, 1)
	if !executionAction(body.Action) || !validGeneration || body.TimeoutSeconds != nil && !validTimeout {
		return request, http.StatusUnprocessableEntity, nil
	}
	fields := map[string]any{
		schemaVersionKey: "participant-execution-control/v1", "execution_scope_ref": scope,
		"action": body.Action, "expected_generation": generation,
	}
	if body.TimeoutSeconds != nil {
		fields["timeout_seconds"] = timeout
	}
	encoded, err := json.Marshal(fields)
	if err != nil {
		return request, 0, err
	}
	if err = json.Unmarshal(encoded, &request); err != nil {
		return request, 0, err
	}
	return request, http.StatusOK, nil
}

func executionAction(action string) bool {
	switch action {
	case "start", "pause", "resume", "drain", resetAction, "teardown":
		return true
	default:
		return false
	}
}
