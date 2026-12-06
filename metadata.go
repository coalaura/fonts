package fonts

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"slices"

	"github.com/coalaura/fonts/internal/font"
	"github.com/coalaura/fonts/internal/sfnt"
)

// Metadata describes a single default face and its optional variations.
type Metadata = font.Metadata

type metadataTable struct {
	tag      Tag
	offset   int64
	stored   int64
	length   int64
	checksum uint32
}

// ReadMetadata reads default-face information and variations from a TTF, OTF,
// WOFF or WOFF2 file. Static fonts have empty variations. Collections return
// ErrCollection. The supplied size must be the file's size.
//
// This is partial validation: directory bounds, resource limits and the consumed
// name, OS/2, head and optional fvar tables are checked using the same metadata
// parsers as Font.Info and Font.Variations. SFNT and WOFF also check the selected
// tables' checksums. Unrelated table contents, padding, whole-font checksums and
// optional container metadata are not validated. Use Decode for full validation.
//
// WOFF2 must decompress through the last required table, discarding intervening
// bytes without reconstructing outlines. Table order therefore determines the
// work saved; late metadata can require nearly all compressed input. Brotli may
// read ahead. The remaining stream and its end marker are not validated.
func ReadMetadata(r io.ReaderAt, size int64) (*Metadata, error) {
	if size > font.MaxSize {
		return nil, ErrLimit
	}

	if size < 4 {
		return nil, fmt.Errorf("%w: font signature", ErrInvalid)
	}

	var signature [4]byte

	err := readMetadataAt(r, size, signature[:], 0)
	if err != nil {
		return nil, err
	}

	switch string(signature[:]) {
	case "ttcf":
		return nil, ErrCollection
	case "wOFF":
		return readWOFFMetadata(r, size)
	case "wOF2":
		return readWOFF2Metadata(r, size)
	default:
		return readSFNTMetadata(r, size)
	}
}

// ReadMetadataFile opens path, reads its single-face metadata and closes it.
func ReadMetadataFile(path string) (*Metadata, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}

	defer file.Close()

	stat, err := file.Stat()
	if err != nil {
		return nil, err
	}

	return ReadMetadata(file, stat.Size())
}

func readSFNTMetadata(reader io.ReaderAt, size int64) (*Metadata, error) {
	var header [12]byte

	err := readMetadataAt(reader, size, header[:], 0)
	if err != nil {
		return nil, err
	}

	err = metadataFlavor(header[:4])
	if err != nil {
		return nil, err
	}

	count := int(binary.BigEndian.Uint16(header[4:]))
	if count == 0 || count > 4095 || int64(count) > (size-12)/16 {
		return nil, fmt.Errorf("%w: SFNT directory", ErrInvalid)
	}

	directory := make([]byte, count*16)

	err = readMetadataAt(reader, size, directory, 12)
	if err != nil {
		return nil, err
	}

	entries := make([]metadataTable, count)
	seen := make(map[Tag]bool, count)
	total := int64(0)

	for index := range entries {
		record := directory[index*16:]

		entry := &entries[index]
		entry.tag = Tag(record[:4])
		entry.offset = int64(binary.BigEndian.Uint32(record[8:]))
		entry.length = int64(binary.BigEndian.Uint32(record[12:]))
		entry.stored = entry.length
		entry.checksum = binary.BigEndian.Uint32(record[4:])

		total += entry.length

		if total > font.MaxSize {
			return nil, ErrLimit
		}

		if entry.offset%4 != 0 || entry.offset > size-entry.length || (entry.length != 0 && entry.offset < int64(12+count*16)) || seen[entry.tag] {
			return nil, fmt.Errorf("%w: SFNT table bounds or duplicate tag", ErrInvalid)
		}

		seen[entry.tag] = true
	}

	slices.SortFunc(entries, compareMetadataTables)

	for index := 1; index < len(entries); index++ {
		if entries[index].offset < entries[index-1].offset+entries[index-1].stored {
			return nil, fmt.Errorf("%w: overlapping tables", ErrInvalid)
		}
	}

	return readMetadataTables(reader, size, entries, false)
}

func readMetadataTables(reader io.ReaderAt, size int64, entries []metadataTable, compressed bool) (*Metadata, error) {
	tables := make(map[Tag][]byte, 4)

	for _, entry := range entries {
		if !isMetadataTable(entry.tag) {
			continue
		}

		var (
			data []byte
			err  error
		)

		if compressed && entry.stored < entry.length {
			data, err = inflateMetadataTable(io.NewSectionReader(reader, entry.offset, entry.stored), entry.length)
		} else {
			data = make([]byte, int(entry.length))
			err = readMetadataAt(reader, size, data, entry.offset)
		}

		if err != nil {
			return nil, fmt.Errorf("%s: %w", entry.tag, err)
		}

		checksum := sfnt.Checksum(data)

		if entry.tag == "head" && len(data) >= 12 {
			checksum -= binary.BigEndian.Uint32(data[8:])
		}

		if checksum != entry.checksum {
			return nil, fmt.Errorf("%w: %s checksum", ErrInvalid, entry.tag)
		}

		tables[entry.tag] = data
	}

	return font.ParseMetadata(tables)
}

func readMetadataAt(reader io.ReaderAt, size int64, data []byte, offset int64) error {
	if offset < 0 || offset > size-int64(len(data)) {
		return fmt.Errorf("%w: metadata bounds", ErrInvalid)
	}

	count, err := reader.ReadAt(data, offset)
	if count == len(data) {
		return nil
	}

	if err == nil {
		err = io.ErrUnexpectedEOF
	}

	return fmt.Errorf("%w: metadata read: %w", ErrInvalid, err)
}

func metadataFlavor(data []byte) error {
	flavor := binary.BigEndian.Uint32(data)
	if flavor == 0x74746366 {
		return ErrCollection
	}

	if flavor != uint32(TrueType) && flavor != uint32(CFF) && flavor != 0x74727565 {
		return fmt.Errorf("%w: font flavor %08x", ErrUnsupported, flavor)
	}

	return nil
}

func isMetadataTable(tag Tag) bool {
	return tag == "name" || tag == "OS/2" || tag == "head" || tag == "fvar"
}

func compareMetadataTables(left, right metadataTable) int {
	if left.offset != right.offset {
		return int(left.offset - right.offset)
	}

	return int(left.stored - right.stored)
}
