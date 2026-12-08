package fonts_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"reflect"
	"strings"
	"testing"

	"github.com/coalaura/fonts"
	"github.com/coalaura/fonts/internal/woff2dir"
	"github.com/coalaura/fonts/woff"
	"github.com/coalaura/fonts/woff2"
)

type metadataFailingReader struct {
	data   []byte
	failAt int64
	err    error
}

type metadataReadFailure struct {
	name    string
	data    []byte
	failAt  int64
	context string
}

type metadataPartialErrorReader struct {
	data    []byte
	failAt  int64
	partial int
}

func (reader *metadataFailingReader) ReadAt(data []byte, offset int64) (int, error) {
	if offset >= reader.failAt {
		return 0, reader.err
	}

	count := copy(data, reader.data[offset:reader.failAt])
	if count < len(data) {
		return count, reader.err
	}

	return count, nil
}

func (reader *metadataPartialErrorReader) ReadAt(data []byte, offset int64) (int, error) {
	if offset >= reader.failAt || reader.partial > 0 {
		return 0, io.EOF
	}

	count := copy(data, reader.data[offset:reader.failAt])
	if count < len(data) {
		reader.partial = count

		return count, fs.ErrPermission
	}

	return count, nil
}

func TestMetadataWOFF2HeaderSemantics(t *testing.T) {
	value := smallMetadataFont(t)

	data, err := woff2.Encode(value)
	if err != nil {
		t.Fatal(err)
	}

	expected := fullMetadata(t, data)

	cases := []metadataInvalidCase{
		{
			name: "reserved",
			mutate: func(data []byte) {
				binary.BigEndian.PutUint16(data[14:], 0xffff)
			},
		},
		{
			name: "oversized hint",
			mutate: func(data []byte) {
				binary.BigEndian.PutUint32(data[16:], 0xffffffff)
			},
		},
		{
			name: "undersized hint",
			mutate: func(data []byte) {
				binary.BigEndian.PutUint32(data[16:], 1)
			},
		},
		{
			name: "table limit",
			mutate: func(data []byte) {
				data[48] = 0
				copy(data[49:], []byte{0x81, 0x80, 0x80, 0x80, 1})
			},
			want: fonts.ErrLimit,
		},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			mutated := bytes.Clone(data)
			test.mutate(mutated)

			actual, err := fonts.ReadMetadata(bytes.NewReader(mutated), int64(len(mutated)))
			if !errors.Is(err, test.want) {
				t.Fatalf("ReadMetadata: got %v, want %v", err, test.want)
			}

			_, err = fonts.Decode(mutated)
			if !errors.Is(err, test.want) {
				t.Fatalf("Decode: got %v, want %v", err, test.want)
			}

			if test.want == nil && (!reflect.DeepEqual(actual, expected) || !reflect.DeepEqual(fullMetadata(t, mutated), expected)) {
				t.Fatal("header variation changed metadata")
			}
		})
	}
}

func TestMetadataReaderErrors(t *testing.T) {
	wrapped, err := woff.Encode(smallMetadataFont(t))
	if err != nil {
		t.Fatal(err)
	}

	fullMetadata(t, wrapped)

	record := selectedCompressedWOFFRecord(t, wrapped, false)
	start := int64(binary.BigEndian.Uint32(record[4:]))
	stored := int64(binary.BigEndian.Uint32(record[8:]))

	early := orderedMetadataWOFF2(t, true)
	late := orderedMetadataWOFF2(t, false)

	fullMetadata(t, early)
	fullMetadata(t, late)

	streamOffset := metadataWOFF2StreamOffset(early)

	cases := []metadataReadFailure{
		{name: "woff directory", data: wrapped, failAt: 45, context: "metadata read"},
		{name: "woff zlib header", data: wrapped, failAt: start + 1, context: "zlib header"},
		{name: "woff zlib stream", data: wrapped, failAt: start + stored/2, context: "zlib stream"},
		{name: "woff zlib checksum", data: wrapped, failAt: start + stored - 1, context: "zlib"},
		{name: "woff2 selected table", data: early, failAt: int64(streamOffset + 1), context: "WOFF2 OS/2"},
		{name: "woff2 skipped table", data: late, failAt: int64(len(late) / 2), context: "WOFF2 skipped table"},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			reader := &metadataFailingReader{data: test.data, failAt: test.failAt, err: fs.ErrPermission}

			_, err := fonts.ReadMetadata(reader, int64(len(test.data)))
			if !errors.Is(err, fs.ErrPermission) || !strings.Contains(err.Error(), test.context) {
				t.Fatalf("permission error in %s: %v", test.context, err)
			}

			reader.err = io.EOF

			_, err = fonts.ReadMetadata(reader, int64(len(test.data)))
			if !errors.Is(err, fonts.ErrInvalid) {
				t.Fatalf("truncated font: %v", err)
			}
		})
	}

	// Every directory byte boundary covers flags, explicit tags and both kinds
	// of UIntBase128 lengths, including errors deferred by buffered read-ahead.
	for offset := 48; offset < streamOffset; offset++ {
		reader := &metadataFailingReader{data: early, failAt: int64(offset), err: fs.ErrPermission}

		_, err := fonts.ReadMetadata(reader, int64(len(early)))
		if !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("WOFF2 directory offset %d: %v", offset, err)
		}
	}
}

func TestMetadataWOFF2PartialReadError(t *testing.T) {
	orders := []bool{false, true}

	for _, early := range orders {
		name := "late"

		if early {
			name = "early"
		}

		t.Run(name, func(t *testing.T) {
			data := orderedMetadataWOFF2(t, early)
			expected := fullMetadata(t, data)

			// Late metadata follows the large incompressible table, so this
			// failure forces Brotli to request more input before reaching it.
			failAt := int64(len(data) / 2)

			if early {
				// A partial Brotli input chunk already contains all early metadata.
				failAt = 32 * 1024
			}

			reader := &metadataPartialErrorReader{data: data, failAt: failAt}
			actual, err := fonts.ReadMetadata(reader, int64(len(data)))

			if reader.partial == 0 {
				t.Fatal("reader did not return bytes with the permission error")
			}

			if early {
				if err != nil || !reflect.DeepEqual(actual, expected) {
					t.Fatalf("completed metadata: metadata=%+v, error=%v", actual, err)
				}
			} else if !errors.Is(err, fs.ErrPermission) {
				t.Fatalf("partial-read permission error: %v", err)
			}
		})
	}
}

func TestMetadataWOFF2CollectionPartialReadError(t *testing.T) {
	orders := []bool{false, true}

	for _, early := range orders {
		name := "late"

		if early {
			name = "early"
		}

		t.Run(name, func(t *testing.T) {
			data := orderedMetadataWOFF2(t, early)
			offset := metadataWOFF2StreamOffset(data)

			count := binary.BigEndian.Uint16(data[12:])
			if count >= 253 {
				t.Fatal("fixture needs single-byte 255UInt16 indices")
			}

			collection := make([]byte, 0, len(data)+5+2*(5+int(count)))
			collection = append(collection, data[:offset]...)
			collection = binary.BigEndian.AppendUint32(collection, 0x10000)
			collection = append(collection, 2)

			for range 2 {
				collection = append(collection, byte(count))
				collection = append(collection, data[4:8]...)

				for index := range count {
					collection = append(collection, byte(index))
				}
			}

			collection = append(collection, data[offset:]...)
			copy(collection[4:8], "ttcf")
			binary.BigEndian.PutUint32(collection[8:], uint32(len(collection)))

			expected, err := woff2dir.ReadCollectionMetadata(bytes.NewReader(collection), int64(len(collection)))
			if err != nil {
				t.Fatal(err)
			}

			failAt := int64(len(collection) / 2)

			if early {
				failAt = 32 * 1024
			}

			reader := &metadataPartialErrorReader{data: collection, failAt: failAt}
			actual, err := woff2dir.ReadCollectionMetadata(reader, int64(len(collection)))

			if reader.partial == 0 {
				t.Fatal("reader did not return bytes with the permission error")
			}

			if early {
				if err != nil || !reflect.DeepEqual(actual, expected) {
					t.Fatalf("completed collection metadata: %v", err)
				}
			} else if !errors.Is(err, fs.ErrPermission) {
				t.Fatalf("partial-read permission error: %v", err)
			}
		})
	}
}

func TestMetadataWOFFCompressedConsumption(t *testing.T) {
	data, err := woff.Encode(smallMetadataFont(t))
	if err != nil {
		t.Fatal(err)
	}

	record := selectedCompressedWOFFRecord(t, data, true)
	stored := binary.BigEndian.Uint32(record[8:])

	// The control has zero alignment padding outside compLength.
	expected := fullMetadata(t, data)
	actual, err := fonts.ReadMetadata(bytes.NewReader(data), int64(len(data)))

	if err != nil || !reflect.DeepEqual(actual, expected) {
		t.Fatalf("ordinary alignment padding: metadata=%+v, error=%v", actual, err)
	}

	// Include one padding byte in compLength without changing the zlib stream,
	// inflated table, checksum, alignment, or any following table offsets.
	binary.BigEndian.PutUint32(record[8:], stored+1)

	_, err = fonts.ReadMetadata(bytes.NewReader(data), int64(len(data)))
	if !errors.Is(err, fonts.ErrInvalid) {
		t.Fatalf("ReadMetadata accepted trailing compressed byte: %v", err)
	}

	_, err = fonts.Decode(data)
	if !errors.Is(err, fonts.ErrInvalid) {
		t.Fatalf("Decode accepted trailing compressed byte: %v", err)
	}
}

func smallMetadataFont(t *testing.T) *fonts.Font {
	t.Helper()

	spec := fonts.FontSpec{
		Flavor:     fonts.TrueType,
		UnitsPerEm: 1000,
		Family:     "Metadata regression",
		Glyphs:     []fonts.Outline{{}},
		Advances:   []uint16{500},
	}

	value, _, err := fonts.Create(spec)
	if err != nil {
		t.Fatal(err)
	}

	return value
}

func selectedCompressedWOFFRecord(t *testing.T, data []byte, padded bool) []byte {
	t.Helper()

	count := int(binary.BigEndian.Uint16(data[12:]))

	var selected []byte

	for index := range count {
		record := data[44+index*20 : 64+index*20]
		stored := binary.BigEndian.Uint32(record[8:])
		length := binary.BigEndian.Uint32(record[12:])

		if !selectedMetadataTag(fonts.Tag(record[:4])) || stored >= length || (padded && (stored%4 == 0 || stored+1 >= length)) {
			continue
		}

		if selected == nil || binary.BigEndian.Uint32(record[4:]) < binary.BigEndian.Uint32(selected[4:]) {
			selected = record
		}
	}

	if selected == nil {
		t.Fatal("fixture needs a compressed metadata table with suitable padding")
	}

	return selected
}

func metadataWOFF2StreamOffset(data []byte) int {
	count := int(binary.BigEndian.Uint16(data[12:]))
	offset := 48

	for range count {
		flags := data[offset]
		offset++

		if flags&63 == 63 {
			offset += 4
		}

		metadataTestBase128(data, &offset)

		transformed := flags>>6 != 0

		if flags&63 == 10 || flags&63 == 11 {
			transformed = flags>>6 == 0
		}

		if transformed {
			metadataTestBase128(data, &offset)
		}
	}

	return offset
}
