package fonts_test

import (
	"image"
	"math"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/coalaura/fonts"
	"github.com/coalaura/fonts/render"
	"golang.org/x/image/math/fixed"
)

func TestIndependentCompositeMetrics(t *testing.T) {
	directory := t.TempDir()

	python := independentTool(t, "PYTHON", "python3")
	runIndependent(t, python, "testdata/placement_regressions.py", "prepare", directory)

	binary := filepath.Join(directory, "fonts")
	command := exec.Command("go", "build", "-o", binary, "./cmd/fonts")

	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("build CLI: %v\n%s", err, output)
	}

	names := []string{"metrics", "metrics-hvar", "metrics-hvar-lsb"}

	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			input := filepath.Join(directory, name+".ttf")
			emitted := filepath.Join(directory, name+".otf")

			command := exec.Command(binary, "convert", "--strict", "--to", "otf", input)

			output, err := command.CombinedOutput()
			if err != nil {
				t.Fatalf("strict CLI conversion: %v\n%s", err, output)
			}

			paths := []string{input, emitted}

			for _, path := range paths {
				source := fixture(t, path)
				checkCompositeMetrics(t, source, name != "metrics", name == "metrics-hvar-lsb")
			}

			if name != "metrics" {
				return
			}

			command = exec.Command(python, "testdata/placement_regressions.py", name, input, emitted)
			output, err = command.CombinedOutput()

			t.Logf("FreeType:\n%s", output)

			if err != nil {
				t.Fatalf("independent metrics: %v", err)
			}
		})
	}
}

func checkCompositeMetrics(t *testing.T, source *fonts.Font, hvar, lsb bool) {
	t.Helper()

	weights := []float64{400, 400.625, 650, 900}

	for _, weight := range weights {
		coordinates := map[fonts.Tag]float64{"wght": weight}

		metrics, err := source.MetricsAt(false, coordinates)
		if err != nil {
			t.Fatal(err)
		}

		face, err := render.NewFace(source, render.Options{PixelsPerEm: 100, Coordinates: coordinates})
		if err != nil {
			t.Fatal(err)
		}

		for glyph := 1; glyph <= 6; glyph++ {
			scalar := (weight - 400) / 500
			left := 50.0
			advance := 600.0

			if glyph == 1 || glyph == 2 || glyph == 4 || glyph == 5 {
				left -= 100 * scalar
				advance += 200 * scalar
			}

			if hvar {
				advance = 600 + 90*scalar
			}

			if lsb {
				left = 50 + 40*scalar
			}

			want := fonts.Metric{Advance: uint16(math.Round(advance)), Bearing: int16(math.Round(left))}
			if metrics[glyph] != want {
				t.Fatalf("%g glyph %d metrics=%+v want=%+v", weight, glyph, metrics[glyph], want)
			}

			character := rune('A' + glyph - 1)

			wantAdvance := fixed.Int26_6(math.Round(advance * 6.4))
			bounds, measured, ok := face.GlyphBounds(character)

			if !ok || bounds.Min.X != fixed.Int26_6(math.Floor(left*6.4)) || measured != wantAdvance {
				t.Fatalf("%g glyph %d bounds=%v advance=%v want left=%g advance=%v", weight, glyph, bounds, measured, left/10, wantAdvance)
			}

			measured, ok = face.GlyphAdvance(character)
			if !ok || measured != wantAdvance {
				t.Fatalf("%g glyph %d advance=%v want=%v", weight, glyph, measured, wantAdvance)
			}

			dot := fixed.P(20, 100)

			rectangle, mask, offset, measured, ok := face.Glyph(dot, character)
			if !ok || measured != wantAdvance {
				t.Fatalf("%g glyph %d mask advance=%v ok=%v", weight, glyph, measured, ok)
			}

			ink := image.Rectangle{}

			for row := rectangle.Min.Y; row < rectangle.Max.Y; row++ {
				for column := rectangle.Min.X; column < rectangle.Max.X; column++ {
					_, _, _, alpha := mask.At(offset.X+column-rectangle.Min.X, offset.Y+row-rectangle.Min.Y).RGBA()
					if alpha != 0 {
						ink = ink.Union(image.Rect(column, row, column+1, row+1))
					}
				}
			}

			if ink.Empty() || ink.Min.X != 20+int(math.Floor(left/10)) {
				t.Fatalf("%g glyph %d mask ink=%v want left=%g", weight, glyph, ink, 20+left/10)
			}
		}

		face.Close()
	}
}
