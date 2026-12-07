package system

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"

	"github.com/coalaura/fonts"
	"github.com/coalaura/fonts/internal/font"
	"github.com/coalaura/fonts/internal/sfnt"
)

type sourceKey struct {
	path  string
	index int
}

func readSource(item source) ([]Face, error) {
	file, err := os.Open(item.Path)
	if err != nil {
		return nil, err
	}

	defer file.Close()

	stat, err := file.Stat()
	if err != nil {
		return nil, err
	}

	offsets, err := faceOffsets(file, stat.Size())
	if err != nil {
		return nil, err
	}

	first := item.Index
	end := item.Index + 1

	if item.Index == -1 {
		first = 0
		end = len(offsets)
	}

	if first < 0 || end > len(offsets) {
		return nil, fmt.Errorf("%w: collection index %d", fonts.ErrInvalid, item.Index)
	}

	faces := make([]Face, 0, end-first)

	for index := first; index < end; index++ {
		face, err := readFaceMetadata(file, stat.Size(), offsets[index])
		if err != nil {
			return nil, fmt.Errorf("face %d: %w", index, err)
		}

		face.Path = item.Path
		face.Index = index

		faces = append(faces, face)
	}

	return faces, nil
}

func loadFace(face Face) (*fonts.Font, error) {
	file, err := os.Open(face.Path)
	if err != nil {
		return nil, err
	}

	defer file.Close()

	data, err := io.ReadAll(io.LimitReader(file, font.MaxSize+1))
	if err != nil {
		return nil, err
	}

	if len(data) > font.MaxSize {
		return nil, fonts.ErrLimit
	}

	var value *fonts.Font

	if len(data) >= 4 && string(data[:4]) == "ttcf" {
		value, err = sfnt.DecodeCollectionFace(data, face.Index)
	} else if face.Index != 0 {
		return nil, fmt.Errorf("%w: non-collection index %d", fonts.ErrInvalid, face.Index)
	} else {
		value, err = fonts.Decode(data)
	}

	if err != nil {
		return nil, err
	}

	// Detect replacements that changed the selected face between List and Load.
	actual, err := metadataFace(value)
	if err != nil {
		return nil, err
	}

	if face.PostScriptName != "" && actual.PostScriptName != face.PostScriptName || face.Family != "" && actual.Family != face.Family || face.Style != "" && actual.Style != face.Style || face.Weight != 0 && actual.Weight != face.Weight {
		return nil, fmt.Errorf("source face changed since discovery (now %s)", actual.String())
	}

	return value, nil
}

func faceOffsets(reader io.ReaderAt, size int64) ([]int64, error) {
	if size > font.MaxSize {
		return nil, fonts.ErrLimit
	}

	var header [12]byte

	err := readAt(reader, size, header[:], 0)
	if err != nil {
		return nil, err
	}

	if string(header[:4]) != "ttcf" {
		return []int64{0}, nil
	}

	version := binary.BigEndian.Uint32(header[4:])
	count := int64(binary.BigEndian.Uint32(header[8:]))

	if version != 0x10000 && version != 0x20000 || count == 0 || count > 4096 || count > (size-12)/4 || version == 0x20000 && size < 24+count*4 {
		return nil, fmt.Errorf("%w: collection directory", fonts.ErrInvalid)
	}

	directory := make([]byte, count*4)

	err = readAt(reader, size, directory, 12)
	if err != nil {
		return nil, err
	}

	offsets := make([]int64, count)

	for index := range offsets {
		offsets[index] = int64(binary.BigEndian.Uint32(directory[index*4:]))
	}

	return offsets, nil
}

func readFaceMetadata(reader io.ReaderAt, size, offset int64) (Face, error) {
	var header [12]byte

	err := readAt(reader, size, header[:], offset)
	if err != nil {
		return Face{}, err
	}

	flavor := fonts.Flavor(binary.BigEndian.Uint32(header[:]))
	if flavor != fonts.TrueType && flavor != fonts.CFF && flavor != 0x74727565 {
		return Face{}, fmt.Errorf("%w: installed source is not an SFNT font", fonts.ErrUnsupported)
	}

	count := int(binary.BigEndian.Uint16(header[4:]))
	if count == 0 || count > 4095 {
		return Face{}, fmt.Errorf("%w: SFNT table count", fonts.ErrInvalid)
	}

	directory := make([]byte, count*16)

	err = readAt(reader, size, directory, offset+12)
	if err != nil {
		return Face{}, err
	}

	tables := make(map[fonts.Tag][]byte, 3)
	total := int64(0)

	for index := range count {
		record := directory[index*16:]

		tag := fonts.Tag(record[:4])
		if tag != "name" && tag != "OS/2" && tag != "head" {
			continue
		}

		start := int64(binary.BigEndian.Uint32(record[8:]))
		length := int64(binary.BigEndian.Uint32(record[12:]))

		total += length
		if total > font.MaxSize {
			return Face{}, fonts.ErrLimit
		}

		if _, exists := tables[tag]; exists {
			return Face{}, fmt.Errorf("%w: duplicate %s table", fonts.ErrInvalid, tag)
		}

		if length > size || start > size-length {
			return Face{}, fmt.Errorf("%w: %s table bounds", fonts.ErrInvalid, tag)
		}

		data := make([]byte, length)

		err = readAt(reader, size, data, start)
		if err != nil {
			return Face{}, err
		}

		tables[tag] = data
	}

	return metadataFace(font.FromTables(flavor, tables))
}

func metadataFace(value *fonts.Font) (Face, error) {
	info, err := value.Info()
	if err != nil {
		return Face{}, err
	}

	names, err := value.Names()
	if err != nil {
		return Face{}, err
	}

	face := Face{Family: info.Family, Style: info.Subfamily, Weight: info.Weight}

	for _, record := range names.Records {
		if record.NameID != 6 {
			continue
		}

		text, err := record.Text()
		if err != nil || text == "" {
			continue
		}

		if face.PostScriptName == "" || record.PlatformID == 3 && record.LanguageID == 0x409 {
			face.PostScriptName = text
		}
	}

	return face, nil
}

func readAt(reader io.ReaderAt, size int64, data []byte, offset int64) error {
	if offset < 0 || offset > size-int64(len(data)) {
		return fmt.Errorf("%w: metadata bounds", fonts.ErrInvalid)
	}

	_, err := reader.ReadAt(data, offset)
	return err
}
