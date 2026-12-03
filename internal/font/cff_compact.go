package font

import "fmt"

// Outline oversized generated programs into non-nested global subroutines.
// Boundaries are drawing operators, where the operand stack is empty. CFF2
// subroutines return implicitly, so no return/endchar operators are inserted.
func compactCFF2Programs(programs [][]byte) ([]byte, error) {
	subroutines := make([][]byte, 0)
	indices := make(map[string]int)
	references := make([][]int, len(programs))

	for glyph, program := range programs {
		if len(program) <= 65535 {
			continue
		}

		chunks, err := splitCFF2Program(program)
		if err != nil {
			return nil, err
		}

		references[glyph] = make([]int, 0, len(chunks))

		for _, chunk := range chunks {
			key := string(chunk)

			index, exists := indices[key]
			if !exists {
				index = len(subroutines)
				indices[key] = index
				subroutines = append(subroutines, chunk)
			}

			references[glyph] = append(references[glyph], index)
		}
	}

	if len(subroutines) > 65536 {
		return nil, fmt.Errorf("%w: CFF2 subroutine operand range", ErrUnsupported)
	}

	bias := 107

	if len(subroutines) >= 33900 {
		bias = 32768
	} else if len(subroutines) >= 1240 {
		bias = 1131
	}

	for glyph, calls := range references {
		if len(calls) == 0 {
			continue
		}

		program := make([]byte, 0, len(calls)*4)

		for _, index := range calls {
			var err error

			program, err = appendCharstringNumber(program, float64(index-bias))
			if err != nil {
				return nil, err
			}

			program = append(program, 29)
		}

		programs[glyph] = program
	}

	for glyph, program := range programs {
		if len(program) > 65535 {
			return nil, fmt.Errorf("%w: glyph %d CharString exceeds 65535 bytes", ErrUnsupported, glyph)
		}
	}

	for _, program := range subroutines {
		if len(program) > 65535 {
			return nil, fmt.Errorf("%w: CFF2 subroutine exceeds 65535 bytes", ErrUnsupported)
		}
	}

	return encodeCFFIndex(subroutines, true)
}

func splitCFF2Program(program []byte) ([][]byte, error) {
	chunks := make([][]byte, 0, len(program)/32768+1)
	start := 0

	for offset := 0; offset < len(program); {
		operator := program[offset]
		size := 1

		switch {
		case operator == 28:
			size = 3
		case operator == 255:
			size = 5
		case operator >= 247:
			size = 2
		case operator < 32 && operator != 5 && operator != 8 && operator != 15 && operator != 16 && operator != 21:
			return nil, fmt.Errorf("%w: unexpected generated CFF2 operator", ErrInvalid)
		}

		offset += size
		if offset > len(program) {
			return nil, fmt.Errorf("%w: truncated generated CFF2 operand", ErrInvalid)
		}

		if offset-start >= 32768 && (operator == 5 || operator == 8 || operator == 21) {
			chunks = append(chunks, program[start:offset])
			start = offset
		}
	}

	if start < len(program) {
		chunks = append(chunks, program[start:])
	}

	return chunks, nil
}
