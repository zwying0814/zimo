package recognizer

import (
	"fmt"

	"zimo/internal/core/decoder"
	"zimo/internal/core/features"
	"zimo/internal/core/fst"
	"zimo/internal/core/ink"
	"zimo/internal/core/mat"
	"zimo/internal/core/net"
	"zimo/internal/core/recospec"
	"zimo/internal/core/settings"
	"zimo/internal/core/store"
	"zimo/internal/core/tflite"
)

type Recognizer struct {
	Spec        *recospec.RecoSpec
	Weights     *tflite.NetworkWeights
	Mapping     *recospec.CTCMapping
	Alphabet    decoder.Alphabet
	Language    *fst.BackoffLM
	CharClasses *decoder.CharClassScorer
	Settings    settings.DecoderSettings
	FST         *fst.CompactFST
}

func Load(recospecBytes, tfliteBytes, fstBytes []byte) (*Recognizer, error) {
	spec, err := recospec.Parse(recospecBytes)
	if err != nil {
		return nil, err
	}
	weights, err := tflite.LoadWeights(tfliteBytes)
	if err != nil {
		return nil, err
	}
	mapping, err := spec.CTCMapping(weights.NumClasses)
	if err != nil {
		return nil, err
	}
	if mapping == nil {
		return nil, fmt.Errorf("recognizer: this pack is a classifier, not a CTC recognizer")
	}
	expectedFeatures := spec.CurveSettings.NumFeatures()
	if spec.NumFeatures != nil && *spec.NumFeatures != expectedFeatures {
		return nil, fmt.Errorf("recognizer: recospec expects %d input features; encoder produces %d",
			*spec.NumFeatures, expectedFeatures)
	}
	if weights.InputSize != expectedFeatures {
		return nil, fmt.Errorf("recognizer: network takes %d inputs; encoder produces %d",
			weights.InputSize, expectedFeatures)
	}

	result := &Recognizer{
		Spec:     spec,
		Weights:  weights,
		Mapping:  mapping,
		Alphabet: buildAlphabet(mapping),
		Settings: settings.DefaultDecoderSettings(),
	}
	if spec.Decoder.BeamWidth != nil {
		result.Settings.BeamWidth = *spec.Decoder.BeamWidth
	}

	classes := spec.Decoder.CharClasses()
	if len(classes) > 0 && len(spec.Decoder.CharClassWeights) > 0 {
		classTables := make([]decoder.CharClass, len(classes))
		for index, class := range classes {
			classTables[index] = decoder.CharClass{Name: class.Name, Members: class.Members}
		}
		classWeights := make([]decoder.CharClassWeight, len(spec.Decoder.CharClassWeights))
		for index, weight := range spec.Decoder.CharClassWeights {
			classWeights[index] = decoder.CharClassWeight{Name: weight.Name, Weight: weight.Weight}
		}
		scorer, err := decoder.NewCharClassScorer(classTables, classWeights, result.Alphabet)
		if err != nil {
			return nil, err
		}
		result.CharClasses = scorer
	}

	if len(fstBytes) > 0 {
		compact, err := fst.Parse(fstBytes)
		if err != nil {
			return nil, err
		}
		result.FST = compact
		result.Language = fst.NewBackoffLM(compact)
	}
	return result, nil
}

func LoadFromCache(cache *store.Store, language string, useLM bool) (*Recognizer, error) {
	recospecBytes, err := cache.RecoSpec(language)
	if err != nil {
		return nil, err
	}
	modelBytes, err := cache.ReadArtifact(language, store.ArtifactTFLite)
	if err != nil {
		return nil, err
	}
	var fstBytes []byte
	if useLM {
		artifacts, artifactErr := cache.Artifacts(language)
		if artifactErr != nil {
			return nil, artifactErr
		}
		if artifacts.FST != "" {
			fstBytes, err = cache.ReadArtifact(language, store.ArtifactFST)
			if err != nil {
				return nil, err
			}
		}
	}
	return Load(recospecBytes, modelBytes, fstBytes)
}

func buildAlphabet(mapping *recospec.CTCMapping) decoder.Alphabet {
	texts := make([]string, len(mapping.NetSymbols))
	for index, symbol := range mapping.NetSymbols {
		if symbol == "[[space]]" {
			texts[index] = " "
		} else {
			texts[index] = symbol
		}
	}
	return decoder.Alphabet{
		Blank:  mapping.BlankIndex,
		Labels: append([]uint32(nil), mapping.NetToFST...),
		Texts:  texts,
	}
}

func (r *Recognizer) HasLanguageModel() bool {
	return r.Language != nil
}

func (r *Recognizer) Features(strokes []ink.Stroke) (mat.Mat, error) {
	return features.Extract(strokes, r.Spec.CurveSettings, r.Spec.Pipeline)
}

func (r *Recognizer) Logits(strokes []ink.Stroke) (mat.Mat, error) {
	encoded, err := r.Features(strokes)
	if err != nil {
		return mat.Mat{}, err
	}
	return net.Forward(r.Weights, &encoded)
}

func (r *Recognizer) RecognizeGreedy(strokes []ink.Stroke) (decoder.Candidate, error) {
	logits, err := r.Logits(strokes)
	if err != nil {
		return decoder.Candidate{}, err
	}
	return decoder.Greedy(&logits, r.Alphabet)
}

func (r *Recognizer) Recognize(strokes []ink.Stroke, nbest int, cfg settings.DecoderSettings) ([]decoder.Candidate, error) {
	logits, err := r.Logits(strokes)
	if err != nil {
		return nil, err
	}
	return r.DecodeLogits(&logits, nbest, cfg)
}

func (r *Recognizer) DecodeLogits(logits *mat.Mat, nbest int, cfg settings.DecoderSettings) ([]decoder.Candidate, error) {
	if logits.Rows() == 0 {
		return nil, nil
	}
	if r.Language == nil {
		candidate, err := decoder.Greedy(logits, r.Alphabet)
		if err != nil {
			return nil, err
		}
		return []decoder.Candidate{candidate}, nil
	}
	if r.CharClasses != nil && cfg.CharClassWeight != 0 {
		fused, err := decoder.NewRescoringLM(r.Language, r.CharClasses, cfg)
		if err != nil {
			return nil, err
		}
		neutral := cfg
		neutral.LMWeight = 1
		return decoder.PrefixBeamSearch(logits, r.Alphabet, fused, neutral, nbest)
	}
	return decoder.PrefixBeamSearch(logits, r.Alphabet, r.Language, cfg, nbest)
}

func (r *Recognizer) String() string {
	return fmt.Sprintf("Recognizer(%s, classes=%d, lm=%t)",
		r.Spec.Languages, r.Weights.NumClasses, r.HasLanguageModel())
}
