package mat

import (
	"fmt"
	"math"
)

type Mat struct {
	rows int
	cols int
	data []float32
}

func Zeros(rows, cols int) Mat {
	return Mat{rows: rows, cols: cols, data: make([]float32, rows*cols)}
}

func FromVec(rows, cols int, data []float32) Mat {
	if len(data) != rows*cols {
		panic(fmt.Sprintf("mat: data length %d does not match %dx%d", len(data), rows, cols))
	}
	return Mat{rows: rows, cols: cols, data: data}
}

func (m Mat) Rows() int {
	return m.rows
}

func (m Mat) Cols() int {
	return m.cols
}

func (m Mat) Data() []float32 {
	return m.data
}

func (m Mat) Row(index int) []float32 {
	return m.data[index*m.cols : (index+1)*m.cols]
}

func (m Mat) At(row, col int) float32 {
	return m.data[row*m.cols+col]
}

func (m Mat) ApproxEqual(other Mat, tolerance float64) bool {
	if m.rows != other.rows || m.cols != other.cols {
		return false
	}
	for i, value := range m.data {
		delta := math.Abs(float64(value - other.data[i]))
		if delta > tolerance {
			return false
		}
	}
	return true
}
