package render

import (
	"os"
	"testing"

	"github.com/coalaura/fonts"
)

func BenchmarkNewFaceDefaultWithoutHVAR(b *testing.B) {
	data, err := os.ReadFile("../testdata/regressions/variable/RobotoFlex.ttf")
	if err != nil {
		b.Fatal(err)
	}

	source, err := fonts.Decode(data)
	if err != nil {
		b.Fatal(err)
	}

	if source.GlyphCount() != 948 {
		b.Fatalf("Roboto Flex glyph count: %d", source.GlyphCount())
	}

	source.DeleteTable("HVAR")

	b.ReportAllocs()

	for b.Loop() {
		face, faceErr := NewFace(source, Options{PixelsPerEm: 100})
		if faceErr != nil {
			b.Fatal(faceErr)
		}

		face.Close()
	}
}
