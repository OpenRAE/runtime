package parity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/OpenRAE/rae/implementations/go/backend"
	"github.com/OpenRAE/rae/implementations/go/contract/binding"
	runtimecontract "github.com/OpenRAE/rae/implementations/go/contract/runtime"
	"github.com/OpenRAE/runtime/implementations/go/runtime/control"
	"github.com/OpenRAE/runtime/implementations/go/runtime/httpapi"
	"github.com/OpenRAE/runtime/implementations/go/runtime/profile"
	"github.com/OpenRAE/runtime/implementations/go/runtime/provider"
	"github.com/OpenRAE/runtime/implementations/go/runtime/store"
)

const (
	clauseEvidenceDirectory = "../../../../docs/explain/reference"
	profileTargetName       = "stub"
	profileRunScope         = "run:admitted"
)

// countingProvisioner witnesses backend effects independently of the ledger.
type countingProvisioner struct {
	backend.Provisioner

	applies int
}

func (p *countingProvisioner) Apply(ctx context.Context, plan binding.ProvisioningPlanV1, snapshot binding.RuntimeSnapshotV1) (runtimecontract.ApplyResult, error) {
	p.applies++
	return p.Provisioner.Apply(ctx, plan, snapshot)
}

type profileOperator struct{}

func (profileOperator) ActorRef() string              { return "operator" }
func (profileOperator) TargetRef() string             { return "target:" + profileTargetName }
func (profileOperator) ScopeRef() string              { return "role:operator" }
func (profileOperator) AuthorizationScopes() []string { return []string{"role:operator"} }

// profileComposition is one reference composition of an available profile.
type profileComposition struct {
	plane   control.ControlPlane
	ledger  provider.AtomicStore
	effects *countingProvisioner
	handler *httpapi.Handler
}

func openProfileComposition(t *testing.T, id profile.ID) *profileComposition {
	t.Helper()
	composition := &profileComposition{ledger: store.NewMemory()}
	options := control.Options{Profile: profile.P0, RunScope: profileRunScope, Clock: participantFixtureClock, Authority: participantFixtureAuthority{}, EnforceFinalSinkFlowControl: new(false)}
	options.Supervision = control.DefaultSupervision()
	options.Supervision.Commit, options.Supervision.Drain = 15*time.Second, 15*time.Second
	if id != profile.P0 {
		durable, err := store.NewSQLite(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		options.Lease, err = durable.Acquire(t.Context(), profileOperator{}.TargetRef())
		if err != nil {
			t.Fatal(err)
		}
		options.Profile, composition.ledger = profile.P1, durable
	}
	options.Store = composition.ledger
	composition.openPlane(t, options)
	if id == profile.P2 {
		composition.serve(t)
	}
	return composition
}

func (c *profileComposition) openPlane(t *testing.T, options control.Options) {
	t.Helper()
	target, effects := profileTarget(t)
	c.effects = effects
	var err error
	c.plane, err = control.New(target, options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := c.plane.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
}

//nolint:ireturn // The runtime exposes its target only through this contract.
func profileTarget(t *testing.T) (control.Target, *countingProvisioner) {
	t.Helper()
	manifest, components, err := participantFixtureComponents()
	if err != nil {
		t.Fatal(err)
	}
	effects := &countingProvisioner{Provisioner: components.Provisioner}
	components.Provisioner = effects
	target, err := control.NewTarget(manifest, components)
	if err != nil {
		t.Fatal(err)
	}
	return target, effects
}

func (c *profileComposition) serve(t *testing.T) {
	t.Helper()
	security := httpapi.DefaultSecurity()
	security.BearerTokens = map[string]httpapi.Principal{}
	for _, actor := range []string{"operator", "other"} {
		security.BearerTokens[actor] = httpapi.Principal{Identity: actor, TargetName: profileTargetName, Roles: []httpapi.Role{httpapi.Operator}}
	}
	handler, err := httpapi.New(c.plane, httpapi.Options{Security: &security, Profile: profile.P2})
	if err != nil {
		t.Fatal(err)
	}
	c.handler = handler
}

func (c *profileComposition) request(t *testing.T, actor, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+actor)
	request.Header.Set("Idempotency-Key", "profile-request")
	response := httptest.NewRecorder()
	c.handler.ServeHTTP(response, request)
	return response
}

// submit drives one provisioning request through the profile's own entry point.
func (c *profileComposition) submit(t *testing.T, run string) error {
	t.Helper()
	body := `{"operations":[],"realization_authority":[],"run_id":"` + run + `"}`
	if c.handler != nil {
		response := c.request(t, "operator", http.MethodPost, "/operations/provisioning", body)
		switch {
		case response.Code == http.StatusOK:
			return nil
		case response.Code == http.StatusConflict && response.Body.String() == `{"detail":"operation conflict"}`:
			return provider.ErrConflict
		default:
			t.Fatalf("served submission: status=%d body=%s", response.Code, response.Body.String())
		}
	}
	command, err := control.PlanDocumentCommand(t.Context(), c.plane, control.Provisioning, []byte(body))
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.plane.Submit(t.Context(), profileOperator{}, control.Request{Command: command, IdempotencyKey: "profile-request"})
	return err
}

// profileCut counts every retained fact and external effect of a composition.
type profileCut struct {
	records, audits, effects int
	revision                 int64
}

func (c *profileComposition) cut(t *testing.T) profileCut {
	t.Helper()
	records, recordErr := c.ledger.LoadRecords(t.Context())
	audits, auditErr := c.ledger.ReadAudit(t.Context())
	state, stateErr := c.ledger.LoadSnapshotState(t.Context())
	if err := errors.Join(recordErr, auditErr, stateErr); err != nil {
		t.Fatal(err)
	}
	return profileCut{records: len(records), audits: len(audits), effects: c.effects.applies, revision: state.Revision}
}

func TestEachProfileRefusesAnotherRunWithoutAChange(t *testing.T) {
	for _, id := range []profile.ID{profile.P0, profile.P1, profile.P2} {
		t.Run(string(id), func(t *testing.T) {
			composition := openProfileComposition(t, id)
			before := composition.cut(t)
			if err := composition.submit(t, "other"); !errors.Is(err, provider.ErrConflict) {
				t.Fatalf("request for another run: %v, want conflict", err)
			}
			if after := composition.cut(t); after != before {
				t.Fatalf("refused request changed the composition: %+v, want %+v", after, before)
			}
			// The same request for the admitted run shows that each witness can change.
			if err := composition.submit(t, "admitted"); err != nil {
				t.Fatal(err)
			}
			want := profileCut{records: before.records + 1, audits: before.audits + 1, effects: before.effects + 1, revision: before.revision + 1}
			if after := composition.cut(t); after != want {
				t.Fatalf("admitted request: %+v, want %+v", after, want)
			}
		})
	}
}

func TestEphemeralStoreRefusesAnotherBinding(t *testing.T) {
	composition := openProfileComposition(t, profile.P0)
	before := composition.cut(t)
	for _, run := range []string{"run:other", profileRunScope} {
		target, _ := profileTarget(t)
		plane, err := control.New(target, control.Options{Profile: profile.P0, Store: composition.ledger, RunScope: run, Clock: participantFixtureClock, Authority: participantFixtureAuthority{}, EnforceFinalSinkFlowControl: new(false)})
		if !errors.Is(err, provider.ErrConflict) || plane != nil {
			t.Fatalf("store bound again to %s: %v, want conflict", run, err)
		}
	}
	if after := composition.cut(t); after != before {
		t.Fatalf("refused binding changed the store: %+v, want %+v", after, before)
	}
	if err := composition.submit(t, "admitted"); err != nil {
		t.Fatalf("refused binding changed the admitted run: %v", err)
	}
}

func TestServedProfileRequiresADurableCoreAndBindsItsReads(t *testing.T) {
	ephemeral := openProfileComposition(t, profile.P0)
	if handler, err := httpapi.New(ephemeral.plane, httpapi.Options{Profile: profile.P2}); err == nil || handler != nil {
		t.Fatal("served profile admitted an ephemeral core")
	}
	served := openProfileComposition(t, profile.P2)
	body := `{"operations":[],"realization_authority":[],"run_id":"admitted"}`
	response := served.request(t, "operator", http.MethodPost, "/operations/provisioning", body)
	var receipt struct {
		OperationID string `json:"operation_id"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &receipt); err != nil || receipt.OperationID == "" {
		t.Fatalf("served receipt: status=%d body=%s error=%v", response.Code, response.Body.String(), err)
	}
	for actor, want := range map[string]int{"operator": http.StatusOK, "other": http.StatusNotFound, "unknown": http.StatusUnauthorized} {
		if got := served.request(t, actor, http.MethodGet, "/operations/"+receipt.OperationID, ""); got.Code != want {
			t.Fatalf("operation read by %s: status=%d, want %d", actor, got.Code, want)
		}
	}
	revision := strconv.FormatInt(served.cut(t).revision, 10)
	snapshot := served.request(t, "operator", http.MethodGet, "/snapshot", "")
	if got := snapshot.Header().Get("X-Raes-Snapshot-Revision"); snapshot.Code != http.StatusOK || got != revision {
		t.Fatalf("snapshot read: status=%d revision=%q, want %q", snapshot.Code, got, revision)
	}
}

// clauseExpectation restates the API-404 profile-to-clause matrix.
type clauseExpectation struct {
	profiles   []profile.ID
	guarantees []string
}

func expectedClauses() map[string]clauseExpectation {
	return map[string]clauseExpectation{
		"API-404-C1": {[]profile.ID{profile.P0, profile.P1, profile.P2}, []string{"in-process-safety", "actor-scoped-idempotency", "target-run-isolation", "revision-cas", "atomic-audit"}},
		"API-404-C2": {[]profile.ID{profile.P1, profile.P2}, []string{"durable-state", "retained-idempotency", "lease-admission", "startup-reconciliation"}},
		"API-404-C3": {[]profile.ID{profile.P2}, []string{"authenticated-transport", "actor-bound-disclosure", "owner-serialized-mutation", "revision-carrying-reads"}},
		"API-404-C4": {profiles: []profile.ID{profile.P0, profile.P1, profile.P2}},
	}
}

func TestClauseEvidenceMatchesTheProfiles(t *testing.T) {
	rows := clauseEvidenceRows(t)
	expected := expectedClauses()
	if len(rows) != len(expected) {
		t.Fatalf("evidence has %d clauses, want %d", len(rows), len(expected))
	}
	for clause, want := range expected {
		cells, found := rows[clause]
		if !found {
			t.Fatalf("%s has no evidence row", clause)
		}
		names := make([]string, 0, len(want.profiles))
		for _, id := range want.profiles {
			names = append(names, string(id))
		}
		if got := strings.Join(names, ", "); cells[1] != got {
			t.Errorf("%s profiles = %q, want %q", clause, cells[1], got)
		}
		labels := want.guarantees
		if len(labels) == 0 {
			labels = []string{"nonclaims"}
		}
		if err := errors.Join(checkFileCell(cells[2]), checkCaseCell(cells[3], labels), checkFileCell(cells[4])); err != nil {
			t.Errorf("%s: %v", clause, err)
		}
	}
}

func TestProfilesDeclareTheExpectedGuaranteesAndLimits(t *testing.T) {
	shared := []string{"multi-owner", "high-availability", "exactly-once-effects", "multitenancy"}
	limits := map[profile.ID][]string{
		profile.P0: append([]string{"durability", "restart-recovery"}, shared...),
		profile.P1: shared,
		profile.P2: append([]string{"multi-worker", "tls-proxy-deployment"}, shared...),
		profile.P3: {"future-coordination"},
	}
	for id, nonclaims := range limits {
		declaration, err := profile.DeclarationFor(id)
		if err != nil {
			t.Fatal(err)
		}
		guarantees := []string{}
		for _, clause := range expectedClauses() {
			if slices.Contains(clause.profiles, id) {
				guarantees = append(guarantees, clause.guarantees...)
			}
		}
		checkClaims(t, id, declaration.Guarantees, guarantees)
		checkClaims(t, id, declaration.Nonclaims, nonclaims)
		if limited := slices.Contains(expectedClauses()["API-404-C4"].profiles, id); limited != declaration.Available {
			t.Errorf("%s availability = %t, but API-404-C4 membership = %t", id, declaration.Available, limited)
		}
	}
}

func checkClaims(t *testing.T, id profile.ID, claims []profile.Claim, want []string) {
	t.Helper()
	got := []string{}
	for _, claim := range claims {
		got = append(got, claim.Identifier)
	}
	slices.Sort(got)
	if sorted := slices.Sorted(slices.Values(want)); !slices.Equal(got, sorted) {
		t.Errorf("%s claims = %v, want %v", id, got, sorted)
	}
}

// clauseEvidenceRows reads the table cells of the evidence page by clause.
func clauseEvidenceRows(t *testing.T) map[string][]string {
	t.Helper()
	page, err := os.ReadFile(filepath.Join(clauseEvidenceDirectory, "api-404-clause-evidence.md"))
	if err != nil {
		t.Fatal(err)
	}
	rows := map[string][]string{}
	for line := range strings.Lines(string(page)) {
		if !strings.HasPrefix(line, "| API-404-") {
			continue
		}
		cells := strings.Split(strings.Trim(strings.TrimSpace(line), "| "), " | ")
		if len(cells) != 5 || rows[cells[0]] != nil {
			t.Fatalf("malformed or duplicate evidence row: %s", line)
		}
		rows[cells[0]] = cells
	}
	return rows
}

// checkFileCell requires every entry of a cell to cite an existing file.
func checkFileCell(cell string) error {
	for entry := range strings.SplitSeq(cell, "<br>") {
		_, path, err := citation(entry)
		if err != nil {
			return err
		}
		if _, err = os.Stat(path); err != nil {
			return err
		}
	}
	return nil
}

// checkCaseCell requires existing test cases for each guarantee label in order.
func checkCaseCell(cell string, want []string) error {
	labels := []string{}
	for entry := range strings.SplitSeq(cell, "<br>") {
		label, tests, _ := strings.Cut(entry, ": ")
		labels = append(labels, strings.Trim(label, "`"))
		for test := range strings.SplitSeq(tests, ", ") {
			name, path, err := citation(test)
			if err != nil {
				return err
			}
			if err = checkTestDeclaration(name, path); err != nil {
				return err
			}
		}
	}
	if !slices.Equal(labels, want) {
		return fmt.Errorf("guarantees = %v, want %v", labels, want)
	}
	return nil
}

// citation admits exactly one Markdown link and resolves its relative path.
func citation(entry string) (string, string, error) {
	link := regexp.MustCompile("^\\[`?([^`\\[\\]]+)`?\\]\\(([^()\\s]+)\\)$").FindStringSubmatch(entry)
	if link == nil {
		return "", "", fmt.Errorf("malformed citation: %q", entry)
	}
	return link[1], filepath.Join(clauseEvidenceDirectory, link[2]), nil
}

func checkTestDeclaration(name, path string) error {
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
	if err != nil {
		return err
	}
	for _, declaration := range file.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if ok && function.Recv == nil && function.Name.Name == name && strings.HasPrefix(name, "Test") && strings.HasSuffix(path, "_test.go") {
			return nil
		}
	}
	return fmt.Errorf("%s does not declare the test %s", path, name)
}

func TestClauseEvidenceRefusesUnusableCitations(t *testing.T) {
	const valid = "[`TestOperatingProfileDeclarations`](../../../implementations/go/runtime/profile/profile_test.go)"
	if err := checkCaseCell("`one`: "+valid+", "+valid, []string{"one"}); err != nil {
		t.Fatal(err)
	}
	for name, cell := range map[string]string{
		"missing destination":          "`one`: [`TestOperatingProfileDeclarations`]",
		"malformed secondary citation": "`one`: " + valid + ", [`TestOperatingProfileDeclarations`](",
		"missing test declaration":     "`one`: " + strings.Replace(valid, "TestOperating", "TestAbsent", 1),
		"guarantee without a test":     "`one`",
		"unexpected guarantee":         "`other`: " + valid,
	} {
		if err := checkCaseCell(cell, []string{"one"}); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	for name, cell := range map[string]string{
		"missing file":              "[Guide](absent.md)",
		"unlinked secondary entry":  "[Page](api-404-clause-evidence.md)<br>Guide",
		"empty implementation cell": "",
	} {
		if err := checkFileCell(cell); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
