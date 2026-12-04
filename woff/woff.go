// Package woff encodes and decodes single-face WOFF 1.0 containers.
package woff

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/coalaura/fonts/internal/font"
	"github.com/coalaura/fonts/internal/sfnt"
)

type Codec struct{}

type tableEntry struct {
	tag      font.Tag
	index    int
	offset   int
	stored   int
	length   int
	checksum uint32
}

func (Codec) Decode(data []byte) (*font.Font, error) {
	return Decode(data)
}

func (Codec) Encode(value *font.Font) ([]byte, error) {
	return Encode(value)
}

// Decode validates the container and tables. Invalid optional metadata content
// is ignored, but invalid block placement and resource limits are fatal.
func Decode(data []byte) (*font.Font, error) {
	if len(data) > font.MaxSize {
		return nil, font.ErrLimit
	}

	if len(data) < 44 || string(data[:4]) != "wOFF" || uint64(binary.BigEndian.Uint32(data[8:])) != uint64(len(data)) || binary.BigEndian.Uint16(data[14:]) != 0 {
		return nil, fmt.Errorf("%w: WOFF header", font.ErrInvalid)
	}

	flavor := font.Flavor(binary.BigEndian.Uint32(data[4:]))
	if flavor == 0x74727565 {
		flavor = font.TrueType
	}

	if flavor != font.TrueType && flavor != font.CFF {
		return nil, fmt.Errorf("%w: WOFF flavor %08x", font.ErrUnsupported, flavor)
	}

	count := int(binary.BigEndian.Uint16(data[12:]))
	if count == 0 || count > 4095 || count > (len(data)-44)/20 {
		return nil, fmt.Errorf("%w: WOFF directory", font.ErrInvalid)
	}

	entries := make([]tableEntry, count)
	total := uint64(12 + count*16)

	for index := range entries {
		record := data[44+index*20:]

		entry := &entries[index]
		entry.tag = font.Tag(record[:4])
		entry.index = index
		entry.offset = font.BoundedUint32(record[4:])
		entry.stored = font.BoundedUint32(record[8:])

		length := uint64(binary.BigEndian.Uint32(record[12:]))

		total += (length + 3) &^ 3
		if total > font.MaxSize {
			return nil, font.ErrLimit
		}

		entry.length = int(length)
		entry.checksum = binary.BigEndian.Uint32(record[16:])

		if entry.stored > entry.length || entry.offset%4 != 0 || entry.offset > len(data)-entry.stored {
			return nil, fmt.Errorf("%w: WOFF table bounds", font.ErrInvalid)
		}

		if index > 0 && entry.tag <= entries[index-1].tag {
			return nil, fmt.Errorf("%w: WOFF table order", font.ErrInvalid)
		}
	}

	declared := uint64(binary.BigEndian.Uint32(data[16:]))
	if declared > font.MaxSize {
		return nil, font.ErrLimit
	}

	if total != declared {
		return nil, fmt.Errorf("%w: WOFF totalSfntSize", font.ErrInvalid)
	}

	// Directory order is by tag; physical table order need not be.
	slices.SortFunc(entries, compareEntries)

	end := 44 + count*20

	for _, entry := range entries {
		if entry.offset != end {
			return nil, fmt.Errorf("%w: WOFF table overlap or gap", font.ErrInvalid)
		}

		end = entry.offset + entry.stored
		padded := align4(end)

		if !zeroPadding(data, end, padded) {
			return nil, fmt.Errorf("%w: WOFF table padding", font.ErrInvalid)
		}

		end = padded
	}

	metaOffset := font.BoundedUint32(data[24:])
	metaLength := font.BoundedUint32(data[28:])
	metaOriginal := uint64(binary.BigEndian.Uint32(data[32:]))
	privateOffset := font.BoundedUint32(data[36:])
	privateLength := font.BoundedUint32(data[40:])

	if metaOffset == 0 {
		if metaLength != 0 || metaOriginal != 0 {
			return nil, fmt.Errorf("%w: WOFF metadata fields", font.ErrInvalid)
		}
	} else {
		if metaOffset != end || metaLength == 0 || metaOffset > len(data)-metaLength {
			return nil, fmt.Errorf("%w: WOFF metadata bounds", font.ErrInvalid)
		}

		end = metaOffset + metaLength
	}

	if privateOffset == 0 {
		if privateLength != 0 {
			return nil, fmt.Errorf("%w: WOFF private fields", font.ErrInvalid)
		}
	} else {
		if privateOffset != align4(end) || privateLength == 0 || privateOffset > len(data)-privateLength || !zeroPadding(data, end, privateOffset) {
			return nil, fmt.Errorf("%w: WOFF private bounds or padding", font.ErrInvalid)
		}

		end = privateOffset + privateLength
	}

	if end != len(data) {
		return nil, fmt.Errorf("%w: WOFF trailing data", font.ErrInvalid)
	}

	if total+metaOriginal+uint64(privateLength) > font.MaxSize {
		return nil, font.ErrLimit
	}

	tables := make(map[font.Tag][]byte, count)
	order := make([]font.Tag, 0, count)
	sfntOffset := uint32(12 + count*16)
	sfntChecksum := sfnt.HeaderChecksum(font.Flavor(binary.BigEndian.Uint32(data[4:])), count)

	for _, entry := range entries {
		table := data[entry.offset : entry.offset+entry.stored]

		if entry.stored < entry.length {
			var err error

			table, err = decompress(table, entry.length)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", entry.tag, err)
			}
		}

		checksum := sfnt.Checksum(table)

		if entry.tag == "head" && len(table) >= 12 {
			checksum -= binary.BigEndian.Uint32(table[8:])
		}

		if checksum != entry.checksum {
			return nil, fmt.Errorf("%w: WOFF %s checksum", font.ErrInvalid, entry.tag)
		}

		tables[entry.tag] = table
		order = append(order, entry.tag)
		sfntChecksum += sfnt.Checksum([]byte(entry.tag)) + entry.checksum + sfntOffset + uint32(entry.length) + sfnt.Checksum(table)
		sfntOffset += uint32(align4(entry.length))
	}

	if sfntChecksum != 0xb1b0afba {
		return nil, fmt.Errorf("%w: WOFF head.checkSumAdjustment", font.ErrInvalid)
	}

	value := font.FromTables(flavor, tables)
	value.SetTableOrder(order)

	err := value.Validate()
	if err != nil {
		return nil, err
	}

	var (
		metadata []byte
		private  []byte
	)

	if metaOffset != 0 {
		metadata, err = decompress(data[metaOffset:metaOffset+metaLength], int(metaOriginal))
		valid := false

		if err == nil {
			valid, err = validateMetadata(metadata)
			if err != nil {
				return nil, err
			}
		}

		if !valid {
			metadata = nil
		}
	}

	if privateOffset != 0 {
		private = data[privateOffset : privateOffset+privateLength]
	}

	value.SetWOFFMetadata(metadata, private)
	value.SetWOFFVersion(binary.BigEndian.Uint16(data[20:]), binary.BigEndian.Uint16(data[22:]))

	return value, nil
}

// Encode uses zlib quality 6.
func Encode(value *font.Font) ([]byte, error) {
	return EncodeWithQuality(value, 6)
}

// EncodeWithQuality accepts levels 0 through 9. Tables are stored raw unless
// compression makes them smaller; metadata always uses zlib framing.
func EncodeWithQuality(value *font.Font, quality int) ([]byte, error) {
	return encodeWithLimit(value, quality, font.MaxSize)
}

func encodeWithLimit(value *font.Font, quality, limit int) ([]byte, error) {
	if quality < 0 || quality > 9 {
		return nil, fmt.Errorf("%w: WOFF quality must be between 0 and 9", font.ErrInvalid)
	}

	err := font.ValidateSize(value)
	if err != nil {
		return nil, err
	}

	encoded, err := sfnt.Encode(value)
	if err != nil {
		return nil, err
	}

	metadata, private := value.WOFFMetadata()
	if len(metadata) != 0 {
		valid, err := validateMetadata(metadata)
		if err != nil {
			return nil, err
		}

		if !valid {
			return nil, fmt.Errorf("%w: WOFF metadata XML", font.ErrInvalid)
		}
	}

	if uint64(len(encoded))+uint64(len(metadata))+uint64(len(private)) > uint64(limit) {
		return nil, font.ErrLimit
	}

	count := int(binary.BigEndian.Uint16(encoded[4:]))

	headerSize := 44 + count*20
	if headerSize > limit {
		return nil, font.ErrLimit
	}

	capacity := min(len(encoded)+32+count*4, limit)

	result := make([]byte, headerSize, capacity)
	copy(result, "wOFF")
	copy(result[4:], encoded[:4])
	binary.BigEndian.PutUint16(result[12:], uint16(count))
	binary.BigEndian.PutUint32(result[16:], uint32(len(encoded)))

	major, minor := value.WOFFVersion()

	binary.BigEndian.PutUint16(result[20:], major)
	binary.BigEndian.PutUint16(result[22:], minor)

	var buffer bytes.Buffer

	writer, err := zlib.NewWriterLevel(&buffer, quality)
	if err != nil {
		return nil, err
	}

	entries := make([]tableEntry, count)

	for index := range entries {
		record := encoded[12+index*16:]
		entries[index] = tableEntry{index: index, offset: int(binary.BigEndian.Uint32(record[8:])), length: int(binary.BigEndian.Uint32(record[12:])), stored: int(binary.BigEndian.Uint32(record[12:]))}
	}

	slices.SortFunc(entries, compareEntries)

	for _, entry := range entries {
		index := entry.index
		record := encoded[12+index*16:]
		offset := entry.offset
		length := entry.length
		table := encoded[offset : offset+length]
		stored := table

		if quality != 0 && length != 0 {
			err = compress(writer, &buffer, table)
			if err != nil {
				return nil, err
			}

			if buffer.Len() < length {
				stored = buffer.Bytes()
			}
		}

		if align4(len(stored)) > limit-len(result) {
			return nil, font.ErrLimit
		}

		directory := result[44+index*20:]
		copy(directory, record[:4])
		binary.BigEndian.PutUint32(directory[4:], uint32(len(result)))
		binary.BigEndian.PutUint32(directory[8:], uint32(len(stored)))
		binary.BigEndian.PutUint32(directory[12:], uint32(length))
		copy(directory[16:], record[4:8])

		result = append(result, stored...)
		result = append(result, make([]byte, align4(len(result))-len(result))...)
	}

	if len(metadata) != 0 {
		err = compress(writer, &buffer, metadata)
		if err != nil {
			return nil, err
		}

		if buffer.Len() > limit-len(result) {
			return nil, font.ErrLimit
		}

		binary.BigEndian.PutUint32(result[24:], uint32(len(result)))
		binary.BigEndian.PutUint32(result[28:], uint32(buffer.Len()))
		binary.BigEndian.PutUint32(result[32:], uint32(len(metadata)))
		result = append(result, buffer.Bytes()...)
	}

	if len(private) != 0 {
		offset := align4(len(result))
		if len(private) > limit-offset {
			return nil, font.ErrLimit
		}

		result = append(result, make([]byte, offset-len(result))...)
		binary.BigEndian.PutUint32(result[36:], uint32(offset))
		binary.BigEndian.PutUint32(result[40:], uint32(len(private)))
		result = append(result, private...)
	}

	binary.BigEndian.PutUint32(result[8:], uint32(len(result)))

	return result, nil
}

func decompress(data []byte, size int) ([]byte, error) {
	input := bytes.NewReader(data)

	reader, err := zlib.NewReader(input)
	if err != nil {
		return nil, fmt.Errorf("%w: WOFF zlib header", font.ErrInvalid)
	}

	defer reader.Close()
	result := make([]byte, size)

	_, err = io.ReadFull(reader, result)
	if err != nil {
		return nil, fmt.Errorf("%w: WOFF zlib stream: %v", font.ErrInvalid, err)
	}

	var extra [1]byte

	count, err := reader.Read(extra[:])
	if count != 0 || !errors.Is(err, io.EOF) || input.Len() != 0 {
		return nil, fmt.Errorf("%w: WOFF zlib length or checksum", font.ErrInvalid)
	}

	return result, nil
}

func compress(writer *zlib.Writer, buffer *bytes.Buffer, data []byte) error {
	// Reuse the compressor and its output buffer for every independent stream.
	buffer.Reset()
	writer.Reset(buffer)

	_, err := writer.Write(data)
	if err != nil {
		return err
	}

	return writer.Close()
}

func compareEntries(left, right tableEntry) int {
	if left.offset != right.offset {
		return left.offset - right.offset
	}

	return left.stored - right.stored
}

func zeroPadding(data []byte, start, end int) bool {
	if end > len(data) {
		return false
	}

	for _, value := range data[start:end] {
		if value != 0 {
			return false
		}
	}

	return true
}

func align4(value int) int {
	return (value + 3) &^ 3
}
