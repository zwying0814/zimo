package segment

import (
	"fmt"

	"zimo/internal/core/decoder"
	"zimo/internal/core/ink"
	"zimo/internal/core/mat"
	"zimo/internal/core/recognizer"
)

type RecognizeOptions struct {
	Greedy bool
	NBest  int
}

type Recognition struct {
	Text       string              `json:"text"`
	Score      float64             `json:"score"`
	Candidates []decoder.Candidate `json:"candidates"`
	Blank      int                 `json:"blank"`
	NumFrames  int                 `json:"num_frames"`
	HasLM      bool                `json:"has_lm"`
}

type AnalyzeOptions struct {
	Greedy  bool
	NBest   int
	Target  *string
	Weights GroupWeights
}

type Analysis struct {
	Text             string              `json:"text"`
	Score            float64             `json:"score"`
	Candidates       []decoder.Candidate `json:"candidates"`
	Blank            int                 `json:"blank"`
	NumFrames        int                 `json:"num_frames"`
	Sources          []CurveSource       `json:"frame_sources"`
	FrameTokens      []FrameToken        `json:"frame_tokens"`
	Alignments       []Alignment         `json:"alignments"`
	AlignmentWarning string              `json:"alignment_warning,omitempty"`
	HasLM            bool                `json:"has_lm"`
	GroupsHybrid     []Group             `json:"groups_hybrid"`
	GroupsMidpoint   []Group             `json:"groups_midpoint"`
	GroupingWarning  string              `json:"grouping_warning,omitempty"`
}

func Recognize(
	engine *recognizer.Recognizer,
	strokes []ink.Stroke,
	options RecognizeOptions,
) (*Recognition, error) {
	logits, err := engine.Logits(strokes)
	if err != nil {
		return nil, err
	}
	candidates, err := decodeCandidates(engine, &logits, options.Greedy, options.NBest)
	if err != nil {
		return nil, err
	}
	result := &Recognition{
		Candidates: candidates,
		Blank:      engine.Alphabet.Blank,
		NumFrames:  logits.Rows(),
		HasLM:      engine.HasLanguageModel(),
	}
	if len(candidates) > 0 {
		result.Text = candidates[0].Text
		result.Score = candidates[0].Score
	}
	return result, nil
}

func Analyze(engine *recognizer.Recognizer, strokes []ink.Stroke, options AnalyzeOptions) (*Analysis, error) {
	sources, err := TraceCurveSources(strokes, engine.Spec.CurveSettings, engine.Spec.Pipeline)
	if err != nil {
		return nil, err
	}
	logits, err := engine.Logits(strokes)
	if err != nil {
		return nil, err
	}
	if logits.Rows() != len(sources) {
		return nil, fmt.Errorf("segment: feature rows (%d) != traced sources (%d)",
			logits.Rows(), len(sources))
	}
	probabilities, err := decoder.LogSoftmax(&logits)
	if err != nil {
		return nil, err
	}
	result := &Analysis{
		Blank:       engine.Alphabet.Blank,
		NumFrames:   logits.Rows(),
		Sources:     sources,
		FrameTokens: FrameTokens(probabilities, logits.Rows(), logits.Cols(), engine.Alphabet),
		HasLM:       engine.HasLanguageModel(),
	}
	result.Candidates, err = decodeCandidates(engine, &logits, options.Greedy, options.NBest)
	if err != nil {
		return nil, err
	}
	if options.Target != nil && *options.Target != "" {
		result.Text = *options.Target
	} else if len(result.Candidates) > 0 {
		result.Text = result.Candidates[0].Text
	}
	if len(result.Candidates) > 0 {
		result.Score = result.Candidates[0].Score
	}
	for _, candidate := range result.Candidates {
		if candidate.Text == result.Text {
			result.Score = candidate.Score
			break
		}
	}

	var classes []int
	var texts []string
	haveTarget := false
	if options.Target != nil && *options.Target != "" {
		classes, texts, haveTarget = EncodeTargetText(result.Text, engine.Alphabet)
	} else if options.Greedy || !engine.HasLanguageModel() {
		classes, texts = GreedyTokens(probabilities, logits.Rows(), logits.Cols(), engine.Alphabet)
		haveTarget = true
	} else {
		classes, texts, haveTarget = EncodeTargetText(result.Text, engine.Alphabet)
	}
	if haveTarget {
		result.Alignments, err = ViterbiAlign(&logits, classes, texts, sources, engine.Alphabet.Blank)
		if err != nil {
			result.AlignmentWarning = err.Error()
			result.Alignments = nil
		}
	} else {
		result.AlignmentWarning = fmt.Sprintf("目标文本 %q 中包含不在当前模型字符表中的字符，无法对齐", result.Text)
	}
	result.GroupsHybrid, result.GroupsMidpoint, result.GroupingWarning =
		ComputeGroups(strokes, result.Alignments, options.Weights)
	return result, nil
}

func decodeCandidates(
	engine *recognizer.Recognizer,
	logits *mat.Mat,
	greedy bool,
	nbest int,
) ([]decoder.Candidate, error) {
	if greedy || !engine.HasLanguageModel() {
		candidate, err := decoder.Greedy(logits, engine.Alphabet)
		if err != nil {
			return nil, err
		}
		return []decoder.Candidate{candidate}, nil
	}
	if nbest < 1 {
		nbest = 1
	}
	return engine.DecodeLogits(logits, nbest, engine.Settings)
}

func ComputeGroups(strokes []ink.Stroke, alignments []Alignment, weights GroupWeights) ([]Group, []Group, string) {
	if len(alignments) == 0 {
		return nil, nil, ""
	}
	if len(strokes) < len(alignments) {
		return nil, nil, fmt.Sprintf(
			"识别出 %d 个字符，但只有 %d 笔；存在跨字连笔，需要进一步在单笔画的曲线段内部切分。",
			len(alignments), len(strokes))
	}
	hybrid, err := GroupStrokesHybrid(strokes, alignments, weights)
	if err != nil {
		return nil, nil, err.Error()
	}
	midpoint, err := AssignByCTCMidpoint(strokes, alignments)
	if err != nil {
		return nil, nil, err.Error()
	}
	return hybrid, midpoint, ""
}
