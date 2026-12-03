package woff2

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"strconv"
	"testing"

	"github.com/coalaura/fonts/internal/font"
	"github.com/coalaura/fonts/internal/sfnt"
)

func TestEncodingQuality(t *testing.T) {
	data, err := os.ReadFile("../testdata/source-serif-4/SourceSerif4-Regular.otf")
	if err != nil {
		t.Fatal(err)
	}

	face, err := sfnt.Decode(data)
	if err != nil {
		t.Fatal(err)
	}

	// Compare against the normal SFNT encoding, which removes stale DSIGs
	// and recalculates checksums before WOFF2 compression at every quality.
	data, err = sfnt.Encode(face)
	if err != nil {
		t.Fatal(err)
	}

	face, err = sfnt.Decode(data)
	if err != nil {
		t.Fatal(err)
	}

	metadata := bytes.Repeat([]byte("<metadata><description>Compression quality and metadata</description></metadata>"), 100)
	private := []byte("private data")

	face.SetWOFFMetadata(metadata, private)

	collection := &font.Collection{Fonts: []*font.Font{face, face}}
	qualities := []int{0, 9, 11}

	for _, quality := range qualities {
		t.Run(strconv.Itoa(quality), func(t *testing.T) {
			encoded, err := EncodeWithQuality(face, quality)
			if err != nil {
				t.Fatal(err)
			}

			decoded, err := Decode(encoded)
			if err != nil {
				t.Fatal(err)
			}

			for _, tag := range face.Tags() {
				before, _ := face.Table(tag)
				after, _ := decoded.Table(tag)

				if tag == "head" {
					// WOFF2 clears the SFNT checksum and sets the lossless
					// compression flag, independently of Brotli quality.
					clear(before[8:12])
					binary.BigEndian.PutUint16(before[16:], binary.BigEndian.Uint16(before[16:])|0x0800)
				}

				if !bytes.Equal(before, after) {
					t.Fatalf("quality %d changed table %s", quality, tag)
				}
			}

			decodedMetadata, decodedPrivate := decoded.WOFFMetadata()
			if !bytes.Equal(decodedMetadata, metadata) || !bytes.Equal(decodedPrivate, private) {
				t.Fatal("metadata or private data changed")
			}

			expectedMetadata, err := compress(metadata, quality)
			if err != nil {
				t.Fatal(err)
			}

			offset := binary.BigEndian.Uint32(encoded[28:])
			size := binary.BigEndian.Uint32(encoded[32:])

			if !bytes.Equal(encoded[offset:offset+size], expectedMetadata) {
				t.Fatal("metadata did not use selected quality")
			}

			encodedCollection, err := EncodeCollectionWithQuality(collection, quality)
			if err != nil {
				t.Fatal(err)
			}

			decodedCollection, err := DecodeCollection(encodedCollection)
			if err != nil || len(decodedCollection.Fonts) != 2 {
				t.Fatalf("collection round trip: %v", err)
			}

			if quality == 9 {
				defaultFont, err := Encode(face)
				if err != nil || !bytes.Equal(defaultFont, encoded) {
					t.Fatalf("default font encoding changed: %v", err)
				}

				defaultCollection, err := EncodeCollection(collection)
				if err != nil || !bytes.Equal(defaultCollection, encodedCollection) {
					t.Fatalf("default collection encoding changed: %v", err)
				}
			}
		})
	}

	invalid := []int{-1, 12, 100}

	for _, quality := range invalid {
		encoded, err := EncodeWithQuality(face, quality)
		if !errors.Is(err, font.ErrInvalid) || encoded != nil {
			t.Fatalf("invalid quality %d: %v", quality, err)
		}

		encoded, err = EncodeCollectionWithQuality(collection, quality)
		if !errors.Is(err, font.ErrInvalid) || encoded != nil {
			t.Fatalf("invalid collection quality %d: %v", quality, err)
		}
	}
}
