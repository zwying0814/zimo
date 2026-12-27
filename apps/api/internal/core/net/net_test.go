package net

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"

	"zimo/internal/core/mat"
	"zimo/internal/core/store"
	"zimo/internal/core/tflite"
)

type goldenDocument struct {
	Model struct {
		NumClasses  int       `json:"num_classes"`
		InputSize   int       `json:"input_size"`
		Layers      int       `json:"layers"`
		HiddenSizes []int     `json:"hidden_sizes"`
		CellClips   []float64 `json:"cell_clips"`
		BlankIndex  int       `json:"blank_index"`
		CharsetSize int       `json:"charset_size"`
	} `json:"model"`
	Trials []struct {
		ID          string      `json:"id"`
		Features    [][]float64 `json:"features"`
		LogitsShape [2]int      `json:"logits_shape"`
	} `json:"trials"`
}

func TestEnglishWeightsAndAllGoldenLogits(t *testing.T) {
	cache, err := store.Open(filepath.Join("..", "..", "..", "models"))
	if err != nil {
		t.Fatal(err)
	}
	modelBytes, err := cache.ReadArtifact("en-US", store.ArtifactTFLite)
	if errors.Is(err, store.ErrNotCached) || errors.Is(err, os.ErrNotExist) {
		t.Skip("en-US TFLite cache is absent")
	}
	if err != nil {
		t.Fatal(err)
	}
	weights, err := tflite.LoadWeights(modelBytes)
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join("..", "..", "..")
	documentBytes, err := os.ReadFile(filepath.Join(root, "testdata", "goldens", "goldens.json"))
	if os.IsNotExist(err) {
		t.Skip("testdata is not present")
	}
	if err != nil {
		t.Fatal(err)
	}
	var document goldenDocument
	if err := json.Unmarshal(documentBytes, &document); err != nil {
		t.Fatal(err)
	}
	if len(document.Trials) != 74 {
		t.Fatalf("trials = %d, want 74", len(document.Trials))
	}
	if len(weights.Layers) != document.Model.Layers ||
		weights.InputSize != document.Model.InputSize ||
		weights.NumClasses != document.Model.NumClasses {
		t.Fatalf("network shape does not match golden model")
	}
	for i, layer := range weights.Layers {
		if layer.Forward.Hidden != document.Model.HiddenSizes[i] ||
			layer.Backward.Hidden != document.Model.HiddenSizes[i] ||
			layer.CellClip != float32(document.Model.CellClips[i]) {
			t.Fatalf("layer %d does not match golden metadata", i)
		}
	}
	empty, err := Forward(weights, ptrMat(mat.Zeros(0, weights.InputSize)))
	if err != nil {
		t.Fatal(err)
	}
	if empty.Rows() != 0 || empty.Cols() != weights.NumClasses {
		t.Fatalf("empty output = [%d, %d]", empty.Rows(), empty.Cols())
	}

	worstDelta := float32(0)
	worstID := ""
	worstIndex := 0
	var worstActual, worstExpected float32
	frames, matches := 0, 0
	for _, trial := range document.Trials {
		features := make([]float32, 0, len(trial.Features)*weights.InputSize)
		for _, row := range trial.Features {
			if len(row) != weights.InputSize {
				t.Fatalf("%s: feature width %d", trial.ID, len(row))
			}
			for _, value := range row {
				features = append(features, float32(value))
			}
		}
		input := mat.FromVec(len(trial.Features), weights.InputSize, features)
		actual, err := Forward(weights, &input)
		if err != nil {
			t.Fatalf("%s: %v", trial.ID, err)
		}
		if actual.Rows() != trial.LogitsShape[0] || actual.Cols() != trial.LogitsShape[1] {
			t.Fatalf("%s: logits shape [%d,%d], want %v",
				trial.ID, actual.Rows(), actual.Cols(), trial.LogitsShape)
		}
		expected, err := goldenLogits(filepath.Join(root, "testdata", "goldens", "logits", trial.ID+".f32"))
		if err != nil {
			t.Fatal(err)
		}
		if len(actual.Data()) != len(expected) {
			t.Fatalf("%s: logits length %d, want %d", trial.ID, len(actual.Data()), len(expected))
		}
		for i, value := range actual.Data() {
			if math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
				t.Fatalf("%s: nonfinite logit at %d", trial.ID, i)
			}
			delta := value - expected[i]
			if delta < 0 {
				delta = -delta
			}
			if delta > worstDelta {
				worstDelta = delta
				worstID = trial.ID
				worstIndex = i
				worstActual, worstExpected = value, expected[i]
			}
		}
		for row := 0; row < actual.Rows(); row++ {
			frames++
			start := row * weights.NumClasses
			if argmax(actual.Data()[start:start+weights.NumClasses]) ==
				argmax(expected[start:start+weights.NumClasses]) {
				matches++
			}
		}
	}
	t.Logf("74 trials: worst absolute logit deviation %g at %s index %d (got %g, expected %g); argmax %d/%d",
		worstDelta, worstID, worstIndex, worstActual, worstExpected, matches, frames)
	if matches != frames {
		t.Fatalf("argmax matches %d/%d", matches, frames)
	}
	if worstDelta > 1e-3 {
		t.Fatalf("worst logit deviation %g exceeds 1e-3", worstDelta)
	}
}

func ptrMat(value mat.Mat) *mat.Mat {
	return &value
}

func goldenLogits(path string) ([]float32, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(data)%4 != 0 {
		return nil, errors.New("golden logits length is not a multiple of 4")
	}
	out := make([]float32, len(data)/4)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(data[i*4 : i*4+4]))
	}
	return out, nil
}

func argmax(values []float32) int {
	bestIndex := 0
	best := float32(math.Inf(-1))
	for i, value := range values {
		if value > best {
			best = value
			bestIndex = i
		}
	}
	return bestIndex
}
