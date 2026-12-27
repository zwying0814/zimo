package segment

import (
	"fmt"
	"math"
	"strconv"

	"zimo/internal/core/curve"
	"zimo/internal/core/decoder"
	"zimo/internal/core/ink"
	"zimo/internal/core/mat"
	"zimo/internal/core/preprocess"
	"zimo/internal/core/settings"
)

type CurveSource struct {
	FrameIndex  int  `json:"frame_index"`
	StrokeIndex *int `json:"stroke_index"`
	PenUp       bool `json:"pen_up"`
	BridgeFrom  *int `json:"bridge_from,omitempty"`
	BridgeTo    *int `json:"bridge_to,omitempty"`
}

func (s CurveSource) ApproxStrokePosition() float64 {
	if !s.PenUp && s.StrokeIndex != nil {
		return float64(*s.StrokeIndex)
	}
	if s.BridgeFrom != nil && s.BridgeTo != nil {
		return 0.5 * float64(*s.BridgeFrom+*s.BridgeTo)
	}
	return 0
}

type FrameToken struct {
	FrameIndex int     `json:"frame_index"`
	TopClass   int     `json:"top_class"`
	TopChar    string  `json:"top_char"`
	TopProb    float64 `json:"top_prob"`
	BlankProb  float64 `json:"blank_prob"`
	IsBlank    bool    `json:"is_blank"`
}

type Alignment struct {
	Char       string      `json:"char"`
	ClassIndex int         `json:"class_index"`
	StartFrame int         `json:"start_frame"`
	EndFrame   int         `json:"end_frame"`
	PeakFrame  int         `json:"peak_frame"`
	Score      float64     `json:"score"`
	Source     CurveSource `json:"source"`
}

func TraceCurveSources(
	strokes []ink.Stroke,
	curveSettings settings.CurveSettings,
	pipeline []settings.PreprocessingStep,
) ([]CurveSource, error) {
	if len(strokes) == 0 {
		return nil, nil
	}
	processed, err := preprocess.Run(strokes, pipeline)
	if err != nil {
		return nil, err
	}
	segmentation, err := curve.Segment(processed, curveSettings)
	if err != nil {
		return nil, err
	}
	var originalRealStrokes []int
	for index, stroke := range strokes {
		if len(stroke.X) != 0 {
			originalRealStrokes = append(originalRealStrokes, index)
		}
	}
	originalStrokeIndex := func(realIndex int) int {
		if realIndex >= 0 && realIndex < len(originalRealStrokes) {
			return originalRealStrokes[realIndex]
		}
		if realIndex < 0 {
			return 0
		}
		return realIndex
	}
	sources := make([]CurveSource, 0, segmentation.NumCurves())
	realIndex := -1
	for _, stroke := range segmentation.Strokes {
		if !stroke.PenUp {
			realIndex++
		}
		for range stroke.Curves {
			source := CurveSource{
				FrameIndex: len(sources),
				PenUp:      stroke.PenUp,
			}
			if stroke.PenUp {
				from := originalStrokeIndex(realIndex)
				to := originalStrokeIndex(realIndex + 1)
				if realIndex+1 >= len(originalRealStrokes) {
					to = from + 1
				}
				source.BridgeFrom = &from
				source.BridgeTo = &to
			} else {
				strokeIndex := originalStrokeIndex(realIndex)
				source.StrokeIndex = &strokeIndex
			}
			sources = append(sources, source)
		}
	}
	return sources, nil
}

func FrameTokens(probabilities []float64, rows, columns int, alphabet decoder.Alphabet) []FrameToken {
	tokens := make([]FrameToken, rows)
	for frame := 0; frame < rows; frame++ {
		offset := frame * columns
		bestIndex, bestValue := 0, probabilities[offset]
		for class := 1; class < columns; class++ {
			value := probabilities[offset+class]
			if value > bestValue {
				bestIndex, bestValue = class, value
			}
		}
		topChar := "_"
		if bestIndex != alphabet.Blank {
			if bestIndex >= 0 && bestIndex < len(alphabet.Texts) {
				topChar = alphabet.Texts[bestIndex]
			} else {
				topChar = "[" + strconv.Itoa(bestIndex) + "]"
			}
		}
		tokens[frame] = FrameToken{
			FrameIndex: frame,
			TopClass:   bestIndex,
			TopChar:    topChar,
			TopProb:    math.Exp(bestValue),
			BlankProb:  math.Exp(probabilities[offset+alphabet.Blank]),
			IsBlank:    bestIndex == alphabet.Blank,
		}
	}
	return tokens
}

func GreedyTokens(probabilities []float64, rows, columns int, alphabet decoder.Alphabet) ([]int, []string) {
	var classes []int
	var texts []string
	previous := -1
	for frame := 0; frame < rows; frame++ {
		offset := frame * columns
		bestIndex := 0
		for class := 1; class < columns; class++ {
			if probabilities[offset+class] > probabilities[offset+bestIndex] {
				bestIndex = class
			}
		}
		if bestIndex != alphabet.Blank && bestIndex != previous {
			classes = append(classes, bestIndex)
			if bestIndex >= 0 && bestIndex < len(alphabet.Texts) {
				texts = append(texts, alphabet.Texts[bestIndex])
			} else {
				texts = append(texts, "")
			}
		}
		previous = bestIndex
	}
	return classes, texts
}

func EncodeTargetText(text string, alphabet decoder.Alphabet) ([]int, []string, bool) {
	lookup := make(map[string]int, len(alphabet.Texts))
	for index, symbol := range alphabet.Texts {
		if index == alphabet.Blank || symbol == "" {
			continue
		}
		if _, exists := lookup[symbol]; !exists {
			lookup[symbol] = index
		}
	}
	var classes []int
	var texts []string
	for _, value := range text {
		symbol := string(value)
		index, ok := lookup[symbol]
		if !ok {
			return nil, nil, false
		}
		classes = append(classes, index)
		texts = append(texts, symbol)
	}
	return classes, texts, true
}

func ViterbiAlign(
	logits *mat.Mat,
	targetClasses []int,
	targetTexts []string,
	sources []CurveSource,
	blank int,
) ([]Alignment, error) {
	rows, columns := logits.Rows(), logits.Cols()
	if rows != len(sources) {
		return nil, fmt.Errorf("segment: frame count mismatch: logits has %d, curve mapping has %d",
			rows, len(sources))
	}
	if len(targetClasses) == 0 || rows == 0 {
		return nil, nil
	}
	if len(targetTexts) != len(targetClasses) {
		return nil, fmt.Errorf("segment: target classes and texts have different lengths")
	}
	probabilities, err := decoder.LogSoftmax(logits)
	if err != nil {
		return nil, err
	}
	extended := make([]int, 0, 2*len(targetClasses)+1)
	extended = append(extended, blank)
	for _, class := range targetClasses {
		extended = append(extended, class, blank)
	}
	statesCount := len(extended)
	dp := make([]float64, rows*statesCount)
	back := make([]int32, rows*statesCount)
	for index := range back {
		back[index] = -1
	}
	for index := range dp {
		dp[index] = math.Inf(-1)
	}
	dp[0] = probabilities[extended[0]]
	if statesCount > 1 {
		dp[1] = probabilities[extended[1]]
	}
	for frame := 1; frame < rows; frame++ {
		for state := 0; state < statesCount; state++ {
			label := extended[state]
			bestPrevious := state
			bestScore := dp[(frame-1)*statesCount+state]
			if state >= 1 {
				candidate := dp[(frame-1)*statesCount+state-1]
				if candidate > bestScore {
					bestScore = candidate
					bestPrevious = state - 1
				}
			}
			if state >= 2 && label != blank && label != extended[state-2] {
				candidate := dp[(frame-1)*statesCount+state-2]
				if candidate > bestScore {
					bestScore = candidate
					bestPrevious = state - 2
				}
			}
			if !math.IsInf(bestScore, 0) && !math.IsNaN(bestScore) {
				dp[frame*statesCount+state] = bestScore + probabilities[frame*columns+label]
				back[frame*statesCount+state] = int32(bestPrevious)
			}
		}
	}
	lastState := statesCount - 1
	if statesCount >= 2 && dp[(rows-1)*statesCount+statesCount-2] >
		dp[(rows-1)*statesCount+lastState] {
		lastState = statesCount - 2
	}
	total := dp[(rows-1)*statesCount+lastState]
	if math.IsInf(total, 0) || math.IsNaN(total) {
		return nil, fmt.Errorf("segment: target sequence cannot be aligned to the given logits")
	}
	states := make([]int, rows)
	states[rows-1] = lastState
	for frame := rows - 1; frame > 0; frame-- {
		previous := back[frame*statesCount+states[frame]]
		if previous < 0 {
			return nil, fmt.Errorf("segment: broken Viterbi backpointer at frame %d", frame)
		}
		states[frame-1] = int(previous)
	}
	alignments := make([]Alignment, 0, len(targetClasses))
	for targetIndex, class := range targetClasses {
		stateIndex := 2*targetIndex + 1
		startFrame, endFrame, peakFrame := -1, -1, -1
		peakScore := math.Inf(-1)
		for frame, state := range states {
			if state != stateIndex {
				continue
			}
			if startFrame < 0 {
				startFrame = frame
			}
			endFrame = frame
			score := probabilities[frame*columns+class]
			if score > peakScore {
				peakScore = score
				peakFrame = frame
			}
		}
		if startFrame < 0 {
			return nil, fmt.Errorf("segment: character %q received zero frames", targetTexts[targetIndex])
		}
		alignments = append(alignments, Alignment{
			Char:       targetTexts[targetIndex],
			ClassIndex: class,
			StartFrame: startFrame,
			EndFrame:   endFrame,
			PeakFrame:  peakFrame,
			Score:      peakScore,
			Source:     sources[peakFrame],
		})
	}
	return alignments, nil
}
