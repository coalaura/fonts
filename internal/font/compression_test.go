package font

import (
	"bytes"
	"encoding/binary"
	"math"
	"reflect"
	"testing"
)

func TestPackedVariationDeltas(t *testing.T) {
	cases := [][]int16{
		{}, {0}, {-128, 127, 0, -1, 1}, {-32768, 32767, -129, 128},
		make([]int16, 129), {300, 0, 301}, {1, 0, 2, 0, 3},
	}

	mixed := make([]int16, 256)

	for index := range mixed {
		if index < 64 {
			mixed[index] = int16(index - 32)
		} else if index >= 192 {
			mixed[index] = int16(index * 100)
		}
	}

	cases = append(cases, mixed)

	for _, values := range cases {
		encoded := appendPackedDeltas(nil, values, make([]int, len(values)+1), make([]byte, len(values)))
		deltas := make([]Vector, len(values))

		rest, err := packedDeltas(encoded, deltas, false)
		if err != nil || len(rest) != 0 {
			t.Fatalf("decode packed deltas: %v, remainder %x", err, rest)
		}

		for index, value := range values {
			if deltas[index].X != float64(value) || deltas[index].Y != 0 {
				t.Fatalf("delta %d: got %v, want %d", index, deltas[index], value)
			}
		}

		if len(values) == 129 && !bytes.Equal(encoded, []byte{128, 191, 191}) {
			t.Fatalf("zero runs are not compact: %x", encoded)
		}
	}
}

func TestSharedVariationTuples(t *testing.T) {
	variations := []outlineVariation{
		{region: Region{{Start: 0, Peak: 1, End: 1}}, phantoms: [4]Vector{{X: 40}, {X: 500}, {Y: -10}, {Y: 20}}},
		{region: Region{{Start: 0, Peak: 0.5, End: 0.75}}},
		{region: Region{{Start: 0, Peak: 0.5, End: 0.5}}},
	}

	outlines := []variableOutline{{variations: variations}, {variations: variations[:1]}}

	shared, indices := sharedVariationPeaks(outlines)
	if len(shared) != 4 || len(indices) != 2 {
		t.Fatalf("unexpected shared peaks: %x, %v", shared, indices)
	}

	deltas := [][]Vector{{{X: 0, Y: -128}, {X: 127, Y: 128}, {X: -32768, Y: 32767}}, {{X: 1.5, Y: -1.5}, {}, {}}, {{}, {}, {}}}

	block, err := encodeGlyphVariations(variations, deltas, 3, indices)
	if err != nil {
		t.Fatal(err)
	}

	if binary.BigEndian.Uint16(block[6:])&0xc000 != 0 || binary.BigEndian.Uint16(block[10:])&0xc000 != 0x4000 || binary.BigEndian.Uint16(block[18:])&0xc000 != 0x4000 {
		t.Fatalf("unexpected tuple flags: %x", block[:24])
	}

	data := make([]byte, 28+len(shared)+len(block))
	binary.BigEndian.PutUint32(data, 0x10000)
	binary.BigEndian.PutUint16(data[4:], 1)
	binary.BigEndian.PutUint16(data[6:], uint16(len(indices)))
	binary.BigEndian.PutUint32(data[8:], 28)
	binary.BigEndian.PutUint16(data[12:], 1)
	binary.BigEndian.PutUint16(data[14:], 1)
	binary.BigEndian.PutUint32(data[16:], uint32(28+len(shared)))
	binary.BigEndian.PutUint32(data[24:], uint32(len(block)))
	copy(data[28:], shared)
	copy(data[28+len(shared):], block)

	maxp := make([]byte, 6)
	binary.BigEndian.PutUint16(maxp[4:], 1)

	face := &Font{tables: map[Tag][]byte{"maxp": maxp, "gvar": data}}

	tuples, err := face.glyphTuples(0, 7)
	if err != nil {
		t.Fatal(err)
	}

	for index, tuple := range tuples {
		if !reflect.DeepEqual(tuple.region, variations[index].region) {
			t.Fatalf("region %d changed: %v", index, tuple.region)
		}

		for point, delta := range tuple.deltas {
			var expected Vector

			if point < 3 {
				expected = deltas[index][point]
			} else {
				expected = variations[index].phantoms[point-3]
			}

			expected.X = math.Round(expected.X)
			expected.Y = math.Round(expected.Y)

			if delta != expected {
				t.Fatalf("tuple %d delta %d: got %v, want %v", index, point, delta, expected)
			}
		}
	}
}

func TestCurveErrorBetweenAxisPeaks(t *testing.T) {
	// These deltas cancel at the common peak and at the default/extremes,
	// but not at the first region's end, halfway along the axis.
	variations := []outlineVariation{
		{region: Region{{Start: 0, Peak: 0.25, End: 0.5}}},
		{region: Region{{Start: 0, Peak: 0.25, End: 1}}},
	}

	curves := [][4]Vector{
		{{}, {X: 20, Y: 40}, {X: 40, Y: 40}, {X: 60}},
		{{}, {Y: 8}, {}, {}},
		{{}, {Y: -8}, {}, {}},
	}

	result := &quadraticOutline{deltas: make([][]Vector, 2)}

	err := approximateCurve(result, curves, curveBoundaryScalars(variations), 0.25, 0)
	if err != nil {
		t.Fatal(err)
	}

	if len(result.points) != 4 {
		t.Fatalf("expected two quadratic pieces, got %d points", len(result.points))
	}

	for step := range 101 {
		coordinate := []float64{float64(step) / 100}
		curve := curves[0]
		points := append([]Vector(nil), result.points...)

		for variant, variation := range variations {
			scalar := variation.region.Scalar(coordinate)

			for index := range curve {
				curve[index] = addVector(curve[index], scaleVector(curves[variant+1][index], scalar))
			}

			for index := range points {
				points[index] = addVector(points[index], scaleVector(result.deltas[variant][index], scalar))
			}
		}

		for sample := range 1001 {
			parameter := float64(sample) / 1000
			piece := min(int(parameter*2), 1)
			local := parameter*2 - float64(piece)
			start := curve[0]

			if piece > 0 {
				start = points[piece*2-1]
			}

			quadratic := addVector(scaleVector(start, (1-local)*(1-local)), addVector(scaleVector(points[piece*2], 2*(1-local)*local), scaleVector(points[piece*2+1], local*local)))
			cubic := addVector(scaleVector(curve[0], (1-parameter)*(1-parameter)*(1-parameter)), addVector(scaleVector(curve[1], 3*parameter*(1-parameter)*(1-parameter)), addVector(scaleVector(curve[2], 3*parameter*parameter*(1-parameter)), scaleVector(curve[3], parameter*parameter*parameter))))

			errorSize := vectorLength(subtractVector(cubic, quadratic))
			if errorSize > 0.25+1e-10 {
				t.Fatalf("axis %g, curve %g: error %g exceeds tolerance", coordinate[0], parameter, errorSize)
			}
		}
	}

	variations[0].region[0].End = 0.25

	if curveBoundaryScalars(variations) != nil {
		t.Fatal("discontinuous region must use conservative bound")
	}

	variations[0].region = append(variations[0].region, RegionAxis{Start: 0, Peak: 1, End: 1})

	if curveBoundaryScalars(variations) != nil {
		t.Fatal("multi-axis region must use conservative bound")
	}
}

func TestCFFDrawingSubroutines(t *testing.T) {
	flavors := []bool{false, true}

	for _, variable := range flavors {
		programs := make([][]byte, 24)

		for glyph := range programs {
			program := []byte{139, 139, 21}

			if !variable {
				program = append([]byte{248, 136}, program...)
			} else {
				program = append([]byte{139, 15}, program...)
			}

			for range 12 {
				for operand := range 6 {
					var err error

					program, err = appendCharstringNumber(program, float64(operand)+0.125)
					if err != nil {
						t.Fatal(err)
					}

					if variable {
						program = append(program, 140, 140, 16)
					}
				}

				program = append(program, 8)
			}

			if !variable {
				program = append(program, 14)
			}

			programs[glyph] = program
		}

		originals := append([][]byte(nil), programs...)

		encoded, err := compactCFFPrograms(programs, variable)
		if err != nil {
			t.Fatal(err)
		}

		subroutines, _, err := cffIndex(encoded, 0, variable)
		if err != nil || len(subroutines) == 0 {
			t.Fatalf("missing subroutines: %v", err)
		}

		before := 0
		after := len(encoded)

		for glyph, program := range programs {
			expanded := expandDrawingSubroutines(t, program, subroutines, variable)
			if !bytes.Equal(expanded, originals[glyph]) {
				t.Fatalf("CFF2=%v glyph %d expansion differs", variable, glyph)
			}

			before += len(originals[glyph])
			after += len(program)
		}

		if after >= before {
			t.Fatalf("subroutines increased size: %d >= %d", after, before)
		}
	}
}

func TestCFFUnprofitableSubroutine(t *testing.T) {
	program := []byte{139, 139, 21, 140, 141, 5, 142, 143, 5}
	programs := [][]byte{program}

	encoded, err := compactCFFPrograms(programs, true)

	if err != nil || !bytes.Equal(encoded, []byte{0, 0, 0, 0}) || !bytes.Equal(programs[0], program) {
		t.Fatalf("unprofitable program changed: %x, %v", encoded, err)
	}
}

func TestCFFSubroutineBiasAcrossBatches(t *testing.T) {
	programs := make([][]byte, 1250)

	for glyph := range programs {
		program := []byte{139, 139, 21}

		// Cross both the discovery batch boundary and the 1,240-subroutine bias.
		for range 128 {
			var err error

			program, err = appendCharstringNumber(program, float64(glyph)+0.125)
			if err != nil {
				t.Fatal(err)
			}

			program = append(program, 139, 5)
		}

		programs[glyph] = program
	}

	programs = append(programs, programs[0])

	originals := append([][]byte(nil), programs...)

	encoded, err := compactCFFPrograms(programs, true)
	if err != nil {
		t.Fatal(err)
	}

	subroutines, _, err := cffIndex(encoded, 0, true)
	if err != nil || len(subroutines) < 1240 {
		t.Fatalf("expected to cross subroutine bias boundary, got %d: %v", len(subroutines), err)
	}

	seen := make(map[string]bool, len(subroutines))

	for _, program := range subroutines {
		key := string(program)
		if seen[key] {
			t.Fatal("duplicate subroutine across discovery batches")
		}

		seen[key] = true
	}

	for glyph, program := range programs {
		expanded := expandDrawingSubroutines(t, program, subroutines, true)
		if !bytes.Equal(expanded, originals[glyph]) {
			t.Fatalf("glyph %d changed across bias boundary", glyph)
		}
	}
}

func expandDrawingSubroutines(t *testing.T, program []byte, subroutines [][]byte, variable bool) []byte {
	t.Helper()

	result := make([]byte, 0, len(program))

	var (
		operandStart int
		operand      float64
	)

	for offset := 0; offset < len(program); {
		operator := program[offset]
		if operator == 28 || operator >= 32 {
			value, next, err := cffNumber(program, offset, false)
			if err != nil {
				t.Fatal(err)
			}

			operandStart = len(result)
			operand = value
			result = append(result, program[offset:next]...)
			offset = next

			continue
		}

		if operator == 29 {
			index := int(operand) + subroutineBias(len(subroutines))
			if index < 0 || index >= len(subroutines) {
				t.Fatalf("invalid subroutine index %d", index)
			}

			body := subroutines[index]

			if !variable {
				if body[len(body)-1] != 11 {
					t.Fatal("CFF1 subroutine is missing return")
				}

				body = body[:len(body)-1]
			} else if body[len(body)-1] == 11 {
				t.Fatal("CFF2 subroutine has an explicit return")
			}

			result = append(result[:operandStart], body...)
		} else {
			result = append(result, operator)
		}

		offset++
	}

	return result
}
