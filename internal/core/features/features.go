package features

import (
	"fmt"
	"math"

	"zimo/internal/core/curve"
	"zimo/internal/core/ink"
	"zimo/internal/core/mat"
	"zimo/internal/core/preprocess"
	"zimo/internal/core/settings"
)

func CurveFeatures(omega curve.Omega, penUp bool, cfg settings.CurveSettings) []float32 {
	points := curve.ControlPointsF32(omega)
	dx := points[3][0] - points[0][0]
	dy := points[3][1] - points[0][1]
	vx := points[1][0] - points[0][0]
	vy := points[1][1] - points[0][1]
	wx := points[2][0] - points[3][0]
	wy := points[2][1] - points[3][1]
	length := sqrt32(dx*dx + dy*dy)
	d1 := float32(0)
	d2 := float32(0)
	if length > 0 {
		d1 = sqrt32(vx*vx+vy*vy) / length
		d2 = sqrt32(wx*wx+wy*wy) / length
	}
	a1 := atan2f(dx*vy-dy*vx, dx*vx+dy*vy)
	a2 := atan2f(dy*wx-dx*wy, -dx*wx-dy*wy)
	pen := float32(1.0)
	if penUp {
		pen = 0
	}
	values := []float32{pen, dx, dy, a1, d1, a2, d2}
	if cfg.InterpolateTime {
		g1 := float32(omega[1][2])
		g2 := float32(omega[2][2])
		g3 := float32(omega[3][2])
		values = append(values,
			(g1+g2)+g3,
			g1/3.0,
			(-g1/3.0-(2.0*g2)/3.0)-g3,
		)
	}
	if cfg.NormalizeOutputsToZeroOne {
		for _, index := range []int{1, 2, 7, 8, 9} {
			if index < len(values) {
				values[index] = clamp32((values[index]+1.0)/2.0, 0, 1)
			}
		}
		pi := float32(math.Pi)
		for _, index := range []int{3, 5} {
			values[index] = clamp32((values[index]+pi)/(2.0*pi), 0, 1)
		}
		for _, index := range []int{4, 6} {
			values[index] = clamp32(values[index], 0, 1)
		}
	}
	return values
}

func Encode(strokes []ink.Stroke, seg *curve.Segmentation, cfg settings.CurveSettings) (mat.Mat, error) {
	if !cfg.UseAnglesRatios {
		return mat.Mat{}, fmt.Errorf("features: only angles/ratios curve features are implemented")
	}
	if cfg.GenerateSecondOrderFeatures {
		return mat.Mat{}, fmt.Errorf("features: second-order curve features are not implemented")
	}
	if len(strokes) != len(seg.Strokes) {
		return mat.Mat{}, fmt.Errorf("features: segmentation has %d strokes for %d input strokes",
			len(seg.Strokes), len(strokes))
	}
	width := cfg.NumFeatures()
	data := make([]float32, 0, seg.NumCurves()*width)
	for index, stroke := range strokes {
		structure := seg.Strokes[index]
		raw, err := curve.StrokePoints(stroke, index)
		if err != nil {
			return mat.Mat{}, err
		}
		points := make([]ink.Point, 0, len(structure.Kept))
		for keptIndex, rawIndex := range structure.Kept {
			if rawIndex < 0 || rawIndex >= len(raw) {
				return mat.Mat{}, fmt.Errorf("features: stroke %d: kept index %d outside %d samples",
					index, rawIndex, len(raw))
			}
			if keptIndex > 0 && structure.Kept[keptIndex-1] >= rawIndex {
				return mat.Mat{}, fmt.Errorf("features: stroke %d: kept indices must increase strictly", index)
			}
			points = append(points, raw[rawIndex])
		}
		curve.NormalizeCurveTime(points)
		for _, span := range structure.Curves {
			if span[0] > span[1] || span[1] >= len(points) || span[0] < 0 {
				return mat.Mat{}, fmt.Errorf("features: stroke %d: invalid curve range", index)
			}
			omega, _, _ := curve.FitCubic(points[span[0] : span[1]+1])
			data = append(data, CurveFeatures(omega, structure.PenUp, cfg)...)
		}
	}
	return mat.FromVec(seg.NumCurves(), width, data), nil
}

func Extract(strokes []ink.Stroke, cfg settings.CurveSettings, pipeline []settings.PreprocessingStep) (mat.Mat, error) {
	if len(strokes) == 0 {
		return mat.Zeros(0, cfg.NumFeatures()), nil
	}
	processed, err := preprocess.Run(strokes, pipeline)
	if err != nil {
		return mat.Mat{}, err
	}
	seg, err := curve.Segment(processed, cfg)
	if err != nil {
		return mat.Mat{}, err
	}
	return Encode(processed, seg, cfg)
}

func sqrt32(value float32) float32 {
	return float32(math.Sqrt(float64(value)))
}

func atan2f(y, x float32) float32 {
	return float32(math.Atan2(float64(y), float64(x)))
}

func clamp32(value, low, high float32) float32 {
	if value < low {
		return low
	}
	if value > high {
		return high
	}
	return value
}
