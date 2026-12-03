package fonts_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coalaura/fonts"
	"github.com/coalaura/fonts/otf"
	"github.com/coalaura/fonts/woff2"
)

func TestIndependentLargeVariableFonts(t *testing.T) {
	ots := independentTool(t, "OTS_SANITIZE", "ots-sanitize")
	google := independentTool(t, "WOFF2_DECOMPRESS", "woff2_decompress")
	python := independentTool(t, "PYTHON", "python3")
	names := []string{"Recursive", "RobotoFlex"}

	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join("testdata", "regressions", "variable", name+".ttf")
			source := fixture(t, path)

			converted, _, err := source.Convert(fonts.CFF, fonts.ConvertOptions{})
			if err != nil {
				t.Fatal(err)
			}

			if !converted.HasTable("CFF2") {
				t.Fatal("variable outlines were not encoded as CFF2")
			}

			plain, err := otf.Encode(converted)
			if err != nil {
				t.Fatal(err)
			}

			if name == "Recursive" && len(plain) >= 26674864 {
				t.Fatalf("Recursive OTF size %d must be below v0.1.0 (26674864)", len(plain))
			}

			compressed, err := woff2.Encode(converted)
			if err != nil {
				t.Fatal(err)
			}

			directory := t.TempDir()
			otfPath := filepath.Join(directory, "font.otf")
			woffPath := filepath.Join(directory, "font.woff2")

			writeTestFile(t, otfPath, plain)
			writeTestFile(t, woffPath, compressed)

			runIndependent(t, ots, otfPath, filepath.Join(directory, "sanitized-otf.otf"))
			runIndependent(t, ots, woffPath, filepath.Join(directory, "sanitized-woff.otf"))
			runIndependent(t, google, woffPath)
			runIndependent(t, python, "testdata/check_cff2.py", path, otfPath)
			runIndependent(t, python, "testdata/check_cff2.py", path, filepath.Join(directory, "font.ttf"))
		})
	}
}

func TestMetadataPreservesLegacyNames(t *testing.T) {
	font := fixture(t, "testdata/regressions/static/OpenSans-SemiBold.ttf")

	names, err := font.Names()
	if err != nil {
		t.Fatal(err)
	}

	values := make(map[uint16]string)

	for _, record := range names.Records {
		if record.PlatformID == 3 && record.LanguageID == 0x409 {
			values[record.NameID], err = record.Text()
			if err != nil {
				t.Fatal(err)
			}
		}
	}

	if values[1] != "Open Sans SemiBold" || values[2] != "Regular" || values[16] != "Open Sans" || values[17] != "SemiBold" {
		t.Fatalf("fixture does not contain distinct legacy and typographic names: %v", values)
	}

	original, _ := font.Table("name")

	info, err := font.Info()
	if err != nil {
		t.Fatal(err)
	}

	err = font.SetInfo(*info)
	if err != nil {
		t.Fatal(err)
	}

	roundTrip, _ := font.Table("name")
	if !bytes.Equal(original, roundTrip) {
		t.Fatal("metadata round-trip changed naming records")
	}

	info.Weight = 650

	err = font.SetInfo(*info)
	if err != nil {
		t.Fatal(err)
	}

	edited, _ := font.Table("name")
	if !bytes.Equal(original, edited) {
		t.Fatal("weight-only edit changed naming records")
	}

	actual, err := font.Info()
	if err != nil || actual.Weight != 650 {
		t.Fatalf("weight edit failed: %+v, %v", actual, err)
	}
}

func TestCSSStyleDetection(t *testing.T) {
	font := fixture(t, "testdata/regressions/static/OpenSans-SemiBold.ttf")

	versions := []uint16{3, 4, 5}
	selections := []uint16{0, 1, 0x200, 0x201}

	for _, version := range versions {
		for _, selection := range selections {
			os2, _ := font.Table("OS/2")
			binary.BigEndian.PutUint16(os2, version)
			binary.BigEndian.PutUint16(os2[62:], selection)

			font.SetTable("OS/2", os2)

			info, err := font.Info()
			if err != nil {
				t.Fatal(err)
			}

			expected := fonts.Upright

			if selection&1 != 0 {
				expected = fonts.Italic
			}

			if version >= 4 && selection&0x200 != 0 {
				expected = fonts.Oblique
			}

			if info.Style != expected {
				t.Fatalf("OS/2 v%d selection %#x: style %d, want %d", version, selection, info.Style, expected)
			}
		}
	}
}

func TestSingleContourStarFill(t *testing.T) {
	outline := fonts.Outline{Segments: []fonts.Segment{
		{Op: fonts.MoveTo, Points: [3]fonts.Vector{{X: 500, Y: 900}}},
		{Op: fonts.LineTo, Points: [3]fonts.Vector{{X: 735, Y: 176}}},
		{Op: fonts.LineTo, Points: [3]fonts.Vector{{X: 120, Y: 624}}},
		{Op: fonts.LineTo, Points: [3]fonts.Vector{{X: 880, Y: 624}}},
		{Op: fonts.LineTo, Points: [3]fonts.Vector{{X: 265, Y: 176}}},
		{Op: fonts.ClosePath},
	}}

	font, _, err := fonts.Create(fonts.FontSpec{Flavor: fonts.TrueType, UnitsPerEm: 1000, Family: "Star", Style: "Regular", Glyphs: []fonts.Outline{{}, outline}, Advances: []uint16{1000, 1000}, Characters: map[rune]uint16{'A': 1}})
	if err != nil {
		t.Fatal(err)
	}

	converted, report, err := font.Convert(fonts.CFF, fonts.ConvertOptions{})
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(strings.Join(report.Losses, " "), "filled-geometry") {
		t.Fatalf("self-intersection fill loss not reported: %+v", report)
	}

	_, strictReport, err := font.Convert(fonts.CFF, fonts.ConvertOptions{Strict: true})
	if !errors.Is(err, fonts.ErrLossyConversion) || !strings.Contains(strings.Join(strictReport.Losses, " "), "filled-geometry") {
		t.Fatalf("strict mode did not reject uncertain star fill: %v, %+v", err, strictReport)
	}

	source, err := fonts.Encode(font)
	if err != nil {
		t.Fatal(err)
	}

	output, err := otf.Encode(converted)
	if err != nil {
		t.Fatal(err)
	}

	directory := t.TempDir()
	sourcePath := filepath.Join(directory, "star.ttf")
	outputPath := filepath.Join(directory, "star.otf")

	writeTestFile(t, sourcePath, source)
	writeTestFile(t, outputPath, output)

	python := independentTool(t, "PYTHON", "python3")
	runIndependent(t, python, "testdata/check_star_fill.py", sourcePath, outputPath)
}
