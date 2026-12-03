package main

import (
	"bytes"
	"encoding/binary"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/coalaura/fonts/woff"
	"github.com/coalaura/fonts/woff2"
)

func TestBuiltCLIWOFF(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "fonts")
	buildCLI(t, binary, "")

	source := filepath.Join("..", "..", "testdata", "source-serif-4", "SourceSerif4Variable-Roman.otf")
	value := decodeCLIFile(t, source)

	metadata := []byte(`<metadata version="1.0"><license><text>license</text></license></metadata>`)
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

	help, _ := runCLI(t, binary, true, "convert", "--help")
	if !strings.Contains(help, "woff-quality") || !strings.Contains(help, "woff or woff2") {
		t.Fatal("WOFF missing from help")
	}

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
	}

	return data
}
