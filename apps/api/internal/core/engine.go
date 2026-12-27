package core

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"

	"zimo/internal/core/decoder"
	"zimo/internal/core/ink"
	"zimo/internal/core/recognizer"
	"zimo/internal/core/segment"
	"zimo/internal/core/store"
)

const (
	DefaultLanguage = "en-US"
	DefaultNBest    = 5
	MaxNBest        = 10
)

var (
	ErrInvalidInput        = errors.New("invalid input")
	ErrUnsupportedLanguage = errors.New("unsupported language")
	ErrModelUnavailable    = errors.New("model unavailable")
)

type Stroke = ink.Stroke
type Candidate = decoder.Candidate
type CurveSource = segment.CurveSource
type FrameToken = segment.FrameToken
type Alignment = segment.Alignment
type Group = segment.Group
type GroupWeights = segment.GroupWeights

func DefaultGroupWeights() GroupWeights {
	return segment.DefaultGroupWeights()
}

type Config struct {
	ModelsDir        string
	AllowedLanguages []string
}

type RecognitionRequest struct {
	Language         string
	Strokes          []Stroke
	UseLanguageModel bool
	NBest            int
}

type SegmentationRequest struct {
	Recognition RecognitionRequest
	Target      *string
	Weights     *GroupWeights
}

type RecognitionResult struct {
	Language   string      `json:"-"`
	Text       string      `json:"text"`
	Score      float64     `json:"score"`
	Candidates []Candidate `json:"candidates"`
	Blank      int         `json:"blank"`
	NumFrames  int         `json:"num_frames"`
	HasLM      bool        `json:"has_lm"`
}

type SegmentationResult struct {
	Recognition      RecognitionResult `json:"recognition"`
	FrameSources     []CurveSource     `json:"frame_sources"`
	FrameTokens      []FrameToken      `json:"frame_tokens"`
	Alignments       []Alignment       `json:"alignments"`
	AlignmentWarning string            `json:"alignment_warning,omitempty"`
	GroupsHybrid     []Group           `json:"groups_hybrid"`
	GroupsMidpoint   []Group           `json:"groups_midpoint"`
	GroupingWarning  string            `json:"grouping_warning,omitempty"`
}

type Engine struct {
	models           *store.Store
	allowedLanguages []string

	mu          sync.Mutex
	recognizers map[engineKey]*recognizer.Recognizer
}

type engineKey struct {
	language string
	useLM    bool
}

func New(config Config) (*Engine, error) {
	models, err := store.Open(config.ModelsDir)
	if err != nil {
		return nil, err
	}
	return &Engine{
		models:           models,
		allowedLanguages: append([]string(nil), config.AllowedLanguages...),
		recognizers:      make(map[engineKey]*recognizer.Recognizer),
	}, nil
}

func (e *Engine) ModelsDir() string {
	return e.models.Dir
}

func (e *Engine) Languages(ctx context.Context) ([]string, error) {
	languages, err := e.models.FilteredLanguages(e.allowedLanguages)
	if err != nil {
		return nil, fmt.Errorf("%w: model index is unavailable in %s: %v",
			ErrModelUnavailable, e.models.Dir, err)
	}
	return languages, nil
}

func (e *Engine) Recognize(
	ctx context.Context,
	request RecognitionRequest,
) (RecognitionResult, error) {
	language, nbest, err := validateRecognition(request)
	if err != nil {
		return RecognitionResult{}, err
	}
	engine, canonical, err := e.engineFor(ctx, language, request.UseLanguageModel)
	if err != nil {
		return RecognitionResult{}, err
	}
	result, err := segment.Recognize(engine, request.Strokes, segment.RecognizeOptions{
		Greedy: !request.UseLanguageModel,
		NBest:  nbest,
	})
	if err != nil {
		return RecognitionResult{}, fmt.Errorf("recognition failed: %w", err)
	}
	return recognitionResult(result, canonical), nil
}

func (e *Engine) Segment(
	ctx context.Context,
	request SegmentationRequest,
) (SegmentationResult, error) {
	language, nbest, err := validateRecognition(request.Recognition)
	if err != nil {
		return SegmentationResult{}, err
	}
	weights := DefaultGroupWeights()
	if request.Weights != nil {
		if err := validateWeights(*request.Weights); err != nil {
			return SegmentationResult{}, err
		}
		weights = *request.Weights
	}
	engine, canonical, err := e.engineFor(ctx, language, request.Recognition.UseLanguageModel)
	if err != nil {
		return SegmentationResult{}, err
	}
	result, err := segment.Analyze(engine, request.Recognition.Strokes, segment.AnalyzeOptions{
		Greedy:  !request.Recognition.UseLanguageModel,
		NBest:   nbest,
		Target:  request.Target,
		Weights: weights,
	})
	if err != nil {
		return SegmentationResult{}, fmt.Errorf("segmentation failed: %w", err)
	}
	return SegmentationResult{
		Recognition: RecognitionResult{
			Language:   canonical,
			Text:       result.Text,
			Score:      result.Score,
			Candidates: nonNil(result.Candidates),
			Blank:      result.Blank,
			NumFrames:  result.NumFrames,
			HasLM:      result.HasLM,
		},
		FrameSources:     nonNil(result.Sources),
		FrameTokens:      nonNil(result.FrameTokens),
		Alignments:       nonNil(result.Alignments),
		AlignmentWarning: result.AlignmentWarning,
		GroupsHybrid:     nonNil(result.GroupsHybrid),
		GroupsMidpoint:   nonNil(result.GroupsMidpoint),
		GroupingWarning:  result.GroupingWarning,
	}, nil
}

func (e *Engine) engineFor(
	ctx context.Context,
	language string,
	useLM bool,
) (*recognizer.Recognizer, string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	index, err := e.models.Index()
	if err != nil {
		return nil, "", fmt.Errorf("%w: model index is unavailable in %s: %v",
			ErrModelUnavailable, e.models.Dir, err)
	}
	canonical, ok := store.ResolveLanguage(index, language)
	if !ok {
		return nil, "", fmt.Errorf("%w: %s", ErrUnsupportedLanguage, language)
	}
	if len(e.allowedLanguages) > 0 {
		enabled := false
		for _, tag := range e.allowedLanguages {
			configured, exists := store.ResolveLanguage(index, tag)
			if exists && configured == canonical {
				enabled = true
				break
			}
		}
		if !enabled {
			return nil, "", fmt.Errorf("%w: %s is disabled by server configuration", ErrUnsupportedLanguage, language)
		}
	}
	artifacts := index.Languages[canonical]
	if artifacts.FST == "" {
		useLM = false
	}
	key := engineKey{language: canonical, useLM: useLM}
	if engine, ok := e.recognizers[key]; ok {
		return engine, canonical, nil
	}
	engine, err := recognizer.LoadFromCache(e.models, canonical, useLM)
	if err != nil {
		return nil, "", fmt.Errorf("%w: model files for %s are incomplete in %s: %v",
			ErrModelUnavailable, canonical, e.models.Dir, err)
	}
	e.recognizers[key] = engine
	return engine, canonical, nil
}

func validateRecognition(request RecognitionRequest) (string, int, error) {
	language := strings.TrimSpace(request.Language)
	if language == "" {
		language = DefaultLanguage
	}
	if len(request.Strokes) == 0 {
		return "", 0, invalidInput("strokes must contain at least one stroke")
	}
	for index, stroke := range request.Strokes {
		if len(stroke.X) == 0 {
			return "", 0, invalidInput("strokes[%d] must contain at least one point", index)
		}
		if len(stroke.X) != len(stroke.Y) {
			return "", 0, invalidInput("strokes[%d].x and strokes[%d].y must have the same length", index, index)
		}
		if len(stroke.T) != 0 && len(stroke.T) != len(stroke.X) {
			return "", 0, invalidInput("strokes[%d].t must be omitted or match the x/y length", index)
		}
		if !finite(stroke.X) || !finite(stroke.Y) || !finite(stroke.T) {
			return "", 0, invalidInput("strokes[%d] coordinates must be finite numbers", index)
		}
	}
	if request.NBest < 0 || request.NBest > MaxNBest {
		return "", 0, invalidInput("nbest must be between 0 and %d", MaxNBest)
	}
	nbest := request.NBest
	if nbest == 0 {
		nbest = DefaultNBest
	}
	return language, nbest, nil
}

func validateWeights(weights GroupWeights) error {
	values := []float64{
		weights.GapWeight,
		weights.OverlapPenalty,
		weights.AnchorPenalty,
		weights.InternalGapPenalty,
	}
	for _, value := range values {
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return invalidInput("group weights must be finite numbers")
		}
	}
	return nil
}

func finite(values []float64) bool {
	for _, value := range values {
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return false
		}
	}
	return true
}

func invalidInput(format string, values ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidInput, fmt.Sprintf(format, values...))
}

func recognitionResult(result *segment.Recognition, language string) RecognitionResult {
	return RecognitionResult{
		Language:   language,
		Text:       result.Text,
		Score:      result.Score,
		Candidates: nonNil(result.Candidates),
		Blank:      result.Blank,
		NumFrames:  result.NumFrames,
		HasLM:      result.HasLM,
	}
}

func nonNil[T any](values []T) []T {
	if values == nil {
		return []T{}
	}
	return values
}
