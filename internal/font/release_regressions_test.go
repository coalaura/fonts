package font

import (
	"bytes"
	"encoding/binary"
	"errors"
	"reflect"
	"testing"
)

func TestSharedGDEFCaretRecords(t *testing.T) {
	widths := []float64{100, 350}
	outlines := make([]Outline, 3)

	for index, width := range widths {
		outlines[index+1] = Outline{Segments: []Segment{
			{Op: MoveTo},
			{Op: LineTo, Points: [3]Vector{{Y: 200}}},
			{Op: LineTo, Points: [3]Vector{{X: width, Y: 200}}},
			{Op: LineTo, Points: [3]Vector{{X: width}}},
			{Op: ClosePath},
		}}
	}

	font, _, err := Create(FontSpec{Flavor: TrueType, UnitsPerEm: 1000, Family: "Carets", Style: "Regular", Glyphs: outlines, Advances: []uint16{500, 500, 500}})
	if err != nil {
		t.Fatal(err)
	}

	sharedLigatures := []bool{false, true}

	for _, sharedLigature := range sharedLigatures {
		// Both glyphs reference point 2 through one shared CaretValue. Also
		// exercise the case where they share the entire LigGlyph record.
		words := []uint16{1, 0, 0, 0, 12, 0, 8, 2, 16, 20, 1, 2, 1, 2, 1, 8, 1, 4, 2, 2}

		if sharedLigature {
			words = []uint16{1, 0, 0, 0, 12, 0, 8, 2, 16, 16, 1, 2, 1, 2, 3, 8, 12, 16, 2, 2, 1, 50, 3, 60, 6, 8, 9, 1, 0x4000}
		}

		data := make([]byte, 0, len(words)*2)

		for _, word := range words {
			data = binary.BigEndian.AppendUint16(data, word)
		}

		font.SetTable("GDEF", data)

		converted, _, convertErr := font.Convert(CFF, ConvertOptions{})
		if convertErr != nil {
			t.Fatal(convertErr)
		}

		unchanged, _ := font.Table("GDEF")
		if !bytes.Equal(unchanged, data) {
			t.Fatal("conversion changed source caret indices")
		}

		output, _ := converted.Table("GDEF")
		list := int(binary.BigEndian.Uint16(output[8:]))

		for index, expected := range widths {
			native, glyphErr := font.TrueTypeGlyph(uint16(index + 1))
			if glyphErr != nil {
				t.Fatal(glyphErr)
			}

			if float64(native.Points[2].X) != expected {
				t.Fatal("fixture point 2 does not have the expected coordinate")
			}

			ligature := list + int(binary.BigEndian.Uint16(output[list+4+index*2:]))
			caret := ligature + int(binary.BigEndian.Uint16(output[ligature+2:]))

			format := binary.BigEndian.Uint16(output[caret:])
			coordinate := int16(binary.BigEndian.Uint16(output[caret+2:]))

			if format != 1 || float64(coordinate) != expected {
				t.Fatalf("shared LigGlyph %v, glyph %d: caret format %d coordinate %d, want %g", sharedLigature, index+1, format, coordinate, expected)
			}

			if sharedLigature {
				coordinateCaret := ligature + int(binary.BigEndian.Uint16(output[ligature+4:]))
				deviceCaret := ligature + int(binary.BigEndian.Uint16(output[ligature+6:]))

				if !bytes.Equal(output[coordinateCaret:coordinateCaret+4], data[40:44]) || !bytes.Equal(output[deviceCaret:deviceCaret+14], data[44:58]) {
					t.Fatal("splitting shared carets changed coordinate or device records")
				}
			}
		}
	}
}

func TestCFF2ProgramCompaction(t *testing.T) {
	program := append([]byte{139, 139, 21}, bytes.Repeat([]byte{140, 139, 5}, 24000)...)
	programs := [][]byte{program, program}

	encoded, err := compactCFFPrograms(programs, true)
	if err != nil {
		t.Fatal(err)
	}

	subroutines, _, err := cffIndex(encoded, 0, true)
	if err != nil {
		t.Fatal(err)
	}

	if len(subroutines) == 0 || !bytes.Equal(programs[0], programs[1]) {
		t.Fatal("oversized identical programs did not share subroutines")
	}

	for _, subroutine := range subroutines {
		if len(subroutine) > 65535 {
			t.Fatal("encoded subroutine exceeds the format limit")
		}
	}

	if len(programs[0]) > 65535 {
		t.Fatal("encoded glyph program exceeds the format limit")
	}

	cff := &cffFont{
		version:     2,
		charstrings: [][]byte{program},
		private:     []cffPrivate{{matrix: [6]float64{1, 0, 0, 1, 0, 0}}},
		selection:   []uint16{0},
	}

	before, err := cff.outline(0, nil, 0)
	if err != nil {
		t.Fatal(err)
	}

	cff.charstrings = programs
	cff.global = subroutines

	after, err := cff.outline(0, nil, 0)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("subroutine compaction changed the outline: %v", err)
	}
}

func TestCFF2VariationStoreLimit(t *testing.T) {
	font, _, err := Create(FontSpec{Flavor: TrueType, UnitsPerEm: 1000, Family: "Limit", Style: "Regular", Glyphs: []Outline{{}}, Advances: []uint16{500}})
	if err != nil {
		t.Fatal(err)
	}

	font = font.Clone()
	original := font.Clone()

	variations := make([]outlineVariation, 500)

	for index := range variations {
		region := make(Region, 32)
		region[0] = RegionAxis{Peak: float64(index+1) / 16384, End: 1}

		variations[index].region = region
	}

	err = font.installCFF([]variableOutline{{variations: variations}}, 32)
	if !errors.Is(err, ErrUnsupported) || !reflect.DeepEqual(original, font) {
		t.Fatalf("oversized CFF2 store was not rejected before installation: %v", err)
	}
}
