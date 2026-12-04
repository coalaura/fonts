package main

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coalaura/fonts"
	"github.com/coalaura/fonts/woff"
	"golang.org/x/image/font/gofont/gomono"
)

func TestBuiltRenderCLI(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "fonts")
	buildCLI(t, binary, "")

	fixtures := []string{
		"source-serif-4/SourceSerif4-Regular.ttf",
		"source-serif-4/SourceSerif4-Regular.otf",
		"source-serif-4/SourceSerif4Variable-Roman.ttf",
		"source-serif-4/SourceSerif4Variable-Roman.otf.woff2",
		"regressions/static/NotoSansTagalog-Regular.ttf",
	}

	for _, fixture := range fixtures {
		t.Run(fixture, func(t *testing.T) {
			directory := t.TempDir()
			input := filepath.Join(directory, "face.font")

			writeCLIFile(t, input, readCLIFile(t, filepath.Join("../../testdata", fixture)))
			runCLI(t, binary, true, "render", input)

			output := filepath.Join(directory, "face.png")
			checkSpecimenPNG(t, output)

			before := readCLIFile(t, output)

			runCLI(t, binary, false, "render", input)

			if !bytes.Equal(before, readCLIFile(t, output)) {
				t.Fatal("existing output changed")
			}

			second := filepath.Join(directory, "second.png")
			runCLI(t, binary, true, "render", input, "-o", second)

			if !bytes.Equal(before, readCLIFile(t, second)) {
				t.Fatal("non-deterministic specimen")
			}
		})
	}

	t.Run("woff1 monospace", func(t *testing.T) {
		source, err := fonts.Decode(gomono.TTF)
		if err != nil {
			t.Fatal(err)
		}

		data, err := woff.Encode(source)
		if err != nil {
			t.Fatal(err)
		}

		directory := t.TempDir()
		input := filepath.Join(directory, "mono.woff")

		writeCLIFile(t, input, data)
		runCLI(t, binary, true, "render", input)

		checkSpecimenPNG(t, filepath.Join(directory, "mono.png"))
	})

	t.Run("companions and long name", func(t *testing.T) {
		directory := t.TempDir()
		files := []string{"SourceSerif4-Regular.ttf", "SourceSerif4-BoldIt.ttf"}
		inputs := make([]string, 0, len(files))

		for _, file := range files {
			source := decodeCLIFile(t, filepath.Join("../../testdata/source-serif-4", file))
			ids := []uint16{1, 16}

			for _, id := range ids {
				err := source.SetName(id, 0x409, "An Unusually Long Family Name for an Editorial Type Specimen")
				if err != nil {
					t.Fatal(err)
				}
			}

			data, err := fonts.Encode(source)
			if err != nil {
				t.Fatal(err)
			}

			input := filepath.Join(directory, file)
			writeCLIFile(t, input, data)
			inputs = append(inputs, input)
		}

		output := filepath.Join(directory, "pair.png")
		runCLI(t, binary, true, "render", inputs[0], inputs[1], "-o", output)

		checkSpecimenPNG(t, output)
	})

	t.Run("failures preserve files", func(t *testing.T) {
		directory := t.TempDir()
		input := filepath.Join(directory, "primary.ttf")

		data := readCLIFile(t, "../../testdata/source-serif-4/SourceSerif4-Regular.ttf")

		writeCLIFile(t, input, data)

		output := filepath.Join(directory, "mismatch.png")

		_, stderr := runCLI(t, binary, false, "render", input, "../../testdata/regressions/variable/RobotoFlex.ttf", "-o", output)
		if !strings.Contains(stderr, "does not match") {
			t.Fatalf("missing family diagnostic: %s", stderr)
		}

		_, err := os.Stat(output)
		if !os.IsNotExist(err) {
			t.Fatal("failed command published output")
		}

		runCLI(t, binary, false, "render", input, "-o", input)

		if !bytes.Equal(data, readCLIFile(t, input)) {
			t.Fatal("input overwritten")
		}

		runCLI(t, binary, false, "render")
		runCLI(t, binary, false, "render", filepath.Join(directory, "missing.ttf"), "-o", output)

		matches, err := filepath.Glob(filepath.Join(directory, ".fonts-*"))
		if err != nil || len(matches) != 0 {
			t.Fatalf("temporary outputs left behind: %v, %v", matches, err)
		}
	})
}

func checkSpecimenPNG(t *testing.T, path string) {
	t.Helper()

	data := readCLIFile(t, path)

	sheet, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}

	bounds := sheet.Bounds()
	if bounds.Dx() != 1600 || bounds.Dy() < 900 || bounds.Dy() > 4000 {
		t.Fatalf("unexpected dimensions: %v", bounds)
	}

	ink := 0
	safe := image.Rect(88, 32, 1512, bounds.Dy()-32)

	for top := range bounds.Dy() {
		for left := range bounds.Dx() {
			red, green, blue, alpha := sheet.At(left, top).RGBA()
			if alpha != 65535 {
				t.Fatal("non-opaque sheet")
			}

			if red == uint32(specimenPaper.R)*257 && green == uint32(specimenPaper.G)*257 && blue == uint32(specimenPaper.B)*257 {
				continue
			}

			if !image.Pt(left, top).In(safe) {
				t.Fatalf("ink outside safe bounds at %d,%d", left, top)
			}

			if red < 160*257 {
				ink++
			}
		}
	}

	if ink < 10000 {
		t.Fatalf("insufficient visible ink: %d pixels", ink)
	}
}
