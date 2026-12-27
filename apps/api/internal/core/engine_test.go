package core

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestEngineRejectsInvalidRecognitionRequests(t *testing.T) {
	engine, err := New(Config{ModelsDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		request RecognitionRequest
	}{
		{
			name: "empty strokes",
		},
		{
			name: "mismatched coordinates",
			request: RecognitionRequest{Strokes: []Stroke{{
				X: []float64{1, 2},
				Y: []float64{1},
			}}},
		},
		{
			name: "non-finite coordinate",
			request: RecognitionRequest{Strokes: []Stroke{{
				X: []float64{math.NaN()},
				Y: []float64{1},
			}}},
		},
		{
			name: "nbest too large",
			request: RecognitionRequest{
				NBest:   MaxNBest + 1,
				Strokes: []Stroke{{X: []float64{1}, Y: []float64{1}}},
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := engine.Recognize(context.Background(), test.request)
			if !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("error = %v, want ErrInvalidInput", err)
			}
		})
	}
}

func TestEngineRejectsInvalidWeights(t *testing.T) {
	engine, err := New(Config{ModelsDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	weights := DefaultGroupWeights()
	weights.GapWeight = math.Inf(1)
	_, err = engine.Segment(context.Background(), SegmentationRequest{
		Recognition: RecognitionRequest{
			Strokes: []Stroke{{X: []float64{1}, Y: []float64{1}}},
		},
		Weights: &weights,
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("error = %v, want ErrInvalidInput", err)
	}
}

func TestEngineRequiresLocalModelIndex(t *testing.T) {
	engine, err := New(Config{ModelsDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	_, err = engine.Recognize(context.Background(), RecognitionRequest{
		Strokes: []Stroke{{X: []float64{1}, Y: []float64{1}}},
	})
	if !errors.Is(err, ErrModelUnavailable) {
		t.Fatalf("error = %v, want ErrModelUnavailable", err)
	}
}

func TestEngineFiltersLanguagesAndRejectsDisabledLanguages(t *testing.T) {
	modelsDir := t.TempDir()
	index := map[string]any{
		"files": map[string]any{},
		"languages": map[string]any{
			"en-US":   map[string]string{},
			"zh-Hani": map[string]string{},
		},
	}
	data, err := json.Marshal(index)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(modelsDir, "index.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	engine, err := New(Config{
		ModelsDir:        modelsDir,
		AllowedLanguages: []string{"en-US"},
	})
	if err != nil {
		t.Fatal(err)
	}
	languages, err := engine.Languages(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(languages) != 1 || languages[0] != "en-US" {
		t.Fatalf("Languages() = %v, want [en-US]", languages)
	}

	_, err = engine.Recognize(context.Background(), RecognitionRequest{
		Language: "zh-Hani",
		Strokes:  []Stroke{{X: []float64{1}, Y: []float64{1}}},
	})
	if !errors.Is(err, ErrUnsupportedLanguage) {
		t.Fatalf("Recognize() error = %v, want ErrUnsupportedLanguage", err)
	}
}
