package tflite

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"zimo/internal/core/store"
)

func TestDequantizeHybridAndAffineUint8(t *testing.T) {
	data := []byte{0, 1, 127, 128, 255}
	wantSigned := []float32{0, 0.5, 63.5, -64, -0.5}
	for _, kind := range []uint8{3, 9} {
		got, err := dequantize(data, kind, 0.5, 0, 0)
		if err != nil || !reflect.DeepEqual(got, wantSigned) {
			t.Fatalf("kind %d: got %v, err %v", kind, got, err)
		}
	}
	got, err := dequantize(data, 3, 0.5, 128, 0)
	if err != nil {
		t.Fatal(err)
	}
	wantAffine := []float32{-64, -63.5, -0.5, 0, 63.5}
	if !reflect.DeepEqual(got, wantAffine) {
		t.Fatalf("affine = %v", got)
	}
	for _, scale := range []float32{0, -1, float32(math.NaN()), float32(math.Inf(1))} {
		if _, err := dequantize(data, 3, scale, 0, 42); err == nil || !strings.Contains(err.Error(), "byte 42") {
			t.Fatalf("scale %v error = %v", scale, err)
		}
	}
}

func TestCustomOptionsAllowPadding(t *testing.T) {
	for _, padding := range []byte{0, 2, 255} {
		got, err := customOptions([]byte{0, 0, 72, 66, 4, 1, 1, padding}, 0)
		if err != nil || got != 50 {
			t.Fatalf("padding %d: got %v, err %v", padding, got, err)
		}
	}
	for _, data := range [][]byte{
		{0, 0, 72, 66, 4, 1, 1},
		{0, 0, 72, 66, 4, 0, 1, 0},
		{0, 0, 128, 191, 4, 1, 1, 0},
		{0, 0, 128, 127, 4, 1, 1, 0},
	} {
		if _, err := customOptions(data, 42); err == nil || !strings.Contains(err.Error(), "byte 42") {
			t.Fatalf("data %v error = %v", data, err)
		}
	}
}

func TestLoadCachedEnglishWeights(t *testing.T) {
	data, err := cachedTFLite()
	if err != nil {
		t.Skip(err)
	}
	weights, err := LoadWeights(data)
	if err != nil {
		t.Fatal(err)
	}
	if weights.InputSize != 10 || weights.NumClasses != 314 || len(weights.Layers) != 6 {
		t.Fatalf("shape: input=%d classes=%d layers=%d",
			weights.InputSize, weights.NumClasses, len(weights.Layers))
	}
	for i, layer := range weights.Layers {
		if layer.Forward.Hidden != 216 || layer.Backward.Hidden != 216 ||
			!layer.Forward.Diagonal || !layer.Backward.Diagonal || layer.CellClip != 50 {
			t.Fatalf("layer %d: %+v", i, layer)
		}
	}
	if len(weights.FCBias) != 314 || len(weights.FCWeights) != 314*432 {
		t.Fatalf("fc shapes: weights=%d bias=%d", len(weights.FCWeights), len(weights.FCBias))
	}
}

func TestTruncatedModelReturnsByteErrors(t *testing.T) {
	data, err := cachedTFLite()
	if err != nil {
		t.Skip(err)
	}
	for _, length := range []int{0, 1, 4, 7, 8, 16, 100, len(data) / 4} {
		_, err := LoadWeights(data[:length])
		if err == nil || !strings.Contains(err.Error(), "byte ") {
			t.Fatalf("length %d: error = %v", length, err)
		}
	}
}

func cachedTFLite() ([]byte, error) {
	cache, err := store.Open(filepath.Join("..", "..", "..", "models"))
	if err != nil {
		return nil, err
	}
	data, err := cache.ReadArtifact("en-US", store.ArtifactTFLite)
	if errors.Is(err, store.ErrNotCached) || errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("en-US TFLite cache is absent")
	}
	return data, err
}
