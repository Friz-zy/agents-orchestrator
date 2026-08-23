package logstore

import (
	"context"
	"testing"

	"github.com/rzv/agents-orchestrator/internal/domain"
)

func TestOffsetsRemainMonotonicAcrossReopenAndAfterFilter(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	id := domain.ID("session")
	first := New(root)
	if err := first.Append(ctx, id, "stdout", []byte("one")); err != nil {
		t.Fatal(err)
	}
	if err := first.Append(ctx, id, "stderr", []byte("two")); err != nil {
		t.Fatal(err)
	}
	second := New(root)
	if err := second.Append(ctx, id, "stdout", []byte("three")); err != nil {
		t.Fatal(err)
	}
	entries, err := second.Read(ctx, id, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Offset != 1 || entries[1].Offset != 2 {
		t.Fatalf("entries after offset 0 = %#v", entries)
	}
	entries, err = second.Read(ctx, id, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("entries after last offset = %#v", entries)
	}
}
