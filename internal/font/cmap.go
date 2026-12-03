package font

import (
	"encoding/binary"
	"fmt"
	"slices"
)

type cmapRecord struct {
	platform uint16
	encoding uint16
	data     []byte
}

// CharacterMap returns the Unicode cmap. Format 14 variation-selector mappings
// are separate and remain intact when SetCharacterMap is used.
func (font *Font) CharacterMap() (map[rune]uint16, error) {
	records, err := font.cmaps()
	if err != nil {
		return nil, err
	}

	result := make(map[rune]uint16)

	for _, record := range records {
		if record.platform != 0 && (record.platform != 3 || (record.encoding != 1 && record.encoding != 10 && record.encoding != 0)) {
			continue
		}

		err = decodeCmap(record.data, result)
		if err != nil {
			return nil, err
		}
	}

	for codepoint, glyph := range result {
		if int(glyph) >= font.GlyphCount() || codepoint > 0x10ffff {
			return nil, fmt.Errorf("%w: cmap glyph or codepoint", ErrInvalid)
		}
	}

	return result, nil
}

func (font *Font) SetCharacterMap(mapping map[rune]uint16) error {
	records, err := font.cmaps()
	if err != nil {
		return err
	}

	points := make([]rune, 0, len(mapping))

	for point, glyph := range mapping {
		if point < 0 || point > 0x10ffff || (point >= 0xd800 && point <= 0xdfff) || int(glyph) >= font.GlyphCount() {
			return fmt.Errorf("%w: cmap mapping", ErrInvalid)
		}

		points = append(points, point)
	}

	slices.Sort(points)

	full := make([]byte, 16, 16+len(points)*12)
	binary.BigEndian.PutUint16(full, 12)

	groups := 0

	for index := 0; index < len(points); {
		start := index

		for index+1 < len(points) && points[index+1] == points[index]+1 && uint32(mapping[points[index+1]]) == uint32(mapping[points[index]])+1 {
			index++
		}

		full = binary.BigEndian.AppendUint32(full, uint32(points[start]))
		full = binary.BigEndian.AppendUint32(full, uint32(points[index]))
		full = binary.BigEndian.AppendUint32(full, uint32(mapping[points[start]]))

		groups++
		index++
	}

	binary.BigEndian.PutUint32(full[4:], uint32(len(full)))
	binary.BigEndian.PutUint32(full[12:], uint32(groups))

	output := make([]cmapRecord, 0, 3)
	output = append(output, cmapRecord{platform: 0, encoding: 4, data: full}, cmapRecord{platform: 3, encoding: 10, data: full})

	for _, record := range records {
		if binary.BigEndian.Uint16(record.data) == 14 {
			output = append(output, record)
		}
	}

	data := make([]byte, 4+len(output)*8)
	binary.BigEndian.PutUint16(data[2:], uint16(len(output)))

	for index, record := range output {
		entry := data[4+index*8:]

		binary.BigEndian.PutUint16(entry, record.platform)
		binary.BigEndian.PutUint16(entry[2:], record.encoding)
		binary.BigEndian.PutUint32(entry[4:], uint32(len(data)))

		data = append(data, record.data...)
	}

	return font.SetTable("cmap", data)
}

func (font *Font) cmaps() ([]cmapRecord, error) {
	data := font.tables["cmap"]
	if len(data) < 4 || binary.BigEndian.Uint16(data) != 0 {
		return nil, fmt.Errorf("%w: cmap header", ErrInvalid)
	}

	count := int(binary.BigEndian.Uint16(data[2:]))
	if count > (len(data)-4)/8 {
		return nil, fmt.Errorf("%w: cmap records", ErrInvalid)
	}

	records := make([]cmapRecord, count)

	for index := range records {
		entry := data[4+index*8:]

		offset := int(binary.BigEndian.Uint32(entry[4:]))
		if offset < 4+count*8 || offset > len(data)-6 {
			return nil, fmt.Errorf("%w: cmap offset", ErrInvalid)
		}

		subtable := data[offset:]
		format := binary.BigEndian.Uint16(subtable)
		length := int(binary.BigEndian.Uint16(subtable[2:]))

		if format == 14 {
			length = int(binary.BigEndian.Uint32(subtable[2:]))
		} else if format >= 8 {
			if len(subtable) < 8 {
				return nil, fmt.Errorf("%w: cmap length", ErrInvalid)
			}

			length = int(binary.BigEndian.Uint32(subtable[4:]))
		}

		if length < 6 || length > len(subtable) {
			return nil, fmt.Errorf("%w: cmap subtable bounds", ErrInvalid)
		}

		records[index] = cmapRecord{platform: binary.BigEndian.Uint16(entry), encoding: binary.BigEndian.Uint16(entry[2:]), data: subtable[:length]}
	}

	return records, nil
}

func decodeCmap(data []byte, output map[rune]uint16) error {
	format := binary.BigEndian.Uint16(data)

	switch format {
	case 0:
		if len(data) < 262 {
			return fmt.Errorf("%w: cmap format 0", ErrInvalid)
		}

		for index, glyph := range data[6:262] {
			if glyph != 0 {
				output[rune(index)] = uint16(glyph)
			}
		}
	case 4:
		return decodeCmap4(data, output)
	case 6, 10:
		var (
			start  int
			count  int
			offset int
		)

		if format == 6 && len(data) >= 10 {
			start = int(binary.BigEndian.Uint16(data[6:]))
			count = int(binary.BigEndian.Uint16(data[8:]))
			offset = 10
		} else if format == 10 && len(data) >= 20 {
			start = int(binary.BigEndian.Uint32(data[12:]))
			count = int(binary.BigEndian.Uint32(data[16:]))
			offset = 20
		}

		if offset == 0 || count > (len(data)-offset)/2 || start+count > 0x110000 {
			return fmt.Errorf("%w: cmap trimmed array", ErrInvalid)
		}

		for index := range count {
			glyph := binary.BigEndian.Uint16(data[offset+index*2:])
			if glyph != 0 {
				output[rune(start+index)] = glyph
			}
		}
	case 12, 13:
		if len(data) < 16 {
			return fmt.Errorf("%w: cmap groups", ErrInvalid)
		}

		count := int(binary.BigEndian.Uint32(data[12:]))
		if count > (len(data)-16)/12 {
			return fmt.Errorf("%w: cmap group count", ErrInvalid)
		}

		var previous uint32

		for index := range count {
			entry := data[16+index*12:]

			start := binary.BigEndian.Uint32(entry)
			end := binary.BigEndian.Uint32(entry[4:])
			glyph := binary.BigEndian.Uint32(entry[8:])

			if start > end || end > 0x10ffff || (index > 0 && start <= previous) || glyph > 65535 || (format == 12 && glyph+end-start > 65535) {
				return fmt.Errorf("%w: cmap group range", ErrInvalid)
			}

			for point := start; point <= end; point++ {
				if glyph != 0 {
					output[rune(point)] = uint16(glyph)
				}

				if format == 12 {
					glyph++
				}
			}

			previous = end
		}
	case 14:
		// Variation selector mappings are not part of the default character map.
	default:
		return fmt.Errorf("%w: cmap format %d", ErrUnsupported, format)
	}

	return nil
}

func decodeCmap4(data []byte, output map[rune]uint16) error {
	if len(data) < 16 {
		return fmt.Errorf("%w: cmap format 4", ErrInvalid)
	}

	count := int(binary.BigEndian.Uint16(data[6:])) / 2
	if count == 0 || count > (len(data)-16)/8 {
		return fmt.Errorf("%w: cmap segments", ErrInvalid)
	}

	previous := -1

	for index := range count {
		end := int(binary.BigEndian.Uint16(data[14+index*2:]))
		start := int(binary.BigEndian.Uint16(data[16+count*2+index*2:]))
		delta := binary.BigEndian.Uint16(data[16+count*4+index*2:])

		rangePosition := 16 + count*6 + index*2
		rangeOffset := int(binary.BigEndian.Uint16(data[rangePosition:]))

		if start > end || start <= previous {
			return fmt.Errorf("%w: cmap segment ordering", ErrInvalid)
		}

		for point := start; point <= end && point < 0xffff; point++ {
			glyph := uint16(point) + delta

			if rangeOffset != 0 {
				position := rangePosition + rangeOffset + (point-start)*2
				if position > len(data)-2 {
					return fmt.Errorf("%w: cmap glyph array", ErrInvalid)
				}

				glyph = binary.BigEndian.Uint16(data[position:])
				if glyph != 0 {
					glyph += delta
				}
			}

			if glyph != 0 {
				output[rune(point)] = glyph
			}
		}

		previous = end
	}

	return nil
}
