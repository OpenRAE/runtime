package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestRuntimeOutputLimitBoundaries(t *testing.T) {
	t.Parallel()
	for _, limit := range []int{0, 1, 2} {
		t.Run(strings.Repeat("x", limit)+"limit", func(t *testing.T) {
			t.Parallel()
			checkOutputLimit(t, limit)
		})
	}
	output := boundedOutput{limit: 1}
	if n, err := output.Write([]byte("xx")); err != nil || n != 2 || !output.overflow || output.Len() != 0 {
		t.Fatal("overflow without cancellation", n, err)
	}
}

func checkOutputLimit(t *testing.T, limit int) {
	t.Helper()
	cancelled := false
	output := boundedOutput{limit: limit, cancel: func() { cancelled = true }}
	for range limit {
		if n, err := output.Write([]byte("x")); err != nil || n != 1 || output.overflow || cancelled {
			t.Fatalf("write before limit: n=%d err=%v overflow=%v cancelled=%v", n, err, output.overflow, cancelled)
		}
	}
	if n, err := output.Write(nil); err != nil || n != 0 || output.overflow || cancelled || output.Len() != limit {
		t.Fatal("exact limit refused", n, err)
	}
	if n, err := output.Write([]byte("y")); err != nil || n != 1 || !output.overflow || !cancelled {
		t.Fatal("excess output accepted", n, err)
	}
	// Overflow stays set, including when a later write would fit.
	cancelled = false
	if n, err := output.Write(nil); err != nil || n != 0 || !output.overflow || !cancelled {
		t.Fatal("overflow state lost", n, err)
	}
	if !bytes.Equal(output.Bytes(), bytes.Repeat([]byte("x"), limit)) {
		t.Fatal("overflow changed retained output")
	}
}
