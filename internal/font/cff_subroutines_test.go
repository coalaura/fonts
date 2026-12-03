package font

import (
	"bytes"
	"errors"
	"fmt"
	"testing"
)

type cffSubroutineBiasCase struct {
	count int
	bias  int
}

type cffCallLimitCase struct {
	count     int
	required  int
	reference int
	calls     int
	selected  int
}

func TestCFF2MixedProgramCompaction(t *testing.T) {
	large := append([]byte{139, 139, 21}, bytes.Repeat([]byte{140, 139, 5}, 24000)...)
	small := append([]byte{139, 15, 139, 139, 21}, bytes.Repeat([]byte{140, 141, 140, 16, 139, 5, 142, 143, 5}, 128)...)

	originals := [][]byte{small, large, small, {139, 139, 21}, large, small}
	programs := append([][]byte(nil), originals...)

	encoded, err := compactCFFPrograms(programs, true)
	if err != nil {
		t.Fatal(err)
	}

	subroutines, _, err := cffIndex(encoded, 0, true)
	if err != nil {
		t.Fatal(err)
	}

	for glyph, program := range programs {
		expanded := expandDrawingSubroutines(t, program, subroutines, true)
		if !bytes.Equal(expanded, originals[glyph]) {
			t.Fatalf("glyph %d instruction bytes changed", glyph)
		}

		if len(program) > 65535 {
			t.Fatalf("glyph %d exceeds the CharString limit", glyph)
		}
	}

	if len(programs[0]) >= len(small) {
		t.Fatal("oversized glyph prevented ordinary glyph compaction")
	}

	for _, program := range subroutines {
		if len(program) > 65535 {
			t.Fatal("subroutine exceeds the CharString limit")
		}
	}

	repeated := append([][]byte(nil), originals...)

	second, err := compactCFFPrograms(repeated, true)
	if err != nil || !bytes.Equal(encoded, second) {
		t.Fatalf("subroutine discovery is not deterministic: %v", err)
	}

	for glyph := range programs {
		if !bytes.Equal(programs[glyph], repeated[glyph]) {
			t.Fatalf("glyph %d compaction is not deterministic", glyph)
		}
	}
}

func TestCFF2CombinedSubroutineBias(t *testing.T) {
	cases := []cffSubroutineBiasCase{{count: 1239, bias: 107}, {count: 1240, bias: 1131}, {count: 33899, bias: 1131}, {count: 33900, bias: 32768}, {count: 65535, bias: 32768}, {count: 65536, bias: 32768}}

	for _, test := range cases {
		count := test.count

		t.Run(fmt.Sprint(count), func(t *testing.T) {
			chunk := bytes.Repeat([]byte{140, 139, 5}, 10923)
			body := bytes.Repeat([]byte{141, 139, 5}, 16)
			large := bytes.Repeat(chunk, 2)
			small := bytes.Repeat(body, 4)
			programs := [][]byte{large, small}

			builder := cffSubroutineBuilder{
				programs:     programs,
				spans:        make([][]drawingSpan, 2),
				replacements: make([][]*drawingSequence, 2),
				subroutines:  make([][]byte, count),
				references:   [][]int{{0, count - 2}, nil},
				required:     count - 1,
				variable:     true,
			}

			for index := range builder.subroutines {
				builder.subroutines[index] = []byte{139, 139, 5}
			}

			builder.subroutines[0] = chunk
			builder.subroutines[count-2] = chunk
			builder.subroutines[count-1] = body

			sequence := &drawingSequence{program: body, index: count - 1}

			for index := range 4 {
				builder.spans[1] = append(builder.spans[1], drawingSpan{start: index * len(body), end: (index + 1) * len(body)})
				builder.replacements[1] = append(builder.replacements[1], sequence)
			}

			encoded, err := builder.encode()
			if err != nil {
				t.Fatal(err)
			}

			subroutines, _, err := cffIndex(encoded, 0, true)
			if err != nil || len(subroutines) != count {
				t.Fatalf("combined subroutine count %d, want %d: %v", len(subroutines), count, err)
			}

			originals := [][]byte{large, small}

			operand, _, err := cffNumber(programs[0], 0, false)
			if err != nil || int(operand) != -test.bias {
				t.Fatalf("first call operand %g, want %d: %v", operand, -test.bias, err)
			}

			operand, _, err = cffNumber(programs[1], 0, false)
			if err != nil || int(operand) != count-1-test.bias {
				t.Fatalf("last call operand %g, want %d: %v", operand, count-1-test.bias, err)
			}

			for glyph, program := range programs {
				expanded := expandDrawingSubroutines(t, program, subroutines, true)
				if !bytes.Equal(expanded, originals[glyph]) {
					t.Fatalf("glyph %d changed at subroutine count %d", glyph, count)
				}
			}
		})
	}
}

func TestCFF2UnprofitableCombinedSubroutines(t *testing.T) {
	chunk := bytes.Repeat([]byte{140, 139, 5}, 110)
	body := bytes.Repeat([]byte{141, 139, 5}, 5)
	large := bytes.Repeat(chunk, 200)
	small := bytes.Repeat(body, 2)

	sequence := &drawingSequence{program: body, index: 1239}
	programs := [][]byte{large, small}

	builder := cffSubroutineBuilder{
		programs:     programs,
		spans:        [][]drawingSpan{nil, {{start: 0, end: 15}, {start: 15, end: 30}}},
		replacements: [][]*drawingSequence{nil, {sequence, sequence}},
		subroutines:  make([][]byte, 1240),
		references:   [][]int{make([]int, 200), nil},
		required:     1239,
		variable:     true,
	}

	for index := range builder.subroutines {
		builder.subroutines[index] = []byte{139, 139, 5}
	}

	builder.subroutines[0] = chunk
	builder.subroutines[1239] = body

	encoded, err := builder.encode()
	if err != nil {
		t.Fatal(err)
	}

	subroutines, _, err := cffIndex(encoded, 0, true)
	if err != nil || len(subroutines) != 1239 || !bytes.Equal(programs[1], small) {
		t.Fatalf("extraction did not account for mandatory call bias growth: %v", err)
	}

	expanded := expandDrawingSubroutines(t, programs[0], subroutines, true)
	if !bytes.Equal(expanded, large) {
		t.Fatal("profitability fallback changed oversized glyph")
	}
}

func TestCFF2OversizedProgramLimits(t *testing.T) {
	chunk := bytes.Repeat([]byte{140, 139, 5}, 10923)
	program := bytes.Repeat(chunk, 3)

	builder := cffSubroutineBuilder{
		programs:    [][]byte{program},
		subroutines: make([][]byte, 65535),
		indices:     make(map[string]int),
		variable:    true,
	}

	err := builder.splitProgram(0)
	if err != nil || len(builder.subroutines) != 65536 {
		t.Fatalf("last legal subroutine rejected: %v", err)
	}

	builder.indices = make(map[string]int)

	err = builder.splitProgram(0)
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("subroutine operand overflow accepted: %v", err)
	}

	unsplittable := append(bytes.Repeat([]byte{139}, 65536), 5)

	_, err = compactCFFPrograms([][]byte{unsplittable}, true)
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("oversized subroutine accepted: %v", err)
	}

	// Each highest-index call occupies four bytes; reject a glyph that still
	// exceeds the limit after splitting without needing a multi-GiB fixture.
	builder.references[0] = make([]int, 16384)

	for index := range builder.references[0] {
		builder.references[0][index] = 65535
	}

	builder.replacements = make([][]*drawingSequence, 1)

	_, _, err = builder.compactPrograms(65536, true)
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("oversized call program accepted: %v", err)
	}

	malformed := [][]byte{{28}, {255, 0}, {247}, {29}}

	for _, program := range malformed {
		_, err = splitCFF2Program(program)
		if !errors.Is(err, ErrInvalid) {
			t.Fatalf("malformed split input %x accepted: %v", program, err)
		}
	}
}

func TestCFF2BiasChangeCallLimits(t *testing.T) {
	cases := []cffCallLimitCase{
		{count: 1240, required: 1239, reference: 0, calls: 21846, selected: 1239},
		{count: 33900, required: 33899, reference: 33898, calls: 16384, selected: 33900},
	}

	for _, test := range cases {
		t.Run(fmt.Sprint(test.count), func(t *testing.T) {
			chunk := []byte{140, 139, 5, 141, 139, 5}
			original := bytes.Repeat(chunk, test.calls)
			programs := [][]byte{original}

			builder := cffSubroutineBuilder{
				programs:     programs,
				replacements: make([][]*drawingSequence, 1),
				subroutines:  make([][]byte, test.count),
				references:   [][]int{make([]int, test.calls)},
				required:     test.required,
				variable:     true,
			}

			for index := range builder.subroutines {
				builder.subroutines[index] = chunk
			}

			for index := range builder.references[0] {
				builder.references[0][index] = test.reference
			}

			encoded, err := builder.encode()
			if err != nil {
				t.Fatal(err)
			}

			subroutines, _, err := cffIndex(encoded, 0, true)
			if err != nil || len(subroutines) != test.selected || len(programs[0]) > 65535 {
				t.Fatalf("bias change selected invalid call program: %v", err)
			}

			expanded := expandDrawingSubroutines(t, programs[0], subroutines, true)
			if !bytes.Equal(expanded, original) {
				t.Fatal("bias change altered oversized glyph")
			}
		})
	}
}
