package fonts_test

import (
	"image"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/coalaura/fonts"
	"github.com/coalaura/fonts/render"
	"golang.org/x/image/math/fixed"
)

func TestIndependentCrossingPlacement(t *testing.T) {
	directory := t.TempDir()

	python := independentTool(t, "PYTHON", "python3")
	runIndependent(t, python, "testdata/placement_regressions.py", "prepare", directory)

	binary := filepath.Join(directory, "fonts")
	runIndependent(t, "go", "build", "-o", binary, "./cmd/fonts")

	input := filepath.Join(directory, "crossing.ttf")
	emitted := filepath.Join(directory, "crossing.otf")
	runIndependent(t, binary, "convert", "--strict", "--to", "otf", input)

	paths := []string{input, emitted}
	weights := []float64{400, 525, 650, 775, 900}
	positions := []int{5, 10, 15, 10, 5}

	for _, path := range paths {
		source := fixture(t, path)

		for index, weight := range weights {
			coordinates := map[fonts.Tag]float64{"wght": weight}

			metrics, err := source.MetricsAt(false, coordinates)
			if err != nil {
				t.Fatal(err)
			}

			left := positions[index]
			if metrics[1].Bearing != int16(left*10) {
				t.Fatalf("%s weight %g metrics=%+v want bearing=%d", path, weight, metrics[1], left*10)
			}

			face, err := render.NewFace(source, render.Options{PixelsPerEm: 100, Coordinates: coordinates})
			if err != nil {
				t.Fatal(err)
			}

			bounds, _, ok := face.GlyphBounds('A')
			if !ok || bounds.Min.X != fixed.I(left) {
				t.Fatalf("%s weight %g bounds=%v want left=%d", path, weight, bounds, left)
			}

			rectangle, mask, offset, _, ok := face.Glyph(fixed.P(20, 100), 'A')
			if !ok {
				t.Fatal("missing glyph")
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

			face.Close()

			if ink.Empty() || ink.Min.X != 20+left {
				t.Fatalf("%s weight %g ink=%v want left=%d", path, weight, ink, 20+left)
			}
		}
	}

	command := exec.Command(python, "testdata/placement_regressions.py", "crossing", input, emitted)
	output, err := command.CombinedOutput()

	t.Logf("FreeType:\n%s", output)

	if err != nil {
		t.Fatalf("independent placement: %v", err)
	}
}
