package recospec

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"zimo/internal/core/settings"
)

func varintBytes(n uint64) []byte {
	var out []byte
	for n >= 0x80 {
		out = append(out, byte(n)|0x80)
		n >>= 7
	}
	return append(out, byte(n))
}

func varintField(field uint32, n uint64) []byte {
	out := varintBytes(uint64(field) << 3)
	return append(out, varintBytes(n)...)
}

func fixed32Field(field uint32, value float32) []byte {
	out := varintBytes(uint64(field)<<3 | 5)
	data := make([]byte, 4)
	binary.LittleEndian.PutUint32(data, math.Float32bits(value))
	return append(out, data...)
}

func fixed64Field(field uint32, value float64) []byte {
	out := varintBytes(uint64(field)<<3 | 1)
	data := make([]byte, 8)
	binary.LittleEndian.PutUint64(data, math.Float64bits(value))
	return append(out, data...)
}

func bytesField(field uint32, body []byte) []byte {
	out := varintBytes(uint64(field)<<3 | 2)
	out = append(out, varintBytes(uint64(len(body)))...)
	return append(out, body...)
}

func join(parts ...[]byte) []byte {
	var out []byte
	for _, part := range parts {
		out = append(out, part...)
	}
	return out
}

func wrapSpec(processor, decoder []byte) []byte {
	tf := join(bytesField(2, processor), bytesField(4, decoder))
	return bytesField(158518157, tf)
}

func TestParseRequiresExtensionProcessorAndDecoder(t *testing.T) {
	for _, data := range [][]byte{
		nil,
		bytesField(158518157, nil),
		bytesField(158518157, bytesField(2, nil)),
		bytesField(158518157, bytesField(4, nil)),
	} {
		if _, err := Parse(data); err == nil {
			t.Fatalf("expected error for %x", data)
		}
	}
	spec, err := Parse(wrapSpec(nil, nil))
	if err != nil {
		t.Fatal(err)
	}
	if spec.CurveSettings != settings.DefaultCurveSettings() {
		t.Fatalf("curve settings = %+v", spec.CurveSettings)
	}
	if spec.NumFeatures != nil || spec.HasFSTDecoder {
		t.Fatalf("unexpected optional state: %+v", spec)
	}
	if mapping, err := spec.CTCMapping(123); err != nil || mapping != nil {
		t.Fatalf("non-CTC mapping = %v, %v", mapping, err)
	}
}

func TestCurveSettingsPipelineAndDefaults(t *testing.T) {
	curve := join(
		fixed64Field(4, 3.1234567890123),
		varintField(6, 1),
		varintField(7, 1),
		varintField(9, 1),
		varintField(10, 1),
	)
	step := func(field uint32, body []byte) []byte {
		return bytesField(1, bytesField(field, body))
	}
	pipeline := join(
		step(5, nil),
		step(6, join(fixed32Field(1, 12.5), varintField(2, 1))),
		step(2, nil),
		step(8, nil),
		step(7, nil),
		step(17, nil),
		step(31, nil),
		step(11, nil),
	)
	processor := join(bytesField(6, curve), varintField(7, 10), bytesField(12, pipeline))
	spec, err := Parse(wrapSpec(processor, nil))
	if err != nil {
		t.Fatal(err)
	}
	if spec.CurveSettings.MaxArcRatio != 3.1234567890123 {
		t.Fatalf("max_arc_ratio = %v", spec.CurveSettings.MaxArcRatio)
	}
	if !spec.CurveSettings.GenerateSecondOrderFeatures ||
		!spec.CurveSettings.UseAnglesRatios ||
		!spec.CurveSettings.InterpolateTime ||
		!spec.CurveSettings.NormalizeOutputsToZeroOne {
		t.Fatalf("flags not set: %+v", spec.CurveSettings)
	}
	if spec.NumFeatures == nil || *spec.NumFeatures != 10 {
		t.Fatalf("num_features = %v", spec.NumFeatures)
	}
	var names []string
	for _, item := range spec.Pipeline {
		names = append(names, item.StepName())
	}
	want := "normalize_time,hallucinate_time,normalize_size,normalize_size_writing_guide_first_stroke," +
		"ink_based_slope_correction,filter_strokes,UNKNOWN,add_pen_up_strokes"
	if got := strings.Join(names, ","); got != want {
		t.Fatalf("pipeline = %s, want %s", got, want)
	}
	hallucinate := spec.Pipeline[1]
	if hallucinate.Interval != 12.5 || !hallucinate.Force {
		t.Fatalf("hallucinate = %+v", hallucinate)
	}
	if spec.Pipeline[4].Field != 7 || spec.Pipeline[6].Name != "UNKNOWN" {
		t.Fatalf("unsupported steps = %+v, %+v", spec.Pipeline[4], spec.Pipeline[6])
	}
}

func TestFSTDecoderAndCTCMapping(t *testing.T) {
	symbols := "<epsilon>\t0\n<reserved>\t1\n[[space]]\t2\n𠮟\t3\n<S>\t4\n</S>\t5\n"
	classEntry := join(bytesField(1, []byte("letters")), fixed64Field(2, 0.75))
	classBody := join(bytesField(2, bytesField(1, classEntry)), bytesField(4, []byte("letters abc\n")))
	fst := join(
		bytesField(1, join(varintField(1, 100), fixed64Field(7, -0.25))),
		bytesField(3, bytesField(4, []byte(symbols))),
		fixed64Field(7, 0.5),
		bytesField(9, classBody),
		fixed64Field(10, -1.5),
	)
	decoder := bytesField(6, fst)
	processor := join(bytesField(1, []byte(" ")), bytesField(1, []byte("𠮟")))
	spec, err := Parse(wrapSpec(processor, decoder))
	if err != nil {
		t.Fatal(err)
	}
	if !spec.HasFSTDecoder || spec.Decoder.BeamWidth == nil || *spec.Decoder.BeamWidth != 100 {
		t.Fatalf("decoder = %+v", spec.Decoder)
	}
	if spec.Decoder.LMWeight == nil || *spec.Decoder.LMWeight != 0.5 ||
		spec.Decoder.PerLabelCost == nil || *spec.Decoder.PerLabelCost != -0.25 ||
		spec.Decoder.InitialSpacePenalty == nil || *spec.Decoder.InitialSpacePenalty != -1.5 {
		t.Fatalf("decoder values = %+v", spec.Decoder)
	}
	classes := spec.Decoder.CharClasses()
	if len(classes) != 1 || classes[0] != (CharClass{Name: "letters", Members: "abc"}) {
		t.Fatalf("classes = %+v", classes)
	}
	if len(spec.Decoder.CharClassWeights) != 1 ||
		spec.Decoder.CharClassWeights[0] != (CharClassWeight{Name: "letters", Weight: 0.75}) {
		t.Fatalf("class weights = %+v", spec.Decoder.CharClassWeights)
	}
	mapping, err := spec.CTCMapping(3)
	if err != nil {
		t.Fatal(err)
	}
	if mapping.BlankIndex != 2 || !mapping.SymbolTableVerified {
		t.Fatalf("mapping = %+v", mapping)
	}
	if got := fmtUint32s(mapping.NetToFST); got != "2,3,1" {
		t.Fatalf("net_to_fst = %s", got)
	}
	if got := strings.Join(mapping.NetSymbols, ","); got != "[[space]],𠮟,<reserved>" {
		t.Fatalf("net_symbols = %s", got)
	}
	spec.Decoder.SymbolTable[2] = " "
	if _, err := spec.CTCMapping(3); err == nil {
		t.Fatal("mismatched symbol table should fail")
	}
}

func fmtUint32s(values []uint32) string {
	var parts []string
	for _, value := range values {
		parts = append(parts, strconv.FormatUint(uint64(value), 10))
	}
	return strings.Join(parts, ",")
}

func TestTextLinesAndSymbolTable(t *testing.T) {
	got := textLines("upper_\nlower_\r\nletters abc def\rblank \n\n space\n")
	want := []string{"upper_", "lower_", "letters abc def", "blank ", "", " space"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("textLines = %q, want %q", got, want)
	}
	symbols, err := parseSymbolTable("a\tb\t2\r\n<reserved>\t1\n")
	if err != nil {
		t.Fatal(err)
	}
	if symbols[2] != "a\tb" || symbols[1] != "<reserved>" {
		t.Fatalf("symbols = %+v", symbols)
	}
	for _, bad := range []string{"a 2", "a\t-1", "a\tx", "a\t2\nb\t2\n"} {
		if _, err := parseSymbolTable(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
}

func TestCachedRecoSpecs(t *testing.T) {
	for _, tag := range []string{"en-US", "zh-Hani-CN"} {
		data, ok := readCachedRecoSpec(tag)
		if !ok {
			t.Skipf("cached %s recospec is not available", tag)
		}
		spec, err := Parse(data)
		if err != nil {
			t.Fatalf("%s: %v", tag, err)
		}
		if !spec.HasFSTDecoder {
			t.Fatalf("%s: expected FST decoder", tag)
		}
		var names []string
		for _, item := range spec.Pipeline {
			names = append(names, item.StepName())
		}
		want := "normalize_time,hallucinate_time,normalize_size_writing_guide_first_stroke,add_pen_up_strokes"
		if got := strings.Join(names, ","); got != want {
			t.Fatalf("%s: pipeline = %s", tag, got)
		}
		if spec.Decoder.BeamWidth == nil || *spec.Decoder.BeamWidth != 1000 {
			t.Fatalf("%s: beam width = %v", tag, spec.Decoder.BeamWidth)
		}
		if tag == "en-US" {
			if len(spec.Charset) != 313 {
				t.Fatalf("en-US: charset = %d, want 313", len(spec.Charset))
			}
			if spec.NumFeatures == nil || *spec.NumFeatures != 10 {
				t.Fatalf("en-US: num_features = %v", spec.NumFeatures)
			}
			if spec.Decoder.LMWeight == nil || math.Abs(*spec.Decoder.LMWeight-0.615223527) > 1e-9 {
				t.Fatalf("en-US: lm_weight = %v", spec.Decoder.LMWeight)
			}
			if spec.CurveSettings != settings.HandwritingCurveSettings() {
				t.Fatalf("en-US: curve settings = %+v", spec.CurveSettings)
			}
			mapping, err := spec.CTCMapping(314)
			if err != nil {
				t.Fatal(err)
			}
			if mapping.BlankIndex != 313 || len(mapping.NetToFST) != 314 || !mapping.SymbolTableVerified {
				t.Fatalf("en-US: mapping = %+v", mapping)
			}
		}
	}
}

func readCachedRecoSpec(tag string) ([]byte, bool) {
	var roots []string
	if root := os.Getenv("ZIMO_MODELS_DIR"); root != "" {
		roots = append(roots, root)
	}
	roots = append(roots, filepath.Join("..", "..", "..", "models"))
	for _, root := range roots {
		data, err := os.ReadFile(filepath.Join(root, "index.json"))
		if err != nil {
			continue
		}
		var index struct {
			Languages map[string]struct {
				Recospec string `json:"recospec"`
			} `json:"languages"`
		}
		if json.Unmarshal(data, &index) != nil {
			continue
		}
		entry, ok := index.Languages[tag]
		if !ok || entry.Recospec == "" {
			continue
		}
		data, err = os.ReadFile(filepath.Join(root, entry.Recospec))
		if err == nil {
			return data, true
		}
	}
	return nil, false
}
