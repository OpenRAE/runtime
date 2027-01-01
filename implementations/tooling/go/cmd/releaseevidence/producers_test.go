package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestNativeAdmissionBindsEveryIdentity(t *testing.T) {
	id := admissionIdentity()
	if e := protectedIdentity(id); e != nil {
		t.Fatal(e)
	}
	for _, kind := range []string{"repository", "source", "signer", "workflow", "ref"} {
		t.Run(kind, func(t *testing.T) {
			candidate := id
			switch kind {
			case "repository":
				candidate.Repository = "foreign"
			case "source":
				candidate.SourceSHA = strings.Repeat("d", 40)
			case "signer":
				candidate.WorkflowSHA = strings.Repeat("d", 40)
			case "workflow":
				candidate.WorkflowRef = strings.Replace(candidate.WorkflowRef, "ci.yml", "foreign.yml", 1)
			case "ref":
				candidate.WorkflowRef = strings.Replace(candidate.WorkflowRef, "heads/dev", "pull/1/merge", 1)
			}
			if e := protectedIdentity(candidate); failureCode(e) != runIdentityMismatchCode {
				t.Fatal("wrong identity refusal", e)
			}
		})
	}
}
func TestNativeAdmissionRejectsForeignOrAbsentAttestations(t *testing.T) {
	v, id, a, p := signedFixture(t)
	profile := reviewedProfile(t)
	profile.Producers = nil
	if e := verifyStatement(encodeVerification(t, v), id, a, p, profile); failureCode(e) != "admission-attestation-foreign-producer" {
		t.Fatal("wrong producer refusal", e)
	}
	delete(v, "signature")
	if e := verifyStatement(encodeVerification(t, v), id, a, p, reviewedProfile(t)); failureCode(e) != "verifier-identity-absent" {
		t.Fatal("wrong attestation refusal", e)
	}
}
func TestRuntimeProducerStatus(t *testing.T) {
	id := admissionIdentity()
	jobs := []map[string]any{}
	for _, name := range []string{"release-build / build", "release-build / check", "release-admit / attest"} {
		jobs = append(jobs, map[string]any{"name": name, "status": "completed", "conclusion": "success", "head_sha": id.SourceSHA, "run_id": 42, "run_attempt": 1})
	}
	run := func(_ context.Context, args []string) ([]byte, error) {
		if len(args) != 2 || args[0] != "api" || !strings.Contains(args[1], "/runs/42/attempts/1/jobs?") {
			t.Fatal("unbound producer lookup", args)
		}
		return json.Marshal(map[string]any{"total_count": len(jobs), "jobs": jobs})
	}
	if e := checkProducers(t.Context(), id, run); e != nil {
		t.Fatal(e)
	}
	for field, foreign := range map[string]any{"status": "foreign", "conclusion": "foreign", "head_sha": "foreign", "run_id": 43, "run_attempt": 2, "name": "foreign"} {
		t.Run(field, func(t *testing.T) {
			old := jobs[0][field]
			jobs[0][field] = foreign
			defer func() { jobs[0][field] = old }()
			if e := checkProducers(t.Context(), id, run); failureCode(e) != "admission-producer-unavailable" {
				t.Fatal("wrong producer refusal", e)
			}
		})
	}
	for _, state := range []string{"failure", "cancelled", "skipped", "timed_out", "action_required", ""} {
		old := jobs[1]["conclusion"]
		jobs[1]["conclusion"] = state
		if e := checkProducers(t.Context(), id, run); failureCode(e) != "admission-producer-unavailable" {
			t.Fatal("wrong producer state refusal", state, e)
		}
		jobs[1]["conclusion"] = old
	}
	jobs = append(jobs, jobs[0])
	if e := checkProducers(t.Context(), id, run); failureCode(e) != "admission-producer-unavailable" {
		t.Fatal("wrong duplicate producer refusal", e)
	}
	unavailable := errors.New("unavailable")
	if e := checkProducers(t.Context(), id, func(context.Context, []string) ([]byte, error) { return nil, unavailable }); !errors.Is(e, unavailable) {
		t.Fatal("wrong service failure", e)
	}
}
func TestNativeTrustedVerifierCancellationCannotAdmit(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, e := runVerifier(ctx, []string{"attestation", "verify", "missing"}); failureCode(e) != "verifier-unavailable" {
		t.Fatal("wrong cancellation refusal", e)
	}
}

func TestRuntimeProducerDocuments(t *testing.T) {
	id := admissionIdentity()

	for _, tc := range []struct{ body, code string }{
		{`{}`, "admission-producer-unavailable"},
		{`{"total_count":4,"jobs":[]}`, runIdentityMismatchCode},
		{`{"total_count":0,"total_count":1}`, "verifier-output-unparsable"},
		{`[]`, "verifier-output-unparsable"},
		{strings.Repeat(" ", verifierLimit+1), "verifier-output-unparsable"},
	} {
		if e := checkProducers(t.Context(), id, func(context.Context, []string) ([]byte, error) { return []byte(tc.body), nil }); failureCode(e) != tc.code {
			t.Fatal("wrong producer document refusal", e)
		}
	}
}

func TestNativeVerifierRefusalCodes(t *testing.T) {
	for _, tc := range []struct {
		code string
		data string
	}{
		{"verifier-no-attestation", `[]`}, {"verifier-no-attestation", `{}`}, {"verifier-identity-absent", `[{},{}]`}, {"verifier-output-unparsable", `not json`}, {"verifier-identity-absent", `[{}]`}, {"verifier-output-oversized", strings.Repeat(" ", verifierLimit+1)},
	} {
		t.Run(tc.code, func(t *testing.T) {
			if _, e := parseVerifier([]byte(tc.data), admissionIdentity()); failureCode(e) != tc.code {
				t.Fatal("wrong refusal", e)
			}
		})
	}
}

func TestReleasePleaseProtectedIdentity(t *testing.T) {
	id := admissionIdentity()
	id.WorkflowRef = id.Repository + "/.github/workflows/release-please.yml@refs/heads/main"
	if err := protectedIdentity(id); err != nil {
		t.Fatal(err)
	}
	id.WorkflowRef = id.Repository + "/.github/workflows/release-please.yml@refs/heads/dev"
	if err := protectedIdentity(id); failureCode(err) != runIdentityMismatchCode {
		t.Fatal(err)
	}
}

func TestReleaseProducerStatus(t *testing.T) {
	id := admissionIdentity()
	id.WorkflowRef = id.Repository + "/.github/workflows/release-please.yml@refs/heads/main"
	jobs := []map[string]any{}
	for _, name := range []string{"release-go / release-build / build", "release-go / release-build / check", "release-go / release-admit / attest"} {
		jobs = append(jobs, map[string]any{"name": name, "status": "completed", "conclusion": "success", "head_sha": id.SourceSHA, "run_id": 42, "run_attempt": 1})
	}
	run := func(_ context.Context, args []string) ([]byte, error) {
		if len(args) != 2 || args[0] != "api" || !strings.Contains(args[1], "/runs/42/attempts/1/jobs?") {
			t.Fatal("unbound producer lookup", args)
		}
		return json.Marshal(map[string]any{"total_count": len(jobs), "jobs": jobs})
	}
	if e := checkProducers(t.Context(), id, run); e != nil {
		t.Fatal(e)
	}
	for field, foreign := range map[string]any{"status": "foreign", "conclusion": "foreign", "head_sha": "foreign", "run_id": 43, "run_attempt": 2, "name": "foreign"} {
		t.Run(field, func(t *testing.T) {
			old := jobs[0][field]
			jobs[0][field] = foreign
			defer func() { jobs[0][field] = old }()
			if e := checkProducers(t.Context(), id, run); failureCode(e) != "admission-producer-unavailable" {
				t.Fatal("wrong producer refusal", e)
			}
		})
	}
	for _, state := range []string{"failure", "cancelled", "skipped", "timed_out", "action_required", ""} {
		old := jobs[1]["conclusion"]
		jobs[1]["conclusion"] = state
		if e := checkProducers(t.Context(), id, run); failureCode(e) != "admission-producer-unavailable" {
			t.Fatal("wrong producer state refusal", state, e)
		}
		jobs[1]["conclusion"] = old
	}
	jobs = append(jobs, jobs[0])
	if e := checkProducers(t.Context(), id, run); failureCode(e) != "admission-producer-unavailable" {
		t.Fatal("wrong duplicate producer refusal", e)
	}
	unavailable := errors.New("unavailable")
	if e := checkProducers(t.Context(), id, func(context.Context, []string) ([]byte, error) { return nil, unavailable }); !errors.Is(e, unavailable) {
		t.Fatal("wrong service failure", e)
	}
}
