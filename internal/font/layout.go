package font

import (
	"encoding/binary"
	"fmt"
)

type Layout struct {
	Scripts  []Script
	Features []Feature
	Lookups  []Lookup
	// FeatureVariations is the unmodified OpenType FeatureVariations structure.
	FeatureVariations []byte
	VariationRecords  []FeatureVariation
}

type Script struct {
	Tag             Tag
	DefaultLanguage *Language
	Languages       []Language
}

type Language struct {
	Tag             Tag
	RequiredFeature uint16
	FeatureIndices  []uint16
}

type Feature struct {
	Tag              Tag
	LookupIndices    []uint16
	ParametersOffset uint16
}

type Lookup struct {
	Type             uint16
	Flags            uint16
	SubtableOffsets  []uint32
	MarkFilteringSet uint16
	Bodies           []LayoutBody
}

// Layout reads script, language, feature and lookup wiring from GSUB or GPOS.
// SubtableOffsets are absolute offsets into the corresponding raw table.
// All lookup bodies, including extensions and feature variations, are retained.
func (font *Font) Layout(tag Tag) (*Layout, error) {
	if tag != "GSUB" && tag != "GPOS" {
		return nil, fmt.Errorf("%w: expected GSUB or GPOS", ErrInvalid)
	}

	data, exists := font.tables[tag]
	if !exists {
		return &Layout{}, nil
	}

	if len(data) < 10 || binary.BigEndian.Uint16(data) != 1 {
		return nil, fmt.Errorf("%w: layout header", ErrInvalid)
	}

	result := &Layout{}
	lookupOffset := int(binary.BigEndian.Uint16(data[8:]))

	var (
		lookupCount int
		err         error
	)

	if lookupOffset != 0 {
		lookupCount, err = listCount(data, lookupOffset, 2)
		if err != nil {
			return nil, err
		}
	}

	result.Lookups = make([]Lookup, lookupCount)

	for index := range result.Lookups {
		offset := lookupOffset + int(binary.BigEndian.Uint16(data[lookupOffset+2+index*2:]))
		if offset > len(data)-6 {
			return nil, fmt.Errorf("%w: lookup offset", ErrInvalid)
		}

		count := int(binary.BigEndian.Uint16(data[offset+4:]))
		if count > (len(data)-offset-6)/2 {
			return nil, fmt.Errorf("%w: lookup subtables", ErrInvalid)
		}

		lookup := Lookup{Type: binary.BigEndian.Uint16(data[offset:]), Flags: binary.BigEndian.Uint16(data[offset+2:]), SubtableOffsets: make([]uint32, count)}

		for subtable := range lookup.SubtableOffsets {
			position := offset + int(binary.BigEndian.Uint16(data[offset+6+subtable*2:]))
			if position > len(data)-2 {
				return nil, fmt.Errorf("%w: lookup subtable offset", ErrInvalid)
			}

			lookup.SubtableOffsets[subtable] = uint32(position)
		}

		if lookup.Flags&0x10 != 0 {
			if offset+6+count*2 > len(data)-2 {
				return nil, fmt.Errorf("%w: mark filtering set", ErrInvalid)
			}

			lookup.MarkFilteringSet = binary.BigEndian.Uint16(data[offset+6+count*2:])
		}

		result.Lookups[index] = lookup
	}

	featureOffset := int(binary.BigEndian.Uint16(data[6:]))

	featureCount, err := listCount(data, featureOffset, 6)
	if err != nil {
		return nil, err
	}

	result.Features = make([]Feature, featureCount)

	for index := range result.Features {
		record := data[featureOffset+2+index*6:]

		offset := featureOffset + int(binary.BigEndian.Uint16(record[4:]))
		if offset > len(data)-4 {
			return nil, fmt.Errorf("%w: feature offset", ErrInvalid)
		}

		count := int(binary.BigEndian.Uint16(data[offset+2:]))
		if count > (len(data)-offset-4)/2 {
			return nil, fmt.Errorf("%w: feature lookup indices", ErrInvalid)
		}

		feature := Feature{Tag: Tag(record[:4]), ParametersOffset: binary.BigEndian.Uint16(data[offset:]), LookupIndices: make([]uint16, count)}

		for lookup := range feature.LookupIndices {
			feature.LookupIndices[lookup] = binary.BigEndian.Uint16(data[offset+4+lookup*2:])
			if int(feature.LookupIndices[lookup]) >= lookupCount {
				return nil, fmt.Errorf("%w: feature lookup reference", ErrInvalid)
			}
		}

		result.Features[index] = feature
	}

	scriptOffset := int(binary.BigEndian.Uint16(data[4:]))

	scriptCount, err := listCount(data, scriptOffset, 6)
	if err != nil {
		return nil, err
	}

	result.Scripts = make([]Script, scriptCount)

	for index := range result.Scripts {
		record := data[scriptOffset+2+index*6:]

		offset := scriptOffset + int(binary.BigEndian.Uint16(record[4:]))
		if offset > len(data)-4 {
			return nil, fmt.Errorf("%w: script offset", ErrInvalid)
		}

		count := int(binary.BigEndian.Uint16(data[offset+2:]))
		if count > (len(data)-offset-4)/6 {
			return nil, fmt.Errorf("%w: language records", ErrInvalid)
		}

		script := Script{Tag: Tag(record[:4]), Languages: make([]Language, count)}

		defaultOffset := int(binary.BigEndian.Uint16(data[offset:]))
		if defaultOffset != 0 {
			language, languageErr := readLanguage(data, offset+defaultOffset, featureCount)
			if languageErr != nil {
				return nil, languageErr
			}

			script.DefaultLanguage = &language
		}

		for languageIndex := range script.Languages {
			entry := data[offset+4+languageIndex*6:]
			position := offset + int(binary.BigEndian.Uint16(entry[4:]))

			language, languageErr := readLanguage(data, position, featureCount)
			if languageErr != nil {
				return nil, languageErr
			}

			language.Tag = Tag(entry[:4])
			script.Languages[languageIndex] = language
		}

		result.Scripts[index] = script
	}

	if binary.BigEndian.Uint16(data[2:]) >= 1 {
		if len(data) < 14 {
			return nil, fmt.Errorf("%w: layout feature variations header", ErrInvalid)
		}

		offset := BoundedUint32(data[10:])
		if offset > 0 {
			if offset > len(data)-8 {
				return nil, fmt.Errorf("%w: feature variations offset", ErrInvalid)
			}

			result.FeatureVariations = append([]byte(nil), data[offset:]...)
		}
	}

	for index := range result.Lookups {
		lookup := &result.Lookups[index]
		lookup.Bodies = make([]LayoutBody, len(lookup.SubtableOffsets))

		for subtable, offset := range lookup.SubtableOffsets {
			body, bodyErr := readLayoutBody(data, tag, lookup.Type, int(offset))
			if bodyErr != nil {
				return nil, bodyErr
			}

			lookup.Bodies[subtable] = body
		}
	}

	if len(result.FeatureVariations) > 0 {
		result.VariationRecords, err = readFeatureVariations(result.FeatureVariations, featureCount, lookupCount)
		if err != nil {
			return nil, err
		}
	}

	return result, nil
}

func listCount(data []byte, offset, width int) (int, error) {
	if offset < 0 || offset > len(data)-2 {
		return 0, fmt.Errorf("%w: layout list offset", ErrInvalid)
	}

	count := int(binary.BigEndian.Uint16(data[offset:]))
	if count > (len(data)-offset-2)/width {
		return 0, fmt.Errorf("%w: layout list count", ErrInvalid)
	}

	return count, nil
}

func readLanguage(data []byte, offset, featureCount int) (Language, error) {
	if offset < 0 || offset > len(data)-6 {
		return Language{}, fmt.Errorf("%w: language offset", ErrInvalid)
	}

	count := int(binary.BigEndian.Uint16(data[offset+4:]))
	required := binary.BigEndian.Uint16(data[offset+2:])

	if count > (len(data)-offset-6)/2 || (required != 0xffff && int(required) >= featureCount) {
		return Language{}, fmt.Errorf("%w: language feature references", ErrInvalid)
	}

	result := Language{RequiredFeature: required, FeatureIndices: make([]uint16, count)}

	for index := range result.FeatureIndices {
		result.FeatureIndices[index] = binary.BigEndian.Uint16(data[offset+6+index*2:])
		if int(result.FeatureIndices[index]) >= featureCount {
			return Language{}, fmt.Errorf("%w: language feature index", ErrInvalid)
		}
	}

	return result, nil
}
