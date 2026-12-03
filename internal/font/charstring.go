package font

import (
	"fmt"
	"math"
	"slices"
)

type charstringState struct {
	font           *cffFont
	private        *cffPrivate
	weights        []float64
	stack          []float64
	transient      [32]float64
	position       Vector
	outline        Outline
	stems          int
	widthSeen      bool
	open           bool
	finished       bool
	variationIndex int
	operations     int
	seac           []float64
}

var standardEncodingSID = [256]uint16{
	161: 96, 162: 97, 163: 98, 164: 99, 165: 100, 166: 101, 167: 102, 168: 103, 169: 104, 170: 105, 171: 106, 172: 107, 173: 108, 174: 109, 175: 110,
	177: 111, 178: 112, 179: 113, 180: 114, 182: 115, 183: 116, 184: 117, 185: 118, 186: 119, 187: 120, 188: 121, 189: 122, 191: 123,
	193: 124, 194: 125, 195: 126, 196: 127, 197: 128, 198: 129, 199: 130, 200: 131, 202: 132, 203: 133, 205: 134, 206: 135, 207: 136, 208: 137,
	225: 138, 227: 139, 232: 140, 233: 141, 234: 142, 235: 143, 241: 144, 245: 145, 248: 146, 249: 147, 250: 148, 251: 149,
}

func (cff *cffFont) outline(glyph uint16, weights []float64, depth int) (*Outline, error) {
	if int(glyph) >= len(cff.charstrings) || depth > 16 {
		return nil, fmt.Errorf("%w: CFF glyph index or seac recursion", ErrInvalid)
	}

	private := &cff.private[cff.selection[glyph]]
	state := charstringState{
		font:           cff,
		private:        private,
		weights:        weights,
		stack:          make([]float64, 0, 48),
		variationIndex: private.variationIndex,
		widthSeen:      cff.version == 2,
	}

	err := state.run(cff.charstrings[glyph], 0)
	if err != nil {
		return nil, fmt.Errorf("glyph %d: %w", glyph, err)
	}

	if cff.version == 1 && !state.finished {
		return nil, fmt.Errorf("%w: CFF missing endchar", ErrInvalid)
	}

	state.close()

	for index := range state.outline.Segments {
		segment := &state.outline.Segments[index]
		count := 1

		switch segment.Op {
		case CurveTo:
			count = 3
		case ClosePath:
			count = 0
		}

		for pointIndex := range count {
			point := segment.Points[pointIndex]
			matrix := private.matrix
			segment.Points[pointIndex] = Vector{X: matrix[0]*point.X + matrix[2]*point.Y + matrix[4], Y: matrix[1]*point.X + matrix[3]*point.Y + matrix[5]}
		}
	}

	if len(state.seac) != 0 {
		for component := range 2 {
			code := state.seac[2+component]
			if code < 0 || code > 255 || code != math.Trunc(code) {
				return nil, fmt.Errorf("%w: seac character code", ErrInvalid)
			}

			sid := standardEncodingSID[int(code)]

			if code >= 32 && code <= 126 {
				sid = uint16(code) - 31
			}

			found := false

			for glyphIndex, glyphSID := range cff.charset {
				if glyphSID != sid {
					continue
				}

				outline, outlineErr := cff.outline(uint16(glyphIndex), weights, depth+1)
				if outlineErr != nil {
					return nil, outlineErr
				}

				if component == 1 {
					matrix := private.matrix
					delta := Vector{X: matrix[0]*state.seac[0] + matrix[2]*state.seac[1], Y: matrix[1]*state.seac[0] + matrix[3]*state.seac[1]}
					translateOutline(outline, delta)
				}

				state.outline.Segments = append(state.outline.Segments, outline.Segments...)
				found = true

				break
			}

			if !found {
				return nil, fmt.Errorf("%w: seac glyph missing from charset", ErrInvalid)
			}
		}
	}

	return &state.outline, nil
}

func (state *charstringState) close() {
	if state.open {
		state.outline.Segments = append(state.outline.Segments, Segment{Op: ClosePath})
		state.open = false
	}
}

func (state *charstringState) move(horizontal, vertical float64) {
	state.close()

	state.position.X += horizontal
	state.position.Y += vertical
	state.outline.Segments = append(state.outline.Segments, Segment{Op: MoveTo, Points: [3]Vector{state.position}})
	state.open = true
}

func (state *charstringState) line(horizontal, vertical float64) {
	state.position.X += horizontal
	state.position.Y += vertical

	state.outline.Segments = append(state.outline.Segments, Segment{Op: LineTo, Points: [3]Vector{state.position}})
}

func (state *charstringState) curve(firstX, firstY, secondX, secondY, thirdX, thirdY float64) {
	first := addVector(state.position, Vector{X: firstX, Y: firstY})
	second := addVector(first, Vector{X: secondX, Y: secondY})
	third := addVector(second, Vector{X: thirdX, Y: thirdY})

	state.outline.Segments = append(state.outline.Segments, Segment{Op: CurveTo, Points: [3]Vector{first, second, third}})
	state.position = third
}

func (state *charstringState) run(program []byte, depth int) error {
	if depth > 10 {
		return fmt.Errorf("%w: CFF subroutine recursion", ErrInvalid)
	}

	for offset := 0; offset < len(program) && !state.finished; {
		state.operations++
		if state.operations > 1000000 || len(state.outline.Segments) > 65535 {
			return ErrLimit
		}

		operator := int(program[offset])
		if operator >= 32 || operator == 28 {
			number, next, err := cffNumber(program, offset, false)
			if err != nil {
				return err
			}

			if len(state.stack) >= 513 {
				return fmt.Errorf("%w: CFF operand stack overflow", ErrInvalid)
			}

			state.stack = append(state.stack, number)
			offset = next

			continue
		}

		offset++

		if operator == 12 {
			if offset >= len(program) {
				return fmt.Errorf("%w: CFF escaped operator", ErrInvalid)
			}

			operator = 1200 + int(program[offset])
			offset++
		}

		stack := state.stack
		count := len(stack)

		switch operator {
		case 1, 3, 18, 23, 19, 20:
			if !state.widthSeen {
				if count%2 == 1 {
					count--
				}

				state.widthSeen = true
			}

			if count%2 != 0 {
				return fmt.Errorf("%w: CFF stem operands", ErrInvalid)
			}

			state.stems += count / 2
			if state.stems > 96 {
				return fmt.Errorf("%w: CFF stem limit", ErrInvalid)
			}

			if operator == 19 || operator == 20 {
				maskSize := (state.stems + 7) / 8
				if maskSize > len(program)-offset {
					return fmt.Errorf("%w: CFF hint mask", ErrInvalid)
				}

				offset += maskSize
			}
		case 4, 21, 22:
			expected := 1

			if operator == 21 {
				expected = 2
			}

			if !state.widthSeen {
				if count == expected+1 {
					stack = stack[1:]
					count--
				}

				state.widthSeen = true
			}

			if count != expected {
				return fmt.Errorf("%w: CFF moveto operands", ErrInvalid)
			}

			switch operator {
			case 4:
				state.move(0, stack[0])
			case 22:
				state.move(stack[0], 0)
			default:
				state.move(stack[0], stack[1])
			}
		case 5, 6, 7:
			if !state.open || count == 0 || (operator == 5 && count%2 != 0) {
				return fmt.Errorf("%w: CFF lineto operands", ErrInvalid)
			}

			if operator == 5 {
				for index := 0; index < count; index += 2 {
					state.line(stack[index], stack[index+1])
				}
			} else {
				horizontal := operator == 6

				for _, delta := range stack {
					if horizontal {
						state.line(delta, 0)
					} else {
						state.line(0, delta)
					}

					horizontal = !horizontal
				}
			}
		case 8, 24, 25:
			if !state.open {
				return fmt.Errorf("%w: CFF curve without contour", ErrInvalid)
			}

			index := 0

			if operator == 25 {
				if count < 8 || (count-6)%2 != 0 {
					return fmt.Errorf("%w: CFF rlinecurve operands", ErrInvalid)
				}

				for index < count-6 {
					state.line(stack[index], stack[index+1])
					index += 2
				}
			} else if (operator == 8 && (count == 0 || count%6 != 0)) || (operator == 24 && (count < 8 || (count-2)%6 != 0)) {
				return fmt.Errorf("%w: CFF curveto operands", ErrInvalid)
			}

			for index+6 <= count {
				state.curve(stack[index], stack[index+1], stack[index+2], stack[index+3], stack[index+4], stack[index+5])
				index += 6
			}

			if operator == 24 {
				state.line(stack[index], stack[index+1])
			}
		case 26, 27, 30, 31:
			if !state.open || count < 4 || (count%4 != 0 && count%4 != 1) {
				return fmt.Errorf("%w: CFF specialized curve operands", ErrInvalid)
			}

			index := 0
			horizontal := operator == 27 || operator == 31
			initial := 0.0

			if (operator == 26 || operator == 27) && count%4 == 1 {
				initial = stack[0]
				index++
			}

			for index+4 <= count {
				firstX := initial
				firstY := stack[index]
				lastX := 0.0
				lastY := stack[index+3]

				if horizontal {
					firstX = stack[index]
					firstY = initial
					lastX = stack[index+3]
					lastY = 0
				}

				if operator == 30 || operator == 31 {
					lastX, lastY = lastY, lastX

					if index+5 == count {
						if horizontal {
							lastX = stack[index+4]
						} else {
							lastY = stack[index+4]
						}
					}
				}

				state.curve(firstX, firstY, stack[index+1], stack[index+2], lastX, lastY)
				initial = 0
				index += 4

				if operator == 30 || operator == 31 {
					horizontal = !horizontal
				}
			}
		case 10, 29:
			if count < 1 {
				return fmt.Errorf("%w: CFF subroutine operand", ErrInvalid)
			}

			subroutines := state.private.subroutines

			if operator == 29 {
				subroutines = state.font.global
			}

			bias := 107

			if len(subroutines) >= 33900 {
				bias = 32768
			} else if len(subroutines) >= 1240 {
				bias = 1131
			}

			subroutine := int(stack[count-1]) + bias
			if stack[count-1] != math.Trunc(stack[count-1]) || subroutine < 0 || subroutine >= len(subroutines) {
				return fmt.Errorf("%w: CFF subroutine index", ErrInvalid)
			}

			state.stack = state.stack[:count-1]

			err := state.run(subroutines[subroutine], depth+1)
			if err != nil {
				return err
			}

			continue
		case 11:
			if depth == 0 || state.font.version == 2 {
				return fmt.Errorf("%w: CFF return outside subroutine", ErrInvalid)
			}

			return nil
		case 14:
			if state.font.version != 1 {
				return fmt.Errorf("%w: CFF2 endchar", ErrInvalid)
			}

			if !state.widthSeen && (count == 1 || count == 5) {
				stack = stack[1:]
				count--
			}

			if count != 0 && count != 4 {
				return fmt.Errorf("%w: CFF endchar operands", ErrInvalid)
			}

			state.seac = append([]float64(nil), stack...)
			state.finished = true
		case 15:
			if state.font.version != 2 || count != 1 || state.font.store == nil || stack[0] != math.Trunc(stack[0]) || stack[0] < 0 || stack[0] >= float64(len(state.font.store.data)) {
				return fmt.Errorf("%w: CFF2 vsindex", ErrInvalid)
			}

			state.variationIndex = int(stack[0])
		case 16:
			err := state.blend()
			if err != nil {
				return err
			}

			continue
		case 1234, 1235, 1236, 1237:
			err := state.flex(operator)
			if err != nil {
				return err
			}
		default:
			err := state.arithmetic(operator)
			if err != nil {
				return err
			}

			continue
		}

		state.stack = state.stack[:0]
	}

	return nil
}

func (state *charstringState) blend() error {
	store := state.font.store
	count := len(state.stack)

	if state.font.version != 2 || count == 0 || store == nil || state.variationIndex < 0 || state.variationIndex >= len(store.data) {
		return fmt.Errorf("%w: CFF2 blend", ErrInvalid)
	}

	indices := store.data[state.variationIndex].indices
	blends := int(state.stack[count-1])

	if blends < 1 || float64(blends) != state.stack[count-1] || blends > (count-1)/(len(indices)+1) {
		return fmt.Errorf("%w: CFF2 blend operands", ErrInvalid)
	}

	start := count - 1 - blends*(len(indices)+1)

	for index := range blends {
		value := state.stack[start+index]

		for region, regionIndex := range indices {
			if int(regionIndex) >= len(state.weights) {
				return fmt.Errorf("%w: CFF2 region weights", ErrInvalid)
			}

			value += state.stack[start+blends+index*len(indices)+region] * state.weights[regionIndex]
		}

		state.stack[start+index] = value
	}

	state.stack = state.stack[:start+blends]

	return nil
}

func (state *charstringState) flex(operator int) error {
	stack := state.stack
	count := len(stack)

	if !state.open {
		return fmt.Errorf("%w: CFF flex without contour", ErrInvalid)
	}

	switch operator {
	case 1234:
		if count != 7 {
			return fmt.Errorf("%w: CFF hflex operands", ErrInvalid)
		}

		state.curve(stack[0], 0, stack[1], stack[2], stack[3], 0)
		state.curve(stack[4], 0, stack[5], -stack[2], stack[6], 0)
	case 1235:
		if count != 13 {
			return fmt.Errorf("%w: CFF flex operands", ErrInvalid)
		}

		state.curve(stack[0], stack[1], stack[2], stack[3], stack[4], stack[5])
		state.curve(stack[6], stack[7], stack[8], stack[9], stack[10], stack[11])
	case 1236:
		if count != 9 {
			return fmt.Errorf("%w: CFF hflex1 operands", ErrInvalid)
		}

		state.curve(stack[0], stack[1], stack[2], stack[3], stack[4], 0)
		state.curve(stack[5], 0, stack[6], stack[7], stack[8], -stack[1]-stack[3]-stack[7])
	case 1237:
		if count != 11 {
			return fmt.Errorf("%w: CFF flex1 operands", ErrInvalid)
		}

		sumX := stack[0] + stack[2] + stack[4] + stack[6] + stack[8]
		sumY := stack[1] + stack[3] + stack[5] + stack[7] + stack[9]
		lastX := -sumX
		lastY := stack[10]

		if math.Abs(sumX) > math.Abs(sumY) {
			lastX = stack[10]
			lastY = -sumY
		}

		state.curve(stack[0], stack[1], stack[2], stack[3], stack[4], stack[5])
		state.curve(stack[6], stack[7], stack[8], stack[9], lastX, lastY)
	}

	return nil
}

func (state *charstringState) arithmetic(operator int) error {
	if state.font.version == 2 {
		return fmt.Errorf("%w: CFF2 operator %d", ErrUnsupported, operator)
	}

	stack := state.stack
	count := len(stack)
	required := 2

	switch operator {
	case 1205, 1209, 1214, 1218, 1221, 1226, 1227:
		required = 1
	case 1222:
		required = 4
	case 1200:
		return nil
	case 1223:
		return fmt.Errorf("%w: nondeterministic CFF random operator", ErrUnsupported)
	}

	if count < required {
		return fmt.Errorf("%w: CFF arithmetic stack underflow", ErrInvalid)
	}

	last := stack[count-1]
	value := 0.0
	consume := required

	switch operator {
	case 1203:
		if stack[count-2] != 0 && last != 0 {
			value = 1
		}
	case 1204:
		if stack[count-2] != 0 || last != 0 {
			value = 1
		}
	case 1205:
		if last == 0 {
			value = 1
		}
	case 1209:
		value = math.Abs(last)
	case 1210:
		value = stack[count-2] + last
	case 1211:
		value = stack[count-2] - last
	case 1212:
		value = stack[count-2] / last
	case 1214:
		value = -last
	case 1215:
		if stack[count-2] == last {
			value = 1
		}
	case 1218:
		state.stack = stack[:count-1]

		return nil
	case 1220, 1221:
		if last != math.Trunc(last) || last < 0 || last >= 32 {
			return fmt.Errorf("%w: CFF transient index", ErrInvalid)
		}

		if operator == 1220 {
			state.transient[int(last)] = stack[count-2]
			state.stack = stack[:count-2]

			return nil
		}

		value = state.transient[int(last)]
	case 1222:
		value = stack[count-4]

		if stack[count-2] > last {
			value = stack[count-3]
		}
	case 1224:
		value = stack[count-2] * last
	case 1226:
		value = math.Sqrt(last)
	case 1227:
		value = last
		consume = 0
	case 1228:
		stack[count-1], stack[count-2] = stack[count-2], stack[count-1]

		return nil
	case 1229:
		index := max(0, int(last))
		if last != math.Trunc(last) || index >= count-1 {
			return fmt.Errorf("%w: CFF index operand", ErrInvalid)
		}

		value = stack[count-2-index]
		consume = 1
	case 1230:
		length := int(stack[count-2])
		rotation := int(last)

		if length < 0 || length > count-2 || float64(length) != stack[count-2] || float64(rotation) != last {
			return fmt.Errorf("%w: CFF roll operands", ErrInvalid)
		}

		state.stack = stack[:count-2]

		if length > 0 {
			rotation = (rotation%length + length) % length
			values := state.stack[len(state.stack)-length:]

			reverseNumbers(values)
			reverseNumbers(values[:rotation])
			reverseNumbers(values[rotation:])
		}

		return nil
	default:
		return fmt.Errorf("%w: CFF operator %d", ErrUnsupported, operator)
	}

	if math.IsNaN(value) || math.IsInf(value, 0) || len(stack)-consume >= 513 {
		return fmt.Errorf("%w: CFF arithmetic result", ErrInvalid)
	}

	state.stack = append(stack[:count-consume], value)

	return nil
}

func reverseNumbers(values []float64) {
	slices.Reverse(values)
}

func translateOutline(outline *Outline, delta Vector) {
	for index := range outline.Segments {
		segment := &outline.Segments[index]
		count := 1

		switch segment.Op {
		case ClosePath:
			count = 0
		case CurveTo:
			count = 3
		}

		for point := range count {
			segment.Points[point] = addVector(segment.Points[point], delta)
		}
	}
}
