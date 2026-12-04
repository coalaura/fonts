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
	fontdata "github.com/coalaura/fonts/internal/font"
	"github.com/coalaura/fonts/woff"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/goregular"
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

	t.Run("complete shared repertoire in either order", func(t *testing.T) {
		directory := t.TempDir()
		full := filepath.Join(directory, "full.ttf")
		subset := filepath.Join(directory, "greek.ttf")

		writeCLIFile(t, full, goregular.TTF)
		source := decodeCLIFile(t, full)

		characters, err := source.CharacterMap()
		if err != nil {
			t.Fatal(err)
		}

		greek := make(map[rune]uint16)
		preceding := 0

		for character, glyph := range characters {
			if character >= 0x391 && character <= 0x3c9 {
				greek[character] = glyph
			} else if character < 0x391 && glyph != 0 {
				preceding++
			}
		}

		if preceding <= 96 || len(greek) < 24 {
			t.Fatal("fixture does not exercise characters beyond the display limit")
		}

		err = source.SetCharacterMap(greek)
		if err != nil {
			t.Fatal(err)
		}

		data, err := fonts.Encode(source)
		if err != nil {
			t.Fatal(err)
		}

		writeCLIFile(t, subset, data)

		forward := filepath.Join(directory, "forward.png")
		reverse := filepath.Join(directory, "reverse.png")

		runCLI(t, binary, true, "render", full, subset, "-o", forward)
		runCLI(t, binary, true, "render", subset, full, "-o", reverse)

		checkSpecimenPNG(t, forward)
		checkSpecimenPNG(t, reverse)
	})

	t.Run("Japanese designer credits", func(t *testing.T) {
		directory := t.TempDir()
		source := japaneseLabelFixture(t)
		credits := []string{"\u5c71", "\u5ddd"}
		regions := make([][]byte, 0, len(credits))

		for index, credit := range credits {
			err := source.SetName(9, 0x409, credit)
			if err != nil {
				t.Fatal(err)
			}

			data, err := fonts.Encode(source)
			if err != nil {
				t.Fatal(err)
			}

			input := filepath.Join(directory, string(rune('a'+index))+".ttf")
			output := strings.TrimSuffix(input, ".ttf") + ".png"

			writeCLIFile(t, input, data)
			runCLI(t, binary, true, "render", input)

			checkSpecimenPNG(t, output)

			sheet, err := png.Decode(bytes.NewReader(readCLIFile(t, output)))
			if err != nil {
				t.Fatal(err)
			}

			region := make([]byte, 0, 1424*28)
			visible := 0

			for row := 257; row < 285; row++ {
				for column := specimenMargin; column < specimenRight; column++ {
					red, _, _, _ := sheet.At(column, row).RGBA()
					region = append(region, byte(red>>8))

					if column > specimenMargin+110 && byte(red>>8) != specimenPaper.R {
						visible++
					}
				}
			}

			if visible == 0 {
				t.Fatal("designer has no visible glyphs after the credit prefix")
			}

			regions = append(regions, region)
		}

		if bytes.Equal(regions[0], regions[1]) {
			t.Fatal("different Japanese credits rendered identically")
		}
	})

	t.Run("bounded input", func(t *testing.T) {
		directory := t.TempDir()
		input := filepath.Join(directory, "oversized.ttf")
		output := filepath.Join(directory, "oversized.png")

		file, err := os.Create(input)
		if err != nil {
			t.Fatal(err)
		}

		err = file.Truncate(fontdata.MaxSize + 1)
		closeErr := file.Close()

		if err != nil || closeErr != nil {
			t.Fatalf("oversized fixture: %v, %v", err, closeErr)
		}

		_, stderr := runCLI(t, binary, false, "render", input)
		if !strings.Contains(stderr, fonts.ErrLimit.Error()) || !strings.Contains(stderr, input) {
			t.Fatalf("missing bounded-read diagnostic and path: %s", stderr)
		}

		_, err = os.Stat(output)
		if !os.IsNotExist(err) {
			t.Fatal("oversized input published output")
		}

		matches, err := filepath.Glob(filepath.Join(directory, ".fonts-*"))
		if err != nil || len(matches) != 0 {
			t.Fatalf("partial output left behind: %v, %v", matches, err)
		}
	})
}

func japaneseLabelFixture(t *testing.T) *fonts.Font {
	t.Helper()

	// Straight strokes for mountain and river keep this label fixture self-contained.
	var (
		mountain fonts.Outline
		river    fonts.Outline
	)

	strokes := []image.Rectangle{image.Rect(100, 0, 180, 500), image.Rect(310, 0, 390, 700), image.Rect(520, 0, 600, 500), image.Rect(100, 0, 600, 80)}

	for index, stroke := range strokes {
		segments := []fonts.Segment{
			{Op: fonts.MoveTo, Points: [3]fonts.Vector{{X: float64(stroke.Min.X), Y: float64(stroke.Min.Y)}}},
			{Op: fonts.LineTo, Points: [3]fonts.Vector{{X: float64(stroke.Max.X), Y: float64(stroke.Min.Y)}}},
			{Op: fonts.LineTo, Points: [3]fonts.Vector{{X: float64(stroke.Max.X), Y: float64(stroke.Max.Y)}}},
			{Op: fonts.LineTo, Points: [3]fonts.Vector{{X: float64(stroke.Min.X), Y: float64(stroke.Max.Y)}}},
			{Op: fonts.ClosePath},
		}

		mountain.Segments = append(mountain.Segments, segments...)

		if index < 3 {
			river.Segments = append(river.Segments, segments...)
		}
	}

	spec := fonts.FontSpec{
		Flavor:     fonts.TrueType,
		UnitsPerEm: 1000,
		Family:     "\u5c71\u5ddd",
		Glyphs:     []fonts.Outline{{}, mountain, river},
		Advances:   []uint16{700, 700, 700},
		Characters: map[rune]uint16{'\u5c71': 1, '\u5ddd': 2},
	}

	source, _, err := fonts.Create(spec)
	if err != nil {
		t.Fatal(err)
	}

	err = source.SetName(2, 0x409, "\u5c71\u5ddd")
	if err != nil {
		t.Fatal(err)
	}

	return source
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
