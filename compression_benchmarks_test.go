package fonts_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/coalaura/fonts"
	"github.com/coalaura/fonts/otf"
	"github.com/coalaura/fonts/ttf"
	"github.com/coalaura/fonts/woff2"
)

// Set COMIC_CODE_DIR to a local directory containing comiccode-{regular,italic}
// in .otf, .ttf and .woff2 formats to opt in to the proprietary-font benchmark.
func BenchmarkComicCode(b *testing.B) {
	directory := os.Getenv("COMIC_CODE_DIR")
	if directory == "" {
		b.Skip("set COMIC_CODE_DIR to opt in with locally supplied Comic Code fonts")
	}

	styles := []string{"regular", "italic"}

	for _, style := range styles {
		b.Run(style, func(b *testing.B) {
			benchmarkCompression(b, filepath.Join(directory, "comiccode-"+style))
		})
	}
}

func BenchmarkSourceSerifCompression(b *testing.B) {
	benchmarkCompression(b, "testdata/source-serif-4/SourceSerif4-Regular")
}

func BenchmarkRecursiveCompression(b *testing.B) {
	benchmarkCompressionCases(b, "testdata/regressions/variable/Recursive", []string{"ttf-to-otf"})
}

func benchmarkCompression(b *testing.B, base string) {
	b.Helper()

	cases := []string{"otf-to-ttf", "ttf-to-otf", "otf-to-woff2-0", "otf-to-woff2-9", "otf-to-woff2-11"}

	benchmarkCompressionCases(b, base, cases)
}

func benchmarkCompressionCases(b *testing.B, base string, cases []string) {
	b.Helper()

	for _, name := range cases {
		b.Run(name, func(b *testing.B) {
			extension := ".otf"

			if name == "ttf-to-otf" {
				extension = ".ttf"
			}

			data, err := os.ReadFile(base + extension)
			if err != nil {
				b.Fatal(err)
			}

			face, err := fonts.Decode(data)
			if err != nil {
				b.Fatal(err)
			}

			var output []byte

			b.ReportAllocs()

			for b.Loop() {
				converted := face

				switch name {
				case "otf-to-ttf":
					converted, _, err = face.Convert(fonts.TrueType, fonts.ConvertOptions{})
				case "ttf-to-otf":
					converted, _, err = face.Convert(fonts.CFF, fonts.ConvertOptions{})
				}

				if err != nil {
					b.Fatal(err)
				}

				switch name {
				case "otf-to-ttf":
					output, err = ttf.Encode(converted)
				case "ttf-to-otf":
					output, err = otf.Encode(converted)
				case "otf-to-woff2-0":
					output, err = woff2.EncodeWithQuality(face, 0)
				case "otf-to-woff2-9":
					output, err = woff2.EncodeWithQuality(face, 9)
				case "otf-to-woff2-11":
					output, err = woff2.EncodeWithQuality(face, 11)
				}

				if err != nil {
					b.Fatal(err)
				}
			}

			b.ReportMetric(float64(len(output)), "output-bytes")
		})
	}
}
