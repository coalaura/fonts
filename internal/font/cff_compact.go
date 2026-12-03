package font

import "fmt"

// Outline oversized generated programs into non-nested global subroutines.
// Boundaries are drawing operators, where the operand stack is empty. CFF2
// subroutines return implicitly, so no return/endchar operators are inserted.
func (builder *cffSubroutineBuilder) splitProgram(glyph int) error {
	chunks, err := splitCFF2Program(builder.programs[glyph])
	if err != nil {
		return err
	}

	if builder.references == nil {
		builder.references = make([][]int, len(builder.programs))
	}

	calls := make([]int, 0, len(chunks))

	for _, chunk := range chunks {
		if len(chunk) > 65535 {
			return fmt.Errorf("%w: CFF2 subroutine exceeds 65535 bytes", ErrUnsupported)
		}

		index, exists := builder.indices[string(chunk)]
		if !exists {
			if len(builder.subroutines) >= 65536 {
				return fmt.Errorf("%w: CFF2 subroutine operand range", ErrUnsupported)
			}

			index = len(builder.subroutines)
			builder.indices[string(chunk)] = index
			builder.subroutines = append(builder.subroutines, chunk)
		}

		calls = append(calls, index)
	}

	builder.references[glyph] = calls

	return nil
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
