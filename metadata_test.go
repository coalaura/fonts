package fonts_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/andybalholm/brotli"
	"github.com/coalaura/fonts"
	"github.com/coalaura/fonts/internal/font"
	"github.com/coalaura/fonts/internal/woff2dir"
	"github.com/coalaura/fonts/woff"
	"github.com/coalaura/fonts/woff2"
)

type metadataReadSpan struct {
	start int64
	end   int64
}

type metadataCountingReader struct {
	reader io.ReaderAt
	bytes  int64
	track  bool
	spans  []metadataReadSpan
}

type metadataFixture struct {
	name string
	data []byte
}

type metadataWOFF2Entry struct {
	tag    fonts.Tag
	record []byte
	data   []byte
}

type metadataInvalidCase struct {
	name   string
	mutate func([]byte)
	want   error
}

var metadataFixtureNames = []string{
	"SourceSerif4-Regular.ttf",
	"SourceSerif4-Regular.otf",
	"SourceSerif4Variable-Roman.ttf",
	"SourceSerif4Variable-Roman.otf",
}

func (reader *metadataCountingReader) ReadAt(data []byte, offset int64) (int, error) {
	count, err := reader.reader.ReadAt(data, offset)
	reader.bytes += int64(count)

	if reader.track && count != 0 {
		reader.spans = append(reader.spans, metadataReadSpan{start: offset, end: offset + int64(count)})
	}

	return count, err
}

func TestReadMetadataParity(t *testing.T) {
	fixtures := metadataFixtures(t)

	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			reader := bytes.NewReader(fixture.data)

			actual, err := fonts.ReadMetadata(reader, int64(len(fixture.data)))
			if err != nil {
				t.Fatal(err)
			}

			expected := fullMetadata(t, fixture.data)
			if !reflect.DeepEqual(actual, expected) {
				t.Fatalf("metadata mismatch:\n got %+v\nwant %+v", actual, expected)
			}

			if actual.Info.Family == "" || actual.Info.Weight == 0 {
				t.Fatalf("missing default-face metadata: %+v", actual.Info)
			}
		})
	}

	// These add italic defaults, multiple axes, and non-Latin name records.
	paths := []string{
		"testdata/source-serif-4/SourceSerif4-BoldIt.ttf",
		"testdata/source-serif-4/SourceSerif4Variable-Italic.otf.woff2",
		"testdata/fraunces/Fraunces-Variable.ttf",
		"testdata/noto-naskh-arabic/NotoNaskhArabic-Regular.ttf",
	}

	for _, path := range paths {
		t.Run(filepath.Base(path), func(t *testing.T) {
			data := readMetadataFixture(t, path)

			actual, err := fonts.ReadMetadataFile(path)
			if err != nil {
				t.Fatal(err)
			}

			if !reflect.DeepEqual(actual, fullMetadata(t, data)) {
				t.Fatal("file metadata differs from full decode")
			}
		})
	}

	_, err := fonts.ReadMetadataFile(filepath.Join(t.TempDir(), "missing.ttf"))
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing file: %v", err)
	}
}

func TestReadMetadataSelectiveIO(t *testing.T) {
	fixtures := metadataFixtures(t)

	for _, fixture := range fixtures {
		if string(fixture.data[:4]) == "wOF2" {
			continue
		}

		t.Run(fixture.name, func(t *testing.T) {
			reader := &metadataCountingReader{reader: bytes.NewReader(fixture.data), track: true}

			_, err := fonts.ReadMetadata(reader, int64(len(fixture.data)))
			if err != nil {
				t.Fatal(err)
			}

			allowed, unrelated := metadataPayloadSpans(fixture.data)

			for _, read := range reader.spans {
				contained := false

				for _, span := range allowed {
					contained = contained || (read.start >= span.start && read.end <= span.end)
				}

				if !contained {
					t.Fatalf("read outside metadata/header/directory: %+v", read)
				}

				for _, span := range unrelated {
					if read.start < span.end && read.end > span.start {
						t.Fatalf("read %+v overlaps unrelated payload %+v", read, span)
					}
				}
			}

			if reader.bytes >= int64(len(fixture.data))/2 {
				t.Fatalf("read %d of %d bytes", reader.bytes, len(fixture.data))
			}
		})
	}
}

func TestReadMetadataWOFF2Order(t *testing.T) {
	orders := []bool{true, false}

	for _, early := range orders {
		name := "late"

		if early {
			name = "early"
		}

		t.Run(name, func(t *testing.T) {
			data := orderedMetadataWOFF2(t, early)
			reader := &metadataCountingReader{reader: bytes.NewReader(data)}

			actual, err := fonts.ReadMetadata(reader, int64(len(data)))
			if err != nil {
				t.Fatal(err)
			}

			if !reflect.DeepEqual(actual, fullMetadata(t, data)) {
				t.Fatal("reordered WOFF2 metadata differs from full decode")
			}

			// The incompressible unrelated table dwarfs Brotli's read-ahead.
			if early && reader.bytes >= int64(len(data))/2 {
				t.Fatalf("early metadata read %d of %d bytes", reader.bytes, len(data))
			}

			if !early && reader.bytes < int64(len(data))-64*1024 {
				t.Fatalf("late metadata unexpectedly read only %d of %d bytes", reader.bytes, len(data))
			}

			t.Logf("read %d of %d bytes", reader.bytes, len(data))
		})
	}
}

func TestReadMetadataTruncated(t *testing.T) {
	fixtures := metadataFixtures(t)

	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			lengths := []int{0, 1, 3, 4, 11, 43, 47, len(fixture.data) / 2}

			for _, length := range lengths {
				_, err := fonts.ReadMetadata(bytes.NewReader(fixture.data[:length]), int64(length))
				if !errors.Is(err, fonts.ErrInvalid) {
					t.Fatalf("length %d: %v", length, err)
				}
			}

			// A ReaderAt shorter than its advertised size must also fail when
			// metadata is consumed, rather than silently accepting short reads.
			_, err := fonts.ReadMetadata(bytes.NewReader(fixture.data[:48]), int64(len(fixture.data)))
			if !errors.Is(err, fonts.ErrInvalid) {
				t.Fatalf("short ReaderAt: %v", err)
			}
		})
	}

	_, err := fonts.ReadMetadata(bytes.NewReader(nil), -1)
	if !errors.Is(err, fonts.ErrInvalid) {
		t.Fatalf("negative size: %v", err)
	}

	reader := &metadataCountingReader{reader: bytes.NewReader(nil)}
	_, err = fonts.ReadMetadata(reader, font.MaxSize+1)

	if !errors.Is(err, fonts.ErrLimit) || reader.bytes != 0 {
		t.Fatalf("file size limit: %v, %d bytes read", err, reader.bytes)
	}
}

func TestReadMetadataInvalidDirectories(t *testing.T) {
	data := readMetadataFixture(t, "testdata/source-serif-4/SourceSerif4-Regular.ttf")

	cases := []metadataInvalidCase{
		{
			name: "range",
			mutate: func(data []byte) {
				binary.BigEndian.PutUint32(data[20:], uint32(len(data)))
			},
			want: fonts.ErrInvalid,
		},
		{
			name: "unaligned",
			mutate: func(data []byte) {
				binary.BigEndian.PutUint32(data[20:], 13)
			},
			want: fonts.ErrInvalid,
		},
		{
			name: "directory overlap",
			mutate: func(data []byte) {
				binary.BigEndian.PutUint32(data[20:], 12)
			},
			want: fonts.ErrInvalid,
		},
		{
			name: "duplicate",
			mutate: func(data []byte) {
				copy(data[28:32], data[12:16])
			},
			want: fonts.ErrInvalid,
		},
		{
			name: "table overlap",
			mutate: func(data []byte) {
				copy(data[36:40], data[20:24])
			},
			want: fonts.ErrInvalid,
		},
		{
			name: "table size limit",
			mutate: func(data []byte) {
				binary.BigEndian.PutUint32(data[24:], font.MaxSize+1)
			},
			want: fonts.ErrLimit,
		},
		{
			name: "directory count",
			mutate: func(data []byte) {
				binary.BigEndian.PutUint16(data[4:], 65535)
			},
			want: fonts.ErrInvalid,
		},
		{
			name: "flavor",
			mutate: func(data []byte) {
				copy(data, "nope")
			},
			want: fonts.ErrUnsupported,
		},
	}

	checkInvalidMetadata(t, data, cases)

	value, err := fonts.Decode(data)
	if err != nil {
		t.Fatal(err)
	}

	wrapped, err := woff.Encode(value)
	if err != nil {
		t.Fatal(err)
	}

	woffCases := []metadataInvalidCase{
		{
			name: "woff range",
			mutate: func(data []byte) {
				binary.BigEndian.PutUint32(data[48:], uint32(len(data)))
			},
			want: fonts.ErrInvalid,
		},
		{
			name: "woff overlap",
			mutate: func(data []byte) {
				copy(data[68:72], data[48:52])
			},
			want: fonts.ErrInvalid,
		},
		{
			name: "woff duplicate",
			mutate: func(data []byte) {
				copy(data[64:68], data[44:48])
			},
			want: fonts.ErrInvalid,
		},
		{
			name: "woff stored length",
			mutate: func(data []byte) {
				binary.BigEndian.PutUint32(data[52:], uint32(len(data)))
			},
			want: fonts.ErrInvalid,
		},
		{
			name: "woff table limit",
			mutate: func(data []byte) {
				binary.BigEndian.PutUint32(data[56:], font.MaxSize+1)
			},
			want: fonts.ErrLimit,
		},
		{
			name: "woff total limit",
			mutate: func(data []byte) {
				binary.BigEndian.PutUint32(data[16:], font.MaxSize+1)
			},
			want: fonts.ErrLimit,
		},
		{
			name: "woff total mismatch",
			mutate: func(data []byte) {
				binary.BigEndian.PutUint32(data[16:], 1)
			},
			want: fonts.ErrInvalid,
		},
		{
			name: "woff reserved",
			mutate: func(data []byte) {
				data[14] = 1
			},
			want: fonts.ErrInvalid,
		},
		{
			name: "woff metadata range",
			mutate: func(data []byte) {
				binary.BigEndian.PutUint32(data[24:], uint32(len(data)+4))
			},
			want: fonts.ErrInvalid,
		},
		{
			name: "woff metadata limit",
			mutate: func(data []byte) {
				binary.BigEndian.PutUint32(data[32:], font.MaxSize+1)
			},
			want: fonts.ErrLimit,
		},
		{
			name: "woff private range",
			mutate: func(data []byte) {
				binary.BigEndian.PutUint32(data[36:], uint32(len(data)+4))
			},
			want: fonts.ErrInvalid,
		},
	}

	checkInvalidMetadata(t, wrapped, woffCases)

	woff2Data := readMetadataFixture(t, "testdata/source-serif-4/SourceSerif4-Regular.ttf.woff2")

	woff2Cases := []metadataInvalidCase{
		{
			name: "woff2 stream range",
			mutate: func(data []byte) {
				binary.BigEndian.PutUint32(data[20:], uint32(len(data)))
			},
			want: fonts.ErrInvalid,
		},
		{
			name: "woff2 total limit",
			mutate: func(data []byte) {
				binary.BigEndian.PutUint32(data[16:], font.MaxSize+1)
			},
			want: fonts.ErrLimit,
		},
		{
			name: "woff2 count limit",
			mutate: func(data []byte) {
				binary.BigEndian.PutUint16(data[12:], 4096)
			},
			want: fonts.ErrLimit,
		},
		{
			name: "woff2 base128 leading zero",
			mutate: func(data []byte) {
				data[48] = 0
				data[49] = 0x80
			},
			want: fonts.ErrInvalid,
		},
		{
			name: "woff2 base128 overflow",
			mutate: func(data []byte) {
				data[48] = 0
				copy(data[49:], []byte{0xff, 0xff, 0xff, 0xff, 0xff})
			},
			want: fonts.ErrInvalid,
		},
		{
			name: "woff2 table limit",
			mutate: func(data []byte) {
				data[48] = 0
				copy(data[49:], []byte{0x81, 0x80, 0x80, 0x80, 1})
			},
			want: fonts.ErrLimit,
		},
		{
			name: "woff2 transform",
			mutate: func(data []byte) {
				data[48] = 0x41
			},
			want: fonts.ErrUnsupported,
		},
		{
			name: "woff2 private range",
			mutate: func(data []byte) {
				binary.BigEndian.PutUint32(data[40:], uint32(len(data)+4))
			},
			want: fonts.ErrInvalid,
		},
	}

	checkInvalidMetadata(t, woff2Data, woff2Cases)
}

func TestReadMetadataCollections(t *testing.T) {
	value := fixture(t, "testdata/source-serif-4/SourceSerif4-Regular.ttf")
	collection := &fonts.Collection{Fonts: []*fonts.Font{value}}

	sfnt, err := fonts.EncodeCollection(collection)
	if err != nil {
		t.Fatal(err)
	}

	compressed, err := woff2.EncodeCollectionWithQuality(collection, 0)
	if err != nil {
		t.Fatal(err)
	}

	wrapped := make([]byte, 44)
	copy(wrapped, "wOFFttcf")
	binary.BigEndian.PutUint32(wrapped[8:], uint32(len(wrapped)))

	inputs := [][]byte{sfnt, compressed, wrapped}

	for _, data := range inputs {
		_, err := fonts.ReadMetadata(bytes.NewReader(data), int64(len(data)))
		if !errors.Is(err, fonts.ErrCollection) {
			t.Fatalf("signature %q: %v", data[:4], err)
		}
	}
}

func TestReadMetadataMalformedTables(t *testing.T) {
	tags := []fonts.Tag{"name", "OS/2", "fvar"}

	for _, tag := range tags {
		t.Run(string(tag), func(t *testing.T) {
			value := fixture(t, "testdata/source-serif-4/SourceSerif4Variable-Roman.otf")
			table, _ := value.Table(tag)

			switch tag {
			case "name":
				binary.BigEndian.PutUint16(table[2:], 65535)
			case "OS/2":
				table = table[:8]
			case "fvar":
				binary.BigEndian.PutUint16(table[8:], 257)
			}

			err := value.SetTable(tag, table)
			if err != nil {
				t.Fatal(err)
			}

			// Encode valid container checksums around invalid metadata, so this
			// exercises the shared parsers rather than checksum rejection.
			sfnt, err := fonts.Encode(value)
			if err != nil {
				t.Fatal(err)
			}

			wrapped, err := woff.Encode(value)
			if err != nil {
				t.Fatal(err)
			}

			compressed, err := woff2.EncodeWithQuality(value, 0)
			if err != nil {
				t.Fatal(err)
			}

			inputs := [][]byte{sfnt, wrapped, compressed}

			for _, data := range inputs {
				_, err = fonts.ReadMetadata(bytes.NewReader(data), int64(len(data)))
				if !errors.Is(err, fonts.ErrInvalid) {
					t.Fatalf("signature %q, table %s: %v", data[:4], tag, err)
				}
			}
		})
	}
}

func TestReadMetadataPartialValidation(t *testing.T) {
	fixtures := metadataFixtures(t)

	for _, fixture := range fixtures {
		if string(fixture.data[:4]) == "wOF2" {
			continue
		}

		t.Run(fixture.name, func(t *testing.T) {
			expected := fullMetadata(t, fixture.data)
			allowed, unrelated := metadataPayloadSpans(fixture.data)
			mutated := bytes.Clone(fixture.data)

			for _, span := range unrelated {
				clear(mutated[span.start:span.end])
			}

			actual, err := fonts.ReadMetadata(bytes.NewReader(mutated), int64(len(mutated)))
			if err != nil || !reflect.DeepEqual(actual, expected) {
				t.Fatalf("unrelated payload corruption affected metadata: %v", err)
			}

			_, err = fonts.Decode(mutated)
			if err == nil {
				t.Fatal("full decode accepted corrupted unrelated payloads")
			}

			for _, span := range allowed[1:] {
				mutated = bytes.Clone(fixture.data)
				mutated[span.start] ^= 0xff

				_, err = fonts.ReadMetadata(bytes.NewReader(mutated), int64(len(mutated)))
				if !errors.Is(err, fonts.ErrInvalid) {
					t.Fatalf("corrupt metadata payload at %d: %v", span.start, err)
				}
			}
		})
	}
}

func TestReadMetadataCompressedStreams(t *testing.T) {
	value := fixture(t, "testdata/source-serif-4/SourceSerif4Variable-Roman.ttf")

	wrapped, err := woff.Encode(value)
	if err != nil {
		t.Fatal(err)
	}

	count := int(binary.BigEndian.Uint16(wrapped[12:]))

	for index := range count {
		record := wrapped[44+index*20:]
		if string(record[:4]) != "name" {
			continue
		}

		offset := int(binary.BigEndian.Uint32(record[4:]))

		stored := int(binary.BigEndian.Uint32(record[8:]))
		original := binary.BigEndian.Uint32(record[12:])

		if uint32(stored) >= original {
			t.Fatal("fixture name table must be compressed")
		}

		reader := bytes.NewReader(wrapped[:offset+stored/2])

		_, err = fonts.ReadMetadata(reader, int64(len(wrapped)))
		if !errors.Is(err, fonts.ErrInvalid) {
			t.Fatalf("truncated zlib stream: %v", err)
		}

		mutated := bytes.Clone(wrapped)

		// Keep the directory's total consistent while making the selected
		// table's actual inflated length disagree with its declared length.
		binary.BigEndian.PutUint32(mutated[44+index*20+12:], original+4)
		binary.BigEndian.PutUint32(mutated[16:], binary.BigEndian.Uint32(wrapped[16:])+4)

		_, err = fonts.ReadMetadata(bytes.NewReader(mutated), int64(len(mutated)))
		if !errors.Is(err, fonts.ErrInvalid) {
			t.Fatalf("zlib decompressed length mismatch: %v", err)
		}
	}

	compressed := orderedMetadataWOFF2(t, false)
	streamSize := binary.BigEndian.Uint32(compressed[20:])
	binary.BigEndian.PutUint32(compressed[20:], streamSize/2)

	_, err = fonts.ReadMetadata(bytes.NewReader(compressed), int64(len(compressed)))
	if !errors.Is(err, fonts.ErrInvalid) {
		t.Fatalf("truncated Brotli stream before late metadata: %v", err)
	}
}

func metadataFixtures(t testing.TB) []metadataFixture {
	t.Helper()
	result := make([]metadataFixture, 0, len(metadataFixtureNames)*3)

	for _, name := range metadataFixtureNames {
		path := filepath.Join("testdata/source-serif-4", name)
		data := readMetadataFixture(t, path)

		result = append(result, metadataFixture{name: name, data: data})
		result = append(result, metadataFixture{name: name + ".woff2", data: readMetadataFixture(t, path+".woff2")})

		value, err := fonts.Decode(data)
		if err != nil {
			t.Fatal(err)
		}

		compressed, err := woff.Encode(value)
		if err != nil {
			t.Fatal(err)
		}

		result = append(result, metadataFixture{name: name + ".woff", data: compressed})
	}

	return result
}

func readMetadataFixture(t testing.TB, path string) []byte {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	return data
}

func fullMetadata(t testing.TB, data []byte) *fonts.Metadata {
	t.Helper()

	value, err := fonts.Decode(data)
	if err != nil {
		t.Fatal(err)
	}

	info, err := value.Info()
	if err != nil {
		t.Fatal(err)
	}

	variations, err := value.Variations()
	if err != nil {
		t.Fatal(err)
	}

	return &fonts.Metadata{Info: *info, Variations: *variations}
}

func metadataPayloadSpans(data []byte) ([]metadataReadSpan, []metadataReadSpan) {
	headerSize := 12
	entrySize := 16
	countOffset := 4
	offsetField := 8
	lengthField := 12

	if string(data[:4]) == "wOFF" {
		headerSize = 44
		entrySize = 20
		countOffset = 12
		offsetField = 4
		lengthField = 8
	}

	count := int(binary.BigEndian.Uint16(data[countOffset:]))
	allowed := make([]metadataReadSpan, 0, 5)
	unrelated := make([]metadataReadSpan, 0, count)
	allowed = append(allowed, metadataReadSpan{end: int64(headerSize + count*entrySize)})

	for index := range count {
		record := data[headerSize+index*entrySize:]
		offset := int64(binary.BigEndian.Uint32(record[offsetField:]))
		length := int64(binary.BigEndian.Uint32(record[lengthField:]))
		span := metadataReadSpan{start: offset, end: offset + length}

		if selectedMetadataTag(fonts.Tag(record[:4])) {
			allowed = append(allowed, span)
		} else {
			unrelated = append(unrelated, span)
		}
	}

	return allowed, unrelated
}

func checkInvalidMetadata(t *testing.T, data []byte, cases []metadataInvalidCase) {
	t.Helper()

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			mutated := bytes.Clone(data)
			test.mutate(mutated)

			_, err := fonts.ReadMetadata(bytes.NewReader(mutated), int64(len(mutated)))
			if !errors.Is(err, test.want) {
				t.Fatalf("got %v, want %v", err, test.want)
			}
		})
	}
}

func orderedMetadataWOFF2(t testing.TB, early bool) []byte {
	t.Helper()

	source := readMetadataFixture(t, "testdata/source-serif-4/SourceSerif4Variable-Roman.ttf.woff2")
	count := int(binary.BigEndian.Uint16(source[12:]))
	entries := make([]metadataWOFF2Entry, 0, count+1)
	lengths := make([]int, 0, count)
	offset := 48
	transformed := false

	for range count {
		start := offset
		flags := source[offset]
		offset++
		tag := fonts.Tag("")

		if flags&63 == 63 {
			tag = fonts.Tag(source[offset : offset+4])
			offset += 4
		} else {
			tag = woff2dir.Tags[flags&63]
		}

		length := metadataTestBase128(source, &offset)
		hasTransform := flags>>6 != 0

		if tag == "glyf" || tag == "loca" {
			hasTransform = flags>>6 == 0
		}

		if hasTransform {
			stored := metadataTestBase128(source, &offset)
			transformed = transformed || (stored != length && stored != 0)
			length = stored
		}

		entries = append(entries, metadataWOFF2Entry{tag: tag, record: source[start:offset]})
		lengths = append(lengths, length)
	}

	if !transformed {
		t.Fatal("fixture must exercise transformed stored lengths")
	}

	compressedSize := int(binary.BigEndian.Uint32(source[20:]))

	stream, err := io.ReadAll(brotli.NewReader(bytes.NewReader(source[offset : offset+compressedSize])))
	if err != nil {
		t.Fatal(err)
	}

	position := 0

	for index, length := range lengths {
		entries[index].data = stream[position : position+length]
		position += length
	}

	// Deterministic incompressible bytes make early/late I/O differences robust
	// against compressor choices and decoder read-ahead.
	noise := make([]byte, 512*1024)
	state := uint32(1)

	for index := range noise {
		state ^= state << 13
		state ^= state >> 17
		state ^= state << 5
		noise[index] = byte(state)
	}

	entries = append(entries, metadataWOFF2Entry{tag: "zzzz", record: []byte{63, 'z', 'z', 'z', 'z', 0xa0, 0x80, 0}, data: noise})

	slices.SortStableFunc(entries, func(left, right metadataWOFF2Entry) int {
		leftSelected := selectedMetadataTag(left.tag)
		rightSelected := selectedMetadataTag(right.tag)

		if leftSelected == rightSelected {
			return 0
		}

		if leftSelected == early {
			return -1
		}

		return 1
	})

	result := bytes.Clone(source[:48])

	var compressed bytes.Buffer

	writer := brotli.NewWriterLevel(&compressed, 0)

	for _, entry := range entries {
		result = append(result, entry.record...)

		_, err = writer.Write(entry.data)
		if err != nil {
			t.Fatal(err)
		}
	}

	err = writer.Close()
	if err != nil {
		t.Fatal(err)
	}

	result = append(result, compressed.Bytes()...)
	binary.BigEndian.PutUint16(result[12:], uint16(count+1))
	binary.BigEndian.PutUint32(result[8:], uint32(len(result)))
	binary.BigEndian.PutUint32(result[16:], binary.BigEndian.Uint32(source[16:])+uint32(len(noise))+16)
	binary.BigEndian.PutUint32(result[20:], uint32(compressed.Len()))
	clear(result[28:48])

	return result
}

func selectedMetadataTag(tag fonts.Tag) bool {
	return tag == "name" || tag == "OS/2" || tag == "head" || tag == "fvar"
}

func metadataTestBase128(data []byte, offset *int) int {
	result := 0

	for {
		value := data[*offset]
		*offset++
		result = result<<7 | int(value&127)

		if value&128 == 0 {
			return result
		}
	}
}
