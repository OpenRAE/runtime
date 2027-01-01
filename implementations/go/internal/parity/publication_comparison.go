package parity

import "encoding/json"

func compareCaseResults(c Case, want, got json.RawMessage) (string, error) {
	if c.Surface == "http-trace" {
		return compareProjected(want, got, httpTraceComparison)
	}
	if receiptHTTPCase(c) {
		return compareProjected(want, got, participantHTTPComparison)
	}

	return compareResults(want, got)
}

func compareProjected(want, got json.RawMessage, project func(json.RawMessage) (json.RawMessage, error)) (string, error) {
	expected, err := project(want)
	if err != nil {
		return "", err
	}
	actual, err := project(got)
	if err != nil {
		return "", err
	}
	return compareResults(expected, actual)
}
