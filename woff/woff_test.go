package woff

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/coalaura/fonts/internal/font"
	"github.com/coalaura/fonts/internal/sfnt"
)

type malformedCase struct {
	name   string
	mutate func([]byte) []byte
	want   error
}

func TestRoundTrip(t *testing.T) {
	fixtures := []string{"SourceSerif4-Regular.ttf", "SourceSerif4-Regular.otf", "SourceSerif4Variable-Roman.ttf", "SourceSerif4Variable-Roman.otf"}

	for _, fixture := range fixtures {
		t.Run(fixture, func(t *testing.T) {
			value := loadFont(t, fixture)

			value.SetTable("ZZZZ", []byte{7, 3, 1})
			value.SetTable("ZERO", nil)
			value.SetTable("DSIG", []byte("invalidated signature"))

			metadata := []byte(`<metadata version="1.0"><description><text xml:lang="en">test</text></description></metadata>`)
			private := []byte{5, 3, 1}

			value.SetWOFFMetadata(metadata, private)
			value.SetWOFFVersion(7, 123)

			for quality := range 10 {
				t.Run(strconv.Itoa(quality), func(t *testing.T) {
					encoded, err := EncodeWithQuality(value, quality)
					if err != nil {
						t.Fatal(err)
					}

					again, err := EncodeWithQuality(value, quality)
					if err != nil || !bytes.Equal(encoded, again) {
						t.Fatalf("nondeterministic output: %v", err)
					}

					decoded, err := (Codec{}).Decode(encoded)
					if err != nil {
						t.Fatal(err)
					}

					compareFonts(t, value, decoded)

					gotMetadata, gotPrivate := decoded.WOFFMetadata()
					major, minor := decoded.WOFFVersion()

					if !bytes.Equal(metadata, gotMetadata) || !bytes.Equal(private, gotPrivate) || major != 7 || minor != 123 {
						t.Fatal("wrapper data changed")
					}

					var (
						raw        int
						compressed int
					)

					count := int(binary.BigEndian.Uint16(encoded[12:]))

					for index := range count {
						record := encoded[44+index*20:]
						if binary.BigEndian.Uint32(record[8:]) == binary.BigEndian.Uint32(record[12:]) {
							raw++
						} else {
							compressed++
						}
					}

					if raw == 0 || quality == 0 && compressed != 0 || quality != 0 && compressed == 0 {
						t.Fatalf("quality %d: raw=%d compressed=%d", quality, raw, compressed)
					}

					metaOffset := int(binary.BigEndian.Uint32(encoded[24:]))
					metaLength := int(binary.BigEndian.Uint32(encoded[28:]))

					inflated, err := decompress(encoded[metaOffset:metaOffset+metaLength], len(metadata))
					if err != nil || !bytes.Equal(inflated, metadata) {
						t.Fatalf("metadata is not zlib-framed: %v", err)
					}
				})
			}
		})
	}
}

func TestQuality(t *testing.T) {
	value := loadFont(t, "SourceSerif4-Regular.otf")

	defaultOutput, err := (Codec{}).Encode(value)
	if err != nil {
		t.Fatal(err)
	}

	levelSix, err := EncodeWithQuality(value, 6)
	if err != nil || !bytes.Equal(defaultOutput, levelSix) {
		t.Fatalf("default quality is not 6: %v", err)
	}

	qualities := []int{-10, -1, 10, 100}

	for _, quality := range qualities {
		_, err = EncodeWithQuality(value, quality)
		if !errors.Is(err, font.ErrInvalid) {
			t.Fatalf("quality %d: %v", quality, err)
		}
	}

	_, err = Encode(nil)
	if !errors.Is(err, font.ErrInvalid) {
		t.Fatalf("nil font: %v", err)
	}
}

func TestWOFF1Malformed(t *testing.T) {
	value := loadFont(t, "SourceSerif4-Regular.otf")

	value.SetTable("ZZZZ", []byte{1, 2, 3})
	value.SetWOFFMetadata([]byte(`<metadata version="1.0"/>`), []byte{5, 4, 3})

	encoded, err := EncodeWithQuality(value, 0)
	if err != nil {
		t.Fatal(err)
	}

	count := int(binary.BigEndian.Uint16(encoded[12:]))
	last := 44 + (count-1)*20
	metadata := int(binary.BigEndian.Uint32(encoded[24:]))
	private := int(binary.BigEndian.Uint32(encoded[36:]))

	cases := []malformedCase{
		{name: "short", mutate: func(data []byte) []byte {
			return data[:43]
		}},
		{name: "signature", mutate: put32(0, 0)},
		{name: "length", mutate: put32(8, uint32(len(encoded)-1))},

		{name: "reserved", mutate: func(data []byte) []byte {
			data[15] = 1

			return data
		}},

		{name: "empty directory", mutate: func(data []byte) []byte {
			clear(data[12:14])

			return data
		}},

		{name: "directory overflow", mutate: func(data []byte) []byte {
			data[12] = 0xff

			return data
		}},

		{name: "unsorted", mutate: func(data []byte) []byte {
			copy(data[44:48], "zzzz")

			return data
		}},

		{name: "duplicate", mutate: func(data []byte) []byte {
			copy(data[64:68], data[44:48])

			return data
		}},
		{name: "unaligned table", mutate: put32(48, uint32(45+count*20))},
		{name: "table overlaps header", mutate: put32(48, 0)},
		{name: "table gap", mutate: put32(48, uint32(48+count*20))},
		{name: "table overlap", mutate: put32(68, binary.BigEndian.Uint32(encoded[48:]))},
		{name: "table offset overflow", mutate: put32(48, 0xfffffffc)},
		{name: "table stored overflow", mutate: put32(52, 0xffffffff)},
		{name: "table length limit", mutate: put32(56, 0xffffffff), want: font.ErrLimit},
		{name: "table checksum", mutate: put32(60, 0)},
		{name: "stored exceeds original", mutate: put32(last+8, 4)},

		{name: "table padding", mutate: func(data []byte) []byte {
			data[metadata-1] = 1

			return data
		}},
		{name: "sfnt size", mutate: put32(16, 0)},
		{name: "sfnt size limit", mutate: put32(16, 0xffffffff), want: font.ErrLimit},
		{name: "metadata missing offset", mutate: put32(24, 0)},
		{name: "metadata empty block", mutate: put32(28, 0)},
		{name: "metadata overlap", mutate: put32(24, uint32(metadata-4))},
		{name: "metadata gap", mutate: put32(24, uint32(metadata+4))},
		{name: "metadata stored overflow", mutate: put32(28, 0xffffffff)},
		{name: "metadata offset overflow", mutate: put32(24, 0xfffffffc)},
		{name: "metadata inflate limit", mutate: put32(32, 0xffffffff), want: font.ErrLimit},
		{name: "aggregate inflate limit", mutate: put32(32, font.MaxSize), want: font.ErrLimit},
		{name: "private missing offset", mutate: put32(36, 0)},
		{name: "private empty block", mutate: put32(40, 0)},
		{name: "private overlap", mutate: put32(36, uint32(private-4))},
		{name: "private gap", mutate: put32(36, uint32(private+4))},
		{name: "private stored overflow", mutate: put32(40, 0xffffffff)},
		{name: "private offset overflow", mutate: put32(36, 0xfffffffc)},
		{name: "trailing data", mutate: func(data []byte) []byte {
			data = append(data, 0)
			binary.BigEndian.PutUint32(data[8:], uint32(len(data)))

			return data
		}},
		{name: "unsupported flavor", mutate: put32(4, 0x74746366), want: font.ErrUnsupported},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			data := test.mutate(bytes.Clone(encoded))
			_, err := Decode(data)

			want := test.want
			if want == nil {
				want = font.ErrInvalid
			}

			if !errors.Is(err, want) {
				t.Fatalf("got %v, want %v", err, want)
			}
		})
	}
}

func TestOptionalBlocks(t *testing.T) {
	value := loadFont(t, "SourceSerif4-Regular.otf")

	for mask := range 4 {
		var (
			metadata []byte
			private  []byte
		)

		if mask&1 != 0 {
			metadata = []byte(`<metadata version="1.0"/>`)
		}

		if mask&2 != 0 {
			private = []byte{9, 8, 7}
		}

		value.SetWOFFMetadata(metadata, private)

		encoded, err := Encode(value)
		if err != nil {
			t.Fatal(err)
		}

		decoded, err := Decode(encoded)
		if err != nil {
			t.Fatal(err)
		}

		gotMetadata, gotPrivate := decoded.WOFFMetadata()
		if !bytes.Equal(gotMetadata, metadata) || !bytes.Equal(gotPrivate, private) {
			t.Fatal("optional blocks changed")
		}

		if mask&1 == 0 {
			continue
		}

		offset := int(binary.BigEndian.Uint32(encoded[24:]))
		encoded[offset] = 0

		decoded, err = Decode(encoded)
		if err != nil {
			t.Fatalf("invalid metadata rejected font: %v", err)
		}

		gotMetadata, gotPrivate = decoded.WOFFMetadata()
		if len(gotMetadata) != 0 || !bytes.Equal(gotPrivate, private) {
			t.Fatal("invalid metadata not discarded or private data lost")
		}
	}
}

func TestInvalidMetadataContent(t *testing.T) {
	value := loadFont(t, "SourceSerif4-Regular.otf")
	value.SetWOFFMetadata([]byte(`<metadata version="1.0"/>`), []byte{1, 2, 3})

	encoded, err := Encode(value)
	if err != nil {
		t.Fatal(err)
	}

	offset := int(binary.BigEndian.Uint32(encoded[24:]))
	contents := []string{
		`<metadata version="1.0"/>`,
		`<metadata version="2.0"/>`,
		`<metadata version="1.0"><license></metadata>`,
		`<metadata version="1.0"><unknown/></metadata>`,
		`<metadata version="1.0" version="1.0"/>`,
		`<!DOCTYPE metadata [<!ENTITY loop "&loop;">]><metadata version="1.0"><license><text>&loop;</text></license></metadata>`,
	}

	var buffer bytes.Buffer

	writer := zlib.NewWriter(&buffer)

	for index, content := range contents {
		value.SetWOFFMetadata([]byte(content), nil)

		_, err = Encode(value)
		if index != 0 && !errors.Is(err, font.ErrInvalid) {
			t.Fatalf("encoder accepted invalid metadata: %v", err)
		}

		err = compress(writer, &buffer, []byte(content))
		if err != nil {
			t.Fatal(err)
		}

		lengths := []int{0, len(content) - 1, len(content), len(content) + 1}

		for _, length := range lengths {
			data := append(bytes.Clone(encoded[:offset]), buffer.Bytes()...)

			privateOffset := align4(len(data))

			data = append(data, make([]byte, privateOffset-len(data))...)
			data = append(data, 1, 2, 3)

			binary.BigEndian.PutUint32(data[8:], uint32(len(data)))
			binary.BigEndian.PutUint32(data[28:], uint32(buffer.Len()))
			binary.BigEndian.PutUint32(data[32:], uint32(length))
			binary.BigEndian.PutUint32(data[36:], uint32(privateOffset))

			decoded, err := Decode(data)
			if err != nil {
				t.Fatalf("invalid optional content rejected font: %v", err)
			}

			compareFonts(t, value, decoded)

			metadata, private := decoded.WOFFMetadata()
			valid := index == 0 && length == len(content)

			if valid != (len(metadata) != 0) || !bytes.Equal(private, []byte{1, 2, 3}) {
				t.Fatal("metadata validity or private bytes changed")
			}
		}
	}
}

func TestExactZlibLength(t *testing.T) {
	data := bytes.Repeat([]byte("table"), 100)

	var buffer bytes.Buffer

	writer := zlib.NewWriter(&buffer)

	err := compress(writer, &buffer, data)
	if err != nil {
		t.Fatal(err)
	}

	encoded := bytes.Clone(buffer.Bytes())
	sizes := []int{0, len(data) - 1, len(data), len(data) + 1}

	for _, size := range sizes {
		decoded, err := decompress(encoded, size)

		if size == len(data) {
			if err != nil || !bytes.Equal(decoded, data) {
				t.Fatalf("valid stream: %v", err)
			}
		} else if !errors.Is(err, font.ErrInvalid) {
			t.Fatalf("size %d: %v", size, err)
		}
	}

	cases := [][]byte{encoded[:len(encoded)-1], append(bytes.Clone(encoded), 0), append(bytes.Clone(encoded), encoded...)}

	corrupt := bytes.Clone(encoded)
	corrupt[len(corrupt)-1] ^= 1

	cases = append(cases, corrupt)

	for _, encoded := range cases {
		_, err := decompress(encoded, len(data))
		if !errors.Is(err, font.ErrInvalid) {
			t.Fatalf("bad stream accepted: %v", err)
		}
	}
}

func TestPhysicalTableOrder(t *testing.T) {
	value := loadFont(t, "SourceSerif4-Regular.otf")

	encoded, err := EncodeWithQuality(value, 0)
	if err != nil {
		t.Fatal(err)
	}

	count := int(binary.BigEndian.Uint16(encoded[12:]))
	result := bytes.Clone(encoded[:44+count*20])
	offsetSum := uint32(0)

	for index := range count {
		record := encoded[44+index*20:]
		offsetSum += binary.BigEndian.Uint32(record[4:]) - uint32(32+count*4)
	}

	newOffset := uint32(12 + count*16)
	headOffset := 0

	for index := count - 1; index >= 0; index-- {
		record := encoded[44+index*20:]
		offset := int(binary.BigEndian.Uint32(record[4:]))
		length := int(binary.BigEndian.Uint32(record[8:]))

		binary.BigEndian.PutUint32(result[48+index*20:], uint32(len(result)))

		if string(record[:4]) == "head" {
			headOffset = len(result)
		}

		offsetSum -= newOffset
		newOffset += uint32(align4(length))

		result = append(result, encoded[offset:offset+align4(length)]...)
	}

	adjustment := binary.BigEndian.Uint32(result[headOffset+8:])
	binary.BigEndian.PutUint32(result[headOffset+8:], adjustment+offsetSum)

	decoded, err := Decode(result)
	if err != nil {
		t.Fatal(err)
	}

	compareFonts(t, value, decoded)
}

func BenchmarkEncode(b *testing.B) {
	value := loadFont(b, "SourceSerif4Variable-Roman.ttf")

	b.ReportAllocs()
	b.SetBytes(int64(value.DataSize()))

	for b.Loop() {
		_, err := Encode(value)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDecode(b *testing.B) {
	value := loadFont(b, "SourceSerif4Variable-Roman.ttf")

	encoded, err := Encode(value)
	if err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.SetBytes(int64(len(encoded)))

	for b.Loop() {
		_, err := Decode(encoded)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func FuzzDecode(f *testing.F) {
	value := loadFont(f, "SourceSerif4-Regular.otf")

	encoded, err := Encode(value)
	if err != nil {
		f.Fatal(err)
	}

	f.Add(encoded)
	f.Add([]byte("wOFF"))

	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = Decode(data)
	})
}

func loadFont(t testing.TB, filename string) *font.Font {
	t.Helper()

	data, err := os.ReadFile(filepath.Join("..", "testdata", "source-serif-4", filename))
	if err != nil {
		t.Fatal(err)
	}

	value, err := sfnt.Decode(data)
	if err != nil {
		t.Fatal(err)
	}

	return value
}

func compareFonts(t *testing.T, before, after *font.Font) {
	t.Helper()

	tags := slices.DeleteFunc(before.Tags(), func(tag font.Tag) bool {
		return tag == "DSIG"
	})

	if !slices.Equal(tags, after.Tags()) || before.Flavor() != after.Flavor() || before.GlyphCount() != after.GlyphCount() || before.IsVariable() != after.IsVariable() {
		t.Fatal("font identity or tables changed")
	}

	for _, tag := range tags {
		left, _ := before.Table(tag)
		right, _ := after.Table(tag)

		if tag == "head" {
			clear(left[8:12])
			clear(right[8:12])
		}

		if !bytes.Equal(left, right) {
			t.Errorf("table %s changed", tag)
		}
	}
}

func put32(offset int, value uint32) func([]byte) []byte {
	return func(data []byte) []byte {
		binary.BigEndian.PutUint32(data[offset:], value)

		return data
	}
}
