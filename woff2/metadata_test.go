package woff2

import (
	"bytes"
	"encoding/binary"
	"os"
	"reflect"
	"testing"

	"github.com/coalaura/fonts/internal/font"
	"github.com/coalaura/fonts/internal/sfnt"
	"github.com/coalaura/fonts/internal/woff2dir"
)

func TestCollectionMetadataSkipsOutlines(t *testing.T) {
	paths := []string{"../testdata/source-serif-4/SourceSerif4-Regular.ttf", "../testdata/source-serif-4/SourceSerif4-BoldIt.ttf"}
	members := make([]*font.Font, 0, len(paths))

	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}

		value, err := sfnt.Decode(data)
		if err != nil {
			t.Fatal(err)
		}

		members = append(members, value)
	}

	data, err := EncodeCollection(&font.Collection{Fonts: members})
	if err != nil {
		t.Fatal(err)
	}

	parsed, err := parse(data)
	if err != nil {
		t.Fatal(err)
	}

	for _, index := range parsed.faces[0].indices {
		entry := &parsed.tables[index]
		if entry.tag == "glyf" {
			// An unsupported glyf transform version must only affect this member's load.
			entry.data[0] = 0xff
		}
	}

	data = encodeMetadataFixture(t, parsed)

	tables, err := woff2dir.ReadCollectionMetadata(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(tables) != len(members) {
		t.Fatalf("collection metadata: %d members, %v", len(tables), err)
	}

	for index := range tables {
		metadata, err := font.ParseMetadata(tables[index])
		if err != nil {
			t.Fatal(err)
		}

		info, err := members[index].Info()
		if err != nil || metadata.Info != *info {
			t.Fatalf("member %d info: %v, want %v: %v", index, metadata.Info, info, err)
		}

		names, err := members[index].Names()
		if err != nil || !reflect.DeepEqual(metadata.Names, *names) {
			t.Fatalf("member %d names: %v", index, err)
		}
	}

	_, err = DecodeCollectionFace(data, 0)
	if err == nil {
		t.Fatal("accepted corrupt first member outlines")
	}

	_, err = DecodeCollectionFace(data, 1)
	if err != nil {
		t.Fatalf("corrupt sibling prevented selected member export: %v", err)
	}

	decoder, err := NewCollectionDecoder(data)
	if err != nil {
		t.Fatal(err)
	}

	_, err = decoder.Decode(0)
	if err == nil {
		t.Fatal("cached decoder accepted corrupt member")
	}

	_, err = decoder.Decode(1)
	if err != nil {
		t.Fatalf("corrupt sibling poisoned cached container: %v", err)
	}

	invalidIndices := []int{-1, 2}

	for _, index := range invalidIndices {
		_, err = DecodeCollectionFace(data, index)
		if err == nil {
			t.Fatalf("accepted member index %d", index)
		}
	}
}

func encodeMetadataFixture(t *testing.T, parsed *container) []byte {
	t.Helper()

	directory := make([]byte, 0, len(parsed.tables)*12)
	stream := make([]byte, 0)

	for _, entry := range parsed.tables {
		directory = append(directory, 63|entry.transform<<6)
		directory = append(directory, entry.tag...)
		directory = appendBase128(directory, entry.length)

		if entry.transformed {
			directory = appendBase128(directory, uint32(len(entry.data)))
		}

		stream = append(stream, entry.data...)
	}

	directory = binary.BigEndian.AppendUint32(directory, 0x10000)
	directory = append255(directory, uint16(len(parsed.faces)))

	for _, face := range parsed.faces {
		directory = append255(directory, uint16(len(face.indices)))
		directory = binary.BigEndian.AppendUint32(directory, uint32(face.flavor))

		for _, index := range face.indices {
			directory = append255(directory, index)
		}
	}

	compressed, err := compress(stream, 0)
	if err != nil {
		t.Fatal(err)
	}

	result := make([]byte, 48, 48+len(directory)+len(compressed))
	copy(result, "wOF2ttcf")
	binary.BigEndian.PutUint16(result[12:], uint16(len(parsed.tables)))
	binary.BigEndian.PutUint32(result[20:], uint32(len(compressed)))
	result = append(result, directory...)
	result = append(result, compressed...)
	binary.BigEndian.PutUint32(result[8:], uint32(len(result)))

	return result
}
