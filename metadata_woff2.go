package fonts

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"

	"github.com/andybalholm/brotli"
	"github.com/coalaura/fonts/internal/font"
	"github.com/coalaura/fonts/internal/woff2dir"
)

type metadataWOFF2Input struct {
	reader io.LimitedReader
	err    error
}

func (input *metadataWOFF2Input) Read(data []byte) (int, error) {
	if input.err != nil {
		return 0, input.err
	}

	count, err := input.reader.Read(data)
	if count > 0 {
		// Brotli can lose errors returned with bytes. Defer the error until it
		// needs more input, allowing completed metadata to return successfully.
		input.err = err

		return count, nil
	}

	return count, err
}

func readWOFF2Metadata(reader io.ReaderAt, size int64) (*Metadata, error) {
	var header [48]byte

	err := readMetadataAt(reader, size, header[:], 0)
	if err != nil {
		return nil, err
	}

	err = metadataFlavor(header[4:8])
	if err != nil {
		return nil, err
	}

	if int64(binary.BigEndian.Uint32(header[8:])) != size {
		return nil, fmt.Errorf("%w: WOFF2 header", ErrInvalid)
	}

	count := int(binary.BigEndian.Uint16(header[12:]))
	compressedSize := int64(binary.BigEndian.Uint32(header[20:]))

	// WOFF2 readers ignore reserved and the advisory totalSfntSize. Limits use
	// the file size and validated directory lengths instead.
	if count > 4095 {
		return nil, ErrLimit
	}

	if count == 0 || compressedSize == 0 || int64(count)*2 > size-48 {
		return nil, fmt.Errorf("%w: WOFF2 directory or stream", ErrInvalid)
	}

	section := io.NewSectionReader(reader, 48, size-48)
	input := bufio.NewReaderSize(section, 1024)

	entries, stored, original, err := readWOFF2MetadataDirectory(input, count)
	if err != nil {
		return nil, err
	}

	position, err := section.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, err
	}

	streamOffset := 48 + position - int64(input.Buffered())
	if compressedSize > size-streamOffset {
		return nil, fmt.Errorf("%w: WOFF2 compressed bounds", ErrInvalid)
	}

	_, err = metadataContainerBlocks(header[28:], size, streamOffset+compressedSize, max(stored, original), false)
	if err != nil {
		return nil, err
	}

	last := -1

	for index, entry := range entries {
		if isMetadataTable(entry.tag) {
			last = index
		}
	}

	tables := make(map[Tag][]byte, 4)
	compressed := &metadataWOFF2Input{reader: io.LimitedReader{R: input, N: compressedSize}}
	stream := brotli.NewReader(compressed)

	// Reuse a bounded scratch buffer; skipped outlines never become table data.
	var scratch [32 * 1024]byte

	for index := 0; index <= last; index++ {
		entry := &entries[index]
		if isMetadataTable(entry.tag) {
			data := make([]byte, int(entry.length))

			_, err = io.ReadFull(stream, data)
			if err != nil {
				return nil, fmt.Errorf("%w: WOFF2 %s: %w", ErrInvalid, entry.tag, err)
			}

			tables[entry.tag] = data
		} else {
			remaining := entry.stored

			for remaining > 0 {
				length := min(remaining, int64(len(scratch)))

				_, err = io.ReadFull(stream, scratch[:length])
				if err != nil {
					return nil, fmt.Errorf("%w: WOFF2 skipped table: %w", ErrInvalid, err)
				}

				remaining -= length
			}
		}
	}

	return font.ParseMetadata(tables)
}

func readWOFF2MetadataDirectory(input *bufio.Reader, count int) ([]metadataTable, int64, int64, error) {
	entries := make([]metadataTable, count)
	seen := make(map[Tag]bool, count)
	stored := int64(0)
	original := int64(12 + count*16)

	for index := range entries {
		flags, err := input.ReadByte()
		if err != nil {
			return nil, 0, 0, fmt.Errorf("%w: WOFF2 directory: %w", ErrInvalid, err)
		}

		entry := &entries[index]

		tagIndex := flags & 63
		if tagIndex == 63 {
			var tag [4]byte

			_, err = io.ReadFull(input, tag[:])
			if err != nil {
				return nil, 0, 0, fmt.Errorf("%w: WOFF2 tag: %w", ErrInvalid, err)
			}

			entry.tag = Tag(tag[:])
		} else {
			entry.tag = woff2dir.Tags[tagIndex]
		}

		if seen[entry.tag] {
			return nil, 0, 0, fmt.Errorf("%w: duplicate WOFF2 table", ErrInvalid)
		}

		seen[entry.tag] = true

		entry.length, err = readMetadataBase128(input)
		if err != nil {
			return nil, 0, 0, err
		}

		transform := flags >> 6
		transformed := transform != 0

		if entry.tag == "glyf" || entry.tag == "loca" {
			if transform != 0 && transform != 3 {
				return nil, 0, 0, fmt.Errorf("%w: glyf/loca transform version", ErrUnsupported)
			}

			transformed = transform == 0
		} else if transformed && (entry.tag != "hmtx" || transform != 1) {
			return nil, 0, 0, fmt.Errorf("%w: %s transform version", ErrUnsupported, entry.tag)
		}

		entry.stored = entry.length

		if transformed {
			entry.stored, err = readMetadataBase128(input)
			if err != nil {
				return nil, 0, 0, err
			}
		}

		if entry.tag == "loca" && transformed && entry.stored != 0 {
			return nil, 0, 0, fmt.Errorf("%w: transformed loca data", ErrInvalid)
		}

		stored += entry.stored
		original += (entry.length + 3) &^ 3

		if stored > font.MaxSize || original > font.MaxSize {
			return nil, 0, 0, ErrLimit
		}
	}

	return entries, stored, original, nil
}

func readMetadataBase128(input io.ByteReader) (int64, error) {
	result := uint32(0)

	for index := range 5 {
		value, err := input.ReadByte()
		if err != nil {
			return 0, fmt.Errorf("%w: WOFF2 UIntBase128: %w", ErrInvalid, err)
		}

		if (index == 0 && value == 0x80) || result&0xfe000000 != 0 {
			return 0, fmt.Errorf("%w: UIntBase128 overflow or leading zero", ErrInvalid)
		}

		result = result<<7 | uint32(value&0x7f)

		if value&0x80 == 0 {
			return int64(result), nil
		}
	}

	return 0, fmt.Errorf("%w: UIntBase128 length", ErrInvalid)
}
