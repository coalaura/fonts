package sfnt

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/coalaura/fonts/internal/font"
)

func TestHeaderSearchFields(t *testing.T) {
	names := []string{"validsfnt-001.otf", "validsfnt-002.ttf"}
	fields := []string{"canonical", "searchRange", "entrySelector", "rangeShift"}

	for _, name := range names {
		for index, field := range fields {
			t.Run(name+"/"+field, func(t *testing.T) {
				canonical, err := os.ReadFile(filepath.Join("..", "..", "testdata", "regressions", "woff1", name))
				if err != nil {
					t.Fatal(err)
				}

				data := bytes.Clone(canonical)

				if index != 0 {
					offset := 4 + index*2
					binary.BigEndian.PutUint16(data[offset:], binary.BigEndian.Uint16(data[offset:])+1)
					repairTestChecksum(t, data)
				}

				value, err := Decode(data)
				if err != nil {
					t.Fatal(err)
				}

				changes := value.SFNTLayoutChanges()

				if index == 0 {
					if len(changes) != 0 {
						t.Fatalf("canonical header reported as loss: %v", changes)
					}
				} else if len(changes) != 1 || changes[0] != "normalized SFNT header search fields" {
					t.Fatalf("missing header repair: %v", changes)
				}

				encoded, err := Encode(value)
				if err != nil || !bytes.Equal(encoded, canonical) {
					t.Fatalf("header repair did not restore canonical font: %v", err)
				}
			})
		}
	}
}

func TestCollectionHeadChecksum(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "regressions", "woff1", "validsfnt-002.ttf"))
	if err != nil {
		t.Fatal(err)
	}

	value, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}

	collection, err := EncodeCollection(&font.Collection{Fonts: []*font.Font{value, value}})
	if err != nil {
		t.Fatal(err)
	}

	offset := int(binary.BigEndian.Uint32(collection[16:]))

	headRecord := testTableRecord(t, collection, offset, "head")
	headOffset := int(binary.BigEndian.Uint32(headRecord[8:]))
	headLength := int(binary.BigEndian.Uint32(headRecord[12:]))

	head := collection[headOffset : headOffset+headLength]
	binary.BigEndian.PutUint32(head[8:], 0x12345678)
	binary.BigEndian.PutUint32(headRecord[4:], Checksum(head))

	decoded, err := DecodeCollectionFace(collection, 1)
	if err != nil {
		t.Fatal(err)
	}

	exported, err := Encode(decoded)
	if err != nil {
		t.Fatal(err)
	}

	_, err = Decode(exported)
	if err != nil {
		t.Fatalf("collection export did not reopen: %v", err)
	}

	tags := []string{"head", "name", "glyf"}

	for _, tag := range tags {
		t.Run(tag, func(t *testing.T) {
			broken := bytes.Clone(collection)
			record := testTableRecord(t, broken, offset, tag)
			start := int(binary.BigEndian.Uint32(record[8:]))
			broken[start] ^= 1

			_, err := DecodeCollectionFace(broken, 1)
			if err == nil {
				t.Fatal("accepted unrelated corruption")
			}
		})
	}

	standaloneHead := testTableRecord(t, exported, 0, "head")
	start := int(binary.BigEndian.Uint32(standaloneHead[8:]))
	length := int(binary.BigEndian.Uint32(standaloneHead[12:]))
	binary.BigEndian.PutUint32(standaloneHead[4:], Checksum(exported[start:start+length]))

	_, err = Decode(exported)
	if err == nil {
		t.Fatal("accepted collection-only checksum in standalone font")
	}
}

func testTableRecord(t *testing.T, data []byte, offset int, tag string) []byte {
	t.Helper()

	count := int(binary.BigEndian.Uint16(data[offset+4:]))

	for index := range count {
		record := data[offset+12+index*16 : offset+28+index*16]
		if string(record[:4]) == tag {
			return record
		}
	}

	t.Fatalf("missing %s", tag)

	return nil
}

func repairTestChecksum(t *testing.T, data []byte) {
	t.Helper()

	count := int(binary.BigEndian.Uint16(data[4:]))

	for index := range count {
		record := data[12+index*16:]
		if string(record[:4]) != "head" {
			continue
		}

		offset := int(binary.BigEndian.Uint32(record[8:])) + 8
		clear(data[offset : offset+4])
		binary.BigEndian.PutUint32(data[offset:], 0xb1b0afba-Checksum(data))

		if Checksum(data) != 0xb1b0afba {
			t.Fatal("invalid fixture checksum")
		}

		return
	}

	t.Fatal("missing head table")
}
