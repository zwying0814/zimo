package ink

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
)

type Stroke struct {
	X     []float64 `json:"x"`
	Y     []float64 `json:"y"`
	T     []float64 `json:"t,omitempty"`
	PenUp bool      `json:"pen_up,omitempty"`
}

func (s Stroke) Len() int {
	return len(s.X)
}

func (s Stroke) IsEmpty() bool {
	return len(s.X) == 0
}

func (s Stroke) IsTimed() bool {
	return len(s.T) == len(s.X) && len(s.X) == len(s.Y)
}

type Point struct {
	X float32
	Y float32
	T float32
}

func (s Stroke) Points() ([]Point, error) {
	if len(s.X) != len(s.Y) {
		return nil, fmt.Errorf("ink: x/y length mismatch (%d != %d)", len(s.X), len(s.Y))
	}
	if len(s.T) != 0 && len(s.T) != len(s.X) {
		return nil, fmt.Errorf("ink: t length mismatch (%d != %d)", len(s.T), len(s.X))
	}
	points := make([]Point, len(s.X))
	for i := range s.X {
		points[i] = Point{X: float32(s.X[i]), Y: float32(s.Y[i])}
		if len(s.T) != 0 {
			points[i].T = float32(s.T[i])
		}
	}
	return points, nil
}

func BBoxDiagonal(points []Point) float32 {
	if len(points) == 0 {
		return 0
	}
	x0, x1 := points[0].X, points[0].X
	y0, y1 := points[0].Y, points[0].Y
	for _, point := range points {
		if point.X < x0 || math.IsNaN(float64(point.X)) {
			x0 = point.X
		}
		if point.X > x1 || math.IsNaN(float64(point.X)) {
			x1 = point.X
		}
		if point.Y < y0 || math.IsNaN(float64(point.Y)) {
			y0 = point.Y
		}
		if point.Y > y1 || math.IsNaN(float64(point.Y)) {
			y1 = point.Y
		}
	}
	dx := x1 - x0
	dy := y1 - y0
	return float32(math.Sqrt(float64(dx*dx + dy*dy)))
}

func ParseStrokes(data []byte) ([]Stroke, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("ink: empty JSON input")
	}
	if trimmed[0] == '[' {
		var strokes []Stroke
		if err := json.Unmarshal(trimmed, &strokes); err != nil {
			return nil, fmt.Errorf("ink: parse strokes: %w", err)
		}
		return strokes, nil
	}
	var document struct {
		Strokes []Stroke `json:"strokes"`
	}
	if err := json.Unmarshal(trimmed, &document); err != nil {
		return nil, fmt.Errorf("ink: parse ink document: %w", err)
	}
	if document.Strokes == nil {
		return nil, fmt.Errorf("ink: JSON object has no strokes field")
	}
	return document.Strokes, nil
}

func LoadStrokes(path string) ([]Stroke, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("ink: read %s: %w", path, err)
	}
	strokes, err := ParseStrokes(data)
	if err != nil {
		return nil, fmt.Errorf("ink: parse %s: %w", path, err)
	}
	return strokes, nil
}
