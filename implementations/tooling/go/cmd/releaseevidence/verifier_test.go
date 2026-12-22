package main

import (
	"bytes"
	"encoding/json"
	"testing"
)

func verifierEntry(t *testing.T, data []byte) json.RawMessage {
	t.Helper()
	var entries []json.RawMessage
	if err := json.Unmarshal(data, &entries); err != nil || len(entries) != 1 {
		t.Fatal("invalid verifier fixture", err)
	}
	return entries[0]
}

func TestRuntimeVerifierSixSubjectStatement(t *testing.T) {
	t.Parallel()
	f := nativeFixture(t)
	assets, err := f.verify()
	if err != nil || len(assets) != 6 {
		t.Fatal("incomplete asset fixture", err)
	}
	p := reviewedProfile(t)
	predicate := releasePredicate(f.identity, p.SDL, nil, "inventory")
	for i, wanted := range assets {
		for _, kind := range []string{"success", "absent", "duplicate", "another-digest"} {
			t.Run(wanted.Filename+"/"+kind, func(t *testing.T) {
				subjects := sixSubjectFixture(assets, i, kind)
				data := signedSubjectsResult(t, f.identity, subjects, predicate)
				wantCode := "admission-subject-digest-mismatch"
				if kind == "success" {
					wantCode = ""
				}
				if err := verifyStatement(data, f.identity, wanted, predicate, p); failureCode(err) != wantCode {
					t.Fatalf("got %q (%v), want %q", failureCode(err), err, wantCode)
				}
			})
		}
	}
}

func sixSubjectFixture(assets []asset, wanted int, kind string) []attestedSubject {
	subjects := make([]attestedSubject, len(assets))
	for i, a := range assets {
		subjects[i] = attestedSubject{Name: a.Filename, Digest: map[string]string{"sha256": a.SHA256}}
	}
	next := (wanted + 1) % len(assets)
	switch kind {
	case "absent":
		subjects[wanted].Name = "foreign"
	case "duplicate":
		subjects[next] = subjects[wanted]
	case "another-digest":
		subjects[wanted].Digest = subjects[next].Digest
	}
	return subjects
}

func TestRuntimeVerifierSelectsCurrentAttempt(t *testing.T) {
	_, id, a, _ := signedFixture(t)
	id.RunAttempt = "3"
	profile := reviewedProfile(t)
	predicate := releasePredicate(id, profile.SDL, nil, "")
	current := verifierEntry(t, signedAssetResult(t, id, a, predicate))
	earlierID := id
	earlierID.RunAttempt = "2"
	earlier := verifierEntry(t, signedAssetResult(t, earlierID, a, releasePredicate(earlierID, profile.SDL, nil, "")))
	earlierID.RunAttempt = "1"
	first := verifierEntry(t, signedAssetResult(t, earlierID, a, releasePredicate(earlierID, profile.SDL, nil, "")))
	foreignID := id
	foreignID.RunID = "41"
	foreign := verifierEntry(t, signedAssetResult(t, foreignID, a, predicate))
	wrongSigner := bytes.ReplaceAll(current, []byte("/"+nativeWorkflow+"@"), []byte("/.github/workflows/foreign.yml@"))
	wrongSubject := a
	wrongSubject.SHA256 = "foreign"
	for _, tc := range []struct {
		name    string
		entries []json.RawMessage
		code    string
	}{
		{"current-first", []json.RawMessage{current, earlier, first}, ""},
		{"current-last", []json.RawMessage{first, earlier, current}, ""},
		{"current-middle", []json.RawMessage{first, current, earlier}, ""},
		{"current-only", []json.RawMessage{current}, ""},
		{"earlier-only", []json.RawMessage{first, earlier}, runIdentityMismatchCode},
		{"foreign-run-only", []json.RawMessage{foreign}, runIdentityMismatchCode},
		{"duplicate-current", []json.RawMessage{current, earlier, current}, "verifier-ambiguous-attestation"},
		{"wrong-current-signer", []json.RawMessage{wrongSigner, earlier}, "admission-attestation-foreign-producer"},
		{"wrong-current-subject", []json.RawMessage{earlier, verifierEntry(t, signedAssetResult(t, id, wrongSubject, predicate))}, "admission-subject-digest-mismatch"},
		{"wrong-current-predicate", []json.RawMessage{earlier, verifierEntry(t, signedAssetResult(t, id, a, map[string]any{}))}, runIdentityMismatchCode},
		{"empty", []json.RawMessage{}, "verifier-no-attestation"},
		{"malformed-first", []json.RawMessage{json.RawMessage(`{}`), current}, "verifier-identity-absent"},
		{"malformed-last", []json.RawMessage{current, json.RawMessage(`{}`)}, "verifier-identity-absent"},
		{"nonobject", []json.RawMessage{current, json.RawMessage(`42`)}, "verifier-no-attestation"},
		{"null", []json.RawMessage{current, json.RawMessage(`null`)}, "verifier-identity-absent"},
		{"malformed-certificate", []json.RawMessage{current, bytes.Replace(earlier, []byte(`"issuer":"`+githubIssuer+`"`), []byte(`"issuer":42`), 1)}, "verifier-no-attestation"},
		{"malformed-statement", []json.RawMessage{current, bytes.Replace(earlier, []byte(`"_type":"https://in-toto.io/Statement/v1"`), []byte(`"_type":42`), 1)}, "verifier-no-attestation"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, err := json.Marshal(tc.entries)
			if err != nil {
				t.Fatal(err)
			}
			if err = verifyStatement(data, id, a, predicate, profile); failureCode(err) != tc.code {
				t.Fatalf("got %q (%v), want %q", failureCode(err), err, tc.code)
			}
		})
	}
}

// The keys match the real gh certificate. Every value is a string.
func TestRuntimeVerifierRealCertificateShape(t *testing.T) {
	v, id, a, predicate := signedFixture(t)
	cert := map[string]string{
		"certificateIssuer":                   "CN=sigstore-intermediate,O=sigstore.dev",
		"subjectAlternativeName":              githubURLPrefix + id.Repository + "/" + nativeWorkflow + "@" + sourceRef(id),
		"issuer":                              githubIssuer,
		"githubWorkflowTrigger":               "push",
		"githubWorkflowSHA":                   id.WorkflowSHA,
		"githubWorkflowName":                  "Go release",
		"githubWorkflowRepository":            id.Repository,
		"githubWorkflowRef":                   sourceRef(id),
		"buildSignerURI":                      githubURLPrefix + id.Repository + "/" + nativeWorkflow + "@" + sourceRef(id),
		"buildSignerDigest":                   id.WorkflowSHA,
		"runnerEnvironment":                   "github-hosted",
		"sourceRepositoryURI":                 githubURLPrefix + id.Repository,
		"sourceRepositoryDigest":              id.SourceSHA,
		"sourceRepositoryRef":                 sourceRef(id),
		"sourceRepositoryIdentifier":          "212613049",
		"sourceRepositoryOwnerURI":            githubURLPrefix + "OpenRAE",
		"sourceRepositoryOwnerIdentifier":     "59704711",
		"buildConfigURI":                      githubURLPrefix + id.WorkflowRef,
		"buildConfigDigest":                   id.WorkflowSHA,
		"buildTrigger":                        "push",
		"runInvocationURI":                    invocation(id),
		"sourceRepositoryVisibilityAtSigning": "public",
	}
	v["signature"] = map[string]any{"certificate": cert}
	if err := verifyStatement(encodeVerification(t, v), id, a, predicate, reviewedProfile(t)); err != nil {
		t.Fatal(err)
	}
	// An extra certificate key must still have a string value.
	invalidCert := make(map[string]any, len(cert)+1)
	for key, value := range cert {
		invalidCert[key] = value
	}
	invalidCert["extra"] = 42
	v["signature"] = map[string]any{"certificate": invalidCert}
	if err := verifyStatement(encodeVerification(t, v), id, a, predicate, reviewedProfile(t)); failureCode(err) != "verifier-no-attestation" {
		t.Fatal("wrong certificate type refusal", err)
	}
}
