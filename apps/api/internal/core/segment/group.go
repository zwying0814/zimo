package segment

import (
	"fmt"
	"math"

	"zimo/internal/core/ink"
)

type GroupWeights struct {
	GapWeight          float64
	OverlapPenalty     float64
	AnchorPenalty      float64
	InternalGapPenalty float64
}

func DefaultGroupWeights() GroupWeights {
	return GroupWeights{
		GapWeight:          2.0,
		OverlapPenalty:     4.0,
		AnchorPenalty:      1.5,
		InternalGapPenalty: 0.8,
	}
}

type BBox [4]float64

type Group struct {
	Char          string `json:"char"`
	StrokeIndices []int  `json:"stroke_indices"`
	AnchorFrame   int    `json:"anchor_frame"`
	BBox          BBox   `json:"bbox"`
}

func strokeBBox(stroke ink.Stroke) BBox {
	if len(stroke.X) == 0 {
		return BBox{}
	}
	minX, maxX := stroke.X[0], stroke.X[0]
	minY, maxY := stroke.Y[0], stroke.Y[0]
	for index := 1; index < len(stroke.X); index++ {
		x, y := stroke.X[index], stroke.Y[index]
		if x < minX {
			minX = x
		}
		if x > maxX {
			maxX = x
		}
		if y < minY {
			minY = y
		}
		if y > maxY {
			maxY = y
		}
	}
	return BBox{minX, minY, maxX, maxY}
}

func unionBBox(boxes []BBox) BBox {
	if len(boxes) == 0 {
		return BBox{}
	}
	result := boxes[0]
	for _, box := range boxes[1:] {
		if box[0] < result[0] {
			result[0] = box[0]
		}
		if box[1] < result[1] {
			result[1] = box[1]
		}
		if box[2] > result[2] {
			result[2] = box[2]
		}
		if box[3] > result[3] {
			result[3] = box[3]
		}
	}
	return result
}

func AssignByCTCMidpoint(strokes []ink.Stroke, alignments []Alignment) ([]Group, error) {
	strokeCount, charCount := len(strokes), len(alignments)
	if charCount == 0 || strokeCount == 0 {
		return nil, nil
	}
	if charCount > strokeCount {
		return nil, fmt.Errorf("segment: cannot split %d strokes into %d whole-stroke groups", strokeCount, charCount)
	}
	anchors := make([]float64, charCount)
	for index, alignment := range alignments {
		anchors[index] = alignment.Source.ApproxStrokePosition()
	}
	cuts := make([]int, 0, charCount+1)
	cuts = append(cuts, 0)
	for index := 0; index < charCount-1; index++ {
		middle := 0.5 * (anchors[index] + anchors[index+1])
		cut := int(math.RoundToEven(middle))
		low := cuts[len(cuts)-1] + 1
		high := strokeCount - (charCount - 1 - index)
		if cut < low {
			cut = low
		}
		if cut > high {
			cut = high
		}
		cuts = append(cuts, cut)
	}
	cuts = append(cuts, strokeCount)
	boxes := make([]BBox, strokeCount)
	for index, stroke := range strokes {
		boxes[index] = strokeBBox(stroke)
	}
	groups := make([]Group, 0, charCount)
	for index := 0; index < charCount; index++ {
		start, end := cuts[index], cuts[index+1]
		strokeIndices := make([]int, end-start)
		for offset := range strokeIndices {
			strokeIndices[offset] = start + offset
		}
		groups = append(groups, Group{
			Char:          alignments[index].Char,
			StrokeIndices: strokeIndices,
			AnchorFrame:   alignments[index].PeakFrame,
			BBox:          unionBBox(boxes[start:end]),
		})
	}
	return groups, nil
}

func GroupStrokesHybrid(strokes []ink.Stroke, alignments []Alignment, weights GroupWeights) ([]Group, error) {
	strokeCount, charCount := len(strokes), len(alignments)
	if charCount == 0 || strokeCount == 0 {
		return nil, nil
	}
	if charCount > strokeCount {
		return nil, fmt.Errorf(
			"segment: cannot split %d strokes into %d whole-stroke groups; curve-level splitting is needed",
			strokeCount, charCount)
	}
	boxes := make([]BBox, strokeCount)
	for index, stroke := range strokes {
		boxes[index] = strokeBBox(stroke)
	}
	allBox := unionBBox(boxes)
	inkHeight := math.Max(allBox[3]-allBox[1], 1e-6)
	anchors := make([]float64, charCount)
	for index, alignment := range alignments {
		anchors[index] = alignment.Source.ApproxStrokePosition()
	}
	size := strokeCount + 1
	indexOf := func(start, end int) int { return start*size + end }
	groupBoxes := make([]BBox, size*size)
	groupCost := make([]float64, size*size)
	for start := 0; start < strokeCount; start++ {
		for end := start + 1; end <= strokeCount; end++ {
			box := unionBBox(boxes[start:end])
			groupBoxes[indexOf(start, end)] = box
			maxInnerGap := 0.0
			if end-start >= 2 {
				for split := start + 1; split < end; split++ {
					leftMax := math.Inf(-1)
					for index := start; index < split; index++ {
						leftMax = math.Max(leftMax, boxes[index][2])
					}
					rightMin := math.Inf(1)
					for index := split; index < end; index++ {
						rightMin = math.Min(rightMin, boxes[index][0])
					}
					gap := (rightMin - leftMax) / inkHeight
					if gap > maxInnerGap {
						maxInnerGap = gap
					}
				}
			}
			groupCost[indexOf(start, end)] = -weights.InternalGapPenalty * maxInnerGap
		}
	}
	anchorTerm := func(charIndex, start, end int) float64 {
		position := anchors[charIndex]
		low, high := float64(start), float64(end-1)
		if low <= position && position <= high {
			return 0
		}
		distance := math.Min(math.Abs(position-low), math.Abs(position-high))
		return -weights.AnchorPenalty * distance
	}
	boundaryTerm := func(leftStart, leftEnd, rightStart, rightEnd int) float64 {
		left := groupBoxes[indexOf(leftStart, leftEnd)]
		right := groupBoxes[indexOf(rightStart, rightEnd)]
		gap := (right[0] - left[2]) / inkHeight
		if gap >= 0 {
			return weights.GapWeight * math.Min(gap, 0.6)
		}
		return weights.OverlapPenalty * gap
	}

	type state struct {
		start int
		end   int
	}
	dp := make([][]float64, charCount)
	parentStart := make([][]int, charCount)
	parentEnd := make([][]int, charCount)
	order := make([][]state, charCount)
	for charIndex := 0; charIndex < charCount; charIndex++ {
		dp[charIndex] = make([]float64, size*size)
		parentStart[charIndex] = make([]int, size*size)
		parentEnd[charIndex] = make([]int, size*size)
		for index := range dp[charIndex] {
			dp[charIndex][index] = math.Inf(-1)
			parentStart[charIndex][index] = -1
			parentEnd[charIndex][index] = -1
		}
	}
	for end := 1; end <= strokeCount-(charCount-1); end++ {
		current := state{start: 0, end: end}
		dp[0][indexOf(0, end)] = groupCost[indexOf(0, end)] + anchorTerm(0, 0, end)
		order[0] = append(order[0], current)
	}
	for charIndex := 1; charIndex < charCount; charIndex++ {
		minEnd := charIndex + 1
		maxEnd := strokeCount - (charCount - 1 - charIndex)
		for end := minEnd; end <= maxEnd; end++ {
			for start := charIndex; start < end; start++ {
				currentIndex := indexOf(start, end)
				base := groupCost[currentIndex] + anchorTerm(charIndex, start, end)
				bestScore := math.Inf(-1)
				bestPrevious := state{start: -1, end: -1}
				for _, previous := range order[charIndex-1] {
					if previous.end != start {
						continue
					}
					score := dp[charIndex-1][indexOf(previous.start, previous.end)] +
						boundaryTerm(previous.start, previous.end, start, end) + base
					if score > bestScore {
						bestScore = score
						bestPrevious = previous
					}
				}
				if bestPrevious.start >= 0 {
					dp[charIndex][currentIndex] = bestScore
					parentStart[charIndex][currentIndex] = bestPrevious.start
					parentEnd[charIndex][currentIndex] = bestPrevious.end
					order[charIndex] = append(order[charIndex], state{start: start, end: end})
				}
			}
		}
	}
	bestFinal := state{start: -1, end: -1}
	bestScore := math.Inf(-1)
	lastChar := charCount - 1
	for _, candidate := range order[lastChar] {
		if candidate.end != strokeCount {
			continue
		}
		score := dp[lastChar][indexOf(candidate.start, candidate.end)]
		if score > bestScore {
			bestScore = score
			bestFinal = candidate
		}
	}
	if bestFinal.start < 0 {
		return nil, fmt.Errorf("segment: no valid hybrid grouping path")
	}
	spans := make([]state, charCount)
	spans[lastChar] = bestFinal
	current := bestFinal
	for charIndex := lastChar; charIndex > 0; charIndex-- {
		currentIndex := indexOf(current.start, current.end)
		current = state{
			start: parentStart[charIndex][currentIndex],
			end:   parentEnd[charIndex][currentIndex],
		}
		spans[charIndex-1] = current
	}
	groups := make([]Group, 0, charCount)
	for index, span := range spans {
		indices := make([]int, span.end-span.start)
		for offset := range indices {
			indices[offset] = span.start + offset
		}
		groups = append(groups, Group{
			Char:          alignments[index].Char,
			StrokeIndices: indices,
			AnchorFrame:   alignments[index].PeakFrame,
			BBox:          groupBoxes[indexOf(span.start, span.end)],
		})
	}
	return groups, nil
}
