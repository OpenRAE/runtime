package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"sync"
	"unicode/utf8"

	"github.com/OpenRAE/rae/implementations/go/contract/validation"

	"github.com/OpenRAE/rae/implementations/go/base/canonjson"
	"github.com/OpenRAE/rae/implementations/go/base/ingress"
)

// maxRequestBytes is the default request limit and the largest one that every route can apply.
const maxRequestBytes = 1_000_000

// maxEscapedByteGrowth is the largest growth when json.Marshal escapes one byte, for example "<" to "\u003c".
const maxEscapedByteGrowth = 6

func requestLimits() ingress.Limits {
	return ingress.Limits{MaxBytes: maxRequestBytes, MaxDepth: 64}
}

// normalizedLimits bounds the text that the handler makes from a request within the request limit.
func normalizedLimits() ingress.Limits {
	limits := requestLimits()
	limits.MaxBytes *= maxEscapedByteGrowth
	return limits
}

func decodeBody(raw []byte, body any) bool {
	if !utf8.Valid(raw) {
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	decoder.UseNumber()
	return decoder.Decode(body) == nil && decoder.Decode(&struct{}{}) == io.EOF
}
func normalJSON(raw []byte) ([]byte, bool) {
	var value any
	if !decodeBody(raw, &value) {
		return nil, false
	}
	encoded, err := json.Marshal(value)
	return encoded, err == nil
}
func portableBody(raw []byte, contract string, body any) bool {
	normalized, ok := normalJSON(raw)
	if !ok {
		return false
	}
	validator, err := httpValidator()
	if err != nil {
		return false
	}
	return validator.CheckPortable(contract, normalized, normalizedLimits()) == nil && json.Unmarshal(normalized, body) == nil
}
func portableCarrier(contract string, value any) bool {
	raw, err := json.Marshal(value)
	if err != nil {
		return false
	}
	var body any
	return portableBody(raw, contract, &body)
}
func sameJSON(raw []byte, value any) bool {
	expected, err := json.Marshal(value)
	if err != nil {
		return false
	}
	normalized, ok := normalJSON(raw)
	if !ok {
		return false
	}
	left, leftErr := canonjson.JCS(normalized)
	right, rightErr := canonjson.JCS(expected)
	return leftErr == nil && rightErr == nil && bytes.Equal(left, right)
}

var httpSchemas = sync.OnceValues(func() (*validation.Validator, error) { return validation.New(nil) }) //nolint:gochecknoglobals // Immutable compiled data or a synchronized process-level cache.
