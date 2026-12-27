package fst

import (
	"encoding/binary"
	"fmt"
	"math"
	"sort"
)

const quantizedInfinity = 254

type Arc struct {
	ILabel    uint32
	OLabel    uint32
	Weight    float64
	NextState uint32
}

type wordArray struct {
	offset int
	count  int
}

type byteRange struct {
	start int
	end   int
}

type CompactFST struct {
	data           []byte
	numArcs        uint64
	numLabels      uint32
	quantum        float32
	useFinalWeight bool
	childStarts    []uint32
	parents        []uint32
	futureStarts   []uint32
	finalStates    []uint32
	contextWords   wordArray
	futureWords    wordArray
	backoffs       byteRange
	finalWeights   byteRange
	futureWeights  byteRange
	missingWeights byteRange
	external       []uint32
	internal       []uint32
	missingLabels  []uint32
	weights        [256]float64
}

type reader struct {
	data   []byte
	offset int
}

func (r *reader) take(count uint64) ([]byte, error) {
	if count > uint64(len(r.data)-r.offset) {
		return nil, fmt.Errorf("fst: truncated input at byte %d (need %d bytes)", r.offset, count)
	}
	start := r.offset
	r.offset += int(count)
	return r.data[start:r.offset], nil
}

func (r *reader) rangeOf(count uint64) (byteRange, error) {
	start := r.offset
	if _, err := r.take(count); err != nil {
		return byteRange{}, err
	}
	return byteRange{start: start, end: r.offset}, nil
}

func (r *reader) u8() (byte, error) {
	bytes, err := r.take(1)
	if err != nil {
		return 0, err
	}
	return bytes[0], nil
}

func (r *reader) u32() (uint32, error) {
	bytes, err := r.take(4)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint32(bytes), nil
}

func (r *reader) u64() (uint64, error) {
	bytes, err := r.take(8)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint64(bytes), nil
}

func (r *reader) string() ([]byte, error) {
	size, err := r.u32()
	if err != nil {
		return nil, err
	}
	if int32(size) < 0 {
		return nil, fmt.Errorf("fst: invalid type string length %d", int32(size))
	}
	bytes, err := r.take(uint64(size))
	if err != nil {
		return nil, err
	}
	for _, value := range bytes {
		if value >= 0x80 {
			return nil, fmt.Errorf("fst: non-ASCII type string")
		}
	}
	return bytes, nil
}

func (r *reader) align(alignment int) error {
	padding := (alignment - r.offset%alignment) % alignment
	_, err := r.take(uint64(padding))
	return err
}

func (r *reader) words(count uint64) (wordArray, error) {
	byteCount := count * 2
	if count > uint64(len(r.data)) || byteCount > uint64(len(r.data)) {
		return wordArray{}, fmt.Errorf("fst: label array size overflows at byte %d", r.offset)
	}
	offset := r.offset
	if _, err := r.take(byteCount); err != nil {
		return wordArray{}, err
	}
	return wordArray{offset: offset, count: int(count)}, nil
}

func (r *reader) bitmap(count uint64) ([]byte, error) {
	wordCount := (count + 63) / 64
	if wordCount > uint64(^uint(0)>>1)/8 {
		return nil, fmt.Errorf("fst: bitmap size exceeds address space")
	}
	size := wordCount * 8
	bytes, err := r.take(size)
	if err != nil {
		return nil, err
	}
	for bit := count; bit < wordCount*64; bit++ {
		if bytes[bit/8]&(1<<(bit%8)) != 0 {
			return nil, fmt.Errorf("fst: nonzero bitmap padding")
		}
	}
	return bytes, nil
}

func Parse(data []byte) (*CompactFST, error) {
	parser := &reader{data: data}
	magic, err := parser.u32()
	if err != nil {
		return nil, err
	}
	if magic != 0x7eb2fdd6 {
		return nil, fmt.Errorf("fst: not an OpenFst binary (bad magic)")
	}
	fstType, err := parser.string()
	if err != nil {
		return nil, err
	}
	arcType, err := parser.string()
	if err != nil {
		return nil, err
	}
	version, err := parser.u32()
	if err != nil {
		return nil, err
	}
	flags, err := parser.u32()
	if err != nil {
		return nil, err
	}
	if _, err := parser.u64(); err != nil {
		return nil, err
	}
	start, err := parser.u64()
	if err != nil {
		return nil, err
	}
	numStates, err := parser.u64()
	if err != nil {
		return nil, err
	}
	headerArcs, err := parser.u64()
	if err != nil {
		return nil, err
	}
	if string(fstType) != "compact_lm" || string(arcType) != "standard" || version != 2 || flags != 4 {
		return nil, fmt.Errorf("fst: unsupported compact LM header")
	}
	if numStates <= 1 || numStates >= 1<<32 || start != 1 {
		return nil, fmt.Errorf("fst: invalid states/start %d/%d", numStates, start)
	}
	numLabels, err := parser.u32()
	if err != nil {
		return nil, err
	}
	missing, err := parser.u32()
	if err != nil {
		return nil, err
	}
	useFinal, err := parser.u8()
	if err != nil {
		return nil, err
	}
	quantumBits, err := parser.u32()
	if err != nil {
		return nil, err
	}
	quantum := math.Float32frombits(quantumBits)
	storageSize, err := parser.u64()
	if err != nil {
		return nil, err
	}
	if useFinal > 1 {
		return nil, fmt.Errorf("fst: invalid use-final flag %d", useFinal)
	}
	if numLabels == 0 || numLabels > 65536 || missing > numLabels {
		return nil, fmt.Errorf("fst: invalid label counts")
	}
	if math.IsNaN(float64(quantum)) || math.IsInf(float64(quantum), 0) || quantum <= 0 {
		return nil, fmt.Errorf("fst: invalid weight quantum %g", quantum)
	}
	if err := parser.align(16); err != nil {
		return nil, err
	}
	storageOffset := parser.offset
	n, err := parser.u64()
	if err != nil {
		return nil, err
	}
	m, err := parser.u64()
	if err != nil {
		return nil, err
	}
	f, err := parser.u64()
	if err != nil {
		return nil, err
	}
	if n != numStates || m >= 1<<32 || f > n || m+n+1 >= 1<<32 ||
		m+n-1+uint64(missing) != headerArcs {
		return nil, fmt.Errorf("fst: header and embedded state/arc counts disagree")
	}

	contextBits, err := parser.bitmap(2*n + 1)
	if err != nil {
		return nil, err
	}
	futureBits, err := parser.bitmap(m + n + 1)
	if err != nil {
		return nil, err
	}
	finalBits, err := parser.bitmap(n)
	if err != nil {
		return nil, err
	}

	stateCount, futureCount, finalCount := int(n), int(m), int(f)
	parents := make([]uint32, 0, stateCount)
	childStarts := make([]uint32, 0, stateCount+1)
	for bit := 0; bit < len(contextBits)*8 && uint64(bit) < 2*n+1; bit++ {
		if contextBits[bit/8]&(1<<(bit%8)) != 0 {
			state := len(parents)
			if state >= stateCount {
				return nil, fmt.Errorf("fst: invalid context LOUDS bitmap")
			}
			if state == 0 {
				if bit != 0 {
					return nil, fmt.Errorf("fst: invalid context LOUDS bitmap")
				}
				parents = append(parents, 0)
			} else {
				parent := bit - (state + 1)
				if parent < 0 || parent >= state {
					return nil, fmt.Errorf("fst: cyclic or disconnected context trie")
				}
				parents = append(parents, uint32(parent))
			}
		} else {
			if len(childStarts) > stateCount || (len(childStarts) == 0 && bit != 1) {
				return nil, fmt.Errorf("fst: invalid context LOUDS bitmap")
			}
			childStarts = append(childStarts, uint32(bit-len(childStarts)))
		}
	}
	if len(parents) != stateCount || len(childStarts) != stateCount+1 {
		return nil, fmt.Errorf("fst: invalid context LOUDS bitmap")
	}

	futureStarts := make([]uint32, 0, stateCount+1)
	for bit := 0; bit < len(futureBits)*8 && uint64(bit) < m+n+1; bit++ {
		if futureBits[bit/8]&(1<<(bit%8)) != 0 {
			continue
		}
		if len(futureStarts) > stateCount || (len(futureStarts) == 0 && bit != 0) {
			return nil, fmt.Errorf("fst: invalid future LOUDS bitmap")
		}
		futureStarts = append(futureStarts, uint32(bit-len(futureStarts)))
	}
	if len(futureStarts) != stateCount+1 || int(futureStarts[stateCount]) != futureCount {
		return nil, fmt.Errorf("fst: future count mismatch")
	}

	finalStates := make([]uint32, 0, finalCount)
	for state := 0; state < stateCount; state++ {
		if finalBits[state/8]&(1<<(state%8)) != 0 {
			finalStates = append(finalStates, uint32(state))
		}
	}
	if len(finalStates) != finalCount {
		return nil, fmt.Errorf("fst: final count mismatch")
	}

	contextWords, err := parser.words(n + 1)
	if err != nil {
		return nil, err
	}
	futureWords, err := parser.words(m)
	if err != nil {
		return nil, err
	}
	backoffs, err := parser.rangeOf(n + 1)
	if err != nil {
		return nil, err
	}
	finalWeights, err := parser.rangeOf(f)
	if err != nil {
		return nil, err
	}
	futureWeights, err := parser.rangeOf(m + 1)
	if err != nil {
		return nil, err
	}
	if uint64(parser.offset-storageOffset) != storageSize {
		return nil, fmt.Errorf("fst: embedded storage size mismatch")
	}
	if err := parser.align(8); err != nil {
		return nil, err
	}
	labelBits, err := parser.bitmap(uint64(numLabels))
	if err != nil {
		return nil, err
	}
	missingWeights, err := parser.rangeOf(uint64(missing))
	if err != nil {
		return nil, err
	}
	if parser.offset != len(data) {
		return nil, fmt.Errorf("fst: unexpected trailing bytes at byte %d", parser.offset)
	}

	external := make([]uint32, 0, numLabels)
	internal := make([]uint32, numLabels)
	missingLabels := make([]uint32, 0, missing)
	for label := uint32(0); label < numLabels; label++ {
		if labelBits[label/8]&(1<<(label%8)) != 0 {
			internal[label] = uint32(len(external))
			external = append(external, label)
		} else {
			internal[label] = ^uint32(0)
			missingLabels = append(missingLabels, label)
		}
	}
	if labelBits[0]&1 == 0 || len(missingLabels)+1 != int(missing) {
		return nil, fmt.Errorf("fst: label bitmap count mismatch")
	}

	result := &CompactFST{
		data:           data,
		numArcs:        headerArcs - 1,
		numLabels:      numLabels,
		quantum:        quantum,
		useFinalWeight: useFinal != 0,
		childStarts:    childStarts,
		parents:        parents,
		futureStarts:   futureStarts,
		finalStates:    finalStates,
		contextWords:   contextWords,
		futureWords:    futureWords,
		backoffs:       backoffs,
		finalWeights:   finalWeights,
		futureWeights:  futureWeights,
		missingWeights: missingWeights,
		external:       external,
		internal:       internal,
		missingLabels:  missingLabels,
	}
	for index := 0; index < len(result.weights); index++ {
		if index == quantizedInfinity {
			result.weights[index] = math.Inf(1)
		} else {
			result.weights[index] = float64(float32(index) * quantum)
		}
	}
	if err := result.validateLabels(); err != nil {
		return nil, err
	}
	return result, nil
}

func (w wordArray) get(data []byte, index int) uint32 {
	offset := w.offset + index*2
	return uint32(binary.LittleEndian.Uint16(data[offset : offset+2]))
}

func (w wordArray) find(data []byte, label uint32, low, high int) (int, bool) {
	end := high
	for low < high {
		middle := low + (high-low)/2
		if w.get(data, middle) < label {
			low = middle + 1
		} else {
			high = middle
		}
	}
	if low < end && w.get(data, low) == label {
		return low, true
	}
	return 0, false
}

func (f *CompactFST) validateLabels() error {
	if f.contextWords.get(f.data, 0) != 65535 || f.contextWords.get(f.data, 1) != 0 {
		return fmt.Errorf("fst: invalid root/BOS context labels")
	}
	for _, item := range []struct {
		words  wordArray
		starts []uint32
	}{
		{f.contextWords, f.childStarts},
		{f.futureWords, f.futureStarts},
	} {
		for rangeIndex := 0; rangeIndex+1 < len(item.starts); rangeIndex++ {
			low, high := int(item.starts[rangeIndex]), int(item.starts[rangeIndex+1])
			for index := low; index < high; index++ {
				label := item.words.get(f.data, index)
				if label >= uint32(len(f.external)) {
					return fmt.Errorf("fst: compact label out of range")
				}
				if index > low && item.words.get(f.data, index-1) >= label {
					return fmt.Errorf("fst: arc/context labels are not strictly sorted")
				}
			}
		}
	}
	for index := 0; index < f.NumFutures(); index++ {
		if f.futureWords.get(f.data, index) == 0 {
			return fmt.Errorf("fst: unexpected explicit epsilon future")
		}
	}
	return nil
}

func (f *CompactFST) Start() uint32 {
	return 1
}

func (f *CompactFST) NumStates() uint32 {
	return uint32(len(f.parents))
}

func (f *CompactFST) NumArcs() uint64 {
	return f.numArcs
}

func (f *CompactFST) NumLabels() uint32 {
	return f.numLabels
}

func (f *CompactFST) NumFutures() int {
	return int(f.futureStarts[len(f.parents)])
}

func (f *CompactFST) NumFinals() int {
	return len(f.finalStates)
}

func (f *CompactFST) Quantum() float32 {
	return f.quantum
}

func (f *CompactFST) UseFinalWeights() bool {
	return f.useFinalWeight
}

func (f *CompactFST) validateState(state uint32) error {
	if state >= f.NumStates() {
		return fmt.Errorf("fst: state out of range: %d", state)
	}
	return nil
}

func (f *CompactFST) context(state uint32) []uint32 {
	var result []uint32
	for state != 0 {
		result = append(result, f.contextWords.get(f.data, int(state)))
		state = f.parents[state]
	}
	return result
}

func (f *CompactFST) transition(context []uint32, label uint32) uint32 {
	state := uint32(0)
	visit := func(word uint32) bool {
		low := int(f.childStarts[state])
		high := int(f.childStarts[state+1])
		child, ok := f.contextWords.find(f.data, word, low, high)
		if !ok {
			return false
		}
		state = uint32(child)
		return true
	}
	if !visit(label) {
		return state
	}
	for index := len(context) - 1; index >= 0; index-- {
		if !visit(context[index]) {
			break
		}
	}
	return state
}

func (f *CompactFST) transitionFromState(state, label uint32) uint32 {
	var context [16]uint32
	depth := 0
	ancestor := state
	for ancestor != 0 {
		if depth == len(context) {
			return f.transition(f.context(state), label)
		}
		context[depth] = f.contextWords.get(f.data, int(ancestor))
		depth++
		ancestor = f.parents[ancestor]
	}
	return f.transition(context[:depth], label)
}

func (f *CompactFST) FinalWeight(state uint32) (float64, error) {
	if err := f.validateState(state); err != nil {
		return 0, err
	}
	return f.literalFinal(state), nil
}

func (f *CompactFST) literalFinal(state uint32) float64 {
	if !f.useFinalWeight {
		return 0
	}
	index := sort.Search(len(f.finalStates), func(index int) bool {
		return f.finalStates[index] >= state
	})
	if index == len(f.finalStates) || f.finalStates[index] != state {
		return math.Inf(1)
	}
	return f.weights[f.data[f.finalWeights.start+index]]
}

func (f *CompactFST) direct(state, label uint32) (uint32, float64, bool) {
	if label == 0 || label >= f.numLabels {
		return 0, 0, false
	}
	compact := f.internal[label]
	if compact == ^uint32(0) {
		if state != 0 {
			return 0, 0, false
		}
		index := sort.Search(len(f.missingLabels), func(index int) bool {
			return f.missingLabels[index] >= label
		})
		if index == len(f.missingLabels) || f.missingLabels[index] != label {
			return 0, 0, false
		}
		weight := f.weights[f.data[f.missingWeights.start+index]]
		return 0, weight, true
	}
	low := int(f.futureStarts[state])
	high := int(f.futureStarts[state+1])
	index, ok := f.futureWords.find(f.data, compact, low, high)
	if !ok {
		return 0, 0, false
	}
	target := f.transitionFromState(state, compact)
	return target, f.weights[f.data[f.futureWeights.start+index]], true
}

func (f *CompactFST) Arcs(state uint32) ([]Arc, error) {
	if err := f.validateState(state); err != nil {
		return nil, err
	}
	var result []Arc
	if state != 0 {
		result = append(result, Arc{
			Weight:    f.weights[f.data[f.backoffs.start+int(state)]],
			NextState: f.parents[state],
		})
	}
	context := f.context(state)
	low := int(f.futureStarts[state])
	high := int(f.futureStarts[state+1])
	missingIndex := 0
	if state != 0 {
		missingIndex = len(f.missingLabels)
	}
	missingEnd := len(f.missingLabels)
	if state != 0 {
		missingEnd = missingIndex
	}
	for index := low; index < high; index++ {
		compact := f.futureWords.get(f.data, index)
		label := f.external[compact]
		for missingIndex < missingEnd && f.missingLabels[missingIndex] < label {
			missing := f.missingLabels[missingIndex]
			result = append(result, Arc{
				ILabel:    missing,
				OLabel:    missing,
				Weight:    f.weights[f.data[f.missingWeights.start+missingIndex]],
				NextState: 0,
			})
			missingIndex++
		}
		result = append(result, Arc{
			ILabel:    label,
			OLabel:    label,
			Weight:    f.weights[f.data[f.futureWeights.start+index]],
			NextState: f.transition(context, compact),
		})
	}
	for missingIndex < missingEnd {
		missing := f.missingLabels[missingIndex]
		result = append(result, Arc{
			ILabel:    missing,
			OLabel:    missing,
			Weight:    f.weights[f.data[f.missingWeights.start+missingIndex]],
			NextState: 0,
		})
		missingIndex++
	}
	return result, nil
}

type BackoffLM struct {
	FST *CompactFST
}

func NewBackoffLM(fst *CompactFST) *BackoffLM {
	return &BackoffLM{FST: fst}
}

func (l *BackoffLM) Start() uint32 {
	return l.FST.Start()
}

func (l *BackoffLM) Advance(state uint32, label uint32) (uint32, float64, bool) {
	if state >= l.FST.NumStates() {
		return 0, 0, false
	}
	cost := 0.0
	for {
		if target, weight, ok := l.FST.direct(state, label); ok {
			cost += weight
			if math.IsNaN(cost) || math.IsInf(cost, 0) {
				return 0, 0, false
			}
			return target, cost, true
		}
		if state == 0 {
			return 0, 0, false
		}
		cost += l.FST.weights[l.FST.data[l.FST.backoffs.start+int(state)]]
		state = l.FST.parents[state]
	}
}

func (l *BackoffLM) Finish(state uint32) float64 {
	if state >= l.FST.NumStates() {
		return math.Inf(1)
	}
	cost := 0.0
	for {
		finalWeight := l.FST.literalFinal(state)
		if !math.IsInf(finalWeight, 0) && !math.IsNaN(finalWeight) || state == 0 {
			return cost + finalWeight
		}
		cost += l.FST.weights[l.FST.data[l.FST.backoffs.start+int(state)]]
		state = l.FST.parents[state]
	}
}
