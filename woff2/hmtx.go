package woff2

import (
	"encoding/binary"
	"fmt"

	"github.com/coalaura/fonts/internal/font"
)

func reconstructHmtx(data []byte, tables map[font.Tag][]byte) ([]byte, error) {
	input := cursor{data: data}

	flags := input.byte()
	header := tables["hhea"]
	maximum := tables["maxp"]

	if flags == 0 || flags&^3 != 0 || len(header) < 36 || len(maximum) < 6 {
		return nil, fmt.Errorf("%w: hmtx transform header", font.ErrInvalid)
	}

	count := int(binary.BigEndian.Uint16(header[34:]))
	glyphs := int(binary.BigEndian.Uint16(maximum[4:]))

	if count == 0 || count > glyphs {
		return nil, fmt.Errorf("%w: hmtx transform counts", font.ErrInvalid)
	}

	value := font.FromTables(font.TrueType, tables)

	offsets, err := value.GlyphOffsets()
	if err != nil {
		return nil, err
	}

	result := make([]byte, count*4+(glyphs-count)*2)

	for index := range count {
		binary.BigEndian.PutUint16(result[index*4:], input.uint16())
	}

	for index := range glyphs {
		position := count*4 + (index-count)*2
		omitted := flags&2 != 0

		if index < count {
			position = index*4 + 2
			omitted = flags&1 != 0
		}

		bearing := uint16(0)

		if !omitted {
			bearing = input.uint16()
		} else if offsets[index] != offsets[index+1] {
			if offsets[index+1]-offsets[index] < 10 {
				return nil, fmt.Errorf("%w: glyph bounds for hmtx", font.ErrInvalid)
			}

			bearing = binary.BigEndian.Uint16(tables["glyf"][int(offsets[index])+2:])
		}

		binary.BigEndian.PutUint16(result[position:], bearing)
	}

	if input.err != nil {
		return nil, input.err
	}

	if input.offset != len(data) {
		return nil, fmt.Errorf("%w: hmtx transform length", font.ErrInvalid)
	}

	return result, nil
}
