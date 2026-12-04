package render

import (
	"os"
	"testing"

	"github.com/coalaura/fonts"
	"golang.org/x/image/math/fixed"
)

type benchmarkFixture struct {
	name        string
	path        string
	first       rune
	coordinates map[fonts.Tag]float64
}

func BenchmarkFace(b *testing.B) {
	fixtures := []benchmarkFixture{
		{name: "TrueType", path: "../testdata/source-serif-4/SourceSerif4-Regular.ttf", first: 'A'},
		{name: "CFF", path: "../testdata/source-serif-4/SourceSerif4-Regular.otf", first: 'A'},
		{name: "CFF2", path: "../testdata/source-serif-4/SourceSerif4Variable-Roman.otf", first: 'A'},
		{name: "CJK", path: os.Getenv("FONTS_CJK_BENCHMARK"), first: '\u4e2d'},
		{name: "RobotoDefault", path: "../testdata/regressions/variable/RobotoFlex.ttf", first: 'A'},
		{name: "RobotoHeavy", path: "../testdata/regressions/variable/RobotoFlex.ttf", first: 'A', coordinates: map[fonts.Tag]float64{"wght": 900}},
	}

	for _, fixture := range fixtures {
		b.Run(fixture.name, func(b *testing.B) {
			if fixture.path == "" {
				b.Skip("set FONTS_CJK_BENCHMARK to a Noto Sans CJK OTF")
			}

			data, err := os.ReadFile(fixture.path)
			if err != nil {
				b.Fatal(err)
			}

			source, err := fonts.Decode(data)
			if err != nil {
				b.Fatal(err)
			}

			b.Run("NewFace", func(b *testing.B) {
				b.ReportAllocs()

				for b.Loop() {
					face, err := NewFace(source, Options{PixelsPerEm: 100, Coordinates: fixture.coordinates})
					if err != nil {
						b.Fatal(err)
					}

					face.Close()
				}
			})

			face, err := NewFace(source, Options{PixelsPerEm: 100, Coordinates: fixture.coordinates})
			if err != nil {
				b.Fatal(err)
			}

			defer face.Close()

			characters := make([]rune, 0, 256)

			for character := fixture.first; len(characters) < 256 && character < 0x10000; character++ {
				_, ok := face.GlyphAdvance(character)
				if ok {
					characters = append(characters, character)
				}
			}

			b.Run("RepeatedGlyph", func(b *testing.B) {
				face.Glyph(fixed.Point26_6{}, fixture.first)

				b.ReportAllocs()

				for b.Loop() {
					_, _, _, _, ok := face.Glyph(fixed.Point26_6{}, fixture.first)
					if !ok {
						b.Fatal("missing glyph")
					}
				}
			})

			b.Run("DistinctGlyphs", func(b *testing.B) {
				index := 0

				b.ReportAllocs()

				for b.Loop() {
					_, _, _, _, ok := face.Glyph(fixed.Point26_6{}, characters[index%len(characters)])
					if !ok {
						b.Fatal("missing glyph")
					}

					index++
				}
			})

			b.Run("GlyphAdvance", func(b *testing.B) {
				b.ReportAllocs()

				for b.Loop() {
					face.GlyphAdvance(fixture.first)
				}
			})
		})
	}
}
