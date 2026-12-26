package fst

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"zimo/internal/core/store"
)

func TestEnglishCachedCompactFST(t *testing.T) {
	cache, err := store.Open(filepath.Join("..", "..", "..", "models"))
	if err != nil {
		t.Fatal(err)
	}
	data, err := cache.ReadArtifact("en-US", store.ArtifactFST)
	if errors.Is(err, store.ErrNotCached) || errors.Is(err, os.ErrNotExist) {
		t.Skip("en-US FST cache is absent")
	}
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.NumStates() != 1_921_076 {
		t.Fatalf("states = %d, want 1921076", parsed.NumStates())
	}
	if parsed.NumArcs() != 6_708_178 {
		t.Fatalf("arcs = %d, want 6708178", parsed.NumArcs())
	}
	if parsed.NumLabels() != 315 || parsed.NumFinals() == 0 || parsed.NumFutures() == 0 {
		t.Fatalf("unexpected topology: labels=%d finals=%d futures=%d",
			parsed.NumLabels(), parsed.NumFinals(), parsed.NumFutures())
	}
	lm := NewBackoffLM(parsed)
	state := lm.Start()
	next, cost, ok := lm.Advance(state, 2)
	if !ok || next >= parsed.NumStates() || cost < 0 {
		t.Fatalf("advance(start, 2) = (%d, %g, %t)", next, cost, ok)
	}
	if mathIsInvalid(lm.Finish(next)) {
		t.Fatalf("finish returned invalid cost")
	}
}

func mathIsInvalid(value float64) bool {
	return value < 0 || value != value
}
