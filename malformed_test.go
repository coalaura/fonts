package fonts_test

import (
	"encoding/binary"
	"os"
	"testing"

	"github.com/coalaura/fonts"
)

type malformedCase struct {
	name   string
	data   []byte
	offset int
	value  uint32
}

func TestMalformedContainers(t *testing.T) {
	sfnt, err := os.ReadFile("testdata/source-serif-4/SourceSerif4-Regular.ttf")
	if err != nil {
		t.Fatal(err)
	}

	compressed, err := os.ReadFile("testdata/source-serif-4/SourceSerif4-Regular.ttf.woff2")
	if err != nil {
		t.Fatal(err)
	}

	cases := []malformedCase{
		{name: "sfnt table beyond input", data: sfnt, offset: 20, value: 0xffffffff},
		{name: "sfnt overflowing table length", data: sfnt, offset: 24, value: 0xffffffff},
		{name: "sfnt duplicate tag", data: sfnt, offset: 28, value: binary.BigEndian.Uint32(sfnt[12:])},
		{name: "sfnt bad head magic", data: sfnt, offset: tableOffset(t, sfnt, "head") + 12, value: 0},
		{name: "woff2 file length", data: compressed, offset: 8, value: 48},
		{name: "woff2 missing Brotli data", data: compressed, offset: 20, value: 0},
		{name: "woff2 oversized Brotli block", data: compressed, offset: 20, value: 0xffffffff},
		{name: "woff2 metadata overlap", data: compressed, offset: 28, value: 48},
		{name: "woff2 private data overlap", data: compressed, offset: 40, value: 48},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			data := append([]byte(nil), test.data...)
			binary.BigEndian.PutUint32(data[test.offset:], test.value)

			_, err := fonts.Decode(data)
			if err == nil {
				t.Fatal("accepted malformed container")
			}
		})
	}

	for length := range 48 {
		_, err = fonts.Decode(compressed[:length])
		if err == nil {
			t.Fatalf("accepted WOFF2 prefix of length %d", length)
		}

		_, err = fonts.Decode(sfnt[:length])
		if err == nil {
			t.Fatalf("accepted SFNT prefix of length %d", length)
		}
	}
}

func TestMalformedStructuredTables(t *testing.T) {
	value := fixture(t, "testdata/source-serif-4/SourceSerif4Variable-Roman.otf")
	tags := []fonts.Tag{"CFF2", "name", "cmap", "fvar", "GSUB", "GPOS"}

	for _, tag := range tags {
		t.Run(string(tag), func(t *testing.T) {
			broken := value.Clone()

			err := broken.SetTable(tag, []byte{0, 0, 0, 0})
			if err != nil {
				t.Fatal(err)
			}

			switch tag {
			case "CFF2":
				_, err = broken.Outline(1, nil)
			case "name":
				_, err = broken.Names()
			case "cmap":
				err = broken.SetTable(tag, []byte{0, 0, 0, 1})
				if err != nil {
					t.Fatal(err)
				}

				_, err = broken.CharacterMap()
			case "fvar":
				_, err = broken.Variations()
			default:
				_, err = broken.Layout(tag)
			}

			if err == nil {
				t.Fatal("accepted malformed structured table")
			}
		})
	}
}

func tableOffset(t *testing.T, data []byte, tag string) int {
	t.Helper()

	count := int(binary.BigEndian.Uint16(data[4:]))

	for index := range count {
		entry := data[12+index*16:]
		if string(entry[:4]) == tag {
			return int(binary.BigEndian.Uint32(entry[8:]))
		}
	}

	t.Fatalf("missing table %s", tag)

	return 0
}
