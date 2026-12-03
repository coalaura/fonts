package font

import (
	"encoding/binary"
	"fmt"
	"math"
	"strings"
)

// FontSpec describes a new static font. Glyph zero is the .notdef glyph.
// Edit existing fonts instead of recreating them to retain layout and metadata.
type FontSpec struct {
	Flavor     Flavor
	UnitsPerEm uint16
	Family     string
	Style      string
	// Weight and Width default to 400 (700 for a Bold style) and 5.
	Weight     uint16
	Width      uint16
	Glyphs     []Outline
	Advances   []uint16
	Characters map[rune]uint16
	Conversion ConvertOptions
}

// SetOutlines replaces all outlines without changing glyph IDs or character and
// layout mappings. Native hints are removed. Variable fonts require editing
// their native variation tables instead; replacing just their defaults would
// leave incompatible delta topology. The edit is atomic on error.
func (font *Font) SetOutlines(outlines []Outline, options ConvertOptions) (*ConversionReport, error) {
	if font.IsVariable() {
		return nil, fmt.Errorf("%w: replacing variable outline topology", ErrUnsupported)
	}

	if len(outlines) == 0 || len(outlines) != font.GlyphCount() {
		return nil, fmt.Errorf("%w: outline count must match glyph count", ErrInvalid)
	}

	tolerance := options.Tolerance
	if tolerance == 0 {
		tolerance = 0.25
	}

	if tolerance <= 0 || math.IsNaN(tolerance) || math.IsInf(tolerance, 0) {
		return nil, fmt.Errorf("%w: outline tolerance", ErrInvalid)
	}

	values := make([]variableOutline, len(outlines))

	for index, outline := range outlines {
		err := validateOutline(outline)
		if err != nil {
			return nil, fmt.Errorf("glyph %d: %w", index, err)
		}

		values[index] = variableOutline{outline: outline}
	}

	result := font.Clone()
	report := &ConversionReport{}

	hinted, err := font.hasNativeHints()
	if err != nil {
		return nil, err
	}

	report.HintsRemoved = hinted

	if font.flavor == TrueType {
		err = result.installTrueType(values, 0, tolerance)

		report.OutlineApproximation = tolerance
		report.CoordinateQuantization = math.Sqrt(0.5)
	} else {
		err = result.installCFF(values, 0)

		report.CoordinateQuantization = 1.0 / 65536

		names, nameErr := font.GlyphNames()
		if nameErr != nil {
			return nil, nameErr
		}

		report.GlyphNamesRegenerated = len(names) == 0
	}

	if err != nil {
		return nil, err
	}

	approximate, quantized, err := encodingLoss(values, font.flavor, tolerance)
	if err != nil {
		return nil, err
	}

	if !approximate {
		report.OutlineApproximation = 0
	}

	if !quantized {
		report.CoordinateQuantization = 0
	}

	drop := []Tag{"DSIG", "fpgm", "prep", "cvt ", "cvar", "gasp", "LTSH", "hdmx", "VDMX"}

	for _, tag := range drop {
		if font.HasTable(tag) {
			report.DroppedTables = append(report.DroppedTables, tag)
			delete(result.tables, tag)
		}
	}

	err = font.repairPointReferences(result)
	if err != nil {
		return nil, err
	}

	err = result.Validate()
	if err != nil {
		return nil, err
	}

	font.recordLosses(result, report)

	if options.Strict && len(report.Losses) > 0 {
		return report, ErrLossyConversion
	}

	*font = *result

	return report, nil
}

// Create builds a Unicode static OpenType font from cubic outlines. Additional
// layout or application-specific tables can be supplied through SetTable.
func Create(spec FontSpec) (*Font, *ConversionReport, error) {
	if len(spec.Glyphs) < 1 || len(spec.Glyphs) > 65535 || len(spec.Advances) != len(spec.Glyphs) || spec.UnitsPerEm < 16 || spec.UnitsPerEm > 16384 || spec.Family == "" {
		return nil, nil, fmt.Errorf("%w: font specification", ErrInvalid)
	}

	if spec.Flavor == 0 {
		spec.Flavor = TrueType
	}

	if spec.Flavor != TrueType && spec.Flavor != CFF {
		return nil, nil, fmt.Errorf("%w: font flavor", ErrInvalid)
	}

	if spec.Style == "" {
		spec.Style = "Regular"
	}

	font := New(spec.Flavor)

	head := make([]byte, 54)
	binary.BigEndian.PutUint32(head, 0x10000)
	binary.BigEndian.PutUint32(head[4:], 0x10000)
	binary.BigEndian.PutUint32(head[12:], 0x5f0f3cf5)
	binary.BigEndian.PutUint16(head[18:], spec.UnitsPerEm)
	binary.BigEndian.PutUint16(head[46:], 8)
	binary.BigEndian.PutUint16(head[48:], 2)

	font.tables["head"] = head

	font.tables["maxp"] = make([]byte, 6)
	binary.BigEndian.PutUint16(font.tables["maxp"][4:], uint16(len(spec.Glyphs)))

	hhea := make([]byte, 36)
	binary.BigEndian.PutUint32(hhea, 0x10000)
	binary.BigEndian.PutUint16(hhea[4:], spec.UnitsPerEm)
	binary.BigEndian.PutUint16(hhea[6:], uint16(-int16(spec.UnitsPerEm/4)))
	binary.BigEndian.PutUint16(hhea[18:], 1)
	binary.BigEndian.PutUint16(hhea[34:], uint16(len(spec.Glyphs)))

	font.tables["hhea"] = hhea

	hmtx := make([]byte, len(spec.Glyphs)*4)

	for index, advance := range spec.Advances {
		binary.BigEndian.PutUint16(hmtx[index*4:], advance)
	}

	font.tables["hmtx"] = hmtx

	post := make([]byte, 32)
	binary.BigEndian.PutUint32(post, 0x30000)
	binary.BigEndian.PutUint16(post[8:], uint16(-int16(spec.UnitsPerEm/10)))
	binary.BigEndian.PutUint16(post[10:], max(1, spec.UnitsPerEm/20))

	font.tables["post"] = post

	os2 := make([]byte, 96)
	binary.BigEndian.PutUint16(os2, 4)
	binary.BigEndian.PutUint16(os2[4:], 400)
	binary.BigEndian.PutUint16(os2[6:], 5)
	copy(os2[58:], "NONE")
	binary.BigEndian.PutUint16(os2[62:], 0xc0)
	binary.BigEndian.PutUint16(os2[64:], 0xffff)
	binary.BigEndian.PutUint16(os2[68:], spec.UnitsPerEm)
	binary.BigEndian.PutUint16(os2[70:], uint16(-int16(spec.UnitsPerEm/4)))
	binary.BigEndian.PutUint16(os2[74:], spec.UnitsPerEm)
	binary.BigEndian.PutUint16(os2[76:], spec.UnitsPerEm/4)
	binary.BigEndian.PutUint16(os2[92:], 32)
	binary.BigEndian.PutUint16(os2[94:], 1)

	font.tables["OS/2"] = os2
	font.tables["name"] = make([]byte, 6)

	binary.BigEndian.PutUint16(font.tables["name"][4:], 6)

	nameIDs := []uint16{1, 2, 4, 6}
	nameValues := []string{spec.Family, spec.Style, spec.Family + " " + spec.Style, postScriptName(spec.Family, spec.Style)}

	for index, nameID := range nameIDs {
		err := font.SetName(nameID, 0x409, nameValues[index])
		if err != nil {
			return nil, nil, err
		}
	}

	font.tables["cmap"] = make([]byte, 4)

	err := font.SetCharacterMap(spec.Characters)
	if err != nil {
		return nil, nil, err
	}

	if spec.Weight == 0 {
		spec.Weight = 400

		if strings.Contains(strings.ToLower(spec.Style), "bold") {
			spec.Weight = 700
		}
	}

	if spec.Width == 0 {
		spec.Width = 5
	}

	err = font.SetInfo(Info{Family: spec.Family, Subfamily: spec.Style, Weight: spec.Weight, Width: spec.Width, Style: inferredStyle(spec.Style)})
	if err != nil {
		return nil, nil, err
	}

	report, err := font.SetOutlines(spec.Glyphs, spec.Conversion)
	if err != nil {
		return nil, nil, err
	}

	metrics, err := font.Metrics(false)
	if err != nil {
		return nil, nil, err
	}

	err = font.SetMetrics(false, metrics)
	if err != nil {
		return nil, nil, err
	}

	return font, report, nil
}

func validateOutline(outline Outline) error {
	open := false

	for _, segment := range outline.Segments {
		count := 1

		switch segment.Op {
		case MoveTo:
			if open {
				return fmt.Errorf("%w: unclosed contour", ErrInvalid)
			}

			open = true
		case LineTo, CurveTo:
			if !open {
				return fmt.Errorf("%w: segment outside contour", ErrInvalid)
			}

			if segment.Op == CurveTo {
				count = 3
			}
		case ClosePath:
			if !open {
				return fmt.Errorf("%w: unmatched contour closure", ErrInvalid)
			}

			open = false
			count = 0
		default:
			return fmt.Errorf("%w: path operation", ErrInvalid)
		}

		for _, point := range segment.Points[:count] {
			if math.IsNaN(point.X) || math.IsNaN(point.Y) || math.IsInf(point.X, 0) || math.IsInf(point.Y, 0) {
				return fmt.Errorf("%w: non-finite coordinate", ErrInvalid)
			}
		}
	}

	if open {
		return fmt.Errorf("%w: unclosed contour", ErrInvalid)
	}

	return nil
}

func postScriptName(family, style string) string {
	result := make([]byte, 0, min(63, len(family)+len(style)+1))

	for _, character := range family + "-" + style {
		if character >= 'A' && character <= 'Z' || character >= 'a' && character <= 'z' || character >= '0' && character <= '9' || character == '-' {
			result = append(result, byte(character))
			if len(result) == 63 {
				break
			}
		}
	}

	if len(result) == 0 {
		return "Untitled-Regular"
	}

	return string(result)
}
