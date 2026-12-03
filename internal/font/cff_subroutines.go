package font

import (
	"bytes"
	"fmt"
	"sort"
)

const cffSubroutineBatchSpans = 131072

type drawingRange struct {
	glyph int
	first int
	last  int
}

type drawingSpan struct {
	start int
	end   int
}

type drawingOccurrence struct {
	glyph int
	first int
	last  int
}

type drawingSequence struct {
	program     []byte
	occurrences []drawingOccurrence
	saving      int
	index       int
}

type cffSubroutineBuilder struct {
	programs     [][]byte
	spans        [][]drawingSpan
	used         [][]bool
	replacements [][]*drawingSequence
	subroutines  [][]byte
	indices      map[string]int
	variable     bool
}

func (builder *cffSubroutineBuilder) compactBatch(ranges []drawingRange) {
	sequences := make(map[uint64]*drawingSequence)

	for _, interval := range ranges {
		glyph := interval.glyph

		program := builder.programs[glyph]
		spans := builder.spans[glyph]

		for first := interval.first; first < interval.last; first++ {
			if builder.used[glyph][first] {
				continue
			}

			span := spans[first]
			hash := uint64(14695981039346656037)
			end := span.start

			for last := first; last < min(first+32, len(spans)); last++ {
				if spans[last].end-span.start > 4096 || builder.used[glyph][last] {
					break
				}

				for _, value := range program[end:spans[last].end] {
					hash = (hash ^ uint64(value)) * 1099511628211
				}

				end = spans[last].end
				if end-span.start < 8 {
					continue
				}

				body := program[span.start:end]

				sequence := sequences[hash]
				if sequence == nil {
					sequence = &drawingSequence{program: body}
					sequences[hash] = sequence
				} else if !bytes.Equal(sequence.program, body) {
					// A hash collision can lose an optimization, never change code.
					continue
				}

				occurrence := drawingOccurrence{glyph: glyph, first: first, last: last + 1}
				sequence.occurrences = append(sequence.occurrences, occurrence)
			}
		}
	}

	returnSize := 1

	if builder.variable {
		returnSize = 0
	}

	candidates := make([]*drawingSequence, 0, len(sequences))

	for _, sequence := range sequences {
		// Four bytes cover every legal call operand plus callgsubr. Each
		// subroutine also adds a four-byte INDEX offset and (in CFF1) return.
		sequence.saving = len(sequence.occurrences)*(len(sequence.program)-4) - len(sequence.program) - returnSize - 4
		if _, exists := builder.indices[string(sequence.program)]; exists {
			sequence.saving = len(sequence.occurrences) * (len(sequence.program) - 4)
		}

		if sequence.saving > 0 {
			candidates = append(candidates, sequence)
		}
	}

	sort.Slice(candidates, func(first, second int) bool {
		if candidates[first].saving != candidates[second].saving {
			return candidates[first].saving > candidates[second].saving
		}

		return bytes.Compare(candidates[first].program, candidates[second].program) < 0
	})

	available := make([]drawingOccurrence, 0)

	for _, sequence := range candidates {
		// Reuse the occurrence buffer; competing sequences and self-overlap
		// must be removed before deciding whether this extraction pays off.
		available = available[:0]
		previousGlyph := -1
		previousEnd := 0

		for _, occurrence := range sequence.occurrences {
			if occurrence.glyph == previousGlyph && occurrence.first < previousEnd {
				continue
			}

			free := true

			for _, occupied := range builder.used[occurrence.glyph][occurrence.first:occurrence.last] {
				if occupied {
					free = false

					break
				}
			}

			if free {
				available = append(available, occurrence)

				previousGlyph = occurrence.glyph
				previousEnd = occurrence.last
			}
		}

		index, exists := builder.indices[string(sequence.program)]
		saving := len(available) * (len(sequence.program) - 4)

		if !exists {
			if len(builder.subroutines) == 65535 {
				continue
			}

			saving -= len(sequence.program) + returnSize + 4
		}

		if saving <= 0 {
			continue
		}

		if !exists {
			index = len(builder.subroutines)
			body := sequence.program

			if !builder.variable {
				body = append(append(make([]byte, 0, len(body)+1), body...), 11)
			}

			builder.subroutines = append(builder.subroutines, body)
			builder.indices[string(sequence.program)] = index
		}

		sequence.index = index
		// Replacements retain the selected sequence, but not its discovery data.
		sequence.occurrences = nil

		for _, occurrence := range available {
			builder.replacements[occurrence.glyph][occurrence.first] = sequence

			for index := occurrence.first; index < occurrence.last; index++ {
				builder.used[occurrence.glyph][index] = true
			}
		}
	}
}

func (builder *cffSubroutineBuilder) encode() ([]byte, error) {
	if len(builder.subroutines) == 0 {
		return encodeCFFIndex(nil, builder.variable)
	}

	bias := subroutineBias(len(builder.subroutines))
	compacted := make([][]byte, len(builder.programs))
	saved := 0

	for glyph, program := range builder.programs {
		var (
			result []byte
			copied int
		)

		for index, sequence := range builder.replacements[glyph] {
			if sequence == nil {
				continue
			}

			if result == nil {
				result = make([]byte, 0, len(program))
			}

			start := builder.spans[glyph][index].start

			result = append(result, program[copied:start]...)
			result, _ = appendCharstringNumber(result, float64(sequence.index-bias))
			result = append(result, 29)

			copied = start + len(sequence.program)
		}

		if result == nil {
			compacted[glyph] = program

			continue
		}

		result = append(result, program[copied:]...)
		compacted[glyph] = result
		saved += len(program) - len(result)
	}

	encoded, err := encodeCFFIndex(builder.subroutines, builder.variable)
	if err != nil {
		return nil, err
	}

	emptySize := 2

	if builder.variable {
		emptySize = 4
	}

	// CharStrings INDEX offsets remain four bytes, so their overhead is
	// unchanged. Include the entire new Global Subrs INDEX in the decision.
	if saved <= len(encoded)-emptySize {
		return encodeCFFIndex(nil, builder.variable)
	}

	copy(builder.programs, compacted)

	return encoded, nil
}

// Only complete drawing operations are extracted: calls begin and end with
// an empty operand stack, and blends retain their caller's variation context.
func compactCFFPrograms(programs [][]byte, variable bool) ([]byte, error) {
	for _, program := range programs {
		if variable && len(program) > 65535 {
			return compactCFF2Programs(programs)
		}
	}

	builder := cffSubroutineBuilder{
		programs:     programs,
		spans:        make([][]drawingSpan, len(programs)),
		used:         make([][]bool, len(programs)),
		replacements: make([][]*drawingSequence, len(programs)),
		subroutines:  make([][]byte, 0, min(len(programs), 65535)),
		indices:      make(map[string]int),
		variable:     variable,
	}

	for glyph, program := range programs {
		spans, err := drawingSpans(program, variable)
		if err != nil {
			return nil, err
		}

		builder.spans[glyph] = spans
		builder.used[glyph] = make([]bool, len(spans))
		builder.replacements[glyph] = make([]*drawingSequence, len(spans))
	}

	// Bound candidate storage independently of font size. Keep the shared
	// subroutine dictionary across batches and assign call bias only at the end.
	ranges := make([]drawingRange, 0, min(len(programs), cffSubroutineBatchSpans))
	count := 0

	for glyph, spans := range builder.spans {
		for first := 0; first < len(spans); {
			last := min(len(spans), first+cffSubroutineBatchSpans-count)
			ranges = append(ranges, drawingRange{glyph: glyph, first: first, last: last})
			count += last - first
			first = last

			if count == cffSubroutineBatchSpans {
				builder.compactBatch(ranges)
				ranges = ranges[:0]
				count = 0
			}
		}
	}

	if count != 0 {
		builder.compactBatch(ranges)
	}

	return builder.encode()
}

func drawingSpans(program []byte, variable bool) ([]drawingSpan, error) {
	spans := make([]drawingSpan, 0, len(program)/12)
	start := 0
	firstDrawing := true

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
		case operator < 32 && operator != 5 && operator != 8 && operator != 14 && operator != 15 && operator != 16 && operator != 21:
			return nil, fmt.Errorf("%w: unexpected generated CharString operator", ErrInvalid)
		}

		offset += size
		if offset > len(program) {
			return nil, fmt.Errorf("%w: truncated generated CharString operand", ErrInvalid)
		}

		switch operator {
		case 15:
			start = offset
		case 5, 8, 21:
			if variable || !firstDrawing {
				spans = append(spans, drawingSpan{start: start, end: offset})
			}

			firstDrawing = false
			start = offset
		}
	}

	return spans, nil
}

func subroutineBias(count int) int {
	if count >= 33900 {
		return 32768
	}

	if count >= 1240 {
		return 1131
	}

	return 107
}
