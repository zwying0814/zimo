package settings

const NumFeatures = 10

const (
	NativeLMWeight       = 0.615223527
	NativeInsertionBonus = 1.901311993598938
)

type CurveSettings struct {
	Tol1                        float64
	Tol2                        float64
	Tol3                        float64
	MaxArcRatio                 float64
	SplitCosThreshold           float64
	GenerateSecondOrderFeatures bool
	UseAnglesRatios             bool
	InterpolateTime             bool
	NormalizeOutputsToZeroOne   bool
}

func DefaultCurveSettings() CurveSettings {
	return CurveSettings{
		Tol1:              0.05,
		Tol2:              0.02,
		Tol3:              0.01,
		MaxArcRatio:       4.0,
		SplitCosThreshold: -0.9,
	}
}

func HandwritingCurveSettings() CurveSettings {
	settings := DefaultCurveSettings()
	settings.MaxArcRatio = 3.0
	settings.SplitCosThreshold = -0.8
	settings.UseAnglesRatios = true
	settings.InterpolateTime = true
	return settings
}

func (c CurveSettings) NumFeatures() int {
	if c.InterpolateTime {
		return NumFeatures
	}
	return 7
}

type StepKind uint8

const (
	StepNormalizeTime StepKind = iota
	StepHallucinateTime
	StepNormalizeSize
	StepNormalizeSizeWritingGuideFirstStroke
	StepAddPenUpStrokes
	StepUnsupported
)

type PreprocessingStep struct {
	Kind             StepKind
	Interval         float32
	Force            bool
	Margin           float32
	FirstPointOrigin bool
	Field            uint32
	Name             string
}

func (s PreprocessingStep) StepName() string {
	switch s.Kind {
	case StepNormalizeTime:
		return "normalize_time"
	case StepHallucinateTime:
		return "hallucinate_time"
	case StepNormalizeSize:
		return "normalize_size"
	case StepNormalizeSizeWritingGuideFirstStroke:
		return "normalize_size_writing_guide_first_stroke"
	case StepAddPenUpStrokes:
		return "add_pen_up_strokes"
	default:
		return s.Name
	}
}

func HandwritingPipeline() []PreprocessingStep {
	return []PreprocessingStep{
		{Kind: StepNormalizeTime},
		{Kind: StepHallucinateTime, Interval: 20, Force: false},
		{Kind: StepNormalizeSizeWritingGuideFirstStroke, Margin: 0, FirstPointOrigin: true},
		{Kind: StepAddPenUpStrokes},
	}
}

type DecoderSettings struct {
	BeamWidth       int
	LMWeight        float64
	InsertionBonus  float64
	CharClassWeight float64
	AcousticScale   float64
}

func DefaultDecoderSettings() DecoderSettings {
	return DecoderSettings{
		BeamWidth:       1000,
		LMWeight:        NativeLMWeight,
		InsertionBonus:  NativeInsertionBonus,
		CharClassWeight: NativeLMWeight,
		AcousticScale:   1.0,
	}
}

func EmpiricalDecoderSettings() DecoderSettings {
	settings := DefaultDecoderSettings()
	settings.LMWeight = 1.0
	settings.CharClassWeight = -1.0
	return settings
}
