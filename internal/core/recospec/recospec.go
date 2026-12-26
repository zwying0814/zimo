package recospec

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"zimo/internal/core/proto"
	"zimo/internal/core/settings"
)

const (
	maxInt32  = uint64(1<<31 - 1)
	maxUint32 = uint64(1<<32 - 1)
)

type CharClass struct {
	Name    string
	Members string
}

type CharClassWeight struct {
	Name   string
	Weight float64
}

type DecoderConfig struct {
	BeamWidth           *int
	LMWeight            *float64
	PerLabelCost        *float64
	InitialSpacePenalty *float64
	CharClassTable      *string
	CharClassWeights    []CharClassWeight
	SymbolTable         map[uint32]string
}

func (d DecoderConfig) CharClasses() []CharClass {
	table := ""
	if d.CharClassTable != nil {
		table = *d.CharClassTable
	}
	var classes []CharClass
	for _, line := range textLines(table) {
		name, members, _ := strings.Cut(line, " ")
		classes = append(classes, CharClass{Name: name, Members: members})
	}
	return classes
}

type RecoSpec struct {
	Languages     []string
	Charset       []string
	NumFeatures   *int
	CurveSettings settings.CurveSettings
	Pipeline      []settings.PreprocessingStep
	Decoder       DecoderConfig
	HasFSTDecoder bool
}

type CTCMapping struct {
	NetToFST            []uint32
	NetSymbols          []string
	BlankIndex          int
	SymbolTableVerified bool
}

func Parse(data []byte) (*RecoSpec, error) {
	spec := &RecoSpec{
		CurveSettings: settings.DefaultCurveSettings(),
		Decoder:       DecoderConfig{SymbolTable: map[uint32]string{}},
	}
	hasTF, hasProcessor, hasDecoder := false, false, false
	err := proto.ForEach(data, func(field uint32, value proto.Value) error {
		switch field {
		case 2:
			language, err := value.AsString()
			if err != nil {
				return err
			}
			spec.Languages = append(spec.Languages, language)
		case 158518157:
			hasTF = true
			body, err := value.AsBytes()
			if err != nil {
				return err
			}
			return proto.ForEach(body, func(field uint32, value proto.Value) error {
				body, err := value.AsBytes()
				if err != nil {
					return err
				}
				switch field {
				case 2:
					hasProcessor = true
					return spec.parseProcessor(body)
				case 4:
					hasDecoder = true
					return proto.ForEach(body, func(field uint32, value proto.Value) error {
						if field != 6 {
							return nil
						}
						spec.HasFSTDecoder = true
						body, err := value.AsBytes()
						if err != nil {
							return err
						}
						return spec.Decoder.parseFST(body)
					})
				}
				return nil
			})
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("recospec: %w", err)
	}
	if !hasTF {
		return nil, fmt.Errorf("recospec: missing TfRecognizerSpec extension")
	}
	if !hasProcessor || !hasDecoder {
		return nil, fmt.Errorf("recospec: TfRecognizerSpec requires processor and decoder configs")
	}
	return spec, nil
}

func (s *RecoSpec) parseProcessor(data []byte) error {
	return proto.ForEach(data, func(field uint32, value proto.Value) error {
		switch field {
		case 1:
			symbol, err := value.AsString()
			if err != nil {
				return err
			}
			s.Charset = append(s.Charset, symbol)
		case 6:
			body, err := value.AsBytes()
			if err != nil {
				return err
			}
			return parseCurveSettings(body, &s.CurveSettings)
		case 7:
			count, err := value.AsU64()
			if err != nil {
				return err
			}
			if count > maxInt32 {
				return fmt.Errorf("invalid num_features %d", count)
			}
			n := int(count)
			s.NumFeatures = &n
		case 12:
			body, err := value.AsBytes()
			if err != nil {
				return err
			}
			return proto.ForEach(body, func(field uint32, value proto.Value) error {
				if field != 1 {
					return nil
				}
				stepBody, err := value.AsBytes()
				if err != nil {
					return err
				}
				step, err := parseStep(stepBody)
				if err != nil {
					return err
				}
				s.Pipeline = append(s.Pipeline, step)
				return nil
			})
		}
		return nil
	})
}

func parseCurveSettings(data []byte, curve *settings.CurveSettings) error {
	return proto.ForEach(data, func(field uint32, value proto.Value) error {
		switch field {
		case 1, 2, 3, 4, 5:
			number, err := value.AsF64()
			if err != nil {
				return err
			}
			switch field {
			case 1:
				curve.Tol1 = number
			case 2:
				curve.Tol2 = number
			case 3:
				curve.Tol3 = number
			case 4:
				curve.MaxArcRatio = number
			case 5:
				curve.SplitCosThreshold = number
			}
		case 6, 7, 9, 10:
			flag, err := value.AsBool()
			if err != nil {
				return err
			}
			switch field {
			case 6:
				curve.GenerateSecondOrderFeatures = flag
			case 7:
				curve.UseAnglesRatios = flag
			case 9:
				curve.InterpolateTime = flag
			case 10:
				curve.NormalizeOutputsToZeroOne = flag
			}
		}
		return nil
	})
}

func parseStep(data []byte) (settings.PreprocessingStep, error) {
	step := settings.PreprocessingStep{
		Kind:  settings.StepUnsupported,
		Field: 0,
		Name:  "UNKNOWN",
	}
	err := proto.ForEach(data, func(field uint32, value proto.Value) error {
		body, err := value.AsBytes()
		if err != nil {
			return err
		}
		switch field {
		case 5:
			step = settings.PreprocessingStep{Kind: settings.StepNormalizeTime}
		case 11:
			step = settings.PreprocessingStep{Kind: settings.StepAddPenUpStrokes}
		case 2, 6, 8:
			var amount float32
			var flag bool
			if field == 2 && step.Kind == settings.StepNormalizeSize {
				amount, flag = step.Margin, step.FirstPointOrigin
			}
			if field == 6 && step.Kind == settings.StepHallucinateTime {
				amount, flag = step.Interval, step.Force
			}
			if field == 8 && step.Kind == settings.StepNormalizeSizeWritingGuideFirstStroke {
				amount, flag = step.Margin, step.FirstPointOrigin
			}
			err := proto.ForEach(body, func(field uint32, value proto.Value) error {
				switch field {
				case 1:
					parsed, err := value.AsF32()
					if err != nil {
						return err
					}
					amount = parsed
				case 2:
					parsed, err := value.AsBool()
					if err != nil {
						return err
					}
					flag = parsed
				}
				return nil
			})
			if err != nil {
				return err
			}
			switch field {
			case 2:
				step = settings.PreprocessingStep{
					Kind: settings.StepNormalizeSize, Margin: amount, FirstPointOrigin: flag,
				}
			case 6:
				step = settings.PreprocessingStep{
					Kind: settings.StepHallucinateTime, Interval: amount, Force: flag,
				}
			case 8:
				step = settings.PreprocessingStep{
					Kind:             settings.StepNormalizeSizeWritingGuideFirstStroke,
					Margin:           amount,
					FirstPointOrigin: flag,
				}
			}
		default:
			step = settings.PreprocessingStep{
				Kind:  settings.StepUnsupported,
				Field: field,
				Name:  stepName(field),
			}
		}
		return nil
	})
	return step, err
}

func stepName(field uint32) string {
	switch field {
	case 1:
		return "resampling"
	case 2:
		return "normalize_size"
	case 3:
		return "sort_strokes"
	case 4:
		return "sanitize_time"
	case 5:
		return "normalize_time"
	case 6:
		return "hallucinate_time"
	case 7:
		return "ink_based_slope_correction"
	case 8:
		return "normalize_size_writing_guide_first_stroke"
	case 9:
		return "detect_and_rearrange_multi_line"
	case 10:
		return "remove_pressure"
	case 11:
		return "add_pen_up_strokes"
	case 12:
		return "time_ms_to_s"
	case 13:
		return "ramer_resampling"
	case 14:
		return "resampling_by_time"
	case 15:
		return "normalize_time_by_size"
	case 16:
		return "normalize_multiline_size"
	case 17:
		return "filter_strokes"
	case 18:
		return "remove_time"
	case 19:
		return "remove_guide"
	case 20:
		return "normalize_size_for_scribe"
	case 21:
		return "normalize_size_by_time"
	case 22:
		return "start_at_origin"
	case 23:
		return "resample_penup_strokes"
	case 24:
		return "remove_time_order"
	case 25:
		return "scale_shift_for_rendering"
	case 26:
		return "shift_ink_based_on_writing_guide"
	case 27:
		return "writing_guide_from_bounding_box"
	case 28:
		return "set_writing_guide"
	case 29:
		return "randomize_ink_position_within_writing_guide"
	case 30:
		return "normalize_size_first_stroke"
	default:
		return "UNKNOWN"
	}
}

func (d *DecoderConfig) parseFST(data []byte) error {
	return proto.ForEach(data, func(field uint32, value proto.Value) error {
		switch field {
		case 1:
			body, err := value.AsBytes()
			if err != nil {
				return err
			}
			return proto.ForEach(body, func(field uint32, value proto.Value) error {
				switch field {
				case 1:
					number, err := value.AsU64()
					if err != nil {
						return err
					}
					maxInt := uint64(^uint(0) >> 1)
					if number > maxInt {
						return fmt.Errorf("beam width does not fit int")
					}
					width := int(number)
					d.BeamWidth = &width
				case 7:
					number, err := value.AsF64()
					if err != nil {
						return err
					}
					d.PerLabelCost = &number
				}
				return nil
			})
		case 3:
			body, err := value.AsBytes()
			if err != nil {
				return err
			}
			return proto.ForEach(body, func(field uint32, value proto.Value) error {
				if field != 4 {
					return nil
				}
				text, err := value.AsString()
				if err != nil {
					return err
				}
				table, err := parseSymbolTable(text)
				if err != nil {
					return err
				}
				d.SymbolTable = table
				return nil
			})
		case 7:
			number, err := value.AsF64()
			if err != nil {
				return err
			}
			d.LMWeight = &number
		case 9:
			body, err := value.AsBytes()
			if err != nil {
				return err
			}
			return d.parseCharClasses(body)
		case 10:
			number, err := value.AsF64()
			if err != nil {
				return err
			}
			d.InitialSpacePenalty = &number
		}
		return nil
	})
}

func (d *DecoderConfig) parseCharClasses(data []byte) error {
	return proto.ForEach(data, func(field uint32, value proto.Value) error {
		body, err := value.AsBytes()
		if err != nil {
			return err
		}
		switch field {
		case 2:
			return proto.ForEach(body, func(field uint32, value proto.Value) error {
				if field != 1 {
					return nil
				}
				entry, err := value.AsBytes()
				if err != nil {
					return err
				}
				class := CharClassWeight{}
				if err := proto.ForEach(entry, func(field uint32, value proto.Value) error {
					switch field {
					case 1:
						name, err := value.AsString()
						if err != nil {
							return err
						}
						class.Name = name
					case 2:
						weight, err := value.AsF64()
						if err != nil {
							return err
						}
						class.Weight = weight
					}
					return nil
				}); err != nil {
					return err
				}
				d.CharClassWeights = append(d.CharClassWeights, class)
				return nil
			})
		case 4:
			table, err := value.AsString()
			if err != nil {
				return err
			}
			d.CharClassTable = &table
		}
		return nil
	})
}

func parseSymbolTable(text string) (map[uint32]string, error) {
	symbols := make(map[uint32]string)
	for _, line := range textLines(text) {
		index := strings.LastIndexByte(line, '\t')
		if index < 0 {
			return nil, fmt.Errorf("FST symbol line has no tab: %q", line)
		}
		symbol := line[:index]
		idText := strings.TrimSpace(line[index+1:])
		id, err := strconv.ParseUint(idText, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("invalid FST symbol id %q", idText)
		}
		if _, exists := symbols[uint32(id)]; exists {
			return nil, fmt.Errorf("duplicate FST symbol id %d", id)
		}
		symbols[uint32(id)] = symbol
	}
	return symbols, nil
}

func textLines(text string) []string {
	var lines []string
	for text != "" {
		sepIndex, sepLen := -1, 0
		var sep rune
		for index, r := range text {
			if isLineSeparator(r) {
				sepIndex, sepLen, sep = index, utf8.RuneLen(r), r
				break
			}
		}
		if sepIndex < 0 {
			lines = append(lines, text)
			break
		}
		lines = append(lines, text[:sepIndex])
		text = text[sepIndex+sepLen:]
		if sep == '\r' && strings.HasPrefix(text, "\n") {
			text = text[1:]
		}
	}
	return lines
}

func isLineSeparator(r rune) bool {
	switch r {
	case '\n', '\r', '\v', '\f', 0x1c, 0x1d, 0x1e, 0x85, 0x2028, 0x2029:
		return true
	default:
		return false
	}
}

func (s *RecoSpec) CTCMapping(numClasses int) (*CTCMapping, error) {
	if !s.HasFSTDecoder {
		return nil, nil
	}
	count := len(s.Charset)
	if numClasses != count+1 {
		return nil, fmt.Errorf("expected %d CTC outputs for %d characters, got %d", count+1, count, numClasses)
	}
	if uint64(count) > maxUint32-3 {
		return nil, fmt.Errorf("charset is too large for FST labels")
	}
	count32 := uint32(count)
	expected := map[uint32]string{
		0:           "<epsilon>",
		1:           "<reserved>",
		count32 + 2: "<S>",
		count32 + 3: "</S>",
	}
	for index, symbol := range s.Charset {
		if symbol == " " {
			symbol = "[[space]]"
		}
		expected[uint32(index)+2] = symbol
	}
	verified := len(s.Decoder.SymbolTable) > 0
	if verified {
		if len(s.Decoder.SymbolTable) != len(expected) {
			return nil, fmt.Errorf("charset does not match the expected contiguous FST symbol table")
		}
		for id, symbol := range expected {
			if s.Decoder.SymbolTable[id] != symbol {
				return nil, fmt.Errorf("charset does not match the expected contiguous FST symbol table")
			}
		}
	}
	netToFST := make([]uint32, 0, numClasses)
	for id := uint32(2); id < count32+2; id++ {
		netToFST = append(netToFST, id)
	}
	netToFST = append(netToFST, 1)
	netSymbols := make([]string, len(netToFST))
	for index, id := range netToFST {
		netSymbols[index] = expected[id]
	}
	return &CTCMapping{
		NetToFST:            netToFST,
		NetSymbols:          netSymbols,
		BlankIndex:          numClasses - 1,
		SymbolTableVerified: verified,
	}, nil
}

func (s RecoSpec) String() string {
	return fmt.Sprintf("RecoSpec(languages=%v charset=%d pipeline=%d)", s.Languages, len(s.Charset), len(s.Pipeline))
}
