package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/OpenRAE/rae/implementations/go/base/ingress"
)

const provenanceType = "https://slsa.dev/provenance/v1"
const githubURLPrefix = "https://github.com/"
const githubWorkflowBuildType = "https://actions.github.io/buildtypes/workflow/v1"
const runtimeRepositoryID = "1445926409"
const runtimeOwnerID = "308592074"
const runIdentityMismatchCode = "admission-run-identity-mismatch"

const verifierNoAttestationCode = "verifier-no-attestation"

func sourceRef(id releaseIdentity) string { _, ref, _ := strings.Cut(id.WorkflowRef, "@"); return ref }
func invocation(id releaseIdentity) string {
	return githubURLPrefix + id.Repository + "/actions/runs/" + id.RunID + "/attempts/" + id.RunAttempt
}

// releasePredicate is the sole definition used by both signing and admission.
func releasePredicate(id releaseIdentity, sdl sdlIdentity, policy map[string]string, inventory string) any {
	workflow, _, _ := strings.Cut(strings.TrimPrefix(id.WorkflowRef, id.Repository+"/"), "@")
	return map[string]any{
		"buildDefinition": map[string]any{
			"buildType": githubWorkflowBuildType,
			"externalParameters": map[string]any{
				"workflow": map[string]string{"ref": sourceRef(id), "repository": githubURLPrefix + id.Repository, "path": workflow},
			},
			"internalParameters": map[string]any{
				"github":          map[string]string{"event_name": "push", "repository_id": runtimeRepositoryID, "repository_owner_id": runtimeOwnerID, "runner_environment": "github-hosted"},
				"runtime_release": map[string]any{"release": id, "policy": policy, "inventory_sha256": inventory},
			},
			"resolvedDependencies": []any{
				map[string]any{"uri": "git+" + githubURLPrefix + id.Repository + "@" + sourceRef(id), "digest": map[string]string{"gitCommit": id.SourceSHA}},
				map[string]any{"uri": "pkg:golang/" + sdl.Module + "@" + sdl.Version, "digest": map[string]string{"gitCommit": sdl.Revision, "goModule": sdl.Sum, "goMod": sdl.GoModSum}, "annotations": sdl},
			},
		},
		"runDetails": map[string]any{"builder": map[string]string{"id": githubURLPrefix + id.Repository + "/" + nativeWorkflow + "@" + sourceRef(id)}, "metadata": map[string]string{"invocationId": invocation(id)}},
	}
}
func verifyArguments(filename string, id releaseIdentity) []string {
	return []string{"attestation", verifyOperation, filename, "--repo", id.Repository, "--signer-workflow", id.Repository + "/" + nativeWorkflow, "--source-digest", id.SourceSHA, "--signer-digest", id.WorkflowSHA, "--source-ref", sourceRef(id), "--cert-oidc-issuer", githubIssuer, "--predicate-type", provenanceType, "--format", "json"}
}
func verifyStatement(data []byte, id releaseIdentity, record asset, predicate any, p releaseProfile) error {
	observed, err := parseVerifier(data, id)
	if err != nil {
		return err
	}
	if !slices.Contains(p.Producers, observed.producer) {
		return refuse("admission-attestation-foreign-producer")
	}
	if err = verifyCertificate(observed.Signature.Certificate, id); err != nil {
		return err
	}
	statement := observed.Statement
	if statement.Type != "https://in-toto.io/Statement/v1" || statement.PredicateType != provenanceType || len(statement.Subjects) == 0 {
		return refuse(runIdentityMismatchCode)
	}
	if err = verifySubject(statement.Subjects, record); err != nil {
		return err
	}
	encoded, err := json.Marshal(predicate)
	if err != nil {
		return err
	}
	var want any
	// Marshal returned valid JSON. Both values use JSON's decoded types.
	_ = json.Unmarshal(encoded, &want)
	expectedJSON, err := json.Marshal(want)
	if err != nil {
		return err
	}
	actualJSON, err := json.Marshal(statement.Predicate)
	if err != nil {
		return err
	}
	if !bytes.Equal(actualJSON, expectedJSON) {
		return refuse(runIdentityMismatchCode)
	}
	return nil
}
func runVerifier(ctx context.Context, args []string) ([]byte, error) {
	child, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	return execute(child, "/usr/bin/gh", "", args, releaseEnvironment(true), verifierLimit)
}

func verifyCertificate(cert map[string]string, id releaseIdentity) error {
	expected := map[string]string{"issuer": githubIssuer, "sourceRepositoryURI": githubURLPrefix + id.Repository, "sourceRepositoryDigest": id.SourceSHA, "sourceRepositoryRef": sourceRef(id), "buildSignerURI": githubURLPrefix + id.Repository + "/" + nativeWorkflow + "@" + sourceRef(id), "buildSignerDigest": id.WorkflowSHA, "buildConfigURI": githubURLPrefix + id.WorkflowRef, "buildConfigDigest": id.WorkflowSHA, "runInvocationURI": invocation(id)}
	for key, value := range expected {
		if cert[key] != value {
			return refuse(runIdentityMismatchCode)
		}
	}

	return nil
}

type attestedSubject struct {
	Name   string            `json:"name"`
	Digest map[string]string `json:"digest"`
}

func verifySubject(subjects []attestedSubject, record asset) error {
	matches := 0
	for _, subject := range subjects {
		if subject.Name == record.Filename {
			if len(subject.Digest) != 1 || subject.Digest["sha256"] != record.SHA256 {
				return refuse("admission-subject-digest-mismatch")
			}
			matches++
		}
	}
	if matches != 1 {
		return refuse("admission-subject-digest-mismatch")
	}
	return nil
}

type verifierAttestation struct {
	Signature struct {
		Certificate map[string]string `json:"certificate"`
	} `json:"signature"`
	Statement *struct {
		Type          string            `json:"_type"`
		PredicateType string            `json:"predicateType"`
		Subjects      []attestedSubject `json:"subject"`
		Predicate     any               `json:"predicate"`
	} `json:"statement"`
	producer producer
}

func parseVerifier(data []byte, id releaseIdentity) (verifierAttestation, error) {
	if len(data) > verifierLimit {
		return verifierAttestation{}, refuse("verifier-output-oversized")
	}
	_, err := ingress.Parse(data, ingress.Limits{MaxBytes: verifierLimit, MaxDepth: 512}, ingress.Array)
	if err != nil {
		if parse, ok := errors.AsType[*ingress.Error](err); ok && parse.Code == ingress.InvalidRoot {
			return verifierAttestation{}, refuse(verifierNoAttestationCode)
		}
		return verifierAttestation{}, refuse("verifier-output-unparsable")
	}
	var entries []struct {
		VerificationResult verifierAttestation `json:"verificationResult"`
	}
	if json.Unmarshal(data, &entries) != nil || len(entries) == 0 {
		return verifierAttestation{}, refuse(verifierNoAttestationCode)
	}
	var selected verifierAttestation
	matches := 0
	for _, entry := range entries {
		observed := entry.VerificationResult
		observed.producer, err = verifierProducer(observed.Signature.Certificate)
		if err != nil {
			return verifierAttestation{}, err
		}
		if observed.Statement == nil {
			return verifierAttestation{}, refuse(verifierNoAttestationCode)
		}
		if observed.Signature.Certificate["runInvocationURI"] == invocation(id) {
			selected = observed
			matches++
		}
	}
	switch matches {
	case 0:
		return verifierAttestation{}, refuse(runIdentityMismatchCode)
	case 1:
		return selected, nil
	default:
		return verifierAttestation{}, refuse("verifier-ambiguous-attestation")
	}
}

func verifierProducer(cert map[string]string) (producer, error) {
	issuer := cert["issuer"]
	if issuer == "" {
		return producer{}, refuse("verifier-identity-absent")
	}
	repository, repoOK := strings.CutPrefix(cert["sourceRepositoryURI"], githubURLPrefix)
	workflow, workflowOK := strings.CutPrefix(cert["buildSignerURI"], githubURLPrefix)
	if !repoOK || !workflowOK {
		return producer{}, refuse("verifier-identity-untrusted-host")
	}
	return producer{Issuer: issuer, Repository: repository, WorkflowRef: workflow}, nil
}
