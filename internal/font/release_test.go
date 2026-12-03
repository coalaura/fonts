package font

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"reflect"
	"slices"
	"testing"
)

func TestSharedGDEFAttachmentRecords(t *testing.T) {
	rectangle := Outline{Segments: []Segment{
		{Op: MoveTo, Points: [3]Vector{{X: 0, Y: 0}}},
		{Op: LineTo, Points: [3]Vector{{X: 0, Y: 200}}},
		{Op: LineTo, Points: [3]Vector{{X: 200, Y: 200}}},
		{Op: LineTo, Points: [3]Vector{{X: 200, Y: 0}}},
		{Op: ClosePath},
	}}

	triangle := Outline{Segments: []Segment{
		{Op: MoveTo, Points: [3]Vector{{X: 0, Y: 0}}},
		{Op: LineTo, Points: [3]Vector{{X: 100, Y: 200}}},
		{Op: LineTo, Points: [3]Vector{{X: 200, Y: 0}}},
		{Op: ClosePath},
	}}

	source, _, err := Create(FontSpec{Flavor: TrueType, UnitsPerEm: 1000, Family: "Attachments", Style: "Regular", Glyphs: []Outline{{}, rectangle, triangle}, Advances: []uint16{300, 300, 300}})
	if err != nil {
		t.Fatal(err)
	}

	err = source.installGlyphNames([]string{".notdef", "rectangle", "triangle"})
	if err != nil {
		t.Fatal(err)
	}

	words := []uint16{1, 0, 0, 12, 0, 0, 8, 2, 16, 16, 1, 2, 1, 2, 2, 0, 1}
	data := make([]byte, 0, len(words)*2)

	for _, word := range words {
		data = binary.BigEndian.AppendUint16(data, word)
	}

	source.SetTable("GDEF", data)

	target, report, err := source.Convert(CFF, ConvertOptions{Strict: true})
	if err != nil {
		t.Fatalf("conversion: %v, report: %+v", err, report)
	}

	unchanged, _ := source.Table("GDEF")
	if !bytes.Equal(unchanged, data) {
		t.Fatal("source attachment indices changed")
	}

	output, _ := target.Table("GDEF")
	list := int(binary.BigEndian.Uint16(output[6:]))

	first := binary.BigEndian.Uint16(output[list+4:])
	second := binary.BigEndian.Uint16(output[list+6:])

	if first == second {
		t.Fatal("different remapped indices still share an AttachPoint record")
	}

	for glyphID := uint16(1); glyphID <= 2; glyphID++ {
		native, glyphErr := source.TrueTypeGlyph(glyphID)
		if glyphErr != nil {
			t.Fatal(glyphErr)
		}

		outline, outlineErr := target.Outline(glyphID, nil)
		if outlineErr != nil {
			t.Fatal(outlineErr)
		}

		points := make([]Vector, 0, len(outline.Segments))

		for _, segment := range outline.Segments {
			if segment.Op != ClosePath {
				points = append(points, segment.Points[0])
			}
		}

		record := list + int(binary.BigEndian.Uint16(output[list+4+int(glyphID-1)*2:]))
		if binary.BigEndian.Uint16(output[record:]) != 2 {
			t.Fatal("attachment count changed")
		}

		actual := make([]Vector, 2)

		for index := range actual {
			point := binary.BigEndian.Uint16(output[record+2+index*2:])
			actual[index] = points[point]
		}

		expected := []Vector{{X: float64(native.Points[0].X), Y: float64(native.Points[0].Y)}, {X: float64(native.Points[1].X), Y: float64(native.Points[1].Y)}}

		for _, point := range expected {
			if !slices.Contains(actual, point) {
				t.Fatalf("glyph %d attachment moved: got %v, want %v", glyphID, actual, expected)
			}
		}
	}
}

func TestNoVariationMetricIndex(t *testing.T) {
	data, err := os.ReadFile("../../testdata/source-serif-4/SourceSerif4Variable-Roman.ttf")
	if err != nil {
		t.Fatal(err)
	}

	// Extract tables without importing SFNT (which imports this package).
	tables := make(map[Tag][]byte)
	count := int(binary.BigEndian.Uint16(data[4:]))

	for index := range count {
		record := data[12+index*16:]
		offset := int(binary.BigEndian.Uint32(record[8:]))
		length := int(binary.BigEndian.Uint32(record[12:]))
		tables[Tag(record[:4])] = data[offset : offset+length]
	}

	font := FromTables(TrueType, tables)
	original, _ := font.Table("HVAR")
	storeOffset := int(binary.BigEndian.Uint32(original[4:]))
	verticalCases := []bool{false, true}

	for _, vertical := range verticalCases {
		metrics, metricErr := font.Metrics(false)
		if metricErr != nil {
			t.Fatal(metricErr)
		}

		tag := Tag("HVAR")

		if vertical {
			tag = "VVAR"
			font.SetTable("vhea", font.tables["hhea"])
			font.SetTable("vmtx", font.tables["hmtx"])
		}

		header := make([]byte, 24)
		binary.BigEndian.PutUint32(header, 0x10000)
		binary.BigEndian.PutUint32(header[4:], 24)
		header = append(header, original[storeOffset:]...)
		binary.BigEndian.PutUint32(header[8:], uint32(len(header)))
		header = append(header, 0, 0x3f, 0, 1, 0xff, 0xff, 0xff, 0xff)

		font.SetTable(tag, header)

		instance, instanceErr := font.MetricsAt(vertical, map[Tag]float64{"wght": 900, "opsz": 60})
		if instanceErr != nil {
			t.Fatal(instanceErr)
		}

		for index, metric := range metrics {
			if instance[index].Advance != metric.Advance {
				t.Fatalf("%s sentinel varied glyph %d", tag, index)
			}
		}

		store, storeErr := font.metricStore(tag)
		if storeErr != nil {
			t.Fatal(storeErr)
		}

		for _, region := range store.regions {
			delta, deltaErr := metricDelta(header, store, 1, 8, region)
			if deltaErr != nil || delta != 0 {
				t.Fatalf("conversion delta for sentinel: %g, %v", delta, deltaErr)
			}
		}
	}
}

func TestMetadataAxisDefaults(t *testing.T) {
	font, _, err := Create(FontSpec{Flavor: TrueType, UnitsPerEm: 1000, Family: "Axes", Style: "Regular", Glyphs: []Outline{{}}, Advances: []uint16{500}})
	if err != nil {
		t.Fatal(err)
	}

	font = font.Clone()
	tags := []Tag{"wdth", "ital", "slnt"}

	for _, tag := range tags {
		fvar := make([]byte, 36)
		binary.BigEndian.PutUint32(fvar, 0x10000)
		binary.BigEndian.PutUint16(fvar[4:], 16)
		binary.BigEndian.PutUint16(fvar[6:], 2)
		binary.BigEndian.PutUint16(fvar[8:], 1)
		binary.BigEndian.PutUint16(fvar[10:], 20)
		binary.BigEndian.PutUint16(fvar[14:], 8)
		copy(fvar[16:], tag)

		if tag == "wdth" {
			binary.BigEndian.PutUint32(fvar[20:], 50<<16)
			binary.BigEndian.PutUint32(fvar[24:], 100<<16)
			binary.BigEndian.PutUint32(fvar[28:], 200<<16)
		} else {
			binary.BigEndian.PutUint32(fvar[28:], 1<<16)
		}

		font.SetTable("fvar", fvar)

		before := font.Clone()
		info := Info{Family: "Axes", Subfamily: "Regular", Weight: 400, Width: 5, Style: Upright}

		switch tag {
		case "wdth":
			info.Width = 3
		case "ital":
			info.Style = Italic
		case "slnt":
			info.Style = Oblique
		}

		err = font.SetInfo(info)
		if !errors.Is(err, ErrInvalid) || !reflect.DeepEqual(before, font) {
			t.Fatalf("conflicting %s edit not rejected atomically: %v", tag, err)
		}
	}
}
