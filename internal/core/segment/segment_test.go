package segment

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"zimo/internal/core/decoder"
	"zimo/internal/core/ink"
	"zimo/internal/core/mat"
	"zimo/internal/core/recognizer"
	"zimo/internal/core/store"
)

type segmentGoldenDocument struct {
	Trials []struct {
		ID          string `json:"id"`
		Ink         string `json:"ink"`
		LogitsShape [2]int `json:"logits_shape"`
		Greedy      struct {
			Text string `json:"text"`
		} `json:"greedy"`
	} `json:"trials"`
}

func TestHybridAndMidpointGoldens(t *testing.T) {
	cache, err := store.Open(filepath.Join("..", "..", "..", "models"))
	if err != nil {
		t.Fatal(err)
	}
	engine, err := recognizer.LoadFromCache(cache, "en-US", false)
	if errors.Is(err, store.ErrNotCached) || errors.Is(err, os.ErrNotExist) {
		t.Skip("en-US model cache is absent")
	}
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join("..", "..", "..")
	data, err := os.ReadFile(filepath.Join(root, "testdata", "goldens", "goldens.json"))
	if os.IsNotExist(err) {
		t.Skip("testdata is not present")
	}
	if err != nil {
		t.Fatal(err)
	}
	var document segmentGoldenDocument
	if err := json.Unmarshal(data, &document); err != nil {
		t.Fatal(err)
	}
	expected := map[string][2]string{
		"reference-hi":        {"h:[0] | i:[1, 2, 3]", "h:[0, 1] | i:[2, 3]"},
		"reference-cat":       {"c:[0] | a:[1] | t:[2, 3, 4]", "c:[0] | a:[1, 2] | t:[3, 4]"},
		"reference-hi-legacy": {"h:[0] | i:[1, 2, 3]", "h:[0, 1] | i:[2, 3]"},
		"word-hi":             {"h:[0] | i:[1, 2, 3]", "h:[0, 1] | i:[2, 3]"},
		"word-cat":            {"c:[0] | a:[1] | t:[2, 3, 4]", "c:[0] | a:[1, 2] | t:[3, 4]"},
		"word-dog":            {"d:[0] | o:[1, 2] | g:[3, 4]", "d:[0, 1] | o:[2] | g:[3, 4]"},
		"word-go":             {"g:[0] | o:[1, 2]", "g:[0, 1] | o:[2]"},
		"word-no":             {"n:[0] | o:[1, 2]", "n:[0, 1] | o:[2]"},
		"word-on":             {"o:[0] | n:[1, 2]", "o:[0] | n:[1, 2]"},
		"word-up":             {"u:[0, 1] | p:[2, 3]", "u:[0, 1] | p:[2, 3]"},
		"word-in":             {"i:[0, 1] | n:[2, 3]", "i:[0, 1] | n:[2, 3]"},
		"word-it":             {"i:[0] | t:[1, 2, 3]", "i:[0, 1] | t:[2, 3]"},
		"word-at":             {"a:[0, 1] | t:[2, 3]", "a:[0, 1] | t:[2, 3]"},
		"word-to":             {"t:[0] | o:[1, 2]", "t:[0, 1] | o:[2]"},
		"word-an":             {"a:[0, 1] | n:[2, 3]", "a:[0, 1] | n:[2, 3]"},
		"word-me":             {"m:[0, 1] | e:[2, 3]", "m:[0, 1, 2] | e:[3]"},
		"word-we":             {"w:[0] | e:[1]", "w:[0] | e:[1]"},
		"word-he":             {"h:[0] | e:[1, 2]", "h:[0, 1] | e:[2]"},
		"word-be":             {"b:[0] | e:[1, 2]", "b:[0, 1] | e:[2]"},
		"word-do":             {"d:[0] | o:[1, 2]", "d:[0, 1] | o:[2]"},
		"word-so":             {"s:[0] | o:[1]", "s:[0] | o:[1]"},
		"word-the":            {"t:[0, 1] | h:[2, 3] | e:[4]", "t:[0, 1] | h:[2, 3] | e:[4]"},
		"word-and":            {"a:[0, 1] | n:[2, 3] | d:[4, 5]", "a:[0, 1] | n:[2, 3] | d:[4, 5]"},
	}
	count := 0
	for _, trial := range document.Trials {
		point, ok := expected[trial.ID]
		if !ok {
			continue
		}
		count++
		strokes, err := ink.LoadStrokes(filepath.Join(root, trial.Ink))
		if err != nil {
			t.Fatal(err)
		}
		sources, err := TraceCurveSources(strokes, engine.Spec.CurveSettings, engine.Spec.Pipeline)
		if err != nil {
			t.Fatalf("%s trace sources: %v", trial.ID, err)
		}
		logits := loadSegmentLogits(t, filepath.Join(root, "testdata", "goldens", "logits", trial.ID+".f32"),
			trial.LogitsShape[0], trial.LogitsShape[1])
		if sources == nil || len(sources) != logits.Rows() {
			t.Fatalf("%s sources=%d frames=%d", trial.ID, len(sources), logits.Rows())
		}
		probabilities, err := decoder.LogSoftmax(logits)
		if err != nil {
			t.Fatal(err)
		}
		classes, texts := GreedyTokens(probabilities, logits.Rows(), logits.Cols(), engine.Alphabet)
		if len(classes) != len([]rune(trial.Greedy.Text)) {
			t.Fatalf("%s greedy tokens=%d text=%q", trial.ID, len(classes), trial.Greedy.Text)
		}
		alignments, err := ViterbiAlign(logits, classes, texts, sources, engine.Alphabet.Blank)
		if err != nil {
			t.Fatalf("%s align: %v", trial.ID, err)
		}
		midpoint, err := AssignByCTCMidpoint(strokes, alignments)
		if err != nil {
			t.Fatalf("%s midpoint: %v", trial.ID, err)
		}
		hybrid, err := GroupStrokesHybrid(strokes, alignments, DefaultGroupWeights())
		if err != nil {
			t.Fatalf("%s hybrid: %v", trial.ID, err)
		}
		if got := formatGroups(midpoint); got != point[0] {
			t.Errorf("%s midpoint = %s, want %s", trial.ID, got, point[0])
		}
		if got := formatGroups(hybrid); got != point[1] {
			t.Errorf("%s hybrid = %s, want %s", trial.ID, got, point[1])
		}
	}
	if count != 23 {
		t.Fatalf("checked %d multi-character trials, want 23", count)
	}
}

func loadSegmentLogits(t *testing.T, path string, rows, columns int) *mat.Mat {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != rows*columns*4 {
		t.Fatalf("%s: byte length %d does not match %dx%d", path, len(data), rows, columns)
	}
	values := make([]float32, rows*columns)
	for index := range values {
		values[index] = math.Float32frombits(binary.LittleEndian.Uint32(data[index*4 : index*4+4]))
	}
	matrix := mat.FromVec(rows, columns, values)
	return &matrix
}

func formatGroups(groups []Group) string {
	parts := make([]string, len(groups))
	for index, group := range groups {
		indices := make([]string, len(group.StrokeIndices))
		for position, value := range group.StrokeIndices {
			indices[position] = fmt.Sprintf("%d", value)
		}
		parts[index] = group.Char + ":[" + strings.Join(indices, ", ") + "]"
	}
	return strings.Join(parts, " | ")
}
