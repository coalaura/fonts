package fonts_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/coalaura/fonts"
	"github.com/coalaura/fonts/woff2"
)

func TestIntegrationFontToolsVersion(t *testing.T) {
	independentTool(t, "PYTHON", "python3")
}

func TestVariableSetterInvariants(t *testing.T) {
	font := fixture(t, "testdata/source-serif-4/SourceSerif4Variable-Roman.ttf")

	metrics, err := font.Metrics(false)
	if err != nil {
		t.Fatal(err)
	}

	err = font.SetMetrics(false, metrics)
	if err != nil {
		t.Fatal(err)
	}

	head, _ := font.Table("head")
	if binary.BigEndian.Uint16(head[16:])&2 == 0 {
		t.Fatal("SetMetrics cleared required variable head flag")
	}

	before := font.Clone()
	metrics[1].Bearing++

	err = font.SetMetrics(false, metrics)
	if !errors.Is(err, fonts.ErrInvalid) || !reflect.DeepEqual(before, font) {
		t.Fatalf("invalid bearing edit was not rejected atomically: %v", err)
	}

	info, err := font.Info()
	if err != nil {
		t.Fatal(err)
	}

	info.Weight = 700

	err = font.SetInfo(*info)
	if !errors.Is(err, fonts.ErrInvalid) || !reflect.DeepEqual(before, font) {
		t.Fatalf("conflicting weight edit was not rejected atomically: %v", err)
	}

	info.Weight = 400
	info.Family = "Renamed Variable Family"

	err = font.SetInfo(*info)
	if err != nil {
		t.Fatal(err)
	}
}

func TestHorizontalMetricsIndependentOfVerticalOrigins(t *testing.T) {
	font := fixture(t, "testdata/source-serif-4/SourceSerif4Variable-Roman.otf")
	coordinates := map[fonts.Tag]float64{"wght": 900, "opsz": 60}

	before, err := font.MetricsAt(false, coordinates)
	if err != nil {
		t.Fatal(err)
	}

	header, _ := font.Table("hhea")
	font.SetTable("vhea", header)

	metrics, _ := font.Table("hmtx")
	font.SetTable("vmtx", metrics)

	font.DeleteTable("VORG")
	font.SetTable("VVAR", []byte{0})

	after, err := font.MetricsAt(false, coordinates)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("horizontal metrics depend on vertical data: %v", err)
	}
}

func TestWOFFPrivateDataEndsAtEOF(t *testing.T) {
	font := fixture(t, "testdata/source-serif-4/SourceSerif4-Regular.ttf")

	for length := 1; length <= 7; length++ {
		private := bytes.Repeat([]byte{0x5a}, length)
		font.SetWOFFMetadata([]byte("<metadata version=\"1.0\"/>"), private)

		encoded, err := woff2.Encode(font)
		if err != nil {
			t.Fatal(err)
		}

		offset := int(binary.BigEndian.Uint32(encoded[40:]))
		if offset%4 != 0 || offset+length != len(encoded) || !bytes.Equal(encoded[offset:], private) {
			t.Fatalf("private length %d has incorrect padding", length)
		}

		decoded, err := woff2.Decode(encoded)
		if err != nil {
			t.Fatal(err)
		}

		_, restored := decoded.WOFFMetadata()
		if !bytes.Equal(private, restored) {
			t.Fatal("private data changed")
		}
	}
}

func TestFilledOverlapConversion(t *testing.T) {
	outline := rectangleOutline(100, 100, 500, 500)
	second := rectangleOutline(300, 100, 700, 500)

	outline.Segments = append(outline.Segments, second.Segments...)

	font, _, err := fonts.Create(fonts.FontSpec{Flavor: fonts.TrueType, UnitsPerEm: 1000, Family: "Overlap", Style: "Regular", Glyphs: []fonts.Outline{{}, outline}, Advances: []uint16{800, 800}, Characters: map[rune]uint16{'A': 1}})
	if err != nil {
		t.Fatal(err)
	}

	post := make([]byte, 38)
	binary.BigEndian.PutUint32(post, 0x20000)
	binary.BigEndian.PutUint16(post[32:], 2)
	binary.BigEndian.PutUint16(post[36:], 36)

	font.SetTable("post", post)

	converted, report, err := font.Convert(fonts.CFF, fonts.ConvertOptions{Strict: true})
	if err != nil {
		t.Fatalf("exact rectangle overlap removal: %v, %+v", err, report)
	}

	source, err := fonts.Encode(font)
	if err != nil {
		t.Fatal(err)
	}

	output, err := fonts.Encode(converted)
	if err != nil {
		t.Fatal(err)
	}

	directory := t.TempDir()
	sourcePath := filepath.Join(directory, "source.ttf")
	outputPath := filepath.Join(directory, "output.otf")

	writeTestFile(t, sourcePath, source)
	writeTestFile(t, outputPath, output)

	python := independentTool(t, "PYTHON", "python3")
	runIndependent(t, python, "testdata/check_fill.py", sourcePath, outputPath)

	outline.Segments[1] = fonts.Segment{Op: fonts.CurveTo, Points: [3]fonts.Vector{{X: 100, Y: 200}, {X: 100, Y: 400}, {X: 100, Y: 500}}}

	_, err = font.SetOutlines([]fonts.Outline{{}, outline}, fonts.ConvertOptions{})
	if err != nil {
		t.Fatal(err)
	}

	_, report, err = font.Convert(fonts.CFF, fonts.ConvertOptions{})
	if err != nil || !strings.Contains(strings.Join(report.Losses, " "), "filled-geometry") {
		t.Fatalf("unresolved overlapping fill loss was not reported: %v, %+v", err, report)
	}

	_, _, err = font.Convert(fonts.CFF, fonts.ConvertOptions{Strict: true})
	if !errors.Is(err, fonts.ErrLossyConversion) {
		t.Fatalf("strict unresolved overlap conversion: %v", err)
	}
}

func rectangleOutline(left, bottom, right, top float64) fonts.Outline {
	return fonts.Outline{Segments: []fonts.Segment{
		{Op: fonts.MoveTo, Points: [3]fonts.Vector{{X: left, Y: bottom}}},
		{Op: fonts.LineTo, Points: [3]fonts.Vector{{X: left, Y: top}}},
		{Op: fonts.LineTo, Points: [3]fonts.Vector{{X: right, Y: top}}},
		{Op: fonts.LineTo, Points: [3]fonts.Vector{{X: right, Y: bottom}}},
		{Op: fonts.ClosePath},
	}}
}
