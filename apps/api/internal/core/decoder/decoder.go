package decoder

import (
	"encoding/binary"
	"fmt"
	"math"
	"sort"
	"strings"

	"zimo/internal/core/mat"
	"zimo/internal/core/settings"
)

var negativeInfinity = math.Inf(-1)

type Alphabet struct {
	Blank  int
	Labels []uint32
	Texts  []string
}

type Candidate struct {
	Text  string  `json:"text"`
	Score float64 `json:"score"`
}

type LanguageModel interface {
	Start() uint32
	Advance(state uint32, label uint32) (uint32, float64, bool)
	Finish(state uint32) float64
}

type CharClass struct {
	Name    string
	Members string
}

type CharClassWeight struct {
	Name   string
	Weight float64
}

type CharClassScorer struct {
	Scores          []float64
	EmptyClasses    []string
	UnmappedWeights []string
}

func NewCharClassScorer(classes []CharClass, weights []CharClassWeight, alphabet Alphabet) (*CharClassScorer, error) {
	if len(alphabet.Labels) != len(alphabet.Texts) {
		return nil, fmt.Errorf("decoder: alphabet labels and texts have different lengths")
	}
	weightByName := make(map[string]float64, len(weights))
	for _, weight := range weights {
		if math.IsNaN(weight.Weight) || math.IsInf(weight.Weight, 0) {
			return nil, fmt.Errorf("decoder: character-class weights must be finite")
		}
		weightByName[weight.Name] = weight.Weight
	}

	membership := make(map[string]string)
	contributing := make(map[string]bool)
	scorer := &CharClassScorer{}
	for _, class := range classes {
		if class.Members == "" {
			scorer.EmptyClasses = append(scorer.EmptyClasses, class.Name)
			continue
		}
		name := class.Name
		if index := strings.IndexByte(name, '_'); index >= 0 {
			name = name[:index+1]
		}
		contributing[name] = true
		for _, member := range expandClassMembers(class.Members) {
			membership[string(member)] = name
		}
	}

	var labelCount uint64
	for _, label := range alphabet.Labels {
		if uint64(label)+1 > labelCount {
			labelCount = uint64(label) + 1
		}
	}
	if labelCount > uint64(^uint(0)>>1) {
		return nil, fmt.Errorf("decoder: FST label is too large")
	}
	scorer.Scores = make([]float64, int(labelCount))
	for index, label := range alphabet.Labels {
		text := rendered(alphabet.Texts[index])
		className, ok := membership[text]
		if !ok {
			className = "no_char_class"
		}
		scorer.Scores[label] = weightByName[className]
	}
	for name := range weightByName {
		if name != "no_char_class" && !contributing[name] {
			scorer.UnmappedWeights = append(scorer.UnmappedWeights, name)
		}
	}
	sort.Strings(scorer.UnmappedWeights)
	return scorer, nil
}

func (s *CharClassScorer) ScoreForLabel(label uint32) float64 {
	if uint64(label) < uint64(len(s.Scores)) {
		return s.Scores[label]
	}
	return 0
}

func expandClassMembers(text string) string {
	var result strings.Builder
	for len(text) > 0 {
		if strings.HasPrefix(text, "[[") {
			if close := strings.Index(text[2:], "]]"); close >= 0 {
				bodyEnd := close + 2
				body := text[2:bodyEnd]
				lowText, highText, hasDash := strings.Cut(body, "-")
				start, startOK := parseHex(lowText)
				stop := start
				stopOK := startOK
				if hasDash {
					if highText == "" {
						stop, stopOK = start, startOK
					} else {
						stop, stopOK = parseHex(highText)
					}
				}
				if startOK && stopOK && start <= stop && stop <= 0x10ffff {
					for codepoint := start; codepoint <= stop; codepoint++ {
						if validRune(codepoint) {
							result.WriteRune(rune(codepoint))
						}
						if codepoint == stop {
							break
						}
					}
					text = text[bodyEnd+2:]
					continue
				}
			}
		}
		r, size := utf8First(text)
		result.WriteRune(r)
		text = text[size:]
	}
	return result.String()
}

func utf8First(text string) (rune, int) {
	for _, r := range text {
		return r, len(string(r))
	}
	return 0, 0
}

func validRune(codepoint uint32) bool {
	return codepoint <= 0x10ffff && (codepoint < 0xd800 || codepoint > 0xdfff)
}

func parseHex(text string) (uint32, bool) {
	text = strings.TrimSpace(text)
	text = strings.TrimPrefix(text, "+")
	if strings.HasPrefix(text, "0x") || strings.HasPrefix(text, "0X") {
		text = text[2:]
		text = strings.TrimPrefix(text, "_")
	}
	var value uint64
	digit := false
	for _, ch := range text {
		if ch == '_' && digit {
			digit = false
			continue
		}
		if ch < '0' || ch > '9' {
			if ch < 'a' || ch > 'f' {
				if ch < 'A' || ch > 'F' {
					return 0, false
				}
				value = value*16 + uint64(ch-'A'+10)
				digit = true
				continue
			}
			value = value*16 + uint64(ch-'a'+10)
			digit = true
			continue
		}
		value = value*16 + uint64(ch-'0')
		digit = true
		if value > math.MaxUint32 {
			return 0, false
		}
	}
	if !digit || value > math.MaxUint32 {
		return 0, false
	}
	return uint32(value), true
}

type RescoringLM struct {
	WordLM      LanguageModel
	Scorer      *CharClassScorer
	WordWeight  float64
	ClassWeight float64
}

func NewRescoringLM(wordLM LanguageModel, scorer *CharClassScorer, cfg settings.DecoderSettings) (*RescoringLM, error) {
	if !finite(cfg.LMWeight) || !finite(cfg.CharClassWeight) {
		return nil, fmt.Errorf("decoder: word and character-class weights must be finite")
	}
	return &RescoringLM{
		WordLM:      wordLM,
		Scorer:      scorer,
		WordWeight:  cfg.LMWeight,
		ClassWeight: cfg.CharClassWeight,
	}, nil
}

func (l *RescoringLM) Start() uint32 {
	return l.WordLM.Start()
}

func (l *RescoringLM) Advance(state uint32, label uint32) (uint32, float64, bool) {
	next, cost, ok := l.WordLM.Advance(state, label)
	if !ok {
		return 0, 0, false
	}
	if !math.IsInf(cost, 0) && !math.IsNaN(cost) {
		cost = l.WordWeight*cost - l.ClassWeight*l.Scorer.ScoreForLabel(label)
	}
	return next, cost, true
}

func (l *RescoringLM) Finish(state uint32) float64 {
	cost := l.WordLM.Finish(state)
	if !math.IsInf(cost, 0) && !math.IsNaN(cost) {
		return l.WordWeight * cost
	}
	return cost
}

func LogSoftmax(logits *mat.Mat) ([]float64, error) {
	if logits.Cols() <= 0 {
		return nil, fmt.Errorf("decoder: logits must have C > 0")
	}
	rows, cols := logits.Rows(), logits.Cols()
	data := logits.Data()
	output := make([]float64, rows*cols)
	for row := 0; row < rows; row++ {
		offset := row * cols
		maximum := negativeInfinity
		hasFinite := false
		for col := 0; col < cols; col++ {
			value := float64(data[offset+col])
			if math.IsNaN(value) || math.IsInf(value, 1) {
				return nil, fmt.Errorf("decoder: logits cannot contain NaN or +inf")
			}
			if !math.IsInf(value, -1) {
				hasFinite = true
				if value > maximum {
					maximum = value
				}
			}
		}
		if !hasFinite {
			return nil, fmt.Errorf("decoder: each frame must have at least one finite logit")
		}
		total := 0.0
		for col := 0; col < cols; col++ {
			shifted := float64(data[offset+col]) - maximum
			output[offset+col] = shifted
			if !math.IsInf(shifted, -1) {
				total += math.Exp(shifted)
			}
		}
		logTotal := math.Log(total)
		for col := 0; col < cols; col++ {
			output[offset+col] -= logTotal
		}
	}
	return output, nil
}

func rendered(text string) string {
	if text == "[[space]]" {
		return " "
	}
	return text
}

func validateAlphabet(alphabet Alphabet, columns int) error {
	if alphabet.Blank < 0 || alphabet.Blank >= columns {
		return fmt.Errorf("decoder: blank index is outside the network alphabet")
	}
	if len(alphabet.Labels) != columns || len(alphabet.Texts) != columns {
		return fmt.Errorf("decoder: alphabet width does not match logits")
	}
	for index, text := range alphabet.Texts {
		if index != alphabet.Blank && text == "" {
			return fmt.Errorf("decoder: nonblank symbols must be nonempty strings")
		}
	}
	return nil
}

func Greedy(logits *mat.Mat, alphabet Alphabet) (Candidate, error) {
	probabilities, err := LogSoftmax(logits)
	if err != nil {
		return Candidate{}, err
	}
	columns := logits.Cols()
	if err := validateAlphabet(alphabet, columns); err != nil {
		return Candidate{}, err
	}
	var text strings.Builder
	score := 0.0
	previous := -1
	for row := 0; row < logits.Rows(); row++ {
		offset := row * columns
		index := 0
		for col := 1; col < columns; col++ {
			if probabilities[offset+col] > probabilities[offset+index] {
				index = col
			}
		}
		if index != alphabet.Blank && previous != index {
			text.WriteString(rendered(alphabet.Texts[index]))
		}
		previous = index
		score += probabilities[offset+index]
	}
	return Candidate{Text: text.String(), Score: score}, nil
}

type prefix struct {
	tokens    []uint32
	state     uint32
	offset    float64
	pBlank    float64
	pNonblank float64
}

func (p *prefix) acoustic() float64 {
	return logAddExp(p.pBlank, p.pNonblank)
}

func (p *prefix) score() float64 {
	return p.acoustic() + p.offset
}

func PrefixBeamSearch(logits *mat.Mat, alphabet Alphabet, lm LanguageModel, cfg settings.DecoderSettings, nbest int) ([]Candidate, error) {
	if cfg.BeamWidth <= 0 || nbest <= 0 {
		return nil, fmt.Errorf("decoder: beam_width and nbest must be positive")
	}
	if !finite(cfg.LMWeight) || !finite(cfg.InsertionBonus) {
		return nil, fmt.Errorf("decoder: lm_weight and insertion_bonus must be finite")
	}
	if !finite(cfg.AcousticScale) || cfg.AcousticScale <= 0 {
		return nil, fmt.Errorf("decoder: acoustic_scale must be finite and positive")
	}
	probabilities, err := LogSoftmax(logits)
	if err != nil {
		return nil, err
	}
	if cfg.AcousticScale != 1 {
		for index := range probabilities {
			probabilities[index] *= cfg.AcousticScale
		}
	}
	columns := logits.Cols()
	if err := validateAlphabet(alphabet, columns); err != nil {
		return nil, err
	}

	startState := uint32(0)
	if lm != nil {
		startState = lm.Start()
	}
	beam := []prefix{{
		state:     startState,
		pBlank:    0,
		pNonblank: negativeInfinity,
	}}

	for row := 0; row < logits.Rows(); row++ {
		frame := probabilities[row*columns : (row+1)*columns]
		next := make([]prefix, 0, cfg.BeamWidth*2)
		slots := make(map[string]int)
		active := make([]int, 0, columns-1)
		for index, emission := range frame {
			if index != alphabet.Blank && !math.IsInf(emission, -1) {
				active = append(active, index)
			}
		}

		for hypothesisIndex := range beam {
			hypothesis := &beam[hypothesisIndex]
			acoustic := hypothesis.acoustic()
			blankMass := acoustic + frame[alphabet.Blank]
			repeatMass := negativeInfinity
			if len(hypothesis.tokens) > 0 {
				repeatMass = hypothesis.pNonblank + frame[hypothesis.tokens[len(hypothesis.tokens)-1]]
			}
			if !math.IsInf(blankMass, -1) || !math.IsInf(repeatMass, -1) {
				key := tokenKey(hypothesis.tokens)
				slot, exists := slots[key]
				if !exists {
					slot = len(next)
					slots[key] = slot
					copyPrefix := *hypothesis
					copyPrefix.pBlank = negativeInfinity
					copyPrefix.pNonblank = negativeInfinity
					next = append(next, copyPrefix)
				}
				next[slot].pBlank = logAddExp(next[slot].pBlank, blankMass)
				next[slot].pNonblank = logAddExp(next[slot].pNonblank, repeatMass)
			}

			extended := make([]uint32, len(hypothesis.tokens)+1)
			copy(extended, hypothesis.tokens)
			for _, index := range active {
				source := acoustic
				if len(hypothesis.tokens) > 0 && hypothesis.tokens[len(hypothesis.tokens)-1] == uint32(index) {
					source = hypothesis.pBlank
				}
				if math.IsInf(source, -1) {
					continue
				}
				extended[len(extended)-1] = uint32(index)
				key := tokenKey(extended)
				slot, exists := slots[key]
				if !exists {
					state, offset := hypothesis.state, hypothesis.offset+cfg.InsertionBonus
					if lm != nil {
						var cost float64
						var ok bool
						state, cost, ok = lm.Advance(hypothesis.state, alphabet.Labels[index])
						if !ok {
							continue
						}
						if math.IsNaN(cost) || math.IsInf(cost, -1) {
							return nil, fmt.Errorf("decoder: LM costs must be finite or +inf (rejection)")
						}
						if math.IsInf(cost, 1) {
							continue
						}
						offset = hypothesis.offset - cfg.LMWeight*cost + cfg.InsertionBonus
					}
					slot = len(next)
					slots[key] = slot
					next = append(next, prefix{
						tokens:    append([]uint32(nil), extended...),
						state:     state,
						offset:    offset,
						pBlank:    negativeInfinity,
						pNonblank: negativeInfinity,
					})
				}
				next[slot].pNonblank = logAddExp(next[slot].pNonblank, source+frame[index])
			}
		}

		ranked := make([]prefix, len(next))
		copy(ranked, next)
		scores := make([]float64, len(ranked))
		for index := range ranked {
			scores[index] = ranked[index].score()
		}
		order := make([]int, len(ranked))
		for index := range order {
			order[index] = index
		}
		sort.SliceStable(order, func(left, right int) bool {
			return scores[order[left]] > scores[order[right]]
		})
		limit := cfg.BeamWidth
		if limit > len(order) {
			limit = len(order)
		}
		beam = make([]prefix, limit)
		for index := 0; index < limit; index++ {
			beam[index] = ranked[order[index]]
		}
		if len(beam) == 0 {
			return nil, nil
		}
	}

	scoresByText := make(map[string]float64)
	for hypothesisIndex := range beam {
		hypothesis := &beam[hypothesisIndex]
		finalCost := 0.0
		if lm != nil {
			finalCost = lm.Finish(hypothesis.state)
			if math.IsNaN(finalCost) || math.IsInf(finalCost, -1) {
				return nil, fmt.Errorf("decoder: LM costs must be finite or +inf (rejection)")
			}
			if math.IsInf(finalCost, 1) {
				continue
			}
		}
		var text strings.Builder
		for _, index := range hypothesis.tokens {
			text.WriteString(rendered(alphabet.Texts[index]))
		}
		key := text.String()
		score := hypothesis.score() - cfg.LMWeight*finalCost
		previous, exists := scoresByText[key]
		if !exists {
			previous = negativeInfinity
		}
		scoresByText[key] = logAddExp(previous, score)
	}
	results := make([]Candidate, 0, len(scoresByText))
	for text, score := range scoresByText {
		results = append(results, Candidate{Text: text, Score: score})
	}
	sort.Slice(results, func(left, right int) bool {
		if results[left].Score != results[right].Score {
			return results[left].Score > results[right].Score
		}
		return results[left].Text < results[right].Text
	})
	if len(results) > nbest {
		results = results[:nbest]
	}
	return results, nil
}

func tokenKey(tokens []uint32) string {
	bytes := make([]byte, len(tokens)*4)
	for index, token := range tokens {
		binary.LittleEndian.PutUint32(bytes[index*4:], token)
	}
	return string(bytes)
}

func logAddExp(a, b float64) float64 {
	if math.IsInf(a, -1) {
		return b
	}
	if math.IsInf(b, -1) {
		return a
	}
	high, low := a, b
	if b > a {
		high, low = b, a
	}
	return high + math.Log1p(math.Exp(low-high))
}

func finite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}
