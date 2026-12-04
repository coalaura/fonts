package fonts_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/coalaura/fonts"
	"github.com/coalaura/fonts/woff"
	"github.com/coalaura/fonts/woff2"
)

const woffInteroperabilityScript = `
import sys
import fontTools
from fontTools.ttLib import TTFont, sfnt
assert fontTools.__version__ == "4.69.1", fontTools.__version__
source, generated, external, quality = sys.argv[1:]
metadata = b'<metadata version="1.0"><description><text xml:lang="en">WOFF interoperability</text></description></metadata>'
private = b'private\x00\x01'
original = TTFont(source, recalcBBoxes=False, recalcTimestamp=False)
output = TTFont(generated, checkChecksums=2, recalcBBoxes=False, recalcTimestamp=False)
assert output.flavor == 'woff'
assert output.sfntVersion == original.sfntVersion
assert set(output.reader.keys()) == (set(original.reader.keys()) - {'DSIG'}) | {'ZZZZ'}
for tag in original.reader.keys():
    if tag == 'DSIG':
        continue
    before, after = original.reader[tag], output.reader[tag]
    if tag == 'head':
        before = before[:8] + bytes(4) + before[12:]
        after = after[:8] + bytes(4) + after[12:]
    assert before == after, tag
assert output.reader['ZZZZ'] == b'unknown table'
assert output.flavorData.metaData == metadata
assert output.flavorData.privData == private
assert (output.flavorData.majorVersion, output.flavorData.minorVersion) == (3, 17)
assert output.getGlyphOrder() == original.getGlyphOrder()
# Reload before packaging: getGlyphOrder decompiles CFF, which would recompile it.
original.close()
original = TTFont(source, recalcBBoxes=False, recalcTimestamp=False)
original.flavor = 'woff'
original.flavorData = sfnt.WOFFFlavorData()
original.flavorData.metaData = metadata
original.flavorData.privData = private
original.flavorData.majorVersion = 3
original.flavorData.minorVersion = 17
sfnt.ZLIB_COMPRESSION_LEVEL = int(quality)
original.save(external)
`

func TestWOFF1IndependentReaders(t *testing.T) {
	python := independentTool(t, "PYTHON", "python3")

	fixtures := []string{"SourceSerif4-Regular.otf", "SourceSerif4Variable-Roman.otf", "SourceSerif4-Regular.ttf", "SourceSerif4Variable-Roman.ttf"}
	qualities := []int{0, 6, 9}
	metadata := []byte(`<metadata version="1.0"><description><text xml:lang="en">WOFF interoperability</text></description></metadata>`)
	private := []byte("private\x00\x01")

	for _, fixture := range fixtures {
		for _, quality := range qualities {
			t.Run(fixture+"/"+strconv.Itoa(quality), func(t *testing.T) {
				sourcePath := filepath.Join("testdata", "source-serif-4", fixture)
				source := readWOFFFont(t, sourcePath)

				value := source.Clone()
				value.SetTable("ZZZZ", []byte("unknown table"))
				value.SetWOFFMetadata(metadata, private)
				value.SetWOFFVersion(3, 17)

				encoded, err := woff.EncodeWithQuality(value, quality)
				if err != nil {
					t.Fatal(err)
				}

				directory := t.TempDir()
				generated := filepath.Join(directory, "go.woff")
				external := filepath.Join(directory, "fonttools.woff")

				err = os.WriteFile(generated, encoded, 0o600)
				if err != nil {
					t.Fatal(err)
				}

				command := exec.Command(python, "-c", woffInteroperabilityScript, sourcePath, generated, external, strconv.Itoa(quality))

				message, err := command.CombinedOutput()
				if err != nil {
					t.Fatalf("FontTools: %v\n%s", err, message)
				}

				decoded := readWOFFFont(t, external)

				compareWOFFTables(t, source, decoded)
				checkWOFFWrapper(t, decoded, metadata, private, 3, 17)

				t.Run("OTS", func(t *testing.T) {
					ots := independentTool(t, "OTS_SANITIZE", "ots-sanitize")
					command := exec.Command(ots, generated, filepath.Join(directory, "sanitized.sfnt"))

					message, err := command.CombinedOutput()
					if err != nil {
						t.Fatalf("OTS: %v\n%s", err, message)
					}
				})
			})
		}
	}
}

func TestWOFFContainers(t *testing.T) {
	fixtures := []string{"SourceSerif4-Regular.otf", "SourceSerif4Variable-Roman.otf", "SourceSerif4Variable-Roman.ttf"}

	for _, fixture := range fixtures {
		t.Run(fixture, func(t *testing.T) {
			value := readWOFFFont(t, filepath.Join("testdata", "source-serif-4", fixture))
			value.SetTable("ZZZZ", []byte("preserved unknown table"))

			metadata := []byte(`<metadata version="1.0"/>`)
			private := []byte{1, 2, 3, 4, 5}

			value.SetWOFFMetadata(metadata, private)
			value.SetWOFFVersion(0, 42)

			encoders := []func(*fonts.Font) ([]byte, error){woff.Encode, woff2.Encode, woff.Encode}

			for _, encode := range encoders {
				encoded, err := encode(value)
				if err != nil {
					t.Fatal(err)
				}

				decoded, err := fonts.Decode(encoded)
				if err != nil {
					t.Fatal(err)
				}

				checkWOFFWrapper(t, decoded, metadata, private, 0, 42)

				for _, tag := range value.Tags() {
					// WOFF2 transforms may normalize these outline/metric tables.
					if tag == "head" || tag == "glyf" || tag == "loca" || tag == "hmtx" || tag == "DSIG" {
						continue
					}

					before, _ := value.Table(tag)
					after, _ := decoded.Table(tag)

					if !bytes.Equal(before, after) {
						t.Errorf("table %s changed", tag)
					}
				}

				if value.Flavor() != decoded.Flavor() || value.GlyphCount() != decoded.GlyphCount() || value.IsVariable() != decoded.IsVariable() {
					t.Fatal("outline flavor, variations or glyph IDs changed")
				}

				value = decoded
			}

			uncompressed, err := fonts.Encode(value)
			if err != nil || string(uncompressed[:4]) == "wOFF" || string(uncompressed[:4]) == "wOF2" {
				t.Fatalf("fonts.Encode did not produce SFNT: %v", err)
			}
		})
	}
}

func TestWOFFWrapperVersions(t *testing.T) {
	versions := [][2]uint16{{9, 27}, {0, 0}, {1, 0}}
	encoders := []func(*fonts.Font) ([]byte, error){woff.Encode, woff2.Encode}

	for _, version := range versions {
		for _, encode := range encoders {
			value := readWOFFFont(t, filepath.Join("testdata", "regressions", "woff1", "validsfnt-001.otf"))
			value.SetWOFFMetadata(nil, nil)
			value.SetWOFFVersion(version[0], version[1])

			encoded, err := encode(value)
			if err != nil {
				t.Fatal(err)
			}

			decoded, err := fonts.Decode(encoded)
			if err != nil {
				t.Fatal(err)
			}

			checkWOFFWrapper(t, decoded, nil, nil, version[0], version[1])

			for _, target := range encoders {
				converted, err := target(decoded)
				if err != nil {
					t.Fatal(err)
				}

				result, err := fonts.Decode(converted)
				if err != nil {
					t.Fatal(err)
				}

				checkWOFFWrapper(t, result, nil, nil, version[0], version[1])
			}

			unwrapped, err := fonts.Encode(decoded)
			if err != nil {
				t.Fatal(err)
			}

			result, err := fonts.Decode(unwrapped)
			if err != nil {
				t.Fatal(err)
			}

			checkWOFFWrapper(t, result, nil, nil, 1, 0)
		}
	}
}

func readWOFFFont(t *testing.T, path string) *fonts.Font {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	value, err := fonts.Read(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}

	return value
}

func compareWOFFTables(t *testing.T, before, after *fonts.Font) {
	t.Helper()

	if !slices.Equal(before.Tags(), after.Tags()) || before.Flavor() != after.Flavor() || before.GlyphCount() != after.GlyphCount() || before.IsVariable() != after.IsVariable() {
		t.Fatal("font identity or tables changed")
	}

	for _, tag := range before.Tags() {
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

func checkWOFFWrapper(t *testing.T, value *fonts.Font, metadata, private []byte, major, minor uint16) {
	t.Helper()

	gotMetadata, gotPrivate := value.WOFFMetadata()
	gotMajor, gotMinor := value.WOFFVersion()

	if !bytes.Equal(gotMetadata, metadata) || !bytes.Equal(gotPrivate, private) || gotMajor != major || gotMinor != minor {
		t.Fatal("metadata, private data or wrapper version changed")
	}
}
