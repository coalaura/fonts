package fonts_test

import (
	"encoding/binary"
	"errors"
	"math"
	"testing"

	"github.com/coalaura/fonts"
	"github.com/coalaura/fonts/woff2"
)

func TestVerticalConversion(t *testing.T) {
	value := fixture(t, "testdata/source-serif-4/SourceSerif4-Regular.ttf")
	header, _ := value.Table("hhea")

	err := value.SetTable("vhea", header)
	if err != nil {
		t.Fatal(err)
	}

	metrics := make([]fonts.Metric, value.GlyphCount())
	origins := make([]int, len(metrics))

	for index := range metrics {
		glyph, err := value.TrueTypeGlyph(uint16(index))
		if err != nil {
			t.Fatal(err)
		}

		// Keep component and composite phantom origins consistent with USE_MY_METRICS.
		metrics[index] = fonts.Metric{Advance: 1000, Bearing: 1000 - glyph.Bounds.YMax}
		origins[index] = 1000
	}

	err = value.SetMetrics(true, metrics)
	if err != nil {
		t.Fatal(err)
	}

	converted, _, err := value.Convert(fonts.CFF, fonts.ConvertOptions{})
	if err != nil {
		t.Fatal(err)
	}

	vorg, exists := converted.Table("VORG")
	if !exists || int(binary.BigEndian.Uint16(vorg[6:])) != len(metrics) {
		t.Fatal("missing vertical origins")
	}

	reopened, _, err := converted.Convert(fonts.TrueType, fonts.ConvertOptions{})
	if err != nil {
		t.Fatal(err)
	}

	actual, err := reopened.Metrics(true)
	if err != nil {
		t.Fatal(err)
	}

	for index, metric := range actual {
		glyph, err := reopened.TrueTypeGlyph(uint16(index))
		if err != nil {
			t.Fatal(err)
		}

		if metric.Advance != metrics[index].Advance || int(glyph.Bounds.YMax)+int(metric.Bearing) != origins[index] {
			t.Fatalf("glyph %d: changed vertical advance or origin", index)
		}
	}
}

func TestCreateAndReplaceOutlines(t *testing.T) {
	outline := fonts.Outline{Segments: []fonts.Segment{
		{Op: fonts.MoveTo, Points: [3]fonts.Vector{{X: 50, Y: 0}}},
		{Op: fonts.LineTo, Points: [3]fonts.Vector{{X: 250, Y: 700}}},
		{Op: fonts.CurveTo, Points: [3]fonts.Vector{{X: 400, Y: 800}, {X: 450, Y: 300}, {X: 500, Y: 0}}},
		{Op: fonts.ClosePath},
	}}

	flavors := []fonts.Flavor{fonts.TrueType, fonts.CFF}

	for _, flavor := range flavors {
		spec := fonts.FontSpec{
			Flavor:     flavor,
			UnitsPerEm: 1000,
			Family:     "Example",
			Glyphs:     []fonts.Outline{{}, outline},
			Advances:   []uint16{500, 600},
			Characters: map[rune]uint16{'A': 1},
		}

		font, report, err := fonts.Create(spec)
		if err != nil {
			t.Fatal(err)
		}

		encoded, err := woff2.Encode(font)
		if err != nil {
			t.Fatal(err)
		}

		decoded, err := woff2.Decode(encoded)
		if err != nil {
			t.Fatal(err)
		}

		actual, err := decoded.Outline(1, nil)
		if err != nil {
			t.Fatal(err)
		}

		if math.Abs(actual.Bounds().MaxY-outline.Bounds().MaxY) > report.OutlineApproximation+report.CoordinateQuantization+0.001 {
			t.Fatal("created outline exceeds conversion tolerance")
		}

		mapping, err := decoded.CharacterMap()
		if err != nil || mapping['A'] != 1 {
			t.Fatalf("character map: %v, %v", mapping, err)
		}

		before, err := fonts.Encode(font)
		if err != nil {
			t.Fatal(err)
		}

		invalid := fonts.Outline{Segments: []fonts.Segment{{Op: fonts.LineTo}}}

		_, err = font.SetOutlines([]fonts.Outline{{}, invalid}, fonts.ConvertOptions{})
		if !errors.Is(err, fonts.ErrInvalid) {
			t.Fatalf("invalid outline: %v", err)
		}

		after, err := fonts.Encode(font)
		if err != nil || string(before) != string(after) {
			t.Fatal("failed outline edit mutated the font")
		}
	}
}
