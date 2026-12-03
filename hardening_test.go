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
)

func TestVariableAdvanceAndPhantoms(t *testing.T) {
	source := fixture(t, "testdata/source-serif-4/SourceSerif4Variable-Roman.otf")

	converted, _, err := source.Convert(fonts.TrueType, fonts.ConvertOptions{})
	if err != nil {
		t.Fatal(err)
	}

	mapping, err := source.CharacterMap()
	if err != nil {
		t.Fatal(err)
	}

	coordinates := map[fonts.Tag]float64{"wght": 900, "opsz": 60}

	metrics, err := converted.MetricsAt(false, coordinates)
	if err != nil {
		t.Fatal(err)
	}

	if metrics[mapping['A']].Advance != 624 {
		t.Fatalf("A HVAR advance at wght=900, opsz=60: %v, %v", metrics[mapping['A']], err)
	}

	converted.DeleteTable("HVAR")

	metrics, err = converted.MetricsAt(false, coordinates)
	if err != nil {
		t.Fatal(err)
	}

	if metrics[mapping['A']].Advance != 624 {
		t.Fatalf("A gvar advance at wght=900, opsz=60: %v, %v", metrics[mapping['A']], err)
	}

	head, _ := converted.Table("head")
	if binary.BigEndian.Uint16(head[16:])&2 == 0 {
		t.Fatal("variable TrueType head flag 1 is clear")
	}
}

func TestStrictConversionAndAttachments(t *testing.T) {
	font := rectangleFont(t, 0)

	converted, report, err := font.Convert(fonts.TrueType, fonts.ConvertOptions{Strict: true})
	if err != nil || len(report.Losses) != 0 {
		t.Fatalf("exact unhinted conversion: %v, %+v", err, report)
	}

	signed := font.Clone()

	err = signed.SetTable("DSIG", []byte{0, 0, 0, 1, 0, 0, 0, 0})
	if err != nil {
		t.Fatal(err)
	}

	_, signatureReport, err := signed.Convert(fonts.TrueType, fonts.ConvertOptions{Strict: true})
	if !errors.Is(err, fonts.ErrLossyConversion) || signatureReport == nil || !strings.Contains(strings.Join(signatureReport.Losses, " "), "DSIG") {
		t.Fatalf("signature loss was not reported: %v, %+v", err, signatureReport)
	}

	beforeNames, err := font.GlyphNames()
	if err != nil {
		t.Fatal(err)
	}

	afterNames, err := converted.GlyphNames()
	if err != nil || !reflect.DeepEqual(beforeNames, afterNames) {
		t.Fatalf("glyph names changed: %v", err)
	}

	attachments := []byte{0, 1, 0, 0, 0, 0, 0, 12, 0, 0, 0, 0, 0, 6, 0, 1, 0, 12, 0, 1, 0, 1, 0, 1, 0, 3, 0, 0, 0, 1, 0, 2}

	err = converted.SetTable("GDEF", attachments)
	if err != nil {
		t.Fatal(err)
	}

	restored, report, err := converted.Convert(fonts.CFF, fonts.ConvertOptions{Strict: true})
	if err != nil || len(report.Losses) != 0 {
		t.Fatalf("representable attachments: %v, %+v", err, report)
	}

	data, _ := restored.Table("GDEF")
	if binary.BigEndian.Uint16(data[6:]) == 0 || binary.BigEndian.Uint16(data[24:]) != 3 {
		t.Fatal("representable attachments were removed")
	}

	font = rectangleFont(t, 0.25)

	err = font.SetTable("GDEF", attachments)
	if err != nil {
		t.Fatal(err)
	}

	before, err := fonts.Encode(font)
	if err != nil {
		t.Fatal(err)
	}

	_, report, err = font.Convert(fonts.TrueType, fonts.ConvertOptions{Strict: true})
	if !errors.Is(err, fonts.ErrLossyConversion) || len(report.Losses) == 0 {
		t.Fatalf("strict lossy conversion: %v, %+v", err, report)
	}

	attachmentLoss := false

	for _, loss := range report.Losses {
		attachmentLoss = attachmentLoss || strings.Contains(loss, "GDEF")
	}

	if !attachmentLoss {
		t.Fatal("missing attachment loss report")
	}

	after, err := fonts.Encode(font)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("failed conversion changed the source")
	}
}

func TestMetadataAndDependentTables(t *testing.T) {
	font := rectangleFont(t, -30)
	info := fonts.Info{Family: "Edited Family", Subfamily: "Bold Italic", Weight: 750, Width: 3, Style: fonts.Italic}

	err := font.SetInfo(info)
	if err != nil {
		t.Fatal(err)
	}

	actual, err := font.Info()
	if err != nil || *actual != info {
		t.Fatalf("metadata: %+v, %v", actual, err)
	}

	characters := make(map[rune]uint16, 98)

	for character := rune(32); character < 127; character++ {
		characters[character] = 1
	}

	characters[0x386] = 1
	characters[0xde] = 1
	characters[0x1f600] = 1

	err = font.SetCharacterMap(characters)
	if err != nil {
		t.Fatal(err)
	}

	outline, err := font.Outline(1, nil)
	if err != nil {
		t.Fatal(err)
	}

	_, err = font.SetOutlines([]fonts.Outline{{}, *outline}, fonts.ConvertOptions{})
	if err != nil {
		t.Fatal(err)
	}

	metrics, err := font.Metrics(false)
	if err != nil || metrics[1].Bearing != -30 {
		t.Fatalf("CFF outline bearing: %v, %v", metrics, err)
	}

	header, _ := font.Table("hhea")
	if int16(binary.BigEndian.Uint16(header[12:])) != -30 || int16(binary.BigEndian.Uint16(header[14:])) != 230 || int16(binary.BigEndian.Uint16(header[16:])) != 370 {
		t.Fatalf("metric extrema: %x", header[10:18])
	}

	os2, _ := font.Table("OS/2")
	if binary.BigEndian.Uint16(os2[64:]) != 32 || binary.BigEndian.Uint16(os2[66:]) != 0xffff || binary.BigEndian.Uint32(os2[42:])&0x81 != 0x81 || binary.BigEndian.Uint32(os2[46:])&(1<<25) == 0 {
		t.Fatal("incorrect OS/2 character ranges")
	}

	if binary.BigEndian.Uint32(os2[78:])&9 != 9 || binary.BigEndian.Uint16(os2[62:])&0x61 != 0x21 {
		t.Fatal("incorrect OS/2 code pages or style flags")
	}

	head, _ := font.Table("head")
	if binary.BigEndian.Uint16(head[44:])&3 != 3 {
		t.Fatal("head style does not match OS/2")
	}

	python := independentTool(t, "PYTHON", "python3")
	ots := independentTool(t, "OTS_SANITIZE", "ots-sanitize")

	data, err := fonts.Encode(font)
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "edited.otf")
	writeTestFile(t, path, data)

	runIndependent(t, python, "testdata/check_edits.py", path)
	runIndependent(t, ots, path, path+".sanitized")
}

func TestStructuredLayout(t *testing.T) {
	font := fixture(t, "testdata/fraunces/Fraunces-Variable.ttf")

	layout, err := font.Layout("GSUB")
	if err != nil {
		t.Fatal(err)
	}

	if len(layout.VariationRecords) != 2 || len(layout.VariationRecords[0].Conditions) != 3 || layout.VariationRecords[1].Conditions[0].AxisIndex != 3 || layout.VariationRecords[1].Conditions[0].Maximum != -0.510009765625 {
		t.Fatalf("feature variation conditions: %+v", layout.VariationRecords)
	}

	substitution := layout.VariationRecords[0].Substitutions[0]
	if substitution.FeatureIndex != 2 || !reflect.DeepEqual(substitution.LookupIndices, []uint16{3}) {
		t.Fatalf("feature substitution: %+v", substitution)
	}

	font = fixture(t, "testdata/source-serif-4/SourceSerif4-Regular.otf")

	layout, err = font.Layout("GSUB")
	if err != nil {
		t.Fatal(err)
	}

	ligatures := collectLayoutBodies(layout.Lookups[12].Bodies, "Ligature")
	if len(ligatures) == 0 || layoutValue(ligatures[0], "LigGlyph") != 824 || layoutValue(ligatures[0], "Component") != 781 {
		t.Fatalf("ligature body: %+v", ligatures)
	}
}

func rectangleFont(t *testing.T, left float64) *fonts.Font {
	t.Helper()

	outline := fonts.Outline{Segments: []fonts.Segment{
		{Op: fonts.MoveTo, Points: [3]fonts.Vector{{X: left, Y: 20}}},
		{Op: fonts.LineTo, Points: [3]fonts.Vector{{X: left + 400, Y: 20}}},
		{Op: fonts.LineTo, Points: [3]fonts.Vector{{X: left + 400, Y: 720}}},
		{Op: fonts.LineTo, Points: [3]fonts.Vector{{X: left, Y: 720}}},
		{Op: fonts.ClosePath},
	}}

	spec := fonts.FontSpec{
		Flavor:     fonts.CFF,
		UnitsPerEm: 1000,
		Family:     "Regression",
		Glyphs:     []fonts.Outline{{}, outline},
		Advances:   []uint16{500, 600},
		Characters: map[rune]uint16{'A': 1},
	}

	font, _, err := fonts.Create(spec)
	if err != nil {
		t.Fatal(err)
	}

	return font
}

func collectLayoutBodies(bodies []fonts.LayoutBody, kind string) []fonts.LayoutBody {
	var result []fonts.LayoutBody

	for _, body := range bodies {
		if body.Kind == kind {
			result = append(result, body)
		}

		for _, field := range body.Fields {
			result = append(result, collectLayoutBodies(field.Tables, kind)...)
		}
	}

	return result
}

func layoutValue(body fonts.LayoutBody, name string) int32 {
	for _, field := range body.Fields {
		if field.Name == name && len(field.Values) > 0 {
			return field.Values[0]
		}
	}

	return -1
}
