package parity

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"testing"
)

type descriptionCloseHandler struct {
	http.Handler

	closeErr error
	closed   int
}

func (h *descriptionCloseHandler) Close() error {
	h.closed++
	return h.closeErr
}

func TestHTTPDescriptionPreservesDecodeAndCloseFailures(t *testing.T) {
	closeErr := errors.New("synthetic close failure")
	handler := &descriptionCloseHandler{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if _, err := io.WriteString(w, `{"openapi":`); err != nil {
				t.Fatal(err)
			}
		}),
		closeErr: closeErr,
	}
	_, err := readHTTPDescription(t.Context(), handler)
	if !errors.Is(err, io.ErrUnexpectedEOF) || !errors.Is(err, closeErr) {
		t.Fatalf("description lost a decode or close failure: %v", err)
	}
	if handler.closed != 1 {
		t.Fatalf("description closed its handler %d times", handler.closed)
	}
}

func TestHTTPDescriptionClosesAfterASuccessfulRead(t *testing.T) {
	for _, closeErr := range []error{nil, errors.New("synthetic close failure")} {
		handler := &descriptionCloseHandler{
			Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if _, err := io.WriteString(w, `{"openapi":"3.1.0","description":"prose"}`); err != nil {
					t.Fatal(err)
				}
			}),
			closeErr: closeErr,
		}
		raw, err := readHTTPDescription(t.Context(), handler)
		if !errors.Is(err, closeErr) || handler.closed != 1 {
			t.Fatal("description lost its close result", err)
		}
		var document map[string]any
		if err := json.Unmarshal(raw, &document); err != nil {
			t.Fatal(err)
		}
		if document["openapi"] != "3.1.0" || document["description"] != nil {
			t.Fatal("description changed its machine-readable schema", document)
		}
	}
}
