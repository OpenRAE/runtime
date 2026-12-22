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
			if e := protectedIdentity(candidate); e == nil {
				t.Fatal("foreign identity accepted")
			}
		})
	}
}
func TestNativeAdmissionRejectsForeignOrAbsentAttestations(t *testing.T) {
	v, id, a, p := signedFixture(t)
	profile := reviewedProfile(t)
	profile.Producers = nil
	if e := verifyStatement(encodeVerification(t, v), id, a, p, profile); e == nil {
		t.Fatal("unapproved producer accepted")
	}
	delete(v, "signature")
	if e := verifyStatement(encodeVerification(t, v), id, a, p, reviewedProfile(t)); e == nil {
		t.Fatal("absent attestation accepted")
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
	for _, field := range []string{"status", "conclusion", "head_sha", "run_id", "run_attempt", "name"} {
		t.Run(field, func(t *testing.T) {
			old := jobs[0][field]
			jobs[0][field] = "foreign"
			defer func() { jobs[0][field] = old }()
			if e := checkProducers(t.Context(), id, run); e == nil {
				t.Fatal("foreign producer admitted")
			}
		})
	}
	for _, state := range []string{"failure", "cancelled", "skipped", "timed_out", "action_required", ""} {
		old := jobs[1]["conclusion"]
		jobs[1]["conclusion"] = state
		if e := checkProducers(t.Context(), id, run); e == nil {
			t.Fatal("non-success producer admitted", state)
		}
		jobs[1]["conclusion"] = old
	}
	jobs = append(jobs, jobs[0])
	if e := checkProducers(t.Context(), id, run); e == nil {
		t.Fatal("duplicate producer admitted")
	}
	if e := checkProducers(t.Context(), id, func(context.Context, []string) ([]byte, error) { return nil, errors.New("unavailable") }); e == nil {
		t.Fatal("unavailable producer admitted")
	}
}
func TestNativeTrustedVerifierCancellationCannotAdmit(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, e := runVerifier(ctx, []string{"attestation", "verify", "missing"}); e == nil {
		t.Fatal("cancelled verification accepted")
	}
}

func TestRuntimeProducerDocuments(t *testing.T) {
	id := admissionIdentity()

	for _, body := range []string{`{}`, `{"total_count":4,"jobs":[]}`, `{"total_count":0,"total_count":1}`, `[]`, strings.Repeat(" ", verifierLimit+1)} {
		if e := checkProducers(t.Context(), id, func(context.Context, []string) ([]byte, error) { return []byte(body), nil }); e == nil {
			t.Fatal("invalid producer document admitted")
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
