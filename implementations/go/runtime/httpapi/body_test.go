package httpapi

import (
	"strings"
	"testing"

	"github.com/OpenRAE/rae/implementations/go/contract/binding"
)

func TestCancellationBodyAcceptsThePublishedOptionalFields(t *testing.T) {
	var command binding.WorkflowCancellationRequestV1
	if !portableBody([]byte(`{"reason":"rr"}`), "workflow-cancellation-request-v1", &command) {
		t.Fatal("valid optional cancellation reason was refused")
	}
}

func TestCancellationBodyAdmitsAReasonWhoseEscapedTextExceedsTheRequestLimit(t *testing.T) {
	const prefix, suffix = `{"reason":"`, `"}`
	reason := strings.Repeat("<", maxRequestBytes-len(prefix)-len(suffix))
	var command binding.WorkflowCancellationRequestV1
	if !portableBody([]byte(prefix+reason+suffix), "workflow-cancellation-request-v1", &command) {
		t.Fatal("valid cancellation reason within the request limit was refused")
	}
}
