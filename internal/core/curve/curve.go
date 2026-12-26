package curve

import (
	"fmt"
	"math"

	"zimo/internal/core/ink"
	"zimo/internal/core/settings"
)

type Omega [4][3]float64

type StrokeSegments struct {
	PenUp  bool
	Kept   []int
	Curves [][2]int
}

type Segmentation struct {
	Strokes []StrokeSegments
}

func (s *Segmentation) NumCurves() int {
	total := 0
	for _, stroke := range s.Strokes {
		total += len(stroke.Curves)
	}
	return total
}

func Segment(strokes []ink.Stroke, cfg settings.CurveSettings) (*Segmentation, error) {
	segmentation := &Segmentation{}
	for index, stroke := range strokes {
		raw, err := StrokePoints(stroke, index)
		if err != nil {
			return nil, err
		}
		diagonal := float64(ink.BBoxDiagonal(raw))
		kept := ThinPoints(raw)
		points := make([]ink.Point, len(kept))
		for i, keptIndex := range kept {
			points[i] = raw[keptIndex]
		}
		NormalizeCurveTime(points)
		var curves [][2]int
		if len(points) != 0 {
			splitPoints(points, 0, cfg, diagonal, &curves)
		}
		for {
			var merged [][2]int
			changed := false
			for i := 0; i < len(curves); {
				if i+1 < len(curves) {
					combinedRange := [2]int{curves[i][0], curves[i+1][1]}
					combined := points[combinedRange[0] : combinedRange[1]+1]
					omega, _, params := FitCubic(combined)
					wrong, bend := fitFailures(combined, omega, params, cfg, diagonal)
					if !wrong && !bend {
						merged = append(merged, combinedRange)
						i += 2
						changed = true
						continue
					}
				}
				merged = append(merged, curves[i])
				i++
			}
			curves = merged
			if !changed {
				break
			}
		}
		segmentation.Strokes = append(segmentation.Strokes, StrokeSegments{
			PenUp:  stroke.PenUp,
			Kept:   kept,
			Curves: curves,
		})
	}
	return segmentation, nil
}

func StrokePoints(stroke ink.Stroke, index int) ([]ink.Point, error) {
	if !stroke.IsTimed() {
		return nil, fmt.Errorf(
			"curve: malformed input (x.size != t.size). stroke=%d: x=%d, y=%d, t=%d",
			index, len(stroke.X), len(stroke.Y), len(stroke.T),
		)
	}
	points := make([]ink.Point, stroke.Len())
	for i := range points {
		points[i] = ink.Point{
			X: float32(stroke.X[i]),
			Y: float32(stroke.Y[i]),
			T: float32(stroke.T[i]),
		}
	}
	return points, nil
}

func ThinPoints(points []ink.Point) []int {
	n := len(points)
	if n < 2 {
		out := make([]int, n)
		for i := range out {
			out[i] = i
		}
		return out
	}
	cumulative := make([]float32, n)
	for i := 1; i < n; i++ {
		cumulative[i] = cumulative[i-1] + distance(points[i], points[i-1])
	}
	e := ink.BBoxDiagonal(points) * 0.00034526698
	e2 := e * e
	length := make([]int, n)
	pred := make([]int, n)
	prefixMax := make([]int, n)
	for i := range length {
		length[i] = 1
	}
	best := 0
	for i := 1; i < n; i++ {
		pred[i] = i
		for j := i - 1; j >= 0; j-- {
			if length[i] > prefixMax[j]+1 {
				break
			}
			candidate := length[j] + 1
			if candidate < length[i] {
				continue
			}
			if !(cumulative[i]-cumulative[j] > e) {
				continue
			}
			dx := points[i].X - points[j].X
			dy := points[i].Y - points[j].Y
			if !(dx*dx+dy*dy > e2) {
				continue
			}
			length[i] = candidate
			pred[i] = j
			if length[i] >= length[best] {
				best = i
			}
		}
		prefixMax[i] = length[best]
	}
	indices := make([]int, 0, length[best])
	index := best
	for i := 0; i < length[best]; i++ {
		indices = append(indices, index)
		index = pred[index]
	}
	for left, right := 0, len(indices)-1; left < right; left, right = left+1, right-1 {
		indices[left], indices[right] = indices[right], indices[left]
	}
	return indices
}

func distance(a, b ink.Point) float32 {
	dx := a.X - b.X
	dy := a.Y - b.Y
	return float32(math.Sqrt(float64(dx*dx + dy*dy)))
}

func sumF32(values []float32) float32 {
	n := len(values)
	if n < 8 {
		result := float32(math.Copysign(0, -1))
		for _, value := range values {
			result += value
		}
		return result
	}
	if n <= 128 {
		var accumulators [8]float32
		copy(accumulators[:], values[:8])
		end := n - n%8
		for start := 8; start < end; start += 8 {
			for j := 0; j < 8; j++ {
				accumulators[j] += values[start+j]
			}
		}
		result := ((accumulators[0] + accumulators[1]) + (accumulators[2] + accumulators[3])) +
			((accumulators[4] + accumulators[5]) + (accumulators[6] + accumulators[7]))
		for _, value := range values[end:] {
			result += value
		}
		return result
	}
	half := (n / 2) / 8 * 8
	return sumF32(values[:half]) + sumF32(values[half:])
}

func NormalizeCurveTime(points []ink.Point) {
	if len(points) == 0 {
		return
	}
	duration := points[len(points)-1].T - points[0].T
	if duration > 0 {
		distances := make([]float32, len(points)-1)
		for i := 0; i+1 < len(points); i++ {
			distances[i] = distance(points[i+1], points[i])
		}
		scale := sumF32(distances) / duration
		for i := range points {
			points[i].T *= scale
		}
	} else {
		for i := range points {
			points[i].T = 0
		}
	}
}

func vandermonde(s float64) [4]float64 {
	return [4]float64{1, s, s * s, s * s * s}
}

func solveCoeffs(points []ink.Point, params []float64) Omega {
	n := len(points)
	var omega Omega
	if n == 0 {
		return omega
	}
	if n == 1 {
		omega[0][0] = float64(points[0].X)
		omega[0][1] = float64(points[0].Y)
		return omega
	}
	cols := n
	if cols > 4 {
		cols = 4
	}
	a := make([][4]float64, n)
	b := make([][3]float64, n)
	for i, s := range params {
		a[i] = vandermonde(s)
		b[i] = [3]float64{float64(points[i].X), float64(points[i].Y), float64(points[i].T)}
	}
	for k := 0; k < cols; k++ {
		normSquared := 0.0
		for i := k; i < n; i++ {
			normSquared += a[i][k] * a[i][k]
		}
		norm := math.Sqrt(normSquared)
		alpha := -math.Copysign(norm, a[k][k])
		v := make([]float64, n-k)
		for i := k; i < n; i++ {
			v[i-k] = a[i][k]
		}
		v[0] -= alpha
		vv := 0.0
		for _, value := range v {
			vv += value * value
		}
		if vv == 0 {
			continue
		}
		for j := k; j < cols; j++ {
			dot := 0.0
			for i, factor := range v {
				dot += factor * a[k+i][j]
			}
			scale := 2.0 * dot / vv
			for i, factor := range v {
				a[k+i][j] -= scale * factor
			}
		}
		for d := 0; d < 3; d++ {
			dot := 0.0
			for i, factor := range v {
				dot += factor * b[k+i][d]
			}
			scale := 2.0 * dot / vv
			for i, factor := range v {
				b[k+i][d] -= scale * factor
			}
		}
		a[k][k] = alpha
	}
	for k := cols - 1; k >= 0; k-- {
		for d := 0; d < 3; d++ {
			tail := 0.0
			for j := k + 1; j < cols; j++ {
				tail += a[k][j] * omega[j][d]
			}
			omega[k][d] = (b[k][d] - tail) / a[k][k]
		}
	}
	return omega
}

func evaluate(omega Omega, basis [4]float64) [3]float64 {
	var out [3]float64
	for d := 0; d < 3; d++ {
		out[d] = ((basis[0]*omega[0][d] + basis[1]*omega[1][d]) + basis[2]*omega[2][d]) +
			basis[3]*omega[3][d]
	}
	return out
}

func sse(points []ink.Point, omega Omega, params []float64) float64 {
	total := 0.0
	for i, point := range points {
		q := evaluate(omega, vandermonde(params[i]))
		rx := float64(point.X) - q[0]
		ry := float64(point.Y) - q[1]
		rt := float64(point.T) - q[2]
		total += rx*rx + ry*ry + rt*rt
	}
	return total
}

func initialS(points []ink.Point) []float64 {
	s := make([]float64, len(points))
	cumulative := float32(0)
	for i := 1; i < len(points); i++ {
		dx := points[i].X - points[i-1].X
		dy := points[i].Y - points[i-1].Y
		cumulative += float32(math.Hypot(float64(dx), float64(dy)))
		s[i] = float64(cumulative)
	}
	total := 0.0
	if len(s) != 0 {
		total = s[len(s)-1]
	}
	for i := range s {
		if total > 1e-12 {
			s[i] /= total
		} else if len(s) > 1 {
			s[i] = float64(i) / float64(len(s)-1)
		} else {
			s[i] = 0
		}
	}
	return s
}

func FitCubic(points []ink.Point) (Omega, float64, []float64) {
	params := initialS(points)
	omega := solveCoeffs(points, params)
	errorValue := sse(points, omega, params)
	if len(points) <= 1 {
		return omega, errorValue, params
	}
	for iteration := 0; iteration < 8; iteration++ {
		updated := make([]float64, len(params))
		for i, point := range points {
			s := params[i]
			q := evaluate(omega, vandermonde(s))
			d1 := evaluate(omega, [4]float64{0, 1, 2 * s, 3 * s * s})
			d2 := evaluate(omega, [4]float64{0, 0, 2, 6 * s})
			rx := float64(point.X) - q[0]
			ry := float64(point.Y) - q[1]
			f := d1[0]*rx + d1[1]*ry
			fp := (d2[0]*rx + d2[1]*ry) - (d1[0]*d1[0] + d1[1]*d1[1])
			step := 0.0
			if math.Abs(fp) > 1e-12 {
				step = f / fp
			}
			updated[i] = clamp(s-step, 0, 1)
		}
		next := solveCoeffs(points, updated)
		nextError := sse(points, next, updated)
		if nextError > errorValue-1e-12 {
			break
		}
		params, omega, errorValue = updated, next, nextError
	}
	return omega, errorValue, params
}

func ControlPointsF32(omega Omega) [4][3]float32 {
	var w [4][3]float32
	for i := 0; i < 4; i++ {
		for d := 0; d < 3; d++ {
			w[i][d] = float32(omega[i][d])
		}
	}
	var out [4][3]float32
	for d := 0; d < 3; d++ {
		out[0][d] = w[0][d]
		out[1][d] = w[0][d] + w[1][d]/3.0
		out[2][d] = w[0][d] + 2.0*w[1][d]/3.0 + w[2][d]/3.0
		out[3][d] = w[0][d] + w[1][d] + w[2][d] + w[3][d]
	}
	return out
}

func sub(a, b [3]float32) [2]float32 {
	return [2]float32{a[0] - b[0], a[1] - b[1]}
}

func dot(a, b [2]float32) float32 {
	return mul32(a[0], b[0]) + mul32(a[1], b[1])
}

func norm(a [2]float32) float32 {
	return float32(math.Sqrt(float64(dot(a, a))))
}

//go:noinline
func mul32(a, b float32) float32 {
	return a * b
}

func fitFailures(points []ink.Point, omega Omega, params []float64, cfg settings.CurveSettings, diagonal float64) (bool, bool) {
	maxSquared := 0.0
	total := 0.0
	for i, point := range points {
		q := evaluate(omega, vandermonde(params[i]))
		dx := float64(point.X) - q[0]
		dy := float64(point.Y) - q[1]
		squared := dx*dx + dy*dy
		if squared > maxSquared || math.IsNaN(squared) {
			maxSquared = squared
		}
		total += squared
	}
	wrong := math.Sqrt(maxSquared) > cfg.Tol2*diagonal ||
		math.Sqrt(total/float64(len(points))) > cfg.Tol3*diagonal
	if len(points) < 4 {
		return wrong, false
	}
	control := ControlPointsF32(omega)
	v := sub(control[1], control[0])
	middle := sub(control[2], control[1])
	w := sub(control[2], control[3])
	lv, lm, lw := norm(v), norm(middle), norm(w)
	chord := norm(sub(control[3], control[0]))
	ratio := ((lv + lm) + lw) / chord
	a := dot(v, middle) / lv
	b := -dot(w, middle) / lw
	minimum := a
	if b < a {
		minimum = b
	}
	score := minimum / lm
	bend := !(chord > 0.0 &&
		ratio <= float32(cfg.MaxArcRatio) &&
		score >= float32(cfg.SplitCosThreshold))
	return wrong, bend
}

func splitAtMinAngle(points []ink.Point, radius float64) *int {
	radius32 := float32(radius)
	bestScore := float32(1.0)
	var best *int
	for i := 1; i < len(points)-1; i++ {
		left := i - 1
		right := i + 1
		for left >= 0 && distance(points[i], points[left]) < radius32 {
			left--
		}
		for right < len(points) && distance(points[right], points[i]) < radius32 {
			right++
		}
		if left < 0 || right >= len(points) {
			continue
		}
		a := [2]float32{points[i].X - points[left].X, points[i].Y - points[left].Y}
		b := [2]float32{points[right].X - points[i].X, points[right].Y - points[i].Y}
		score := dot(a, b) / (norm(a) * norm(b))
		if score < bestScore {
			bestScore = score
			index := i
			best = &index
		}
	}
	return best
}

func splitAtMaxCurvature(omega Omega, params []float64) int {
	s := make([]float32, len(params))
	for i, value := range params {
		s[i] = float32(value)
	}
	var w [4][3]float32
	for i := 0; i < 4; i++ {
		for d := 0; d < 3; d++ {
			w[i][d] = float32(omega[i][d])
		}
	}
	a, b := s[1], s[len(s)-2]
	h := (b - a) / 99.0
	best := float32(-1.0)
	star := a
	for j := 0; j < 100; j++ {
		var t float32
		if abs32(a) <= abs32(b) {
			if j == 99 {
				t = b
			} else {
				t = a + float32(j)*h
			}
		} else if j == 0 {
			t = a
		} else {
			t = b + (float32(j)-99.0)*h
		}
		var d1, d2 [2]float32
		for d := 0; d < 2; d++ {
			d1[d] = ((0.0*w[0][d] + w[1][d]) + (2.0*t)*w[2][d]) + (3.0*t*t)*w[3][d]
			d2[d] = ((0.0*w[0][d] + 0.0*w[1][d]) + 2.0*w[2][d]) + (6.0*t)*w[3][d]
		}
		num := abs32(d1[0]*d2[1] - d1[1]*d2[0])
		speed2 := dot(d1, d1)
		den := float32(math.Sqrt(float64((speed2 * speed2) * speed2)))
		kappa := float32(0)
		if den > 0 {
			kappa = num / den
		}
		if kappa > best || (math.IsNaN(float64(kappa)) && !math.IsNaN(float64(best))) {
			best = kappa
			star = t
		}
	}
	index := 1
	nearest := abs32(s[1] - star)
	for i := 2; i < len(s)-1; i++ {
		delta := abs32(s[i] - star)
		if delta < nearest || (math.IsNaN(float64(delta)) && !math.IsNaN(float64(nearest))) {
			nearest = delta
			index = i
		}
	}
	return index
}

func splitPoints(points []ink.Point, start int, cfg settings.CurveSettings, diagonal float64, out *[][2]int) {
	if len(points) < 4 {
		*out = append(*out, [2]int{start, start + len(points) - 1})
		return
	}
	omega, _, params := FitCubic(points)
	wrong, bend := fitFailures(points, omega, params, cfg, diagonal)
	var corner *int
	if wrong {
		corner = splitAtMinAngle(points, cfg.Tol1*diagonal)
	}
	var index int
	if corner != nil {
		index = *corner
	} else if bend {
		index = splitAtMaxCurvature(omega, params)
	} else {
		*out = append(*out, [2]int{start, start + len(points) - 1})
		return
	}
	index = clampInt(index, 1, len(points)-2)
	splitPoints(points[:index+1], start, cfg, diagonal, out)
	splitPoints(points[index:], start+index, cfg, diagonal, out)
}

func clamp(v, low, high float64) float64 {
	if v < low {
		return low
	}
	if v > high {
		return high
	}
	return v
}

func clampInt(v, low, high int) int {
	if v < low {
		return low
	}
	if v > high {
		return high
	}
	return v
}

func abs32(value float32) float32 {
	return float32(math.Abs(float64(value)))
}
