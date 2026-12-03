package fonts_test

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coalaura/fonts"
	"github.com/coalaura/fonts/woff2"
)

type outlineExpectations struct {
	Expected map[string]expectedFont `json:"expected"`
	Cases    map[string]shapingCase  `json:"cases"`
}

type expectedFont struct {
	Outlines []expectedInstance             `json:"outlines"`
	Shape    map[string][][]json.RawMessage `json:"shape"`
}

type expectedInstance struct {
	Axes   map[fonts.Tag]float64    `json:"axes"`
	Glyphs map[string]expectedGlyph `json:"glyphs"`
}

type expectedGlyph struct {
	ID      uint16     `json:"gid"`
	Bounds  [4]float64 `json:"bbox"`
	Advance float64    `json:"advance"`
}

func TestOutlineExpectations(t *testing.T) {
	data, err := os.ReadFile("testdata/expectations.json")
	if err != nil {
		t.Fatal(err)
	}

	var expectations outlineExpectations

	err = json.Unmarshal(data, &expectations)
	if err != nil {
		t.Fatal(err)
	}

	for name, expected := range expectations.Expected {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join("testdata", strings.TrimPrefix(name, "fonts/"))

			encoded, readErr := os.ReadFile(path)
			if readErr != nil {
				t.Fatal(readErr)
			}

			font, decodeErr := fonts.Decode(encoded)
			if decodeErr != nil {
				t.Fatal(decodeErr)
			}

			for _, instance := range expected.Outlines {
				for glyphName, glyph := range instance.Glyphs {
					outline, outlineErr := font.Outline(glyph.ID, instance.Axes)
					if outlineErr != nil {
						t.Fatalf("%s %v: %v", glyphName, instance.Axes, outlineErr)
					}

					bounds := outline.Bounds()
					actual := [4]float64{bounds.MinX, bounds.MinY, bounds.MaxX, bounds.MaxY}

					for index, value := range actual {
						if math.Abs(value-glyph.Bounds[index]) > 0.001 {
							t.Errorf("%s %v bounds: got %v, want %v", glyphName, instance.Axes, actual, glyph.Bounds)

							break
						}
					}
				}
			}
		})
	}
}

func TestOutlineConversion(t *testing.T) {
	data, err := os.ReadFile("testdata/expectations.json")
	if err != nil {
		t.Fatal(err)
	}

	var expectations outlineExpectations

	err = json.Unmarshal(data, &expectations)
	if err != nil {
		t.Fatal(err)
	}

	for name, expected := range expectations.Expected {
		if strings.HasSuffix(name, ".woff2") && !strings.Contains(name, "Italic") {
			continue
		}

		t.Run(name, func(t *testing.T) {
			path := filepath.Join("testdata", strings.TrimPrefix(name, "fonts/"))

			encoded, readErr := os.ReadFile(path)
			if readErr != nil {
				t.Fatal(readErr)
			}

			source, decodeErr := fonts.Decode(encoded)
			if decodeErr != nil {
				t.Fatal(decodeErr)
			}

			target := fonts.CFF

			if source.Flavor() == fonts.CFF {
				target = fonts.TrueType
			}

			converted, report, convertErr := source.Convert(target, fonts.ConvertOptions{Tolerance: 0.1})
			if convertErr != nil {
				t.Fatal(convertErr)
			}

			if converted.Flavor() != target || converted.IsVariable() != source.IsVariable() || converted.GlyphCount() != source.GlyphCount() {
				t.Fatal("conversion changed identity or variation support")
			}

			preservedTags := []fonts.Tag{"GSUB", "GPOS", "fvar", "avar", "HVAR", "MVAR", "STAT", "name", "cmap"}

			for _, tag := range preservedTags {
				before, _ := source.Table(tag)
				after, _ := converted.Table(tag)

				if !bytes.Equal(before, after) {
					t.Fatalf("conversion unexpectedly changed %s", tag)
				}
			}

			compressed, encodeErr := woff2.Encode(converted)
			if encodeErr != nil {
				t.Fatal(encodeErr)
			}

			converted, decodeErr = woff2.Decode(compressed)
			if decodeErr != nil {
				t.Fatal(decodeErr)
			}

			for _, instance := range expected.Outlines {
				for glyphName, glyph := range instance.Glyphs {
					outline, outlineErr := converted.Outline(glyph.ID, instance.Axes)
					if outlineErr != nil {
						t.Fatalf("%s %v: %v", glyphName, instance.Axes, outlineErr)
					}

					bounds := outline.Bounds()
					actual := [4]float64{bounds.MinX, bounds.MinY, bounds.MaxX, bounds.MaxY}

					for index, value := range actual {
						if math.Abs(value-glyph.Bounds[index]) > report.OutlineApproximation+report.CoordinateQuantization+0.001 {
							t.Errorf("%s %v converted bounds: got %v, want %v", glyphName, instance.Axes, actual, glyph.Bounds)

							break
						}
					}
				}
			}
		})
	}
}
