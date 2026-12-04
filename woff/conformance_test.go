package woff

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/coalaura/fonts/internal/font"
	"github.com/coalaura/fonts/internal/sfnt"
)

const boundarySize = 64 << 10

func TestW3CChecksums(t *testing.T) {
	names := []string{"invalidsfnt-checksum-001.otf", "invalidsfnt-checksum-002.otf", "directory-origCheckSum-001.woff", "directory-origCheckSum-002.woff"}

	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			data := w3cFixture(t, name)
			decode := sfnt.Decode

			if filepath.Ext(name) == ".woff" {
				decode = Decode
			}

			_, err := decode(data)
			if !errors.Is(err, font.ErrInvalid) {
				t.Fatalf("checksum mismatch accepted: %v", err)
			}
		})
	}
}

func TestW3CPhysicalOrderRoundTrip(t *testing.T) {
	names := []string{"validsfnt-001.otf", "validsfnt-002.ttf"}
	qualities := []int{0, 6, 9}

	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			source := w3cFixture(t, name)

			value, err := sfnt.Decode(source)
			if err != nil {
				t.Fatal(err)
			}

			if slices.Equal(value.TableOrder(), value.Tags()) {
				t.Fatal("fixture must have physical order different from directory order")
			}

			for _, quality := range qualities {
				encoded, err := EncodeWithQuality(value.Clone(), quality)
				if err != nil {
					t.Fatal(err)
				}

				decoded, err := Decode(encoded)
				if err != nil {
					t.Fatal(err)
				}

				result, err := sfnt.Encode(decoded)
				if err != nil || !bytes.Equal(source, result) {
					t.Fatalf("quality %d: SFNT bytes changed: %v", quality, err)
				}
			}
		})
	}
}

func TestEncoderSizeBoundaries(t *testing.T) {
	value, err := sfnt.Decode(w3cFixture(t, "validsfnt-002.ttf"))
	if err != nil {
		t.Fatal(err)
	}

	err = value.SetTable("ZZZZ", nil)
	if err != nil {
		t.Fatal(err)
	}

	base, err := sfnt.Encode(value)
	if err != nil {
		t.Fatal(err)
	}

	// Exercise the production limit checks at a smaller bound so every test run,
	// including 386, can cover exact and overflowing output without large fixtures.
	err = value.SetTable("ZZZZ", make([]byte, boundarySize-len(base)))
	if err != nil {
		t.Fatal(err)
	}

	encoded, err := encodeWithLimit(value, 6, boundarySize)
	if err != nil || binary.BigEndian.Uint32(encoded[16:]) != boundarySize {
		t.Fatalf("exact-size reconstructed SFNT rejected: %v", err)
	}

	_, err = encodeWithLimit(value, 0, boundarySize)
	if !errors.Is(err, font.ErrLimit) {
		t.Fatalf("oversized raw WOFF accepted: %v", err)
	}

	err = value.SetTable("ZZZZ", make([]byte, boundarySize-len(base)+1))
	if err != nil {
		t.Fatal(err)
	}

	_, err = encodeWithLimit(value, 6, boundarySize)
	if !errors.Is(err, font.ErrLimit) {
		t.Fatalf("oversized reconstructed SFNT accepted: %v", err)
	}

	for tableLength := range 4 {
		err = value.SetTable("ZZZZ", make([]byte, tableLength))
		if err != nil {
			t.Fatal(err)
		}

		for blocks := range 4 {
			var (
				metadata []byte
				private  []byte
			)

			if blocks&1 != 0 {
				metadata = []byte(`<metadata version="1.0"/>`)
			}

			if blocks&2 != 0 {
				private = []byte{1, 2, 3}
			}

			value.SetWOFFMetadata(metadata, private)

			expected, err := EncodeWithQuality(value, 0)
			if err != nil {
				t.Fatal(err)
			}

			actual, err := encodeWithLimit(value, 0, len(expected))
			if err != nil || !bytes.Equal(actual, expected) {
				t.Fatalf("table length %d, blocks %d: exact output rejected: %v", tableLength, blocks, err)
			}

			_, err = encodeWithLimit(value, 0, len(expected)-1)
			if !errors.Is(err, font.ErrLimit) {
				t.Fatalf("table length %d, blocks %d: over-limit output accepted: %v", tableLength, blocks, err)
			}
		}
	}
}

func w3cFixture(t testing.TB, name string) []byte {
	t.Helper()

	data, err := os.ReadFile(filepath.Join("..", "testdata", "regressions", "woff1", name))
	if err != nil {
		t.Fatal(err)
	}

	return data
}
