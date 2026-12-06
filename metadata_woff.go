package fonts

import (
	"bufio"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/coalaura/fonts/internal/font"
)

func readWOFFMetadata(reader io.ReaderAt, size int64) (*Metadata, error) {
	var header [44]byte

	err := readMetadataAt(reader, size, header[:], 0)
	if err != nil {
		return nil, err
	}

	err = metadataFlavor(header[4:8])
	if err != nil {
		return nil, err
	}

	if int64(binary.BigEndian.Uint32(header[8:])) != size || binary.BigEndian.Uint16(header[14:]) != 0 {
		return nil, fmt.Errorf("%w: WOFF header", ErrInvalid)
	}

	count := int(binary.BigEndian.Uint16(header[12:]))
	if count == 0 || count > 4095 || int64(count) > (size-44)/20 {
		return nil, fmt.Errorf("%w: WOFF directory", ErrInvalid)
	}

	directory := make([]byte, count*20)

	err = readMetadataAt(reader, size, directory, 44)
	if err != nil {
		return nil, err
	}

	entries := make([]metadataTable, count)
	total := int64(12 + count*16)

	for index := range entries {
		record := directory[index*20:]

		entry := &entries[index]
		entry.tag = Tag(record[:4])
		entry.offset = int64(binary.BigEndian.Uint32(record[4:]))
		entry.stored = int64(binary.BigEndian.Uint32(record[8:]))
		entry.length = int64(binary.BigEndian.Uint32(record[12:]))
		entry.checksum = binary.BigEndian.Uint32(record[16:])

		total += (entry.length + 3) &^ 3

		if total > font.MaxSize {
			return nil, ErrLimit
		}

		if entry.stored > entry.length || entry.offset%4 != 0 || entry.offset > size-entry.stored {
			return nil, fmt.Errorf("%w: WOFF table bounds", ErrInvalid)
		}

		if index > 0 && entry.tag <= entries[index-1].tag {
			return nil, fmt.Errorf("%w: WOFF table order", ErrInvalid)
		}
	}

	declared := int64(binary.BigEndian.Uint32(header[16:]))
	if declared > font.MaxSize {
		return nil, ErrLimit
	}

	if total != declared {
		return nil, fmt.Errorf("%w: WOFF totalSfntSize", ErrInvalid)
	}

	slices.SortFunc(entries, compareMetadataTables)

	end := int64(44 + count*20)

	for _, entry := range entries {
		if entry.offset != end {
			return nil, fmt.Errorf("%w: WOFF table overlap or gap", ErrInvalid)
		}

		end = (entry.offset + entry.stored + 3) &^ 3
	}

	end, err = metadataContainerBlocks(header[24:], size, end, total, true)
	if err != nil {
		return nil, err
	}

	if end != size {
		return nil, fmt.Errorf("%w: WOFF trailing data", ErrInvalid)
	}

	return readMetadataTables(reader, size, entries, true)
}

func inflateMetadataTable(section *io.SectionReader, length int64) ([]byte, error) {
	input := bufio.NewReader(section)

	reader, err := zlib.NewReader(input)
	if err != nil {
		return nil, fmt.Errorf("%w: zlib header: %w", ErrInvalid, err)
	}

	defer reader.Close()

	data := make([]byte, int(length))

	_, err = io.ReadFull(reader, data)
	if err != nil {
		return nil, fmt.Errorf("%w: zlib stream: %w", ErrInvalid, err)
	}

	var extra [1]byte

	count, err := reader.Read(extra[:])
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: zlib trailer: %w", ErrInvalid, err)
	}

	if count != 0 || !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: zlib length or checksum", ErrInvalid)
	}

	// The ByteReader prevents hidden zlib read-ahead; subtract our buffered bytes
	// to distinguish stream contents from bytes merely fetched from the section.
	position, err := section.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, err
	}

	if position-int64(input.Buffered()) != section.Size() {
		return nil, fmt.Errorf("%w: zlib compressed length", ErrInvalid)
	}

	return data, nil
}

func metadataContainerBlocks(fields []byte, size, end, total int64, contiguous bool) (int64, error) {
	metaOffset := int64(binary.BigEndian.Uint32(fields))
	metaLength := int64(binary.BigEndian.Uint32(fields[4:]))
	metaOriginal := int64(binary.BigEndian.Uint32(fields[8:]))
	privateOffset := int64(binary.BigEndian.Uint32(fields[12:]))
	privateLength := int64(binary.BigEndian.Uint32(fields[16:]))

	if total+metaOriginal+privateLength > font.MaxSize {
		return 0, ErrLimit
	}

	if metaOffset == 0 {
		if metaLength != 0 || metaOriginal != 0 {
			return 0, fmt.Errorf("%w: container metadata fields", ErrInvalid)
		}
	} else {
		if metaOffset < end || metaOffset%4 != 0 || metaLength == 0 || metaOffset > size-metaLength || (contiguous && metaOffset != end) {
			return 0, fmt.Errorf("%w: container metadata bounds", ErrInvalid)
		}

		end = metaOffset + metaLength
	}

	if privateOffset == 0 {
		if privateLength != 0 {
			return 0, fmt.Errorf("%w: container private fields", ErrInvalid)
		}
	} else {
		if privateOffset < end || privateOffset%4 != 0 || privateLength == 0 || privateOffset > size-privateLength || (contiguous && privateOffset != (end+3)&^3) {
			return 0, fmt.Errorf("%w: container private bounds", ErrInvalid)
		}

		end = privateOffset + privateLength
	}

	return end, nil
}
