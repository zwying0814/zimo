package tflite

import (
	"encoding/binary"
	"fmt"
	"math"
)

const Gates = 4

type DirectionWeights struct {
	InputKernels      []float32
	RecurrentKernels  []float32
	Diagonal          bool
	Biases            []float32
	InitialActivation []float32
	InitialCell       []float32
	Hidden            int
	Input             int
}

type LayerWeights struct {
	Forward       DirectionWeights
	Backward      DirectionWeights
	CellClip      float32
	CustomOptions []byte
}

type NetworkWeights struct {
	Layers     []LayerWeights
	FCWeights  []float32
	FCBias     []float32
	InputSize  int
	NumClasses int
}

func LoadWeights(data []byte) (*NetworkWeights, error) {
	fb := flatbuffer(data)
	identifier, err := fb.bytes(4, 4)
	if err != nil {
		return nil, err
	}
	if string(identifier) != "TFL3" {
		return nil, fmt.Errorf("tflite: byte 4: expected TFL3 identifier")
	}
	root, err := fb.indirect(0)
	if err != nil {
		return nil, err
	}
	model, err := fb.table(root)
	if err != nil {
		return nil, err
	}
	graphs, err := model.vector(8, 4)
	if err != nil {
		return nil, err
	}
	if graphs.len != 1 {
		return nil, fmt.Errorf("tflite: unsupported: expected exactly one subgraph, got %d", graphs.len)
	}
	graph, err := graphs.table(0)
	if err != nil {
		return nil, err
	}
	graphInputs, err := graph.vector(6, 4)
	if err != nil {
		return nil, err
	}
	graphOutputs, err := graph.vector(8, 4)
	if err != nil {
		return nil, err
	}
	if graphInputs.len != 1 || graphOutputs.len != 1 {
		return nil, fmt.Errorf("tflite: unsupported: expected one input and one output")
	}
	tensorVec, err := graph.vector(4, 4)
	if err != nil {
		return nil, err
	}
	bufferVec, err := model.vector(12, 4)
	if err != nil {
		return nil, err
	}
	tensors := tensors{tensors: tensorVec, buffers: bufferVec}
	current, err := graphInputs.i32(0)
	if err != nil {
		return nil, err
	}
	inputShape, err := tensors.shape(current)
	if err != nil {
		return nil, err
	}
	if !equalInts(inputShape, []int{1, 1, 10}) {
		return nil, fmt.Errorf("tflite: unsupported: expected handwriting input [1, 1, 10], got %v", inputShape)
	}
	inputTensor, err := tensors.tensor(current)
	if err != nil {
		return nil, err
	}
	inputKind, err := inputTensor.u8(6, 0)
	if err != nil {
		return nil, err
	}
	if inputKind != 0 {
		return nil, fmt.Errorf("tflite: unsupported: only float-input hybrid networks are supported")
	}
	codes, err := model.vector(6, 4)
	if err != nil {
		return nil, err
	}
	ops, err := graph.vector(10, 4)
	if err != nil {
		return nil, err
	}
	width := 10
	var layers []LayerWeights
	var fcWeights, fcBias []float32
	hasHead := false
	for k := 0; k < ops.len; k++ {
		op, err := ops.table(k)
		if err != nil {
			return nil, err
		}
		codeIndexRaw, err := op.u32(4, 0)
		if err != nil {
			return nil, err
		}
		code, err := codes.table(int(codeIndexRaw))
		if err != nil {
			return nil, err
		}
		builtinRaw, err := code.i32(10, 0)
		if err != nil {
			return nil, err
		}
		builtin := int(builtinRaw)
		if builtin < 127 {
			legacy, err := code.u8(4, 0)
			if err != nil {
				return nil, err
			}
			builtin = int(int8(legacy))
		}
		customBytes, err := code.string(6)
		if err != nil {
			return nil, err
		}
		custom := string(customBytes)
		inputs, err := op.vector(6, 4)
		if err != nil {
			return nil, err
		}
		outputs, err := op.vector(8, 4)
		if err != nil {
			return nil, err
		}
		if inputs.len == 0 || outputs.len != 1 {
			return nil, fmt.Errorf("tflite: byte %d: operator %d is not a connected single-output chain", op.pos, k)
		}
		firstInput, err := inputs.i32(0)
		if err != nil {
			return nil, err
		}
		if firstInput != current {
			return nil, fmt.Errorf("tflite: byte %d: operator %d is not connected to the previous output", op.pos, k)
		}
		switch {
		case custom == "bidirectional_sequence_indylstm":
			if inputs.len != 29 {
				return nil, fmt.Errorf("tflite: byte %d: expected 29 IndyLSTM inputs, got %d", op.pos, inputs.len)
			}
			raw, err := op.vector(14, 1)
			if err != nil {
				return nil, err
			}
			rawOptions, err := fb.bytes(raw.pos, raw.len)
			if err != nil {
				return nil, err
			}
			cellClip, err := customOptions(rawOptions, raw.pos)
			if err != nil {
				return nil, err
			}
			forward, err := tensors.direction(inputs, directionSlots{1, 9, 25}, width, true)
			if err != nil {
				return nil, err
			}
			backward, err := tensors.direction(inputs, directionSlots{13, 21, 27}, width, true)
			if err != nil {
				return nil, err
			}
			width, err = addSize(forward.Hidden, backward.Hidden, op.pos)
			if err != nil {
				return nil, err
			}
			layers = append(layers, LayerWeights{
				Forward:       forward,
				Backward:      backward,
				CellClip:      cellClip,
				CustomOptions: append([]byte(nil), rawOptions...),
			})
		case builtin == 52:
			if inputs.len != 48 {
				return nil, fmt.Errorf("tflite: byte %d: expected 48 builtin bidirectional LSTM inputs, got %d", op.pos, inputs.len)
			}
			for _, slots := range [][]int{
				{9, 10, 11, 16, 17, 26, 27, 28, 33, 34},
				{39, 40, 41, 42, 43, 44, 45, 46, 47},
			} {
				for _, slot := range slots {
					value, err := inputs.i32(slot)
					if err != nil {
						return nil, err
					}
					if value != -1 {
						return nil, fmt.Errorf("tflite: operator %d: unsupported LSTM auxiliary input", k)
					}
				}
			}
			for _, slot := range []int{1, 5, 12, 18, 22, 29} {
				value, err := inputs.i32(slot)
				if err != nil {
					return nil, err
				}
				if value < 0 {
					return nil, fmt.Errorf("tflite: operator %d: CIFG LSTM inputs are unsupported", k)
				}
			}
			options, err := builtinOptions(op, 69)
			if err != nil {
				return nil, err
			}
			cellClip, err := options.f32(6, 0)
			if err != nil {
				return nil, err
			}
			usePeephole, err := options.u8(4, 0)
			if err != nil {
				return nil, err
			}
			cifg, err := options.u8(10, 0)
			if err != nil {
				return nil, err
			}
			projection, err := options.f32(8, 0)
			if err != nil {
				return nil, err
			}
			auxiliary, err := options.u8(14, 0)
			if err != nil {
				return nil, err
			}
			if usePeephole != 4 || cifg == 0 || projection != 0 || auxiliary != 0 ||
				!finite(cellClip) || cellClip < 0 {
				return nil, fmt.Errorf("tflite: operator %d: unsupported builtin bidirectional LSTM options", k)
			}
			if _, err := options.u8(12, 1); err != nil {
				return nil, err
			}
			forward, err := tensors.direction(inputs, directionSlots{1, 12, 35}, width, false)
			if err != nil {
				return nil, err
			}
			backward, err := tensors.direction(inputs, directionSlots{18, 29, 37}, width, false)
			if err != nil {
				return nil, err
			}
			width, err = addSize(forward.Hidden, backward.Hidden, op.pos)
			if err != nil {
				return nil, err
			}
			layers = append(layers, LayerWeights{
				Forward:  forward,
				Backward: backward,
				CellClip: cellClip,
			})
		case builtin == 9:
			if len(layers) == 0 || k != ops.len-1 || inputs.len != 3 {
				return nil, fmt.Errorf("tflite: unsupported: expected one final fully connected layer")
			}
			options, err := builtinOptions(op, 8)
			if err != nil {
				return nil, err
			}
			for _, slot := range []int{4, 6, 10} {
				flag, err := options.u8(slot, 0)
				if err != nil {
					return nil, err
				}
				if flag != 0 {
					return nil, fmt.Errorf("tflite: unsupported: expected a plain linear fully connected layer")
				}
			}
			biasIndex, err := inputs.i32(2)
			if err != nil {
				return nil, err
			}
			biasShape, err := tensors.shape(biasIndex)
			if err != nil {
				return nil, err
			}
			if len(biasShape) != 1 || biasShape[0] <= 0 {
				return nil, fmt.Errorf("tflite: byte %d: expected nonempty fully connected bias vector", op.pos)
			}
			numClasses := biasShape[0]
			fcBias, err = tensors.read(biasIndex, biasShape, false)
			if err != nil {
				return nil, err
			}
			weightsIndex, err := inputs.i32(1)
			if err != nil {
				return nil, err
			}
			fcWeights, err = tensors.read(weightsIndex, []int{numClasses, width}, false)
			if err != nil {
				return nil, err
			}
			hasHead = true
			width = numClasses
		default:
			return nil, fmt.Errorf("tflite: unsupported: operator %d custom=%q builtin=%d", k, custom, builtin)
		}
		outputIndex, err := outputs.i32(0)
		if err != nil {
			return nil, err
		}
		current = outputIndex
		shape, err := tensors.shape(current)
		if err != nil {
			return nil, err
		}
		if len(shape) != 0 && shape[len(shape)-1] != width {
			return nil, fmt.Errorf("tflite: byte %d: operator %d output width does not match weights", op.pos, k)
		}
		outputTensor, err := tensors.tensor(current)
		if err != nil {
			return nil, err
		}
		outputKind, err := outputTensor.u8(6, 0)
		if err != nil {
			return nil, err
		}
		if outputKind != 0 {
			return nil, fmt.Errorf("tflite: operator %d: expected float output", k)
		}
	}
	graphOutput, err := graphOutputs.i32(0)
	if err != nil {
		return nil, err
	}
	if current != graphOutput {
		return nil, fmt.Errorf("tflite: byte %d: graph output is not the final operator output", graph.pos)
	}
	if !hasHead {
		return nil, fmt.Errorf("tflite: unsupported: network does not end in fully connected handwriting logits")
	}
	return &NetworkWeights{
		Layers:     layers,
		FCWeights:  fcWeights,
		FCBias:     fcBias,
		InputSize:  10,
		NumClasses: len(fcBias),
	}, nil
}

func customOptions(data []byte, offset int) (float32, error) {
	if len(data) != 8 || data[4] != 4 || data[5] != 1 || data[6] != 1 {
		return 0, fmt.Errorf("tflite: byte %d: unsupported IndyLSTM custom options", offset)
	}
	clip := math.Float32frombits(binary.LittleEndian.Uint32(data[:4]))
	if !finite(clip) || clip < 0 {
		return 0, fmt.Errorf("tflite: byte %d: invalid cell clipping threshold %v", offset, clip)
	}
	return clip, nil
}

func dequantize(data []byte, tensorType uint8, scale float32, zeroPoint int64, offset int) ([]float32, error) {
	if !finite(scale) || scale <= 0 {
		return nil, fmt.Errorf("tflite: byte %d: invalid quantization scale %v", offset, scale)
	}
	out := make([]float32, len(data))
	for i, b := range data {
		var value float32
		if tensorType == 9 || zeroPoint == 0 {
			value = float32(int8(b))
		} else {
			value = float32(b)
		}
		out[i] = (value - float32(zeroPoint)) * scale
	}
	return out, nil
}

func builtinOptions(op table, expected uint8) (table, error) {
	actual, err := op.u8(10, 0)
	if err != nil {
		return table{}, err
	}
	if actual != expected {
		return table{}, fmt.Errorf("tflite: byte %d: unsupported builtin options (got %d, expected %d)",
			op.pos, actual, expected)
	}
	field, ok, err := op.field(12, 4)
	if err != nil {
		return table{}, err
	}
	if !ok {
		return table{}, fmt.Errorf("tflite: byte %d: missing builtin options table", op.pos)
	}
	target, err := op.fb.indirect(field)
	if err != nil {
		return table{}, err
	}
	return op.fb.table(target)
}

type tensors struct {
	tensors vector
	buffers vector
}

func (ts tensors) tensor(index int32) (table, error) {
	if index < 0 {
		return table{}, fmt.Errorf("tflite: byte %d: invalid tensor index %d", ts.tensors.pos, index)
	}
	return ts.tensors.table(int(index))
}

func (ts tensors) shape(index int32) ([]int, error) {
	tensor, err := ts.tensor(index)
	if err != nil {
		return nil, err
	}
	shape, err := tensor.vector(4, 4)
	if err != nil {
		return nil, err
	}
	out := make([]int, shape.len)
	for i := 0; i < shape.len; i++ {
		dim, err := shape.i32(i)
		if err != nil {
			return nil, err
		}
		if dim < 0 {
			return nil, fmt.Errorf("tflite: byte %d: negative tensor %d dimension %d",
				shape.pos+i*4, index, dim)
		}
		out[i] = int(dim)
	}
	return out, nil
}

func product(values []int) (int, error) {
	result := 1
	for _, value := range values {
		if value < 0 {
			return 0, fmt.Errorf("tflite: negative tensor dimension")
		}
		if value != 0 && result > maxInt/value {
			return 0, fmt.Errorf("tflite: tensor shape overflow")
		}
		result *= value
	}
	return result, nil
}

func (ts tensors) read(index int32, expected []int, state bool) ([]float32, error) {
	tensor, err := ts.tensor(index)
	if err != nil {
		return nil, err
	}
	shape, err := ts.shape(index)
	if err != nil {
		return nil, err
	}
	if !equalInts(shape, expected) {
		return nil, fmt.Errorf("tflite: byte %d: tensor %d shape %v does not match %v",
			tensor.pos, index, shape, expected)
	}
	count, err := product(expected)
	if err != nil {
		return nil, err
	}
	kind, err := tensor.u8(6, 0)
	if err != nil {
		return nil, err
	}
	if kind != 0 && kind != 3 && kind != 9 {
		return nil, fmt.Errorf("tflite: unsupported: tensor %d weight type %d", index, kind)
	}
	bufferIndex, err := tensor.u32(8, 0)
	if err != nil {
		return nil, err
	}
	bufferTable, err := ts.buffers.table(int(bufferIndex))
	if err != nil {
		return nil, err
	}
	buffer, err := bufferTable.vector(4, 1)
	if err != nil {
		return nil, err
	}
	if buffer.len == 0 && state && kind == 0 {
		return make([]float32, count), nil
	}
	elementSize := 1
	if kind == 0 {
		elementSize = 4
	}
	if buffer.len == 0 || count > maxInt/elementSize || count*elementSize != buffer.len {
		return nil, fmt.Errorf("tflite: byte %d: tensor %d buffer size does not match %v",
			buffer.pos, index, expected)
	}
	data, err := tensor.fb.bytes(buffer.pos, buffer.len)
	if err != nil {
		return nil, err
	}
	var values []float32
	if kind == 0 {
		values = make([]float32, count)
		for i := 0; i < count; i++ {
			values[i] = math.Float32frombits(binary.LittleEndian.Uint32(data[i*4 : i*4+4]))
		}
	} else {
		field, ok, err := tensor.field(12, 4)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, fmt.Errorf("tflite: byte %d: tensor %d has no quantization", tensor.pos, index)
		}
		target, err := tensor.fb.indirect(field)
		if err != nil {
			return nil, err
		}
		quant, err := tensor.fb.table(target)
		if err != nil {
			return nil, err
		}
		scales, err := quant.vector(8, 4)
		if err != nil {
			return nil, err
		}
		zeroPoints, err := quant.vector(10, 8)
		if err != nil {
			return nil, err
		}
		if scales.len != 1 || zeroPoints.len != 1 {
			return nil, fmt.Errorf("tflite: byte %d: tensor %d expected per-tensor quantization",
				quant.pos, index)
		}
		scaleBits, err := tensor.fb.u32(scales.pos)
		if err != nil {
			return nil, err
		}
		zeroBytes, err := tensor.fb.bytes(zeroPoints.pos, 8)
		if err != nil {
			return nil, err
		}
		zeroPoint := int64(binary.LittleEndian.Uint64(zeroBytes))
		values, err = dequantize(data, kind, math.Float32frombits(scaleBits), zeroPoint, scales.pos)
		if err != nil {
			return nil, err
		}
	}
	for _, value := range values {
		if !finite(value) {
			return nil, fmt.Errorf("tflite: byte %d: tensor %d has nonfinite weights", buffer.pos, index)
		}
	}
	return values, nil
}

type directionSlots struct {
	start      int
	biasStart  int
	stateStart int
}

func (ts tensors) direction(inputs vector, slots directionSlots, width int, diagonal bool) (DirectionWeights, error) {
	biasIndex, err := inputs.i32(slots.biasStart)
	if err != nil {
		return DirectionWeights{}, err
	}
	biasShape, err := ts.shape(biasIndex)
	if err != nil {
		return DirectionWeights{}, err
	}
	if len(biasShape) != 1 || biasShape[0] <= 0 {
		return DirectionWeights{}, fmt.Errorf("tflite: byte %d: expected nonempty gate bias vector", inputs.pos)
	}
	hidden := biasShape[0]
	recShape := []int{hidden, hidden}
	if diagonal {
		recShape = []int{hidden}
	}
	readInput := func(slot int, shape []int, state bool) ([]float32, error) {
		index, err := inputs.i32(slot)
		if err != nil {
			return nil, err
		}
		return ts.read(index, shape, state)
	}
	weights := DirectionWeights{Diagonal: diagonal, Hidden: hidden, Input: width}
	for gate := 0; gate < Gates; gate++ {
		values, err := readInput(slots.start+gate, []int{hidden, width}, false)
		if err != nil {
			return DirectionWeights{}, err
		}
		weights.InputKernels = append(weights.InputKernels, values...)
		values, err = readInput(slots.start+4+gate, recShape, false)
		if err != nil {
			return DirectionWeights{}, err
		}
		weights.RecurrentKernels = append(weights.RecurrentKernels, values...)
		values, err = readInput(slots.biasStart+gate, []int{hidden}, false)
		if err != nil {
			return DirectionWeights{}, err
		}
		weights.Biases = append(weights.Biases, values...)
	}
	weights.InitialActivation, err = readInput(slots.stateStart, []int{1, hidden}, true)
	if err != nil {
		return DirectionWeights{}, err
	}
	weights.InitialCell, err = readInput(slots.stateStart+1, []int{1, hidden}, true)
	if err != nil {
		return DirectionWeights{}, err
	}
	return weights, nil
}

type flatbuffer []byte

const maxInt = int(^uint(0) >> 1)

func (fb flatbuffer) bytes(pos, length int) ([]byte, error) {
	if pos < 0 || length < 0 || pos > len(fb) || length > len(fb)-pos {
		return nil, fmt.Errorf("tflite: byte %d: need %d bytes, file length %d", pos, length, len(fb))
	}
	return fb[pos : pos+length], nil
}

func (fb flatbuffer) u16(pos int) (uint16, error) {
	data, err := fb.bytes(pos, 2)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint16(data), nil
}

func (fb flatbuffer) u32(pos int) (uint32, error) {
	data, err := fb.bytes(pos, 4)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint32(data), nil
}

func (fb flatbuffer) indirect(pos int) (int, error) {
	distance, err := fb.u32(pos)
	if err != nil {
		return 0, err
	}
	if distance < 4 {
		return 0, fmt.Errorf("tflite: byte %d: invalid relative offset %d", pos, distance)
	}
	target := uint64(pos) + uint64(distance)
	if target > uint64(maxInt) {
		return 0, fmt.Errorf("tflite: byte %d: relative offset overflow", pos)
	}
	if _, err := fb.bytes(int(target), 4); err != nil {
		return 0, err
	}
	return int(target), nil
}

func (fb flatbuffer) table(pos int) (table, error) {
	raw, err := fb.u32(pos)
	if err != nil {
		return table{}, err
	}
	distance := int32(raw)
	vtable64 := int64(pos) - int64(distance)
	if vtable64 < 0 || vtable64 > int64(maxInt) {
		return table{}, fmt.Errorf("tflite: byte %d: invalid vtable offset %d", pos, distance)
	}
	vtable := int(vtable64)
	vsize16, err := fb.u16(vtable)
	if err != nil {
		return table{}, err
	}
	if _, err := fb.bytes(vtable, 4); err != nil {
		return table{}, err
	}
	size16, err := fb.u16(vtable + 2)
	if err != nil {
		return table{}, err
	}
	vsize, size := int(vsize16), int(size16)
	if vsize < 4 || vsize%2 != 0 || size < 4 {
		return table{}, fmt.Errorf("tflite: byte %d: invalid vtable/table size %d/%d", vtable, vsize, size)
	}
	if _, err := fb.bytes(vtable, vsize); err != nil {
		return table{}, err
	}
	if _, err := fb.bytes(pos, size); err != nil {
		return table{}, err
	}
	return table{fb: fb, pos: pos, vtable: vtable, vsize: vsize, size: size}, nil
}

type table struct {
	fb     flatbuffer
	pos    int
	vtable int
	vsize  int
	size   int
}

func (t table) field(slot, width int) (int, bool, error) {
	if slot >= t.vsize {
		return 0, false, nil
	}
	offset16, err := t.fb.u16(t.vtable + slot)
	if err != nil {
		return 0, false, err
	}
	offset := int(offset16)
	if offset == 0 {
		return 0, false, nil
	}
	if offset < 4 || offset > t.size-width || width < 0 {
		return 0, false, fmt.Errorf("tflite: byte %d: field points outside table at byte %d", t.vtable+slot, t.pos)
	}
	return t.pos + offset, true, nil
}

func (t table) u8(slot int, defaultValue uint8) (uint8, error) {
	pos, ok, err := t.field(slot, 1)
	if err != nil || !ok {
		return defaultValue, err
	}
	data, err := t.fb.bytes(pos, 1)
	if err != nil {
		return 0, err
	}
	return data[0], nil
}

func (t table) u32(slot int, defaultValue uint32) (uint32, error) {
	pos, ok, err := t.field(slot, 4)
	if err != nil || !ok {
		return defaultValue, err
	}
	return t.fb.u32(pos)
}

func (t table) i32(slot int, defaultValue int32) (int32, error) {
	value, err := t.u32(slot, uint32(defaultValue))
	return int32(value), err
}

func (t table) f32(slot int, defaultValue float32) (float32, error) {
	value, err := t.u32(slot, math.Float32bits(defaultValue))
	return math.Float32frombits(value), err
}

func (t table) vector(slot, width int) (vector, error) {
	field, ok, err := t.field(slot, 4)
	if err != nil {
		return vector{}, err
	}
	if !ok {
		return vector{fb: t.fb, pos: t.pos, width: width}, nil
	}
	start, err := t.fb.indirect(field)
	if err != nil {
		return vector{}, err
	}
	lengthRaw, err := t.fb.u32(start)
	if err != nil {
		return vector{}, err
	}
	length := uint64(lengthRaw)
	if width != 0 && length > uint64(maxInt/width) {
		return vector{}, fmt.Errorf("tflite: byte %d: vector size overflow", start)
	}
	extent := int(length) * width
	pos := start + 4
	if _, err := t.fb.bytes(pos, extent); err != nil {
		return vector{}, err
	}
	return vector{fb: t.fb, pos: pos, len: int(length), width: width}, nil
}

func (t table) string(slot int) ([]byte, error) {
	value, err := t.vector(slot, 1)
	if err != nil {
		return nil, err
	}
	field, ok, err := t.field(slot, 4)
	if err != nil {
		return nil, err
	}
	if ok {
		terminator, err := t.fb.bytes(value.pos+value.len, 1)
		if err != nil {
			return nil, err
		}
		if terminator[0] != 0 {
			return nil, fmt.Errorf("tflite: byte %d: string lacks terminator", value.pos)
		}
	}
	_ = field
	return t.fb.bytes(value.pos, value.len)
}

type vector struct {
	fb    flatbuffer
	pos   int
	len   int
	width int
}

func (v vector) element(index int) (int, error) {
	if index < 0 || index >= v.len {
		return 0, fmt.Errorf("tflite: byte %d: vector index %d exceeds length %d", v.pos, index, v.len)
	}
	return v.pos + index*v.width, nil
}

func (v vector) i32(index int) (int32, error) {
	pos, err := v.element(index)
	if err != nil {
		return 0, err
	}
	value, err := v.fb.u32(pos)
	return int32(value), err
}

func (v vector) table(index int) (table, error) {
	pos, err := v.element(index)
	if err != nil {
		return table{}, err
	}
	target, err := v.fb.indirect(pos)
	if err != nil {
		return table{}, err
	}
	return v.fb.table(target)
}

func addSize(a, b, pos int) (int, error) {
	if a < 0 || b < 0 || a > maxInt-b {
		return 0, fmt.Errorf("tflite: byte %d: output width overflow", pos)
	}
	return a + b, nil
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func finite(value float32) bool {
	return !math.IsNaN(float64(value)) && !math.IsInf(float64(value), 0)
}
