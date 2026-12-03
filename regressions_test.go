package fonts_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/coalaura/fonts"
	"github.com/coalaura/fonts/woff2"
)

func TestIndependentAdditionalFonts(t *testing.T) {
	python := independentTool(t, "PYTHON", "python3")
	google := independentTool(t, "WOFF2_DECOMPRESS", "woff2_decompress")
	ots := independentTool(t, "OTS_SANITIZE", "ots-sanitize")

	directory := t.TempDir()
	runIndependent(t, python, "testdata/conversion_regressions.py", "prepare", directory)

	inputs := []string{"origin.ttf", "no-hvar.ttf", "vertical.ttf", "vertical-vvar.ttf"}

	for _, name := range inputs {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(directory, name)

			input, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}

			font, err := fonts.Decode(input)
			if err != nil {
				t.Fatal(err)
			}

			flavors := []fonts.Flavor{fonts.CFF, fonts.TrueType}

			for _, flavor := range flavors {
				font, _, err = font.Convert(flavor, fonts.ConvertOptions{Tolerance: 0.1})
				if err != nil {
					t.Fatal(err)
				}

				encoded, encodeErr := woff2.Encode(font)
				if encodeErr != nil {
					t.Fatal(encodeErr)
				}

				output := filepath.Join(t.TempDir(), "converted.woff2")
				writeTestFile(t, output, encoded)

				runIndependent(t, google, output)
				runIndependent(t, ots, output, output+".sanitized")
				runIndependent(t, python, "testdata/conversion_regressions.py", "conversion", path, output[:len(output)-6]+".ttf")
			}
		})
	}

	t.Run("shared collection", func(t *testing.T) {
		path := filepath.Join(directory, "shared.ttc")

		input, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}

		collection, err := fonts.DecodeCollection(input)
		if err != nil {
			t.Fatal(err)
		}

		encoded, err := fonts.EncodeCollection(collection)
		if err != nil {
			t.Fatal(err)
		}

		output := filepath.Join(directory, "encoded.ttc")
		writeTestFile(t, output, encoded)

		runIndependent(t, python, "testdata/conversion_regressions.py", "collection", path, output)

		compressed, err := woff2.EncodeCollection(collection)
		if err != nil {
			t.Fatal(err)
		}

		output = filepath.Join(directory, "encoded.woff2")
		writeTestFile(t, output, compressed)

		runIndependent(t, google, output)
		runIndependent(t, ots, output, output+".sanitized")
		runIndependent(t, python, "testdata/conversion_regressions.py", "collection", path, filepath.Join(directory, "encoded.ttf"))
	})
}

func TestBitmapOnlyFont(t *testing.T) {
	path := os.Getenv("NOTO_COLOR_EMOJI")
	if path == "" {
		path = "/usr/share/fonts/noto/NotoColorEmoji.ttf"
	}

	input, err := os.ReadFile(path)
	if err != nil {
		if os.Getenv("FONTS_INTEGRATION") != "" {
			t.Fatal(err)
		}

		t.Skip("set NOTO_COLOR_EMOJI to test the external bitmap font")
	}

	font, err := fonts.Decode(input)
	if err != nil {
		t.Fatal(err)
	}

	characters, err := font.CharacterMap()
	if err != nil || len(characters) == 0 {
		t.Fatalf("bitmap cmap: %v", err)
	}

	_, err = font.Info()
	if err != nil {
		t.Fatal(err)
	}

	_, err = font.Layout("GSUB")
	if err != nil {
		t.Fatal(err)
	}

	_, _, err = font.Convert(fonts.CFF, fonts.ConvertOptions{})
	if !errors.Is(err, fonts.ErrUnrepresentable) {
		t.Fatalf("bitmap outline conversion: %v", err)
	}

	encoded, err := woff2.Encode(font)
	if err != nil {
		t.Fatal(err)
	}

	decoded, err := woff2.Decode(encoded)
	if err != nil {
		t.Fatal(err)
	}

	tags := []fonts.Tag{"CBDT", "CBLC", "GSUB", "cmap", "vmtx"}

	for _, tag := range tags {
		original, _ := font.Table(tag)
		result, _ := decoded.Table(tag)

		if !bytes.Equal(original, result) {
			t.Errorf("bitmap table %s changed", tag)
		}
	}

	google := independentTool(t, "WOFF2_DECOMPRESS", "woff2_decompress")
	ots := independentTool(t, "OTS_SANITIZE", "ots-sanitize")

	output := filepath.Join(t.TempDir(), "emoji.woff2")
	writeTestFile(t, output, encoded)

	runIndependent(t, google, output)
	runIndependent(t, ots, output, output+".sanitized")
}

func TestUnsignedCollectionCount(t *testing.T) {
	data := make([]byte, 16)
	copy(data, "ttcf")
	binary.BigEndian.PutUint32(data[4:], 0x10000)

	counts := []uint32{0x80000000, 0xffffffff, 4097}

	for _, count := range counts {
		binary.BigEndian.PutUint32(data[8:], count)

		_, err := fonts.DecodeCollection(data)
		if err == nil {
			t.Fatalf("accepted collection count %d", count)
		}
	}
}

func runIndependent(t *testing.T, executable string, arguments ...string) {
	t.Helper()

	output, err := exec.Command(executable, arguments...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", executable, arguments, err, output)
	}
}

func writeTestFile(t *testing.T, path string, data []byte) {
	t.Helper()

	err := os.WriteFile(path, data, 0o600)
	if err != nil {
		t.Fatal(err)
	}
}
