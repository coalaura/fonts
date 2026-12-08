// Package woff2 implements WOFF 2.0 font compression entirely in Go.
package woff2

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"github.com/andybalholm/brotli"
	"github.com/coalaura/fonts/internal/font"
	"github.com/coalaura/fonts/internal/sfnt"
	"github.com/coalaura/fonts/internal/woff2dir"
)

const collectionFlavor = 0x74746366

type Codec struct{}

// CollectionDecoder retains a decompressed WOFF2 container for selected-member
// decoding. Each Decode call returns an independent font; a failed member does
// not prevent decoding other members.
type CollectionDecoder struct {
	parsed *container
}

type tableEntry struct {
	tag          font.Tag
	length       uint32
	transform    byte
	transformed  bool
	data         []byte
	storedLength uint32
}

type faceEntry struct {
	flavor  font.Flavor
	indices []uint16
}

type container struct {
	tables      []tableEntry
	faces       []faceEntry
	metadata    []byte
	privateData []byte
	major       uint16
	minor       uint16
	collection  bool
}

func (Codec) Decode(data []byte) (*font.Font, error) {
	return Decode(data)
}

func (Codec) Encode(value *font.Font) ([]byte, error) {
	return Encode(value)
}

// Decode reconstructs and validates only the selected zero-based member.
func (decoder *CollectionDecoder) Decode(index int) (*font.Font, error) {
	if decoder.parsed == nil || index < 0 || index >= len(decoder.parsed.faces) {
		return nil, fmt.Errorf("%w: WOFF2 collection index %d", font.ErrInvalid, index)
	}

	return decoder.parsed.font(index)
}

func (parsed *container) font(index int) (*font.Font, error) {
	face := parsed.faces[index]

	tables := make(map[font.Tag][]byte, len(face.indices))
	entries := make(map[font.Tag]tableEntry, len(face.indices))

	for _, tableIndex := range face.indices {
		entry := parsed.tables[tableIndex]
		if _, exists := tables[entry.tag]; exists {
			return nil, fmt.Errorf("%w: duplicate WOFF2 table", font.ErrInvalid)
		}

		tables[entry.tag] = entry.data
		entries[entry.tag] = entry
	}

	glyf, hasGlyf := entries["glyf"]
	loca, hasLoca := entries["loca"]

	if hasGlyf != hasLoca || glyf.transformed != loca.transformed {
		return nil, fmt.Errorf("%w: glyf/loca transform mismatch", font.ErrInvalid)
	}

	if glyf.transformed {
		head := tables["head"]
		maxp := tables["maxp"]

		if len(head) < 54 || len(maxp) < 6 {
			return nil, fmt.Errorf("%w: transformed glyph dependencies", font.ErrInvalid)
		}

		glyphData, locations, err := reconstructGlyf(glyf.data, binary.BigEndian.Uint16(maxp[4:]), binary.BigEndian.Uint16(head[50:]))
		if err != nil {
			return nil, err
		}

		if len(locations) != int(loca.length) {
			return nil, fmt.Errorf("%w: transformed loca length", font.ErrInvalid)
		}

		tables["glyf"] = glyphData
		tables["loca"] = locations
	}

	if entries["hmtx"].transformed {
		metrics, err := reconstructHmtx(entries["hmtx"].data, tables)
		if err != nil {
			return nil, err
		}

		if len(metrics) != int(entries["hmtx"].length) {
			return nil, fmt.Errorf("%w: transformed hmtx length", font.ErrInvalid)
		}

		tables["hmtx"] = metrics
	}

	size := len(parsed.metadata) + len(parsed.privateData)

	for _, data := range tables {
		size += len(data)
		if size > font.MaxSize {
			return nil, font.ErrLimit
		}
	}

	result := font.FromTables(face.flavor, tables)
	result.SetWOFFMetadata(parsed.metadata, parsed.privateData)
	result.SetWOFFVersion(parsed.major, parsed.minor)

	err := result.Validate()
	if err != nil {
		return nil, err
	}

	return result, nil
}

func Decode(data []byte) (*font.Font, error) {
	parsed, err := parse(data)
	if err != nil {
		return nil, err
	}

	if parsed.collection {
		return nil, font.ErrCollection
	}

	return parsed.font(0)
}

func DecodeCollection(data []byte) (*font.Collection, error) {
	parsed, err := parse(data)
	if err != nil {
		return nil, err
	}

	if !parsed.collection {
		return nil, fmt.Errorf("%w: not a WOFF2 collection", font.ErrInvalid)
	}

	result := &font.Collection{Fonts: make([]*font.Font, len(parsed.faces))}
	total := 0

	for index := range result.Fonts {
		for _, tableIndex := range parsed.faces[index].indices {
			total += int(parsed.tables[tableIndex].length)
		}

		if total > font.MaxSize {
			return nil, font.ErrLimit
		}

		result.Fonts[index], err = parsed.font(index)
		if err != nil {
			return nil, fmt.Errorf("face %d: %w", index, err)
		}
		// Transformed glyf's declared length can differ from its reconstruction.
		// Account for actual storage, including per-face auxiliary data copies.
		for _, tableIndex := range parsed.faces[index].indices {
			total -= int(parsed.tables[tableIndex].length)
		}

		total += result.Fonts[index].DataSize()
		if total > font.MaxSize {
			return nil, font.ErrLimit
		}
	}

	return result, nil
}

// DecodeCollectionFace decodes only the selected zero-based WOFF2 member.
// Other members' outlines are not reconstructed or validated.
func DecodeCollectionFace(data []byte, index int) (*font.Font, error) {
	decoder, err := NewCollectionDecoder(data)
	if err != nil {
		return nil, err
	}

	return decoder.Decode(index)
}

// NewCollectionDecoder parses and decompresses a collection once without
// reconstructing member outlines. The decoder owns the parsed table data.
func NewCollectionDecoder(data []byte) (*CollectionDecoder, error) {
	parsed, err := parse(data)
	if err != nil {
		return nil, err
	}

	if !parsed.collection {
		return nil, fmt.Errorf("%w: not a WOFF2 collection", font.ErrInvalid)
	}

	parsed.privateData = bytes.Clone(parsed.privateData)

	return &CollectionDecoder{parsed: parsed}, nil
}

func Encode(value *font.Font) ([]byte, error) {
	return EncodeWithQuality(value, 9)
}

// EncodeWithQuality encodes a font using Brotli quality 0 through 11 for
// font data and metadata. Level 11 is slower but generally smaller.
func EncodeWithQuality(value *font.Font, quality int) ([]byte, error) {
	if value == nil {
		return nil, font.ErrInvalid
	}

	return encodeFonts([]*font.Font{value}, false, quality)
}

func EncodeCollection(value *font.Collection) ([]byte, error) {
	return EncodeCollectionWithQuality(value, 9)
}

// EncodeCollectionWithQuality is EncodeWithQuality for a font collection.
func EncodeCollectionWithQuality(value *font.Collection, quality int) ([]byte, error) {
	if value == nil || len(value.Fonts) == 0 || len(value.Fonts) > 4096 {
		return nil, font.ErrInvalid
	}

	return encodeFonts(value.Fonts, true, quality)
}

func parse(data []byte) (*container, error) {
	if len(data) > font.MaxSize {
		return nil, font.ErrLimit
	}

	if len(data) < 48 || string(data[:4]) != "wOF2" || uint64(binary.BigEndian.Uint32(data[8:])) != uint64(len(data)) {
		return nil, fmt.Errorf("%w: WOFF2 header", font.ErrInvalid)
	}

	flavor := binary.BigEndian.Uint32(data[4:])

	count := int(binary.BigEndian.Uint16(data[12:]))
	compressedSize := font.BoundedUint32(data[20:])

	if count == 0 || compressedSize == 0 {
		return nil, fmt.Errorf("%w: empty WOFF2 directory or stream", font.ErrInvalid)
	}

	parsed := &container{
		tables:     make([]tableEntry, count),
		major:      binary.BigEndian.Uint16(data[24:]),
		minor:      binary.BigEndian.Uint16(data[26:]),
		collection: flavor == collectionFlavor,
	}

	input := cursor{data: data, offset: 48}
	total := uint64(0)

	for index := range parsed.tables {
		flags := input.byte()
		tagIndex := flags & 63
		entry := &parsed.tables[index]

		if tagIndex == 63 {
			entry.tag = font.Tag(input.take(4))
		} else {
			entry.tag = woff2dir.Tags[tagIndex]
		}

		entry.length = input.base128()
		entry.storedLength = entry.length
		entry.transform = flags >> 6

		if entry.tag == "glyf" || entry.tag == "loca" {
			if entry.transform != 0 && entry.transform != 3 {
				return nil, fmt.Errorf("%w: glyf/loca transform version", font.ErrUnsupported)
			}

			entry.transformed = entry.transform == 0
		} else {
			entry.transformed = entry.transform != 0
			if entry.transformed && (entry.tag != "hmtx" || entry.transform != 1) {
				return nil, fmt.Errorf("%w: %s transform version %d", font.ErrUnsupported, entry.tag, entry.transform)
			}
		}

		if entry.transformed {
			entry.storedLength = input.base128()
		}

		if entry.tag == "loca" && entry.transformed && entry.storedLength != 0 {
			return nil, fmt.Errorf("%w: transformed loca data", font.ErrInvalid)
		}

		total += uint64(entry.storedLength)
		if total > font.MaxSize || entry.length > font.MaxSize {
			return nil, font.ErrLimit
		}
	}

	if input.err != nil {
		return nil, input.err
	}

	if parsed.collection {
		version := input.uint32()
		faces := int(input.uint255())

		if (version != 0x10000 && version != 0x20000) || faces == 0 || faces > 4096 {
			return nil, fmt.Errorf("%w: WOFF2 collection directory", font.ErrInvalid)
		}

		parsed.faces = make([]faceEntry, faces)

		for index := range parsed.faces {
			face := &parsed.faces[index]
			tables := int(input.uint255())
			face.flavor = font.Flavor(input.uint32())

			if tables == 0 || tables > count || tables > 4095 {
				return nil, fmt.Errorf("%w: WOFF2 face table count", font.ErrInvalid)
			}

			face.indices = make([]uint16, tables)
			glyfIndex := -1
			locaIndex := -1

			for table := range face.indices {
				tableIndex := input.uint255()
				if int(tableIndex) >= count {
					return nil, fmt.Errorf("%w: WOFF2 collection table index", font.ErrInvalid)
				}

				face.indices[table] = tableIndex

				if parsed.tables[tableIndex].tag == "glyf" {
					glyfIndex = int(tableIndex)
				}

				if parsed.tables[tableIndex].tag == "loca" {
					locaIndex = int(tableIndex)
				}
			}

			if (glyfIndex >= 0 || locaIndex >= 0) && (glyfIndex < 0 || locaIndex != glyfIndex+1) {
				return nil, fmt.Errorf("%w: WOFF2 collection glyph pairing", font.ErrInvalid)
			}
		}
	} else {
		if count > 4095 {
			return nil, font.ErrLimit
		}

		face := faceEntry{flavor: font.Flavor(flavor), indices: make([]uint16, count)}

		for index := range face.indices {
			face.indices[index] = uint16(index)
		}

		parsed.faces = []faceEntry{face}
	}

	compressed := input.take(compressedSize)

	if input.err != nil {
		return nil, input.err
	}

	uncompressed, err := decompress(compressed, int(total))
	if err != nil {
		return nil, err
	}

	offset := 0

	for index := range parsed.tables {
		entry := &parsed.tables[index]
		entry.data = uncompressed[offset : offset+int(entry.storedLength)]
		offset += int(entry.storedLength)
	}

	metaOffset := font.BoundedUint32(data[28:])
	metaLength := font.BoundedUint32(data[32:])
	metaOriginal := font.BoundedUint32(data[36:])
	privateOffset := font.BoundedUint32(data[40:])
	privateLength := font.BoundedUint32(data[44:])

	end := input.offset

	if metaOffset == 0 {
		if metaLength != 0 || metaOriginal != 0 {
			return nil, fmt.Errorf("%w: WOFF2 metadata fields", font.ErrInvalid)
		}
	} else {
		if metaOffset < end || metaOffset%4 != 0 || metaLength == 0 || metaOffset > len(data)-metaLength {
			return nil, fmt.Errorf("%w: WOFF2 metadata bounds", font.ErrInvalid)
		}

		parsed.metadata, err = decompress(data[metaOffset:metaOffset+metaLength], metaOriginal)
		if err != nil {
			return nil, err
		}

		end = metaOffset + metaLength
	}

	if privateOffset == 0 {
		if privateLength != 0 {
			return nil, fmt.Errorf("%w: WOFF2 private data fields", font.ErrInvalid)
		}
	} else {
		if privateOffset < end || privateOffset%4 != 0 || privateLength == 0 || privateOffset > len(data)-privateLength {
			return nil, fmt.Errorf("%w: WOFF2 private data bounds", font.ErrInvalid)
		}

		parsed.privateData = data[privateOffset : privateOffset+privateLength]
	}

	return parsed, nil
}

func decompress(data []byte, size int) ([]byte, error) {
	if size < 0 || size > font.MaxSize {
		return nil, font.ErrLimit
	}

	reader := brotli.NewReader(bytes.NewReader(data))
	result := make([]byte, size)

	_, err := io.ReadFull(reader, result)
	if err != nil {
		return nil, fmt.Errorf("%w: Brotli stream: %v", font.ErrInvalid, err)
	}

	var extra [1]byte

	count, err := reader.Read(extra[:])
	if count != 0 || !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: Brotli length mismatch", font.ErrInvalid)
	}

	return result, nil
}

func compress(data []byte, quality int) ([]byte, error) {
	var output bytes.Buffer

	writer := brotli.NewWriterLevel(&output, quality)

	_, err := writer.Write(data)
	if err != nil {
		return nil, err
	}

	err = writer.Close()
	if err != nil {
		return nil, err
	}

	return output.Bytes(), nil
}

func encodeFonts(fonts []*font.Font, collection bool, quality int) ([]byte, error) {
	if quality < 0 || quality > 11 {
		return nil, fmt.Errorf("%w: WOFF2 quality must be between 0 and 11", font.ErrInvalid)
	}

	entries := make([]tableEntry, 0, len(fonts)*20)
	faces := make([]faceEntry, len(fonts))
	sfntSize := 0

	if collection {
		sfntSize = 12 + len(fonts)*4
	}

	for index, value := range fonts {
		encoded, err := sfnt.Encode(value)
		if err != nil {
			return nil, err
		}

		sfntSize += len(encoded)
		if sfntSize > font.MaxSize {
			return nil, font.ErrLimit
		}

		normalized, err := sfnt.Decode(encoded)
		if err != nil {
			return nil, err
		}

		tags := normalized.Tags()

		// WOFF2 collections require glyf/loca to be adjacent in the global directory.
		if collection {
			for position, tag := range tags {
				if tag == "loca" {
					tags = append(tags[:position], tags[position+1:]...)

					break
				}
			}

			for position, tag := range tags {
				if tag == "glyf" {
					tags = append(tags, "")
					copy(tags[position+2:], tags[position+1:])
					tags[position+1] = "loca"

					break
				}
			}
		}

		transformed, err := transformGlyf(normalized)
		if err != nil {
			return nil, err
		}

		reconstructedLength := 0

		if transformed != nil {
			for glyphID := range normalized.GlyphCount() {
				glyph, glyphErr := normalized.TrueTypeGlyph(uint16(glyphID))
				if glyphErr != nil {
					return nil, glyphErr
				}

				encodedGlyph, glyphErr := font.EncodeGlyph(glyph)
				if glyphErr != nil {
					return nil, glyphErr
				}

				// The reference WOFF2 reconstruction pads every glyph to four bytes.
				reconstructedLength += (len(encodedGlyph) + 3) &^ 3
			}

			head, _ := normalized.Table("head")
			if binary.BigEndian.Uint16(head[50:]) == 0 && reconstructedLength > 131070 {
				transformed = nil
			}
		}

		faces[index] = faceEntry{flavor: font.Flavor(value.SFNTSignature()), indices: make([]uint16, 0, len(tags))}

		for _, tag := range tags {
			if len(entries) >= 65535 {
				return nil, font.ErrLimit
			}

			data, _ := normalized.Table(tag)
			entry := tableEntry{tag: tag, length: uint32(len(data)), data: data}

			if tag == "head" {
				clear(data[8:12])
				flags := binary.BigEndian.Uint16(data[16:])
				binary.BigEndian.PutUint16(data[16:], flags|0x0800)
			}

			if tag == "glyf" || tag == "loca" {
				entry.transform = 3

				if transformed != nil {
					entry.transformed = true
					entry.transform = 0
					entry.data = nil

					if tag == "glyf" {
						entry.data = transformed
						sfntSize += reconstructedLength - ((len(data) + 3) &^ 3)
						entry.length = uint32(reconstructedLength)
					}
				}
			}

			faces[index].indices = append(faces[index].indices, uint16(len(entries)))
			entries = append(entries, entry)
		}
	}

	if collection {
		entries = deduplicateTables(entries, faces)
	}

	sfntSize = 0

	if collection {
		sfntSize = 12 + len(faces)*4
	}

	for _, face := range faces {
		sfntSize += 12 + len(face.indices)*16
	}

	for _, entry := range entries {
		if uint64(entry.length)+uint64(sfntSize)+3 > font.MaxSize {
			return nil, font.ErrLimit
		}

		sfntSize += (int(entry.length) + 3) &^ 3
	}

	directory := make([]byte, 0, len(entries)*8)
	stream := make([]byte, 0, sfntSize)

	for _, entry := range entries {
		tagIndex := byte(63)

		for index, tag := range woff2dir.Tags {
			if tag == entry.tag {
				tagIndex = byte(index)

				break
			}
		}

		directory = append(directory, tagIndex|entry.transform<<6)

		if tagIndex == 63 {
			directory = append(directory, entry.tag...)
		}

		directory = appendBase128(directory, entry.length)

		if entry.transformed {
			directory = appendBase128(directory, uint32(len(entry.data)))
		}

		stream = append(stream, entry.data...)
	}

	if collection {
		directory = binary.BigEndian.AppendUint32(directory, 0x10000)
		directory = append255(directory, uint16(len(faces)))

		for _, face := range faces {
			directory = append255(directory, uint16(len(face.indices)))
			directory = binary.BigEndian.AppendUint32(directory, uint32(face.flavor))

			for _, index := range face.indices {
				directory = append255(directory, index)
			}
		}
	}

	compressed, err := compress(stream, quality)
	if err != nil {
		return nil, err
	}

	result := make([]byte, 48, 48+len(directory)+len(compressed))
	copy(result, "wOF2")

	flavor := fonts[0].SFNTSignature()

	if collection {
		flavor = collectionFlavor
	}

	binary.BigEndian.PutUint32(result[4:], flavor)
	binary.BigEndian.PutUint16(result[12:], uint16(len(entries)))
	binary.BigEndian.PutUint32(result[16:], uint32(sfntSize))
	binary.BigEndian.PutUint32(result[20:], uint32(len(compressed)))

	major, minor := fonts[0].WOFFVersion()

	binary.BigEndian.PutUint16(result[24:], major)
	binary.BigEndian.PutUint16(result[26:], minor)

	result = append(result, directory...)
	result = append(result, compressed...)

	metadata, privateData := fonts[0].WOFFMetadata()
	if len(metadata) > 0 {
		compressed, err = compress(metadata, quality)
		if err != nil {
			return nil, err
		}

		for len(result)%4 != 0 {
			result = append(result, 0)
		}

		binary.BigEndian.PutUint32(result[28:], uint32(len(result)))
		binary.BigEndian.PutUint32(result[32:], uint32(len(compressed)))
		binary.BigEndian.PutUint32(result[36:], uint32(len(metadata)))

		result = append(result, compressed...)
	}

	if len(privateData) > 0 {
		for len(result)%4 != 0 {
			result = append(result, 0)
		}

		binary.BigEndian.PutUint32(result[40:], uint32(len(result)))
		binary.BigEndian.PutUint32(result[44:], uint32(len(privateData)))

		result = append(result, privateData...)
	}

	for len(privateData) == 0 && len(result)%4 != 0 {
		result = append(result, 0)
	}

	if len(result) > font.MaxSize {
		return nil, font.ErrLimit
	}

	binary.BigEndian.PutUint32(result[8:], uint32(len(result)))

	return result, nil
}

func deduplicateTables(entries []tableEntry, faces []faceEntry) []tableEntry {
	result := make([]tableEntry, 0, len(entries))
	shared := make(map[[32]byte][]int, len(entries))

	for face := range faces {
		for position := 0; position < len(faces[face].indices); position++ {
			entry := entries[faces[face].indices[position]]
			key := sha256.Sum256(entry.data)
			found := -1
			pair := entry.tag == "glyf"

			for _, candidate := range shared[key] {
				if !equalEntry(entry, result[candidate]) {
					continue
				}

				if pair && (candidate+1 >= len(result) || !equalEntry(entries[faces[face].indices[position+1]], result[candidate+1])) {
					continue
				}

				found = candidate

				break
			}

			if found < 0 {
				found = len(result)
				result = append(result, entry)
				shared[key] = append(shared[key], found)

				if pair {
					result = append(result, entries[faces[face].indices[position+1]])
				}
			}

			faces[face].indices[position] = uint16(found)

			if pair {
				position++
				faces[face].indices[position] = uint16(found + 1)
			}
		}
	}

	return result
}

func equalEntry(left, right tableEntry) bool {
	return left.tag == right.tag && left.length == right.length && left.transform == right.transform && bytes.Equal(left.data, right.data)
}
