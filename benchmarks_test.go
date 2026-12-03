package fonts_test

import (
	"os"
	"testing"

	"github.com/coalaura/fonts"
)

func BenchmarkVariableTrueTypeToCFF2(b *testing.B) {
	font := benchmarkVariableFont(b)

	b.ReportAllocs()

	for b.Loop() {
		_, _, err := font.Convert(fonts.CFF, fonts.ConvertOptions{})
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMetricsAt(b *testing.B) {
	font := benchmarkVariableFont(b)
	coordinates := map[fonts.Tag]float64{"wght": 900, "opsz": 60}

	b.ReportAllocs()

	for b.Loop() {
		_, err := font.MetricsAt(false, coordinates)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func benchmarkVariableFont(b *testing.B) *fonts.Font {
	b.Helper()

	data, err := os.ReadFile("testdata/source-serif-4/SourceSerif4Variable-Roman.ttf")
	if err != nil {
		b.Fatal(err)
	}

	font, err := fonts.Decode(data)
	if err != nil {
		b.Fatal(err)
	}

	return font
}
