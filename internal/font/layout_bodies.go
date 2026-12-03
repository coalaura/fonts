package font

import (
	"encoding/binary"
	"fmt"
	"math/bits"
)

// LayoutBody is an owned, structured OpenType lookup subtable or nested record.
// Kind and field names follow the OpenType specification (SingleSubst,
// LigatureSet, PairPos, Coverage, Anchor, etc.). Offsets are resolved to Tables;
// signed values are sign-extended. Editing this snapshot does not edit the font.
type LayoutBody struct {
	Kind   string
	Format uint16
	Fields []LayoutField
}

type LayoutField struct {
	Name   string
	Values []int32
	Tables []LayoutBody
}

type layoutBodyReader struct {
	data      []byte
	position  int
	err       error
	remaining int
}

func (reader *layoutBodyReader) word() uint16 {
	if reader.position < 0 || reader.position > len(reader.data)-2 || reader.remaining <= 0 {
		reader.err = fmt.Errorf("%w: lookup body bounds or complexity", ErrInvalid)

		return 0
	}

	value := binary.BigEndian.Uint16(reader.data[reader.position:])

	reader.position += 2
	reader.remaining--

	return value
}

func (reader *layoutBodyReader) long() int {
	high := uint32(reader.word())

	value := high<<16 | uint32(reader.word())
	if value > MaxSize {
		reader.err = ErrInvalid

		return MaxSize + 1
	}

	return int(value)
}

func (reader *layoutBodyReader) words(count int) []int32 {
	if count < 0 || count > reader.remaining || count > (len(reader.data)-reader.position)/2 {
		reader.err = ErrInvalid

		return nil
	}

	values := make([]int32, count)

	for index := range values {
		values[index] = int32(reader.word())
	}

	return values
}

func (reader *layoutBodyReader) child(kind string, offset, depth, first, second int) LayoutBody {
	saved := reader.position
	result := reader.body(kind, offset, depth+1, first, second)
	reader.position = saved

	return result
}

func (reader *layoutBodyReader) offsets(kind string, base, count, depth, first, second int) []LayoutBody {
	offsets := reader.words(count)
	result := make([]LayoutBody, len(offsets))

	for index, offset := range offsets {
		if offset != 0 {
			result[index] = reader.child(kind, base+int(offset), depth, first, second)
		}
	}

	return result
}

func (reader *layoutBodyReader) value(format uint16, base, depth int) LayoutBody {
	result := LayoutBody{Kind: "ValueRecord"}

	if format&0xff00 != 0 {
		reader.err = ErrInvalid

		return result
	}

	names := []string{"XPlacement", "YPlacement", "XAdvance", "YAdvance", "XPlaDevice", "YPlaDevice", "XAdvDevice", "YAdvDevice"}

	for index, name := range names {
		if format&(1<<uint(index)) == 0 {
			continue
		}

		value := reader.word()

		if index < 4 {
			addLayoutValue(&result, name, int32(int16(value)))
		} else if value != 0 {
			addLayoutTables(&result, name, []LayoutBody{reader.child("Device", base+int(value), depth, 0, 0)})
		}
	}

	return result
}

func (reader *layoutBodyReader) body(kind string, base, depth, first, second int) LayoutBody {
	result := LayoutBody{Kind: kind}

	if reader.err != nil {
		return result
	}

	if depth > 16 || base < 0 || base > len(reader.data)-2 {
		reader.err = ErrInvalid

		return result
	}

	reader.position = base

	switch kind {
	case "Coverage":
		result.Format = reader.word()
		count := int(reader.word())

		switch result.Format {
		case 1:
			addLayoutWords(&result, "GlyphArray", reader.words(count))
		case 2:
			addLayoutWords(&result, "RangeRecords", reader.words(count*3))
		default:
			reader.err = ErrInvalid
		}
	case "ClassDef":
		result.Format = reader.word()

		switch result.Format {
		case 1:
			addLayoutValue(&result, "StartGlyph", int32(reader.word()))
			count := int(reader.word())
			addLayoutWords(&result, "ClassValueArray", reader.words(count))
		case 2:
			count := int(reader.word())
			addLayoutWords(&result, "ClassRangeRecords", reader.words(count*3))
		default:
			reader.err = ErrInvalid
		}
	case "Device":
		start := reader.word()
		end := reader.word()

		result.Format = reader.word()
		if result.Format == 0x8000 {
			addLayoutValue(&result, "DeltaSetOuterIndex", int32(start))
			addLayoutValue(&result, "DeltaSetInnerIndex", int32(end))
		} else if result.Format >= 1 && result.Format <= 3 && end >= start {
			addLayoutValue(&result, "StartSize", int32(start))

			count := int(end-start) + 1
			width := uint(1) << result.Format
			packed := reader.words((count*int(width) + 15) / 16)

			if reader.err != nil {
				return result
			}

			values := make([]int32, count)

			for index := range values {
				shift := 16 - width - uint(index)*width%16
				value := uint32(packed[uint(index)*width/16]) >> shift & ((1 << width) - 1)
				values[index] = int32(value<<(32-width)) >> (32 - width)
			}

			addLayoutWords(&result, "DeltaValues", values)
		} else {
			reader.err = ErrInvalid
		}
	case "Anchor":
		result.Format = reader.word()

		addLayoutValue(&result, "XCoordinate", int32(int16(reader.word())))
		addLayoutValue(&result, "YCoordinate", int32(int16(reader.word())))

		if result.Format == 2 {
			addLayoutValue(&result, "AnchorPoint", int32(reader.word()))
		} else if result.Format == 3 {
			addLayoutTables(&result, "DeviceTables", reader.offsets("Device", base, 2, depth, 0, 0))
		} else if result.Format != 1 {
			reader.err = ErrInvalid
		}
	case "Sequence", "AlternateSet":
		count := int(reader.word())
		addLayoutWords(&result, "Glyphs", reader.words(count))
	case "LigatureSet":
		count := int(reader.word())

		addLayoutTables(&result, "Ligatures", reader.offsets("Ligature", base, count, depth, 0, 0))
	case "Ligature":
		addLayoutValue(&result, "LigGlyph", int32(reader.word()))

		count := int(reader.word())
		if count < 1 {
			reader.err = ErrInvalid

			return result
		}

		addLayoutWords(&result, "Component", reader.words(count-1))
	case "PairSet":
		count := int(reader.word())
		values := make([]LayoutBody, 0, min(count, reader.remaining))

		for range count {
			if reader.err != nil {
				break
			}

			pair := LayoutBody{Kind: "PairValueRecord"}

			addLayoutValue(&pair, "SecondGlyph", int32(reader.word()))
			addLayoutTables(&pair, "Value1", []LayoutBody{reader.value(uint16(first), base, depth)})
			addLayoutTables(&pair, "Value2", []LayoutBody{reader.value(uint16(second), base, depth)})

			values = append(values, pair)
		}

		addLayoutTables(&result, "PairValueRecords", values)
	case "MarkArray":
		count := int(reader.word())
		values := make([]LayoutBody, 0, min(count, reader.remaining))

		for range count {
			if reader.err != nil {
				break
			}

			mark := LayoutBody{Kind: "MarkRecord"}
			addLayoutValue(&mark, "Class", int32(reader.word()))

			offset := int(reader.word())
			if offset != 0 {
				addLayoutTables(&mark, "MarkAnchor", []LayoutBody{reader.child("Anchor", base+offset, depth, 0, 0)})
			}

			values = append(values, mark)
		}

		addLayoutTables(&result, "MarkRecords", values)
	case "BaseArray", "Mark2Array", "LigatureAttach":
		count := int(reader.word())
		if first < 0 || count != 0 && first > reader.remaining/count {
			reader.err = ErrLimit

			return result
		}

		addLayoutValue(&result, "ClassCount", int32(first))
		addLayoutValue(&result, "Count", int32(count))
		addLayoutTables(&result, "Anchors", reader.offsets("Anchor", base, count*first, depth, 0, 0))
	case "LigatureArray":
		count := int(reader.word())
		addLayoutTables(&result, "LigatureAttach", reader.offsets("LigatureAttach", base, count, depth, first, 0))
	case "ContextRuleSet", "ChainRuleSet":
		count := int(reader.word())
		rule := "ContextRule"

		if kind == "ChainRuleSet" {
			rule = "ChainRule"
		}

		addLayoutTables(&result, "Rules", reader.offsets(rule, base, count, depth, 0, 0))
	case "ContextRule":
		count := int(reader.word())
		records := int(reader.word())

		addLayoutWords(&result, "Input", reader.words(count-1))
		addLayoutWords(&result, "LookupRecords", reader.words(records*2))
	case "ChainRule":
		count := int(reader.word())
		addLayoutWords(&result, "Backtrack", reader.words(count))

		count = int(reader.word())
		addLayoutWords(&result, "Input", reader.words(count-1))

		count = int(reader.word())
		addLayoutWords(&result, "LookAhead", reader.words(count))

		count = int(reader.word())
		addLayoutWords(&result, "LookupRecords", reader.words(count*2))
	default:
		reader.lookup(&result, base, depth)
	}

	return result
}

func (reader *layoutBodyReader) lookup(result *LayoutBody, base, depth int) {
	result.Format = reader.word()
	if result.Kind == "ExtensionSubst" || result.Kind == "ExtensionPos" {
		typeID := reader.word()
		offset := reader.long()

		tag := Tag("GSUB")

		if result.Kind == "ExtensionPos" {
			tag = "GPOS"
		}

		kind := layoutKind(tag, typeID)
		if result.Format != 1 || kind == "" || kind == result.Kind {
			reader.err = ErrInvalid

			return
		}

		addLayoutTables(result, "Extension", []LayoutBody{reader.child(kind, base+offset, depth, 0, 0)})

		return
	}

	if result.Kind == "ContextSubst" || result.Kind == "ContextPos" || result.Kind == "ChainContextSubst" || result.Kind == "ChainContextPos" {
		reader.context(result, base, depth)

		return
	}

	coverage := int(reader.word())
	addLayoutTables(result, "Coverage", []LayoutBody{reader.child("Coverage", base+coverage, depth, 0, 0)})

	switch result.Kind {
	case "SingleSubst":
		switch result.Format {
		case 1:
			addLayoutValue(result, "DeltaGlyphID", int32(int16(reader.word())))
		case 2:
			count := int(reader.word())
			addLayoutWords(result, "Substitute", reader.words(count))
		default:
			reader.err = ErrInvalid
		}
	case "MultipleSubst", "AlternateSubst", "LigatureSubst":
		if result.Format != 1 {
			reader.err = ErrInvalid

			return
		}

		kind := "Sequence"

		switch result.Kind {
		case "AlternateSubst":
			kind = "AlternateSet"
		case "LigatureSubst":
			kind = "LigatureSet"
		}

		count := int(reader.word())
		addLayoutTables(result, kind, reader.offsets(kind, base, count, depth, 0, 0))
	case "ReverseChainSingleSubst":
		if result.Format != 1 {
			reader.err = ErrInvalid

			return
		}

		count := int(reader.word())
		addLayoutTables(result, "BacktrackCoverage", reader.offsets("Coverage", base, count, depth, 0, 0))

		count = int(reader.word())
		addLayoutTables(result, "LookAheadCoverage", reader.offsets("Coverage", base, count, depth, 0, 0))

		count = int(reader.word())
		addLayoutWords(result, "Substitute", reader.words(count))
	case "SinglePos":
		format := reader.word()
		count := 1

		if result.Format == 2 {
			count = int(reader.word())
		} else if result.Format != 1 {
			reader.err = ErrInvalid

			return
		}

		if count > reader.remaining {
			reader.err = ErrLimit

			return
		}

		values := make([]LayoutBody, count)

		for index := range values {
			values[index] = reader.value(format, base, depth)
		}

		addLayoutTables(result, "Value", values)
	case "PairPos":
		first := reader.word()
		second := reader.word()

		switch result.Format {
		case 1:
			count := int(reader.word())
			addLayoutTables(result, "PairSet", reader.offsets("PairSet", base, count, depth, int(first), int(second)))
		case 2:
			addLayoutTables(result, "ClassDef1", reader.offsets("ClassDef", base, 1, depth, 0, 0))
			addLayoutTables(result, "ClassDef2", reader.offsets("ClassDef", base, 1, depth, 0, 0))

			rows := int(reader.word())
			columns := int(reader.word())

			addLayoutValue(result, "Class1Count", int32(rows))
			addLayoutValue(result, "Class2Count", int32(columns))

			if rows != 0 && columns > reader.remaining/rows {
				reader.err = ErrLimit

				return
			}

			count := rows * columns
			words := bits.OnesCount16(first) + bits.OnesCount16(second)

			if words != 0 && count > (len(reader.data)-reader.position)/(words*2) {
				reader.err = ErrInvalid

				return
			}

			reader.remaining -= count
			values := make([]LayoutBody, count)

			for index := range values {
				values[index] = LayoutBody{Kind: "Class2Record"}

				addLayoutTables(&values[index], "Value1", []LayoutBody{reader.value(first, base, depth)})
				addLayoutTables(&values[index], "Value2", []LayoutBody{reader.value(second, base, depth)})
			}

			addLayoutTables(result, "ClassRecords", values)
		default:
			reader.err = ErrInvalid
		}
	case "CursivePos":
		count := int(reader.word())

		if result.Format != 1 {
			reader.err = ErrInvalid

			return
		}

		addLayoutTables(result, "EntryExitAnchors", reader.offsets("Anchor", base, count*2, depth, 0, 0))
	case "MarkBasePos", "MarkLigPos", "MarkMarkPos":
		if result.Format != 1 {
			reader.err = ErrInvalid

			return
		}

		addLayoutTables(result, "SecondCoverage", reader.offsets("Coverage", base, 1, depth, 0, 0))

		classes := int(reader.word())
		addLayoutValue(result, "ClassCount", int32(classes))

		addLayoutTables(result, "MarkArray", reader.offsets("MarkArray", base, 1, depth, 0, 0))

		kind := "BaseArray"

		switch result.Kind {
		case "MarkLigPos":
			kind = "LigatureArray"
		case "MarkMarkPos":
			kind = "Mark2Array"
		}

		addLayoutTables(result, kind, reader.offsets(kind, base, 1, depth, classes, 0))
	default:
		reader.err = fmt.Errorf("%w: lookup type %s", ErrUnsupported, result.Kind)
	}
}

func (reader *layoutBodyReader) context(result *LayoutBody, base, depth int) {
	chain := result.Kind == "ChainContextSubst" || result.Kind == "ChainContextPos"

	if result.Format == 3 {
		if chain {
			count := int(reader.word())
			addLayoutTables(result, "BacktrackCoverage", reader.offsets("Coverage", base, count, depth, 0, 0))
		}

		count := int(reader.word())
		records := 0

		if !chain {
			records = int(reader.word())
		}

		addLayoutTables(result, "InputCoverage", reader.offsets("Coverage", base, count, depth, 0, 0))

		if chain {
			count = int(reader.word())
			addLayoutTables(result, "LookAheadCoverage", reader.offsets("Coverage", base, count, depth, 0, 0))

			records = int(reader.word())
		}

		addLayoutWords(result, "LookupRecords", reader.words(records*2))

		return
	}

	addLayoutTables(result, "Coverage", reader.offsets("Coverage", base, 1, depth, 0, 0))

	if result.Format == 2 {
		count := 1

		if chain {
			count = 3
		}

		addLayoutTables(result, "ClassDefinitions", reader.offsets("ClassDef", base, count, depth, 0, 0))
	} else if result.Format != 1 {
		reader.err = ErrInvalid

		return
	}

	count := int(reader.word())
	kind := "ContextRuleSet"

	if chain {
		kind = "ChainRuleSet"
	}

	addLayoutTables(result, "RuleSets", reader.offsets(kind, base, count, depth, 0, 0))
}

func readLayoutBody(data []byte, tag Tag, typeID uint16, offset int) (LayoutBody, error) {
	reader := layoutBodyReader{data: data, remaining: 1 << 20}

	kind := layoutKind(tag, typeID)
	if kind == "" {
		return LayoutBody{}, fmt.Errorf("%w: layout lookup type", ErrUnsupported)
	}

	result := reader.body(kind, offset, 0, 0, 0)
	return result, reader.err
}

func layoutKind(tag Tag, typeID uint16) string {
	kinds := []string{"", "SingleSubst", "MultipleSubst", "AlternateSubst", "LigatureSubst", "ContextSubst", "ChainContextSubst", "ExtensionSubst", "ReverseChainSingleSubst"}

	if tag == "GPOS" {
		kinds = []string{"", "SinglePos", "PairPos", "CursivePos", "MarkBasePos", "MarkLigPos", "MarkMarkPos", "ContextPos", "ChainContextPos", "ExtensionPos"}
	}

	if int(typeID) >= len(kinds) {
		return ""
	}

	return kinds[typeID]
}

func addLayoutValue(body *LayoutBody, name string, value int32) {
	body.Fields = append(body.Fields, LayoutField{Name: name, Values: []int32{value}})
}

func addLayoutWords(body *LayoutBody, name string, values []int32) {
	body.Fields = append(body.Fields, LayoutField{Name: name, Values: values})
}

func addLayoutTables(body *LayoutBody, name string, values []LayoutBody) {
	body.Fields = append(body.Fields, LayoutField{Name: name, Tables: values})
}
