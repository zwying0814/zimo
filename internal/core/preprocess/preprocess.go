package preprocess

import (
	"fmt"
	"math"

	"zimo/internal/core/ink"
	"zimo/internal/core/settings"
)

const float32Epsilon = float32(1.1920928955078125e-07)

func cloneStrokes(strokes []ink.Stroke) []ink.Stroke {
	out := make([]ink.Stroke, len(strokes))
	for i, stroke := range strokes {
		out[i] = ink.Stroke{
			X:     append([]float64(nil), stroke.X...),
			Y:     append([]float64(nil), stroke.Y...),
			T:     append([]float64(nil), stroke.T...),
			PenUp: stroke.PenUp,
		}
	}
	return out
}

func NormalizeTime(strokes []ink.Stroke) []ink.Stroke {
	out := cloneStrokes(strokes)
	if len(strokes) == 0 || len(strokes[0].T) == 0 {
		return out
	}
	origin := float32(strokes[0].T[0])
	for i := range out {
		for j := range out[i].T {
			out[i].T[j] = float64(float32(out[i].T[j]) - origin)
		}
	}
	return out
}

func HallucinateTime(strokes []ink.Stroke, interval float32, force bool) []ink.Stroke {
	out := cloneStrokes(strokes)
	if !force {
		allTimed := true
		for _, stroke := range strokes {
			if len(stroke.T) != len(stroke.X) {
				allTimed = false
				break
			}
		}
		if allTimed {
			return out
		}
	}
	index := 0
	for i := range out {
		out[i].T = hallucinatedTimes(index, len(out[i].X), interval)
		index += len(out[i].X)
	}
	return out
}

func hallucinatedTimes(index, length int, interval float32) []float64 {
	start := float32(index)
	step := float32(index+1) - start
	out := make([]float64, length)
	for i := range out {
		out[i] = float64((start + float32(i)*step) * interval)
	}
	return out
}

func NormalizeSize(strokes []ink.Stroke, margin float32, firstPointOrigin bool) []ink.Stroke {
	var first *ink.Stroke
	for i := range strokes {
		if len(strokes[i].X) != 0 {
			first = &strokes[i]
			break
		}
	}
	if first == nil {
		return cloneStrokes(strokes)
	}
	xmin, xmax := coordinateBounds(strokes, true)
	ymin, ymax := coordinateBounds(strokes, false)
	height := ymax - ymin
	widthHeight := (xmax - xmin) / 100.0
	if widthHeight > height {
		height = widthHeight
	}
	if height < float32Epsilon {
		height = 1.0
	}
	margin = margin * height
	denominator := height + 2.0*margin
	y0 := ymin - margin
	x0 := xmin - margin
	if firstPointOrigin {
		x0 = float32(first.X[0])
	}
	out := cloneStrokes(strokes)
	for i := range out {
		for j := range out[i].X {
			out[i].X[j] = float64((float32(out[i].X[j]) - x0) / denominator)
		}
		for j := range out[i].Y {
			out[i].Y[j] = float64((float32(out[i].Y[j]) - y0) / denominator)
		}
	}
	return out
}

func coordinateBounds(strokes []ink.Stroke, useX bool) (float32, float32) {
	minValue := float32(math.Inf(1))
	maxValue := float32(math.Inf(-1))
	for _, stroke := range strokes {
		if len(stroke.X) == 0 {
			continue
		}
		values := stroke.X
		if !useX {
			values = stroke.Y
		}
		for _, raw := range values {
			value := float32(raw)
			if value <= minValue || math.IsNaN(float64(value)) {
				minValue = value
			}
			if value >= maxValue || math.IsNaN(float64(value)) {
				maxValue = value
			}
		}
	}
	return minValue, maxValue
}

func AddPenUpStrokes(strokes []ink.Stroke) []ink.Stroke {
	var real []ink.Stroke
	for _, stroke := range strokes {
		if len(stroke.X) != 0 {
			real = append(real, stroke)
		}
	}
	out := make([]ink.Stroke, 0, len(real)*2)
	for i, stroke := range real {
		down := cloneStroke(stroke)
		down.PenUp = false
		out = append(out, down)
		if i+1 >= len(real) {
			continue
		}
		next := real[i+1]
		last := len(stroke.X) - 1
		bridge := ink.Stroke{
			X:     []float64{stroke.X[last], next.X[0]},
			Y:     []float64{stroke.Y[last], next.Y[0]},
			PenUp: true,
		}
		if len(stroke.T) > 0 && len(next.T) > 0 {
			bridge.T = []float64{stroke.T[len(stroke.T)-1], next.T[0]}
		}
		out = append(out, bridge)
	}
	return out
}

func cloneStroke(stroke ink.Stroke) ink.Stroke {
	return ink.Stroke{
		X:     append([]float64(nil), stroke.X...),
		Y:     append([]float64(nil), stroke.Y...),
		T:     append([]float64(nil), stroke.T...),
		PenUp: stroke.PenUp,
	}
}

func Run(strokes []ink.Stroke, steps []settings.PreprocessingStep) ([]ink.Stroke, error) {
	for index, stroke := range strokes {
		if len(stroke.X) != len(stroke.Y) {
			return nil, fmt.Errorf("preprocess: stroke %d: x/y lengths differ (%d vs %d)",
				index, len(stroke.X), len(stroke.Y))
		}
	}
	out := cloneStrokes(strokes)
	for _, step := range steps {
		switch step.Kind {
		case settings.StepNormalizeTime:
			out = NormalizeTime(out)
		case settings.StepHallucinateTime:
			out = HallucinateTime(out, step.Interval, step.Force)
		case settings.StepNormalizeSize, settings.StepNormalizeSizeWritingGuideFirstStroke:
			out = NormalizeSize(out, step.Margin, step.FirstPointOrigin)
		case settings.StepAddPenUpStrokes:
			out = AddPenUpStrokes(out)
		default:
			return nil, fmt.Errorf("preprocess: unsupported step %q (field %d)", step.Name, step.Field)
		}
	}
	return out, nil
}
