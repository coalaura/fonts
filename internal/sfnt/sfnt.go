// Package sfnt implements the common OpenType table container.
package sfnt

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math/bits"
	"slices"
	"sort"

	"github.com/coalaura/fonts/internal/font"
)

type span struct {
	start uint32
	end   uint32
	tag   font.Tag
}

type sharedTable struct {
	tag    font.Tag
	digest [32]byte
}

func Decode(data []byte) (*font.Font, error) {
	if len(data) >= 4 && string(data[:4]) == "ttcf" {
		return nil, font.ErrCollection
	}

	value, err := decodeAt(data, 0, true)
	if err != nil {
		return nil, err
	}

	if Checksum(data) != 0xb1b0afba {
		return nil, fmt.Errorf("%w: SFNT head.checkSumAdjustment", font.ErrInvalid)
	}

	return value, nil
}

func DecodeCollection(data []byte) (*font.Collection, error) {
	if len(data) < 12 || len(data) > font.MaxSize || string(data[:4]) != "ttcf" {
		return nil, fmt.Errorf("%w: collection header", font.ErrInvalid)
	}

	version := binary.BigEndian.Uint32(data[4:])
	unsignedCount := binary.BigEndian.Uint32(data[8:])

	if (version != 0x10000 && version != 0x20000) || unsignedCount == 0 || unsignedCount > 4096 || uint64(unsignedCount) > uint64((len(data)-12)/4) {
		return nil, fmt.Errorf("%w: collection directory", font.ErrInvalid)
	}

	count := int(unsignedCount)

	if version == 0x20000 && len(data) < 24+count*4 {
		return nil, fmt.Errorf("%w: collection signature fields", font.ErrInvalid)
	}

	collection := &font.Collection{Fonts: make([]*font.Font, count)}
	total := 0

	for index := range collection.Fonts {
		offset := font.BoundedUint32(data[12+index*4:])

		decoded, err := decodeAt(data, offset, false)
		if err != nil {
			return nil, fmt.Errorf("face %d: %w", index, err)
		}

		total += decoded.DataSize()

		if total > font.MaxSize {
			return nil, font.ErrLimit
		}

		collection.Fonts[index] = decoded
	}

	return collection, nil
}

// DecodeCollectionFace decodes only the requested member of a TTC/OTC.
func DecodeCollectionFace(data []byte, index int) (*font.Font, error) {
	if len(data) < 12 || len(data) > font.MaxSize || string(data[:4]) != "ttcf" {
		return nil, fmt.Errorf("%w: collection header", font.ErrInvalid)
	}

	version := binary.BigEndian.Uint32(data[4:])
	count := uint64(binary.BigEndian.Uint32(data[8:]))

	if version != 0x10000 && version != 0x20000 || count == 0 || count > 4096 || count > uint64((len(data)-12)/4) || index < 0 || uint64(index) >= count {
		return nil, fmt.Errorf("%w: collection directory or index", font.ErrInvalid)
	}

	if version == 0x20000 && uint64(len(data)) < 24+count*4 {
		return nil, fmt.Errorf("%w: collection signature fields", font.ErrInvalid)
	}

	offset := font.BoundedUint32(data[12+index*4:])
	return decodeAt(data, offset, false)
}

func Encode(value *font.Font) ([]byte, error) {
	if value == nil {
		return nil, fmt.Errorf("%w: nil font", font.ErrInvalid)
	}

	err := value.Validate()
	if err != nil {
		return nil, err
	}

	tags := value.Tags()
	// An SFNT rebuild invalidates a digital signature, even without user edits.
	tags = withoutSignature(tags)
	if len(tags) > 4095 {
		return nil, font.ErrLimit
	}

	tables := make([][]byte, len(tags))
	size := 12 + len(tags)*16

	for index, tag := range tags {
		tables[index], _ = value.Table(tag)

		size += align4(len(tables[index]))
		if size > font.MaxSize {
			return nil, font.ErrLimit
		}
	}

	result := make([]byte, size)
	binary.BigEndian.PutUint32(result, value.SFNTSignature())
	putDirectoryHeader(result, len(tags))

	offset := 12 + len(tags)*16
	headOffset := 0

	for _, tag := range withoutSignature(value.TableOrder()) {
		index, _ := slices.BinarySearch(tags, tag)
		table := tables[index]

		if tag == "head" {
			clear(table[8:12])
			headOffset = offset
		}

		record := result[12+index*16:]
		copy(record, tag)
		binary.BigEndian.PutUint32(record[4:], Checksum(table))
		binary.BigEndian.PutUint32(record[8:], uint32(offset))
		binary.BigEndian.PutUint32(record[12:], uint32(len(table)))

		copy(result[offset:], table)
		offset += align4(len(table))
	}

	binary.BigEndian.PutUint32(result[headOffset+8:], 0xb1b0afba-Checksum(result))

	return result, nil
}

func EncodeCollection(collection *font.Collection) ([]byte, error) {
	if collection == nil || len(collection.Fonts) == 0 || len(collection.Fonts) > 4096 {
		return nil, fmt.Errorf("%w: collection count", font.ErrInvalid)
	}

	encoded := make([][]byte, len(collection.Fonts))
	size := 12 + 4*len(encoded)

	for index, value := range collection.Fonts {
		data, err := Encode(value)
		if err != nil {
			return nil, fmt.Errorf("face %d: %w", index, err)
		}

		encoded[index] = data

		size += 12 + int(binary.BigEndian.Uint16(data[4:]))*16
		if size > font.MaxSize {
			return nil, font.ErrLimit
		}
	}

	result := make([]byte, size)
	copy(result, "ttcf")
	binary.BigEndian.PutUint32(result[4:], 0x10000)
	binary.BigEndian.PutUint32(result[8:], uint32(len(encoded)))

	offset := 12 + 4*len(encoded)
	shared := make(map[sharedTable][]span)

	for index, data := range encoded {
		binary.BigEndian.PutUint32(result[12+index*4:], uint32(offset))
		count := int(binary.BigEndian.Uint16(data[4:]))

		for table := range count {
			record := data[12+table*16:]
			local := int(binary.BigEndian.Uint32(record[8:]))

			if string(record[:4]) == "head" {
				clear(data[local+8 : local+12])
			}

			length := int(binary.BigEndian.Uint32(record[12:]))
			contents := data[local : local+length]
			key := sharedTable{tag: font.Tag(record[:4]), digest: sha256.Sum256(contents)}
			position := -1

			for _, candidate := range shared[key] {
				if bytes.Equal(result[candidate.start:candidate.end], contents) {
					position = int(candidate.start)

					break
				}
			}

			if position < 0 {
				position = len(result)
				if align4(length) > font.MaxSize-position {
					return nil, font.ErrLimit
				}

				result = append(result, contents...)
				result = append(result, make([]byte, align4(length)-length)...)

				shared[key] = append(shared[key], span{start: uint32(position), end: uint32(position + length)})
			}

			binary.BigEndian.PutUint32(record[8:], uint32(position))
		}

		directorySize := 12 + count*16
		copy(result[offset:], data[:directorySize])
		offset += directorySize
	}

	return result, nil
}

func Checksum(data []byte) uint32 {
	var sum uint32

	for len(data) >= 4 {
		sum += binary.BigEndian.Uint32(data)
		data = data[4:]
	}

	for index, value := range data {
		sum += uint32(value) << (24 - 8*index)
	}

	return sum
}

// HeaderChecksum is the checksum of a canonical single-face SFNT offset table.
func HeaderChecksum(flavor font.Flavor, count int) uint32 {
	var header [12]byte

	binary.BigEndian.PutUint32(header[:], uint32(flavor))
	putDirectoryHeader(header[:], count)

	return Checksum(header[:])
}

func decodeAt(data []byte, offset int, standalone bool) (*font.Font, error) {
	if len(data) > font.MaxSize {
		return nil, font.ErrLimit
	}

	if offset < 0 || offset > len(data)-12 {
		return nil, fmt.Errorf("%w: SFNT header", font.ErrInvalid)
	}

	header := data[offset:]

	flavor := font.Flavor(binary.BigEndian.Uint32(header))
	if flavor != font.TrueType && flavor != font.CFF && flavor != 0x74727565 {
		return nil, fmt.Errorf("%w: SFNT flavor %08x", font.ErrUnsupported, flavor)
	}

	count := int(binary.BigEndian.Uint16(header[4:]))
	if count == 0 || count > 4095 || count > (len(header)-12)/16 {
		return nil, fmt.Errorf("%w: SFNT directory", font.ErrInvalid)
	}

	tables := make(map[font.Tag][]byte, count)
	spans := make([]span, 0, count)

	var (
		total            int
		directoryChanged bool
	)

	for index := range count {
		record := header[12+index*16:]

		tag := font.Tag(record[:4])
		if index > 0 && tag <= font.Tag(header[12+(index-1)*16:16+(index-1)*16]) {
			directoryChanged = true
		}

		start := uint64(binary.BigEndian.Uint32(record[8:]))
		length := uint64(binary.BigEndian.Uint32(record[12:]))

		if start+length > uint64(len(data)) || start%4 != 0 {
			return nil, fmt.Errorf("%w: %s table bounds", font.ErrInvalid, tag)
		}

		if _, exists := tables[tag]; exists {
			return nil, fmt.Errorf("%w: duplicate %s table", font.ErrInvalid, tag)
		}

		if length > 0 && start < uint64(offset+12+count*16) && start+length > uint64(offset) {
			return nil, fmt.Errorf("%w: table overlaps directory", font.ErrInvalid)
		}

		tables[tag] = data[start : start+length]

		storedChecksum := binary.BigEndian.Uint32(record[4:])
		checksum := Checksum(tables[tag])

		// Apple collections can include checkSumAdjustment in the head checksum.
		// Accept only that exact alternate sum, and only for collection members.
		collectionHeadChecksum := !standalone && tag == "head" && length >= 12 && checksum == storedChecksum

		if tag == "head" && length >= 12 {
			checksum -= binary.BigEndian.Uint32(tables[tag][8:])
		}

		if checksum != storedChecksum && !collectionHeadChecksum {
			return nil, fmt.Errorf("%w: SFNT %s checksum", font.ErrInvalid, tag)
		}

		total += int(length)
		if total > font.MaxSize {
			return nil, font.ErrLimit
		}

		spans = append(spans, span{start: uint32(start), end: uint32(start + length), tag: tag})
	}

	sort.Slice(spans, func(left, right int) bool {
		if spans[left].start != spans[right].start {
			return spans[left].start < spans[right].start
		}

		return spans[left].end < spans[right].end
	})

	for index := 1; index < len(spans); index++ {
		if spans[index].start < spans[index-1].end {
			return nil, fmt.Errorf("%w: overlapping tables", font.ErrInvalid)
		}
	}

	result := font.FromTables(flavor, tables)
	order := make([]font.Tag, len(spans))

	for index, span := range spans {
		order[index] = span.tag
	}

	result.SetTableOrder(order)

	if standalone {
		var canonical [12]byte

		putDirectoryHeader(canonical[:], count)
		headerChanged := !bytes.Equal(header[6:12], canonical[6:12])
		end := 12 + count*16
		paddingChanged := false

		for _, span := range spans {
			if int(span.start) != end {
				paddingChanged = true
			}

			end = align4(int(span.end))
			if end > len(data) {
				paddingChanged = true

				continue
			}

			for _, padding := range data[span.end:end] {
				if padding != 0 {
					paddingChanged = true
				}
			}
		}

		paddingChanged = paddingChanged || end != len(data)

		if headerChanged || directoryChanged || paddingChanged {
			changes := make([]string, 0, 3)

			if headerChanged {
				changes = append(changes, "normalized SFNT header search fields")
			}

			if directoryChanged {
				changes = append(changes, "normalized SFNT directory ordering")
			}

			if paddingChanged {
				changes = append(changes, "normalized SFNT table padding")
			}

			result.SetSFNTLayoutChanges(changes)
		}
	}

	err := result.Validate()
	if err != nil {
		return nil, err
	}

	return result, nil
}

func putDirectoryHeader(data []byte, count int) {
	power := bits.Len(uint(count)) - 1

	binary.BigEndian.PutUint16(data[4:], uint16(count))
	binary.BigEndian.PutUint16(data[6:], uint16(16<<power))
	binary.BigEndian.PutUint16(data[8:], uint16(power))
	binary.BigEndian.PutUint16(data[10:], uint16(count*16-(16<<power)))
}

func withoutSignature(tags []font.Tag) []font.Tag {
	result := tags[:0]

	for _, tag := range tags {
		if tag != "DSIG" {
			result = append(result, tag)
		}
	}

	return result
}

func align4(value int) int {
	return (value + 3) &^ 3
}
