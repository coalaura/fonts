package woff2dir

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"

	"github.com/andybalholm/brotli"
	"github.com/coalaura/fonts/internal/font"
)

type metadataEntry struct {
	tag    font.Tag
	length uint32
	stored uint32
	data   []byte
}

// ReadCollectionMetadata reads only the metadata tables of each WOFF2 member.
// Intervening outline bytes are discarded without reconstruction or validation.
// Members retain their directory order, including members with invalid metadata.
func ReadCollectionMetadata(reader io.ReaderAt, size int64) ([]map[font.Tag][]byte, error) {
	if size > font.MaxSize {
		return nil, font.ErrLimit
	}

	if size < 48 {
		return nil, fmt.Errorf("%w: WOFF2 header", font.ErrInvalid)
	}

	section := io.NewSectionReader(reader, 0, size)

	var header [48]byte

	_, err := io.ReadFull(section, header[:])
	if err != nil {
		return nil, err
	}

	if string(header[:8]) != "wOF2ttcf" || int64(binary.BigEndian.Uint32(header[8:])) != size {
		return nil, fmt.Errorf("%w: WOFF2 collection header", font.ErrInvalid)
	}

	count := int(binary.BigEndian.Uint16(header[12:]))
	compressedSize := int64(binary.BigEndian.Uint32(header[20:]))

	if count == 0 || compressedSize == 0 || int64(count)*2 > size-48 {
		return nil, fmt.Errorf("%w: WOFF2 directory or stream", font.ErrInvalid)
	}

	input := bufio.NewReaderSize(section, 1024)

	entries, err := readMetadataEntries(input, count)
	if err != nil {
		return nil, err
	}

	indices, err := readMetadataFaces(input, entries)
	if err != nil {
		return nil, err
	}

	position, err := section.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, err
	}

	streamOffset := position - int64(input.Buffered())
	if compressedSize > size-streamOffset {
		return nil, fmt.Errorf("%w: WOFF2 compressed bounds", font.ErrInvalid)
	}

	err = metadataBlocks(header[28:], size, streamOffset+compressedSize)
	if err != nil {
		return nil, err
	}

	last := -1

	for index := range entries {
		if metadataTag(entries[index].tag) {
			last = index
		}
	}

	stream := brotli.NewReader(io.LimitReader(input, compressedSize))

	// Reuse bounded storage for skipped tables; outlines never become table data.
	var scratch [32 * 1024]byte

	for index := 0; index <= last; index++ {
		entry := &entries[index]
		if metadataTag(entry.tag) {
			entry.data = make([]byte, int(entry.length))
			_, err = io.ReadFull(stream, entry.data)
		} else {
			remaining := int64(entry.stored)

			for remaining > 0 {
				length := min(remaining, int64(len(scratch)))

				_, err = io.ReadFull(stream, scratch[:length])
				if err != nil {
					break
				}

				remaining -= length
			}
		}

		if err != nil {
			return nil, fmt.Errorf("%w: WOFF2 %s: %w", font.ErrInvalid, entry.tag, err)
		}
	}

	faces := make([]map[font.Tag][]byte, len(indices))

	for index, member := range indices {
		tables := make(map[font.Tag][]byte, 4)

		for _, tableIndex := range member {
			entry := &entries[tableIndex]
			if metadataTag(entry.tag) {
				tables[entry.tag] = entry.data
			}
		}

		faces[index] = tables
	}

	return faces, nil
}

func readMetadataEntries(input *bufio.Reader, count int) ([]metadataEntry, error) {
	entries := make([]metadataEntry, count)

	var (
		stored   uint64
		original uint64
	)

	for index := range entries {
		flags, err := input.ReadByte()
		if err != nil {
			return nil, err
		}

		entry := &entries[index]

		tagIndex := flags & 63
		if tagIndex == 63 {
			var tag [4]byte

			_, err = io.ReadFull(input, tag[:])
			if err != nil {
				return nil, err
			}

			entry.tag = font.Tag(tag[:])
		} else {
			entry.tag = Tags[tagIndex]
		}

		entry.length, err = readBase128(input)
		if err != nil {
			return nil, err
		}

		transform := flags >> 6
		transformed := transform != 0

		if entry.tag == "glyf" || entry.tag == "loca" {
			if transform != 0 && transform != 3 {
				return nil, fmt.Errorf("%w: glyf/loca transform version", font.ErrUnsupported)
			}

			transformed = transform == 0
		} else if transformed && (entry.tag != "hmtx" || transform != 1) {
			return nil, fmt.Errorf("%w: %s transform version", font.ErrUnsupported, entry.tag)
		}

		entry.stored = entry.length

		if transformed {
			entry.stored, err = readBase128(input)
			if err != nil {
				return nil, err
			}
		}

		if entry.tag == "loca" && transformed && entry.stored != 0 {
			return nil, fmt.Errorf("%w: transformed loca data", font.ErrInvalid)
		}

		stored += uint64(entry.stored)
		original += uint64(entry.length)

		if stored > font.MaxSize || original > font.MaxSize {
			return nil, font.ErrLimit
		}
	}

	return entries, nil
}

func readMetadataFaces(input *bufio.Reader, entries []metadataEntry) ([][]uint16, error) {
	var version [4]byte

	_, err := io.ReadFull(input, version[:])
	if err != nil {
		return nil, err
	}

	count, err := readUint255(input)
	if err != nil {
		return nil, err
	}

	if binary.BigEndian.Uint32(version[:]) != 0x10000 && binary.BigEndian.Uint32(version[:]) != 0x20000 || count == 0 || count > 4096 {
		return nil, fmt.Errorf("%w: WOFF2 collection directory", font.ErrInvalid)
	}

	faces := make([][]uint16, int(count))

	for index := range faces {
		tables, err := readUint255(input)
		if err != nil {
			return nil, err
		}

		var flavor [4]byte

		_, err = io.ReadFull(input, flavor[:])
		if err != nil {
			return nil, err
		}

		value := font.Flavor(binary.BigEndian.Uint32(flavor[:]))
		if value != font.TrueType && value != font.CFF && value != 0x74727565 {
			return nil, fmt.Errorf("%w: WOFF2 member flavor", font.ErrUnsupported)
		}

		if tables == 0 || int(tables) > len(entries) || tables > 4095 {
			return nil, fmt.Errorf("%w: WOFF2 face table count", font.ErrInvalid)
		}

		faces[index] = make([]uint16, int(tables))
		seen := make(map[font.Tag]bool, int(tables))

		for position := range faces[index] {
			tableIndex, err := readUint255(input)
			if err != nil {
				return nil, err
			}

			if int(tableIndex) >= len(entries) || seen[entries[tableIndex].tag] {
				return nil, fmt.Errorf("%w: WOFF2 member table index or duplicate tag", font.ErrInvalid)
			}

			seen[entries[tableIndex].tag] = true
			faces[index][position] = tableIndex
		}
	}

	return faces, nil
}

func readBase128(input io.ByteReader) (uint32, error) {
	result := uint32(0)

	for index := range 5 {
		value, err := input.ReadByte()
		if err != nil {
			return 0, err
		}

		if index == 0 && value == 0x80 || result&0xfe000000 != 0 {
			return 0, fmt.Errorf("%w: UIntBase128 overflow or leading zero", font.ErrInvalid)
		}

		result = result<<7 | uint32(value&0x7f)

		if value&0x80 == 0 {
			return result, nil
		}
	}

	return 0, fmt.Errorf("%w: UIntBase128 length", font.ErrInvalid)
}

func readUint255(input io.ByteReader) (uint16, error) {
	code, err := input.ReadByte()
	if err != nil {
		return 0, err
	}

	if code < 253 {
		return uint16(code), nil
	}

	value, err := input.ReadByte()
	if err != nil {
		return 0, err
	}

	if code == 253 {
		low, err := input.ReadByte()
		return uint16(value)<<8 | uint16(low), err
	}

	if code == 254 {
		return uint16(value) + 506, nil
	}

	return uint16(value) + 253, nil
}

func metadataTag(tag font.Tag) bool {
	return tag == "name" || tag == "OS/2" || tag == "head" || tag == "fvar"
}

func metadataBlocks(header []byte, size, end int64) error {
	metaOffset := int64(binary.BigEndian.Uint32(header))
	metaLength := int64(binary.BigEndian.Uint32(header[4:]))
	metaOriginal := int64(binary.BigEndian.Uint32(header[8:]))
	privateOffset := int64(binary.BigEndian.Uint32(header[12:]))
	privateLength := int64(binary.BigEndian.Uint32(header[16:]))

	if metaOffset == 0 {
		if metaLength != 0 || metaOriginal != 0 {
			return fmt.Errorf("%w: WOFF2 metadata fields", font.ErrInvalid)
		}
	} else {
		if metaOffset < end || metaOffset%4 != 0 || metaLength == 0 || metaOffset > size-metaLength {
			return fmt.Errorf("%w: WOFF2 metadata bounds", font.ErrInvalid)
		}

		end = metaOffset + metaLength
	}

	if metaOriginal > font.MaxSize {
		return font.ErrLimit
	}

	if privateOffset == 0 {
		if privateLength != 0 {
			return fmt.Errorf("%w: WOFF2 private data fields", font.ErrInvalid)
		}
	} else if privateOffset < end || privateOffset%4 != 0 || privateLength == 0 || privateOffset > size-privateLength {
		return fmt.Errorf("%w: WOFF2 private data bounds", font.ErrInvalid)
	}

	return nil
}
