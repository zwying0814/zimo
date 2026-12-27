package recognizer

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"

	"zimo/internal/core/decoder"
	"zimo/internal/core/mat"
	"zimo/internal/core/settings"
	"zimo/internal/core/store"
)

type goldenCandidate struct {
	Text  string  `json:"text"`
	Score float64 `json:"score"`
}

type goldenDocument struct {
	Trials []struct {
		ID          string            `json:"id"`
		LogitsShape [2]int            `json:"logits_shape"`
		Greedy      goldenCandidate   `json:"greedy"`
		LMNative    []goldenCandidate `json:"lm_native"`
		LMEmpirical []goldenCandidate `json:"lm_empirical"`
	} `json:"trials"`
}

func TestEnglishGoldenGreedyAndLanguageModel(t *testing.T) {
	cache, err := store.Open(filepath.Join("..", "..", "..", "models"))
	if err != nil {
		t.Fatal(err)
	}
	model, err := LoadFromCache(cache, "en-US", true)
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
	var document goldenDocument
	if err := json.Unmarshal(data, &document); err != nil {
		t.Fatal(err)
	}
	native := settings.DefaultDecoderSettings()
	empirical := settings.EmpiricalDecoderSettings()
	for _, trial := range document.Trials {
		logits := readGoldenLogits(t, filepath.Join(root, "testdata", "goldens", "logits", trial.ID+".f32"),
			trial.LogitsShape[0], trial.LogitsShape[1])
		greedy, err := decoder.Greedy(logits, model.Alphabet)
		if err != nil {
			t.Fatalf("%s greedy: %v", trial.ID, err)
		}
		assertCandidate(t, trial.ID+" greedy", greedy,
			decoder.Candidate{Text: trial.Greedy.Text, Score: trial.Greedy.Score})

		actualNative, err := model.DecodeLogits(logits, len(trial.LMNative), native)
		if err != nil {
			t.Fatalf("%s native: %v", trial.ID, err)
		}
		assertCandidates(t, trial.ID+" native", actualNative, trial.LMNative)

		actualEmpirical, err := model.DecodeLogits(logits, len(trial.LMEmpirical), empirical)
		if err != nil {
			t.Fatalf("%s empirical: %v", trial.ID, err)
		}
		assertCandidates(t, trial.ID+" empirical", actualEmpirical, trial.LMEmpirical)
	}
}

func readGoldenLogits(t *testing.T, path string, rows, columns int) *mat.Mat {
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

func assertCandidates(t *testing.T, label string, actual []decoder.Candidate, expected []goldenCandidate) {
	t.Helper()
	if len(actual) != len(expected) {
		t.Fatalf("%s: got %d candidates, want %d\nactual=%+v", label, len(actual), len(expected), actual)
	}
	for index := range actual {
		assertCandidate(t, label, actual[index], decoder.Candidate{Text: expected[index].Text, Score: expected[index].Score})
	}
}

func assertCandidate(t *testing.T, label string, actual, expected decoder.Candidate) {
	t.Helper()
	if actual.Text != expected.Text || math.Abs(actual.Score-expected.Score) > 1e-7 {
		t.Fatalf("%s: got %q %.12f, want %q %.12f",
			label, actual.Text, actual.Score, expected.Text, expected.Score)
	}
}
