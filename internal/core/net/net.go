package net

import (
	"fmt"
	"math"

	"zimo/internal/core/mat"
	"zimo/internal/core/tflite"
)

func Direction(features *mat.Mat, weights *tflite.DirectionWeights, cellClip float32, reverse bool) (mat.Mat, error) {
	if features.Cols() != weights.Input {
		return mat.Mat{}, fmt.Errorf("net: expected features [T, %d], got [T, %d]", weights.Input, features.Cols())
	}
	if err := finite(features.Data(), "features"); err != nil {
		return mat.Mat{}, err
	}
	if math.IsNaN(float64(cellClip)) || math.IsInf(float64(cellClip), 0) || cellClip < 0 {
		return mat.Mat{}, fmt.Errorf("net: cell clipping threshold must be finite and nonnegative")
	}
	hidden, input := weights.Hidden, weights.Input
	if hidden <= 0 || input <= 0 {
		return mat.Mat{}, fmt.Errorf("net: LSTM dimensions must be positive")
	}
	gates, err := size(tflite.Gates, hidden)
	if err != nil {
		return mat.Mat{}, err
	}
	inputCount, err := size(gates, input)
	if err != nil {
		return mat.Mat{}, err
	}
	if err := checkTensor(weights.InputKernels, inputCount, "input kernels"); err != nil {
		return mat.Mat{}, err
	}
	recurrentCount := gates
	if !weights.Diagonal {
		recurrentCount, err = size(gates, hidden)
		if err != nil {
			return mat.Mat{}, err
		}
	}
	if err := checkTensor(weights.RecurrentKernels, recurrentCount, "recurrent kernels"); err != nil {
		return mat.Mat{}, err
	}
	if err := checkTensor(weights.Biases, gates, "gate biases"); err != nil {
		return mat.Mat{}, err
	}
	if err := checkTensor(weights.InitialActivation, hidden, "initial activation"); err != nil {
		return mat.Mat{}, err
	}
	if err := checkTensor(weights.InitialCell, hidden, "initial cell"); err != nil {
		return mat.Mat{}, err
	}
	projected, err := project(features, weights.InputKernels, weights.Biases)
	if err != nil {
		return mat.Mat{}, err
	}
	h := append([]float32(nil), weights.InitialActivation...)
	c := append([]float32(nil), weights.InitialCell...)
	output := mat.Zeros(features.Rows(), hidden)
	for step := 0; step < features.Rows(); step++ {
		t := step
		if reverse {
			t = features.Rows() - 1 - step
		}
		gateRow := projected.Row(t)
		for gate, value := range gateRow {
			var recurrent float32
			if weights.Diagonal {
				recurrent = weights.RecurrentKernels[gate] * h[gate%hidden]
			} else {
				start := gate * hidden
				recurrent = dot(weights.RecurrentKernels[start:start+hidden], h)
			}
			gateRow[gate] = value + recurrent
		}
		for j := 0; j < hidden; j++ {
			inputGate := sigmoid(gateRow[j])
			forgetGate := sigmoid(gateRow[hidden+j])
			candidate := tanh32(gateRow[2*hidden+j])
			outGate := sigmoid(gateRow[3*hidden+j])
			c[j] = forgetGate*c[j] + inputGate*candidate
			if cellClip > 0 {
				c[j] = clamp32(c[j], -cellClip, cellClip)
			}
			h[j] = outGate * tanh32(c[j])
		}
		copy(output.Row(t), h)
	}
	return output, nil
}

func Bidirectional(features *mat.Mat, layer *tflite.LayerWeights) (mat.Mat, error) {
	forward, err := Direction(features, &layer.Forward, layer.CellClip, false)
	if err != nil {
		return mat.Mat{}, err
	}
	backward, err := Direction(features, &layer.Backward, layer.CellClip, true)
	if err != nil {
		return mat.Mat{}, err
	}
	width := forward.Cols() + backward.Cols()
	if width < forward.Cols() || width < backward.Cols() {
		return mat.Mat{}, fmt.Errorf("net: bidirectional output width overflow")
	}
	if _, err := size(features.Rows(), width); err != nil {
		return mat.Mat{}, err
	}
	output := mat.Zeros(features.Rows(), width)
	for t := 0; t < features.Rows(); t++ {
		copy(output.Row(t), forward.Row(t))
		copy(output.Row(t)[forward.Cols():], backward.Row(t))
	}
	return output, nil
}

func Forward(weights *tflite.NetworkWeights, features *mat.Mat) (mat.Mat, error) {
	if features.Cols() != weights.InputSize {
		return mat.Mat{}, fmt.Errorf("net: expected features [T, %d], got [T, %d]", weights.InputSize, features.Cols())
	}
	if err := finite(features.Data(), "features"); err != nil {
		return mat.Mat{}, err
	}
	if weights.InputSize <= 0 || weights.NumClasses <= 0 {
		return mat.Mat{}, fmt.Errorf("net: network dimensions must be positive")
	}
	current := *features
	for i := range weights.Layers {
		next, err := Bidirectional(&current, &weights.Layers[i])
		if err != nil {
			return mat.Mat{}, err
		}
		current = next
	}
	fcWeightCount, err := size(weights.NumClasses, current.Cols())
	if err != nil {
		return mat.Mat{}, err
	}
	if err := checkTensor(weights.FCWeights, fcWeightCount, "fully connected weights"); err != nil {
		return mat.Mat{}, err
	}
	if err := checkTensor(weights.FCBias, weights.NumClasses, "fully connected bias"); err != nil {
		return mat.Mat{}, err
	}
	return project(&current, weights.FCWeights, weights.FCBias)
}

func size(rows, cols int) (int, error) {
	if rows < 0 || cols < 0 || (rows != 0 && cols > maxInt/rows) {
		return 0, fmt.Errorf("net: matrix dimensions %dx%d overflow", rows, cols)
	}
	return rows * cols, nil
}

const maxInt = int(^uint(0) >> 1)

func finite(values []float32, name string) error {
	for _, value := range values {
		if math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
			return fmt.Errorf("net: %s must be finite", name)
		}
	}
	return nil
}

func checkTensor(values []float32, expected int, name string) error {
	if len(values) != expected {
		return fmt.Errorf("net: %s: expected %d values, got %d", name, expected, len(values))
	}
	return finite(values, name)
}

func dot(a, b []float32) float32 {
	sum := float32(0)
	for i := range a {
		sum += a[i] * b[i]
	}
	return sum
}

func project(input *mat.Mat, kernels, biases []float32) (mat.Mat, error) {
	if _, err := size(input.Rows(), len(biases)); err != nil {
		return mat.Mat{}, err
	}
	if len(biases) == 0 {
		return mat.Zeros(input.Rows(), 0), nil
	}
	kernelCount, err := size(len(biases), input.Cols())
	if err != nil {
		return mat.Mat{}, err
	}
	if len(kernels) != kernelCount {
		return mat.Mat{}, fmt.Errorf("net: projection kernels: expected %d values, got %d", kernelCount, len(kernels))
	}
	output := mat.Zeros(input.Rows(), len(biases))
	for t := 0; t < input.Rows(); t++ {
		row := output.Row(t)
		inputRow := input.Row(t)
		for j := range row {
			start := j * input.Cols()
			row[j] = dot(kernels[start:start+input.Cols()], inputRow) + biases[j]
		}
	}
	return output, nil
}

func sigmoid(x float32) float32 {
	e := float32(math.Exp(float64(-abs32(x))))
	if x >= 0 {
		return 1.0 / (1.0 + e)
	}
	return e / (1.0 + e)
}

func tanh32(x float32) float32 {
	return float32(math.Tanh(float64(x)))
}

func abs32(x float32) float32 {
	return float32(math.Abs(float64(x)))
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

var _ = fmt.Sprintf
