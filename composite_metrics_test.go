package fonts_test

import (
	"image"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

	names := []string{"metrics", "metrics-default", "metrics-hvar", "metrics-hvar-lsb", "metrics-vvar", "metrics-vvar-origin", "metrics-vvar-bearing"}

	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			input := filepath.Join(directory, name+".ttf")
			emitted := filepath.Join(directory, name+".otf")

			command := exec.Command(binary, "convert", "--strict", "--to", "otf", input)

			output, err := command.CombinedOutput()

			conflict := name == "metrics-hvar-lsb" || name == "metrics-vvar-origin" || name == "metrics-vvar-bearing"
			if conflict {
				if err == nil || !strings.Contains(string(output), "conflicting") {
					t.Fatalf("strict conversion accepted conflicting metrics: %v\n%s", err, output)
				}

				_, statErr := os.Stat(emitted)
				if !os.IsNotExist(statErr) {
					t.Fatalf("strict conflict published output: %v", statErr)
				}

				command = exec.Command(binary, "convert", "--to", "otf", input)

				output, err = command.CombinedOutput()
				if !strings.Contains(string(output), "conflicting") {
					t.Fatalf("ordinary conversion omitted metric loss: %s", output)
				}
			}

			if err != nil {
				t.Fatalf("CLI conversion: %v\n%s", err, output)
			}

			paths := []string{input, emitted}

			for _, path := range paths {
				source := fixture(t, path)

				checkCompositeMetrics(t, source, name == "metrics-hvar" || name == "metrics-hvar-lsb", name == "metrics-hvar-lsb")
				checkCompositeVerticalMetrics(t, source, name)
			}

			if name == "metrics-hvar" || name == "metrics-hvar-lsb" {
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

func checkCompositeVerticalMetrics(t *testing.T, source *fonts.Font, name string) {
	t.Helper()

	weights := []float64{400, 650, 900}

	for _, weight := range weights {
		metrics, err := source.MetricsAt(true, map[fonts.Tag]float64{"wght": weight})
		if err != nil {
			t.Fatal(err)
		}

		for glyph := 1; glyph <= 6; glyph++ {
			scalar := (weight - 400) / 500
			advance := 1000.0
			bearing := 200.0

			if glyph == 1 || glyph == 2 || glyph == 4 || glyph == 5 {
				advance += 200 * scalar
				bearing += 100 * scalar
			}

			if name == "metrics-vvar" || name == "metrics-vvar-origin" || name == "metrics-vvar-bearing" {
				advance = 1000 + 300*scalar
			}

			if name == "metrics-vvar-bearing" {
				bearing = 200 + 40*scalar
			}

			want := fonts.Metric{Advance: uint16(advance), Bearing: int16(bearing)}
			if metrics[glyph] != want {
				t.Fatalf("%s weight %g glyph %d vertical=%+v want=%+v", name, weight, glyph, metrics[glyph], want)
			}
		}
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
