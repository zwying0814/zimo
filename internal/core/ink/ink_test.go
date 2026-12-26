package ink

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadStrokes(t *testing.T) {
	path := filepath.Join("..", "..", "..", "testdata", "hi.json")
	strokes, err := LoadStrokes(path)
	if errors.Is(err, os.ErrNotExist) {
		t.Skip("testdata is not present")
	}
	if err != nil {
		t.Fatal(err)
	}
	if len(strokes) != 4 {
		t.Fatalf("len(strokes) = %d, want 4", len(strokes))
	}
	if strokes[0].Len() != 24 {
		t.Fatalf("strokes[0].Len() = %d, want 24", strokes[0].Len())
	}
	if !strokes[0].IsTimed() {
		t.Fatal("strokes[0] should be timed")
	}
	points, err := strokes[0].Points()
	if err != nil {
		t.Fatal(err)
	}
	if points[0].X != 10 || points[0].Y != 8 || points[0].T != 0 {
		t.Fatalf("first point = %+v", points[0])
	}
}

func TestUntimedStrokePreservesLengthMismatch(t *testing.T) {
	strokes, err := ParseStrokes([]byte(`{"strokes":[{"x":[0,1],"y":[0,1],"t":[0]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if strokes[0].IsTimed() {
		t.Fatal("stroke with mismatched time should not be timed")
	}
	if _, err := strokes[0].Points(); err == nil {
		t.Fatal("Points should reject mismatched time")
	}
}

func TestBBoxDiagonal(t *testing.T) {
	got := BBoxDiagonal([]Point{{X: 0, Y: 0}, {X: 3, Y: 4}})
	if math.Abs(float64(got-5.0)) > 1e-6 {
		t.Fatalf("diagonal = %v, want 5", got)
	}
}
