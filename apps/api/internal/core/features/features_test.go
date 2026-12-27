package features

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"

	"zimo/internal/core/curve"
	"zimo/internal/core/ink"
	"zimo/internal/core/settings"
)

type goldenDocument struct {
	Trials []struct {
		Ink      string      `json:"ink"`
		Features [][]float64 `json:"features"`
	} `json:"trials"`
}

func TestAll74FeatureGoldens(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	data, err := os.ReadFile(filepath.Join(root, "testdata", "goldens", "goldens.json"))
	if os.IsNotExist(err) {
		t.Skip("testdata is not present")
	}
	if err != nil {
		t.Fatal(err)
	}
	var document goldenDocument
	if err := json.Unmarshal(data, &document); err != nil {
		t.Fatal(err)
	}
	if len(document.Trials) != 74 {
		t.Fatalf("trials = %d, want 74", len(document.Trials))
	}
	cfg := settings.HandwritingCurveSettings()
	pipeline := settings.HandwritingPipeline()
	matched := 0
	worst := 0.0
	worstWhere := ""
	for _, trial := range document.Trials {
		strokes, err := ink.LoadStrokes(filepath.Join(root, trial.Ink))
		if err != nil {
			t.Fatalf("%s: %v", trial.Ink, err)
		}
		actual, err := Extract(strokes, cfg, pipeline)
		if err != nil {
			t.Fatalf("%s: %v", trial.Ink, err)
		}
		if actual.Rows() != len(trial.Features) {
			t.Fatalf("%s: rows = %d, want %d", trial.Ink, actual.Rows(), len(trial.Features))
		}
		if actual.Cols() != 10 {
			t.Fatalf("%s: cols = %d, want 10", trial.Ink, actual.Cols())
		}
		matched++
		for row, expectedRow := range trial.Features {
			if len(expectedRow) != 10 {
				t.Fatalf("%s row %d: expected width %d", trial.Ink, row, len(expectedRow))
			}
			for col, expected64 := range expectedRow {
				got := actual.At(row, col)
				if math.IsNaN(float64(got)) || math.IsInf(float64(got), 0) {
					t.Fatalf("%s row %d col %d: non-finite %v", trial.Ink, row, col, got)
				}
				expected := float32(expected64)
				delta := math.Abs(float64(got - expected))
				if delta > worst {
					worst = delta
					worstWhere = trial.Ink
				}
				if delta > 1e-5 {
					t.Fatalf("%s row %d col %d: got %v, want %v (delta %g)",
						trial.Ink, row, col, got, expected, delta)
				}
			}
		}
	}
	t.Logf("%d/74 exact row counts; worst feature deviation %g at %s", matched, worst, worstWhere)
}

func TestNativeFeatureLayoutAndTimeLegs(t *testing.T) {
	omega := curve.Omega{
		{0, 0, 1e20},
		{3, 0, 3},
		{0, 0, 6},
		{0, 0, 9},
	}
	cfg := settings.HandwritingCurveSettings()
	row := CurveFeatures(omega, false, cfg)
	if len(row) != 10 {
		t.Fatalf("len(row) = %d, want 10", len(row))
	}
	if row[1] != 3 || row[2] != 0 {
		t.Fatalf("dx/dy = %v/%v", row[1], row[2])
	}
	wantTail := []float32{18, 1, -14}
	for i, want := range wantTail {
		if row[7+i] != want {
			t.Fatalf("time feature %d = %v, want %v", i, row[7+i], want)
		}
	}
}
