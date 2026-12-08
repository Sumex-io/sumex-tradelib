package utils

import (
	"context"
	"testing"
)

func TestTruncationIsReportedOnlyToItsOwnContext(t *testing.T) {
	MarkTruncated(context.Background())

	ctx, truncated := WithTruncation(context.Background())
	_, other := WithTruncation(context.Background())
	if truncated() {
		t.Fatal("truncated before any read")
	}
	MarkTruncated(context.WithValue(ctx, struct{}{}, 1))
	if !truncated() || other() {
		t.Fatalf("truncated = %v, other = %v", truncated(), other())
	}
}
