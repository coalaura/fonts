package sfnt

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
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
