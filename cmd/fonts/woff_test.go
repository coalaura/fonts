package main

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/coalaura/fonts/internal/sfnt"
	"github.com/coalaura/fonts/woff"
	"github.com/coalaura/fonts/woff2"
)

func TestBuiltCLIWOFF(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "fonts")
	buildCLI(t, binary, "")

	source := filepath.Join("..", "..", "testdata", "source-serif-4", "SourceSerif4Variable-Roman.otf")
	value := decodeCLIFile(t, source)

	metadata := []byte(`<?xml version="1.0"?><!DOCTYPE metadata [<!ENTITY owner "Example &amp; Company"><!ENTITY license "Licensed by &owner;">]><metadata version="1.0"><license><text>&license;</text></license></metadata>`)
	private := []byte{8, 6, 4}

	value.SetWOFFMetadata(metadata, private)
	value.SetWOFFVersion(9, 27)

	encoded, err := woff2.Encode(value)
	if err != nil {
		t.Fatal(err)
	}

	input := filepath.Join(t.TempDir(), "input.woff2")
	writeCLIFile(t, input, encoded)

	qualities := []int{0, 6, 9}

	for _, quality := range qualities {
		directory := t.TempDir()
		output := filepath.Join(directory, "input.woff")

		_, stderr := runCLI(t, binary, true, "convert", "--to", "woff", "--woff-quality", strconv.Itoa(quality), "--strict", "--out-dir", directory, input)
		if stderr != "" {
			t.Fatalf("preserved wrapper reported as loss: %s", stderr)
		}

		expected, err := woff.EncodeWithQuality(decodeCLIFile(t, input), quality)
		if err != nil || !bytes.Equal(readCLIFile(t, output), expected) {
			t.Fatalf("quality %d not applied: %v", quality, err)
		}

		backDirectory := t.TempDir()

		_, stderr = runCLI(t, binary, true, "convert", "--to", "woff2", "--strict", "--out-dir", backDirectory, output)
		if stderr != "" {
			t.Fatalf("preserved wrapper reported as loss: %s", stderr)
		}

		decoded := decodeCLIFile(t, filepath.Join(backDirectory, "input.woff2"))

		gotMetadata, gotPrivate := decoded.WOFFMetadata()
		major, minor := decoded.WOFFVersion()

		if !bytes.Equal(gotMetadata, metadata) || !bytes.Equal(gotPrivate, private) || major != 9 || minor != 27 {
			t.Fatal("wrapper data lost")
		}

		runCLI(t, binary, false, "convert", "--to", "woff", "--out-dir", directory, input)

		if !bytes.Equal(readCLIFile(t, output), expected) {
			t.Fatal("existing output overwritten")
		}

		_, stderr = runCLI(t, binary, false, "convert", "--to", "otf", "--strict", output)
		if !strings.Contains(stderr, "discarded WOFF metadata") || !strings.Contains(stderr, "discarded WOFF private data") {
			t.Fatalf("missing strict loss report: %s", stderr)
		}

		assertMissing(t, filepath.Join(directory, "input.otf"))

		runCLI(t, binary, true, "convert", "--to", "otf", output)
	}

	t.Run("default quality", func(t *testing.T) {
		directory := t.TempDir()
		runCLI(t, binary, true, "convert", "--to", "woff", "--out-dir", directory, input)

		expected, err := woff.Encode(decodeCLIFile(t, input))
		if err != nil || !bytes.Equal(readCLIFile(t, filepath.Join(directory, "input.woff")), expected) {
			t.Fatalf("default quality is not 6: %v", err)
		}
	})

	t.Run("invalid quality", func(t *testing.T) {
		invalid := []string{"-1", "10", "invalid"}

		for _, quality := range invalid {
			directory := t.TempDir()
			runCLI(t, binary, false, "convert", "--to", "woff", "--woff-quality", quality, "--out-dir", directory, input)

			assertMissing(t, filepath.Join(directory, "input.woff"))
		}

		formats := []string{"ttf", "otf", "woff2"}

		for _, format := range formats {
			directory := t.TempDir()
			runCLI(t, binary, false, "convert", "--to", format, "--woff-quality", "6", "--out-dir", directory, input)

			assertMissing(t, filepath.Join(directory, "input."+format))
		}

		runCLI(t, binary, false, "convert", "--to", "woff", "--woff2-quality", "9", input)
	})

	t.Run("batch continues", func(t *testing.T) {
		directory := t.TempDir()
		bad := filepath.Join(t.TempDir(), "bad.woff")

		writeCLIFile(t, bad, []byte("wOFFtruncated"))
		runCLI(t, binary, false, "convert", "--to", "woff", "--strict", "--out-dir", directory, bad, input)

		assertMissing(t, filepath.Join(directory, "bad.woff"))
		decodeCLIFile(t, filepath.Join(directory, "input.woff"))
	})

	t.Run("strict signature", func(t *testing.T) {
		value.SetWOFFMetadata(nil, nil)

		encoded, err := woff.EncodeWithQuality(value, 0)
		if err != nil {
			t.Fatal(err)
		}

		// Rename a nonessential table in a valid WOFF without using an encoder,
		// which would correctly drop DSIG. Keep the directory sorted afterward.
		encoded = addWOFFSignature(t, encoded)

		directory := t.TempDir()
		input := filepath.Join(directory, "signed.woff")

		writeCLIFile(t, input, encoded)

		_, stderr := runCLI(t, binary, false, "convert", "--to", "woff2", "--strict", input)
		if !strings.Contains(stderr, "removed DSIG table") {
			t.Fatalf("missing signature loss: %s", stderr)
		}

		assertMissing(t, filepath.Join(directory, "signed.woff2"))
	})

	t.Run("source checksums", func(t *testing.T) {
		names := []string{"invalidsfnt-checksum-001.otf", "invalidsfnt-checksum-002.otf", "directory-origCheckSum-001.woff", "directory-origCheckSum-002.woff"}
		modes := []bool{false, true}

		for _, name := range names {
			for _, strict := range modes {
				directory := t.TempDir()
				input := filepath.Join("..", "..", "testdata", "regressions", "woff1", name)
				arguments := []string{"convert", "--to", "woff", "--out-dir", directory}

				if strict {
					arguments = append(arguments, "--strict")
				}

				arguments = append(arguments, input)

				_, stderr := runCLI(t, binary, false, arguments...)
				if !strings.Contains(stderr, "checksum") && !strings.Contains(stderr, "checkSumAdjustment") {
					t.Fatalf("missing checksum failure: %s", stderr)
				}

				assertMissing(t, filepath.Join(directory, strings.TrimSuffix(name, filepath.Ext(name))+".woff"))
			}
		}
	})

	t.Run("strict unpreservable metadata", func(t *testing.T) {
		examples := []string{
			`<!DOCTYPE metadata [<!ENTITY external SYSTEM "https://invalid.example/license">]><metadata version="1.0"><license><text>&external;</text></license></metadata>`,
			`<!DOCTYPE metadata [<?license keep?><!ELEMENT metadata EMPTY>]><metadata version="1.0"/>`,
			`<!DOCTYPE metadata [<!NOTATION image SYSTEM "image/png"><!ENTITY logo SYSTEM "https://invalid.example/logo.png" NDATA image>]><metadata version="1.0"><copyright><text>Copyright Example. All rights reserved.</text></copyright></metadata>`,
			`<!DOCTYPE metadata [<!ENTITY logo SYSTEM "https://invalid.example/logo.png" NDATA image><!NOTATION image SYSTEM "image/png">]><metadata version="1.0"><copyright><text>Copyright Example. All rights reserved.</text></copyright></metadata>`,
			`<!DOCTYPE metadata [<!NOTATION image SYSTEM "image/png"><!ENTITY logo PUBLIC "logo" "file:///never-read.png" NDATA image>]><metadata version="1.0"><copyright><text>Copyright Example. All rights reserved.</text></copyright></metadata>`,
			`<!DOCTYPE metadata [<!ENTITY logo PUBLIC "logo" "file:///never-read.png" NDATA image><!NOTATION image SYSTEM "image/png">]><metadata version="1.0"><copyright><text>Copyright Example. All rights reserved.</text></copyright></metadata>`,
		}

		for _, example := range examples {
			metadata := []byte(example)
			value.SetWOFFMetadata(metadata, nil)

			encoded, err := woff2.Encode(value)
			if err != nil {
				t.Fatal(err)
			}

			directory := t.TempDir()
			input := filepath.Join(directory, "unsupported.woff2")

			writeCLIFile(t, input, encoded)

			_, stderr := runCLI(t, binary, false, "convert", "--to", "woff", "--strict", input)
			if !strings.Contains(stderr, "fonts: unsupported font operation") {
				t.Fatalf("valid unsupported XML reported as malformed: %s", stderr)
			}

			assertMissing(t, filepath.Join(directory, "unsupported.woff"))

			value.SetWOFFMetadata(nil, nil)

			encoded, err = woff.Encode(value)
			if err != nil {
				t.Fatal(err)
			}

			directory = t.TempDir()
			input = filepath.Join(directory, "unsupported.woff")

			writeCLIFile(t, input, appendWOFFMetadata(t, encoded, metadata))

			_, stderr = runCLI(t, binary, false, "convert", "--to", "woff2", "--strict", input)
			if !strings.Contains(stderr, "fonts: unsupported font operation") {
				t.Fatalf("valid unsupported XML reported as malformed: %s", stderr)
			}

			assertMissing(t, filepath.Join(directory, "unsupported.woff2"))
		}
	})

	t.Run("DTD processing instruction metadata", func(t *testing.T) {
		metadata := []byte(`<?xml version="1.0"?><!DOCTYPE metadata [<?license retain XML?><!ENTITY license "All rights reserved.">]><metadata version="1.0"><license><text>&license;</text></license></metadata>`)
		if len(metadata) != 181 {
			t.Fatalf("license regression must contain 181 bytes, got %d", len(metadata))
		}

		value.SetWOFFMetadata(nil, nil)

		encoded, err := woff.Encode(value)
		if err != nil {
			t.Fatal(err)
		}

		input := filepath.Join(t.TempDir(), "license.woff")
		writeCLIFile(t, input, appendWOFFMetadata(t, encoded, metadata))

		formats := []string{"woff2", "woff"}

		for _, format := range formats {
			directory := t.TempDir()

			_, stderr := runCLI(t, binary, true, "convert", "--to", format, "--strict", "--out-dir", directory, input)
			if stderr != "" {
				t.Fatalf("valid metadata reported as loss: %s", stderr)
			}

			input = filepath.Join(directory, "license."+format)

			actual, _ := decodeCLIFile(t, input).WOFFMetadata()
			if !bytes.Equal(actual, metadata) {
				t.Fatalf("%s metadata changed: got %q, want %q", format, actual, metadata)
			}
		}
	})

	t.Run("source layout normalization", func(t *testing.T) {
		names := []string{"invalidsfnt-padding-002.otf", "invalidsfnt-padding-003.otf", "invalidsfnt-padding-004.otf", "invalidsfnt-directory-order-001.otf"}
		formats := []string{"woff", "woff2"}

		for _, name := range names {
			for _, format := range formats {
				directory := t.TempDir()
				input := filepath.Join("..", "..", "testdata", "regressions", "woff1", name)
				output := filepath.Join(directory, strings.TrimSuffix(name, ".otf")+"."+format)

				_, stderr := runCLI(t, binary, false, "convert", "--to", format, "--strict", "--out-dir", directory, input)
				if !strings.Contains(stderr, "normalized SFNT") || !strings.Contains(stderr, "strict conversion refused") {
					t.Fatalf("%s: missing strict layout loss: %s", name, stderr)
				}

				assertMissing(t, output)

				_, stderr = runCLI(t, binary, true, "convert", "--to", format, "--out-dir", directory, input)
				if !strings.Contains(stderr, "normalized SFNT") {
					t.Fatalf("%s: missing normalization warning: %s", name, stderr)
				}

				decodeCLIFile(t, output)
			}
		}
	})

	t.Run("legacy true signature", func(t *testing.T) {
		source := legacyCLITrueType(t)
		input := filepath.Join(t.TempDir(), "legacy.ttf")

		writeCLIFile(t, input, source)

		directory := t.TempDir()

		_, stderr := runCLI(t, binary, true, "convert", "--to", "woff", "--strict", "--out-dir", directory, input)
		if stderr != "" {
			t.Fatalf("valid physical order reported as loss: %s", stderr)
		}

		input = filepath.Join(directory, "legacy.woff")

		encoded := readCLIFile(t, input)
		if string(encoded[4:8]) != "true" {
			t.Fatal("legacy WOFF signature lost")
		}

		directory = t.TempDir()
		runCLI(t, binary, true, "convert", "--to", "ttf", "--strict", "--out-dir", directory, input)

		if !bytes.Equal(readCLIFile(t, filepath.Join(directory, "legacy.ttf")), source) {
			t.Fatal("legacy SFNT bytes changed")
		}
	})

	help, _ := runCLI(t, binary, true, "convert", "--help")
	if !strings.Contains(help, "woff-quality") || !strings.Contains(help, "woff or woff2") {
		t.Fatal("WOFF missing from help")
	}

}

func legacyCLITrueType(t *testing.T) []byte {
	t.Helper()

	source := readCLIFile(t, filepath.Join("..", "..", "testdata", "regressions", "woff1", "validsfnt-002.ttf"))
	copy(source, "true")

	count := int(binary.BigEndian.Uint16(source[4:]))

	for index := range count {
		record := source[12+index*16:]
		if string(record[:4]) == "head" {
			offset := int(binary.BigEndian.Uint32(record[8:])) + 8
			clear(source[offset : offset+4])
			binary.BigEndian.PutUint32(source[offset:], 0xb1b0afba-sfnt.Checksum(source))
		}
	}

	return source
}

func appendWOFFMetadata(t *testing.T, data, metadata []byte) []byte {
	t.Helper()

	var buffer bytes.Buffer

	writer := zlib.NewWriter(&buffer)

	_, err := writer.Write(metadata)
	if err != nil {
		t.Fatal(err)
	}

	err = writer.Close()
	if err != nil {
		t.Fatal(err)
	}

	binary.BigEndian.PutUint32(data[24:], uint32(len(data)))
	binary.BigEndian.PutUint32(data[28:], uint32(buffer.Len()))
	binary.BigEndian.PutUint32(data[32:], uint32(len(metadata)))
	data = append(data, buffer.Bytes()...)
	binary.BigEndian.PutUint32(data[8:], uint32(len(data)))

	return data
}

func addWOFFSignature(t *testing.T, data []byte) []byte {
	t.Helper()

	count := int(binary.BigEndian.Uint16(data[12:]))
	records := make([][20]byte, count)
	found := false

	for index := range records {
		copy(records[index][:], data[44+index*20:])

		if string(records[index][:4]) == "STAT" {
			copy(records[index][:4], "DSIG")
			found = true
		}
	}

	if !found {
		t.Fatal("fixture lacks STAT")
	}

	slices.SortFunc(records, func(left, right [20]byte) int {
		return bytes.Compare(left[:4], right[:4])
	})

	for index := range records {
		copy(data[44+index*20:], records[index][:])

		if string(records[index][:4]) == "head" {
			offset := int(binary.BigEndian.Uint32(records[index][4:])) + 8
			adjustment := binary.BigEndian.Uint32(data[offset:])
			adjustment += binary.BigEndian.Uint32([]byte("STAT")) - binary.BigEndian.Uint32([]byte("DSIG"))

			binary.BigEndian.PutUint32(data[offset:], adjustment)
		}
	}

	return data
}
