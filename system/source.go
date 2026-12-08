package system

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
	"os"

	"github.com/coalaura/fonts"
	"github.com/coalaura/fonts/internal/font"
	"github.com/coalaura/fonts/internal/sfnt"
	"github.com/coalaura/fonts/internal/woff2dir"
	"github.com/coalaura/fonts/woff2"
)

type sourceKey struct {
	path  string
	index int
}

type collectionMetadata struct {
	faces []Face
	err   error
}

type sourceScanner struct {
	collections            map[string]collectionMetadata
	readCollectionMetadata func(io.ReaderAt, int64) ([]map[font.Tag][]byte, error)
}

func (scanner *sourceScanner) readSource(item source) ([]Face, error) {
	if item.loadError != nil {
		return nil, item.loadError
	}

	if metadata, ok := scanner.collections[item.Path]; ok {
		return selectWOFF2Faces(metadata, item)
	}

	file, err := os.Open(item.Path)
	if err != nil {
		return nil, err
	}

	defer file.Close()

	stat, err := file.Stat()
	if err != nil {
		return nil, err
	}

	var signature [8]byte

	err = readAt(file, stat.Size(), signature[:], 0)
	if err != nil {
		return nil, err
	}

	if string(signature[:]) == "wOF2ttcf" {
		readMetadata := scanner.readCollectionMetadata
		if readMetadata == nil {
			readMetadata = woff2dir.ReadCollectionMetadata
		}

		members, err := readMetadata(file, stat.Size())
		metadata := collectionMetadata{err: err}

		if err == nil {
			metadata.faces = collectionFaces(members)
		}

		if scanner.collections == nil {
			scanner.collections = make(map[string]collectionMetadata)
		}

		scanner.collections[item.Path] = metadata

		return selectWOFF2Faces(metadata, item)
	}

	offsets, err := faceOffsets(file, stat.Size())
	if err != nil {
		return nil, err
	}

	if item.Index < -1 || item.Index >= len(offsets) {
		return nil, fmt.Errorf("%w: collection index %d", fonts.ErrInvalid, item.Index)
	}

	first := item.Index
	end := item.Index + 1

	if item.Index == -1 {
		first = 0
		end = len(offsets)
	}

	faces := make([]Face, 0, end-first)

	for index := first; index < end; index++ {
		face, err := readFaceMetadata(file, stat.Size(), offsets[index])
		if err != nil {
			face.loadError = fmt.Errorf("face %d: %w", index, err)
		}

		// A descriptor with no member index cannot name every collection sibling.
		if item.Index == index || len(offsets) == 1 {
			fillNativeNames(&face, item)
		}

		face.Path = item.Path
		face.Index = index

		faces = append(faces, face)
	}

	return faces, nil
}

func readSource(item source) ([]Face, error) {
	var scanner sourceScanner

	return scanner.readSource(item)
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
	} else if len(data) >= 8 && string(data[:8]) == "wOF2ttcf" {
		value, err = woff2.DecodeCollectionFace(data, face.Index)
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

	namesChanged := face.nameDigest != [32]byte{} && actual.nameDigest != face.nameDigest
	weightChanged := face.nameDigest != [32]byte{} && actual.embeddedWeight != face.embeddedWeight

	fillNativeNames(&actual, source{Family: face.nativeFamily, Style: face.nativeStyle, Weight: face.nativeWeight, PostScriptName: face.nativePSName})

	if namesChanged || weightChanged || face.PostScriptName != "" && actual.PostScriptName != face.PostScriptName || face.Family != "" && actual.Family != face.Family || face.Style != "" && actual.Style != face.Style || face.Weight != 0 && actual.Weight != face.Weight {
		return nil, fmt.Errorf("source face changed since discovery (now %s)", actual.String())
	}

	return value, nil
}

func selectWOFF2Faces(metadata collectionMetadata, item source) ([]Face, error) {
	if metadata.err != nil {
		return nil, metadata.err
	}

	if item.Index < -1 || item.Index >= len(metadata.faces) {
		return nil, fmt.Errorf("%w: collection index %d", fonts.ErrInvalid, item.Index)
	}

	first := item.Index
	end := item.Index + 1

	if item.Index == -1 {
		first = 0
		end = len(metadata.faces)
	}

	faces := make([]Face, 0, end-first)

	for index := first; index < end; index++ {
		// Keep native fallbacks out of the scan's shared embedded metadata.
		face := metadata.faces[index]

		if item.Index == index || len(metadata.faces) == 1 {
			fillNativeNames(&face, item)
		}

		face.Path = item.Path
		face.Index = index

		faces = append(faces, face)
	}

	return faces, nil
}

func collectionFaces(members []map[font.Tag][]byte) []Face {
	faces := make([]Face, len(members))

	for index, tables := range members {
		metadata, err := font.ParseMetadata(tables)
		if err != nil {
			faces[index].loadError = fmt.Errorf("face %d: %w", index, err)
		} else {
			faces[index] = faceFromMetadata(&metadata.Info, &metadata.Names)
		}
	}

	return faces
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

	if offset == 0 && (string(header[:4]) == "wOFF" || string(header[:4]) == "wOF2") {
		metadata, err := fonts.ReadMetadata(reader, size)
		if err != nil {
			return Face{}, err
		}

		return faceFromMetadata(&metadata.Info, &metadata.Names), nil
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

	return faceFromMetadata(info, names), nil
}

func faceFromMetadata(info *fonts.Info, names *fonts.Names) Face {
	face := Face{Family: info.Family, Style: info.Subfamily, Weight: info.Weight, embeddedWeight: info.Weight}
	digest := sha256.New()

	var header [12]byte

	for _, record := range names.Records {
		// Include undecodable records so native-name fallback cannot hide replacement.
		binary.BigEndian.PutUint16(header[:], record.PlatformID)
		binary.BigEndian.PutUint16(header[2:], record.EncodingID)
		binary.BigEndian.PutUint16(header[4:], record.LanguageID)
		binary.BigEndian.PutUint16(header[6:], record.NameID)
		binary.BigEndian.PutUint32(header[8:], uint32(len(record.Value)))
		digest.Write(header[:])

		digest.Write(record.Value)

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

	digest.Sum(face.nameDigest[:0])

	return face
}

func fillNativeNames(face *Face, item source) {
	if face.Family == "" {
		face.Family = item.Family
		face.nativeFamily = item.Family
	}

	if face.Style == "" {
		face.Style = item.Style
		face.nativeStyle = item.Style
	}

	if face.PostScriptName == "" {
		face.PostScriptName = item.PostScriptName
		face.nativePSName = item.PostScriptName
	}

	if face.Weight == 0 {
		face.Weight = item.Weight
		face.nativeWeight = item.Weight
	}
}

func readAt(reader io.ReaderAt, size int64, data []byte, offset int64) error {
	if offset < 0 || offset > size-int64(len(data)) {
		return fmt.Errorf("%w: metadata bounds", fonts.ErrInvalid)
	}

	_, err := reader.ReadAt(data, offset)
	return err
}
