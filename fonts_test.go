package fonts_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/coalaura/fonts"
	"github.com/coalaura/fonts/otf"
	"github.com/coalaura/fonts/ttf"
	"github.com/coalaura/fonts/woff2"
)

func TestFixtures(t *testing.T) {
	paths, err := filepath.Glob("testdata/*/*")
	if err != nil {
		t.Fatal(err)
	}

	count := 0

	for _, path := range paths {
		extension := filepath.Ext(path)
		if extension != ".ttf" && extension != ".otf" && extension != ".woff2" {
			continue
		}

		count++

		t.Run(filepath.Base(path), func(t *testing.T) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}

			value, err := fonts.Decode(data)
			if err != nil {
				t.Fatal(err)
			}

			mapping, err := value.CharacterMap()
			if err != nil || len(mapping) == 0 {
				t.Fatalf("cmap: %v", err)
			}

			_, err = value.Names()
			if err != nil {
				t.Fatal(err)
			}

			encoded, err := fonts.Encode(value)
			if err != nil {
				t.Fatal(err)
			}

			if checksum(encoded) != 0xb1b0afba {
				t.Fatal("incorrect SFNT checksum")
			}

			reopened, err := fonts.Decode(encoded)
			if err != nil {
				t.Fatal(err)
			}

			compareFonts(t, value, reopened)

			compressed, err := woff2.Encode(value)
			if err != nil {
				t.Fatal(err)
			}

			reopened, err = woff2.Decode(compressed)
			if err != nil {
				t.Fatal(err)
			}

			compareFonts(t, value, reopened)

			if extension == ".woff2" {
				reference, err := os.ReadFile(path[:len(path)-6])
				if err == nil {
					original, decodeErr := fonts.Decode(reference)
					if decodeErr != nil {
						t.Fatal(decodeErr)
					}

					compareFonts(t, original, value)
				} else if !errors.Is(err, os.ErrNotExist) {
					t.Fatal(err)
				}
			}
		})
	}

	if count != 12 {
		t.Fatalf("tested %d fixtures, expected 12", count)
	}
}

func TestEditingAndOwnership(t *testing.T) {
	value := fixture(t, "testdata/source-serif-4/SourceSerif4Variable-Roman.ttf")

	before, _ := value.Table("GSUB")
	clone := value.Clone()

	err := clone.SetName(1, 0x0409, "Edited family")
	if err != nil {
		t.Fatal(err)
	}

	metrics, err := clone.Metrics(false)
	if err != nil {
		t.Fatal(err)
	}

	metrics[1].Advance += 20

	err = clone.SetMetrics(false, metrics)
	if err != nil {
		t.Fatal(err)
	}

	mapping, err := clone.CharacterMap()
	if err != nil {
		t.Fatal(err)
	}

	mapping[0x1f600] = mapping['A']

	err = clone.SetCharacterMap(mapping)
	if err != nil {
		t.Fatal(err)
	}

	clone.SetWOFFMetadata([]byte("<metadata version=\"1.0\"/>"), []byte{1, 2, 3})
	clone.SetWOFFVersion(3, 7)

	encoded, err := woff2.Encode(clone)
	if err != nil {
		t.Fatal(err)
	}

	reopened, err := fonts.Decode(encoded)
	if err != nil {
		t.Fatal(err)
	}

	actual, err := reopened.Metrics(false)
	if err != nil || !reflect.DeepEqual(metrics, actual) {
		t.Fatalf("edited metrics: %v", err)
	}

	actualMap, err := reopened.CharacterMap()
	if err != nil || !reflect.DeepEqual(mapping, actualMap) {
		t.Fatalf("edited cmap: %v", err)
	}

	names, err := reopened.Names()
	if err != nil {
		t.Fatal(err)
	}

	found := false

	for _, record := range names.Records {
		if record.NameID == 1 && record.PlatformID == 3 && record.LanguageID == 0x0409 {
			text, textErr := record.Text()
			if textErr != nil || text != "Edited family" {
				t.Fatalf("edited name: %q, %v", text, textErr)
			}

			found = true
		}
	}

	if !found {
		t.Fatal("missing edited name")
	}

	after, _ := reopened.Table("GSUB")
	if !bytes.Equal(before, after) {
		t.Fatal("layout changed during unrelated edits")
	}

	metadata, privateData := reopened.WOFFMetadata()
	major, minor := reopened.WOFFVersion()

	if string(metadata) != "<metadata version=\"1.0\"/>" || !bytes.Equal(privateData, []byte{1, 2, 3}) || major != 3 || minor != 7 {
		t.Fatal("WOFF2 auxiliary data changed")
	}

	originalMetrics, _ := value.Metrics(false)
	if originalMetrics[1].Advance == metrics[1].Advance {
		t.Fatal("clone edited the original")
	}

	clear(after)

	untouched, _ := reopened.Table("GSUB")
	if !bytes.Equal(before, untouched) {
		t.Fatal("table accessor exposed internal storage")
	}
}

func TestCollections(t *testing.T) {
	first := fixture(t, "testdata/source-serif-4/SourceSerif4-Regular.ttf")
	second := fixture(t, "testdata/source-serif-4/SourceSerif4Variable-Roman.otf")

	collection := &fonts.Collection{Fonts: []*fonts.Font{first, second}}
	encoders := []func(*fonts.Collection) ([]byte, error){fonts.EncodeCollection, woff2.EncodeCollection}

	for _, encode := range encoders {
		data, err := encode(collection)
		if err != nil {
			t.Fatal(err)
		}

		_, err = fonts.Decode(data)
		if !errors.Is(err, fonts.ErrCollection) {
			t.Fatalf("collection in single-face API: %v", err)
		}

		reopened, err := fonts.DecodeCollection(data)
		if err != nil {
			t.Fatal(err)
		}

		if len(reopened.Fonts) != 2 {
			t.Fatal("collection face count changed")
		}

		compareFonts(t, first, reopened.Fonts[0])
		compareFonts(t, second, reopened.Fonts[1])
	}
}

func TestFlavorMismatch(t *testing.T) {
	value := fixture(t, "testdata/source-serif-4/SourceSerif4-Regular.otf")

	_, err := ttf.Encode(value)
	if !errors.Is(err, fonts.ErrOutlineConversion) {
		t.Fatal(err)
	}

	value = fixture(t, "testdata/source-serif-4/SourceSerif4-Regular.ttf")

	_, err = otf.Encode(value)
	if !errors.Is(err, fonts.ErrOutlineConversion) {
		t.Fatal(err)
	}
}

func FuzzDecode(f *testing.F) {
	paths := []string{"testdata/source-serif-4/SourceSerif4-Regular.ttf", "testdata/source-serif-4/SourceSerif4-Regular.otf", "testdata/source-serif-4/SourceSerif4-Regular.ttf.woff2", "testdata/source-serif-4/SourceSerif4Variable-Roman.otf.woff2"}

	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			f.Fatal(err)
		}

		f.Add(data)
	}

	f.Add([]byte("wOF2"))
	f.Add([]byte("OTTO"))

	flavors := []fonts.Flavor{fonts.TrueType, fonts.CFF}

	for _, flavor := range flavors {
		value, _, err := fonts.Create(fonts.FontSpec{Flavor: flavor, UnitsPerEm: 1000, Family: "Fuzz", Style: "Regular", Glyphs: []fonts.Outline{{}}, Advances: []uint16{500}})
		if err != nil {
			f.Fatal(err)
		}

		data, err := fonts.Encode(value)
		if err != nil {
			f.Fatal(err)
		}

		f.Add(data)

		data, err = woff2.Encode(value)
		if err != nil {
			f.Fatal(err)
		}

		f.Add(data)
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		value, err := fonts.Decode(data)
		if err != nil {
			return
		}

		_, _ = value.Names()
		_, _ = value.CharacterMap()
		_, _ = value.Metrics(false)
		_, _ = value.Variations()
		_, _ = value.Layout("GSUB")
		_, _ = value.Layout("GPOS")
		_, _ = value.Outline(0, nil)
		_, _ = value.Outline(uint16(value.GlyphCount()-1), nil)
	})
}

func fixture(t *testing.T, path string) *fonts.Font {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	value, err := fonts.Decode(data)
	if err != nil {
		t.Fatal(err)
	}

	return value
}

func compareFonts(t *testing.T, expected, actual *fonts.Font) {
	t.Helper()

	if expected.Flavor() != actual.Flavor() || expected.GlyphCount() != actual.GlyphCount() {
		t.Fatal("font identity changed")
	}

	for _, tag := range expected.Tags() {
		if tag == "DSIG" || tag == "head" || tag == "loca" || tag == "glyf" {
			continue
		}

		before, _ := expected.Table(tag)
		after, exists := actual.Table(tag)

		if !exists || !bytes.Equal(before, after) {
			t.Errorf("table %s changed", tag)
		}
	}

	before, _ := expected.Table("head")
	after, _ := actual.Table("head")

	clear(before[8:12])
	clear(after[8:12])

	before[16] &^= 8
	after[16] &^= 8

	if !bytes.Equal(before, after) {
		t.Error("head fields changed")
	}

	if expected.Flavor() != fonts.TrueType {
		return
	}

	for index := range expected.GlyphCount() {
		first, err := expected.TrueTypeGlyph(uint16(index))
		if err != nil {
			t.Fatal(err)
		}

		second, err := actual.TrueTypeGlyph(uint16(index))
		if err != nil {
			t.Fatal(err)
		}

		if !reflect.DeepEqual(first, second) {
			t.Fatalf("glyph %d changed", index)
		}
	}
}

func checksum(data []byte) uint32 {
	var result uint32

	for len(data) >= 4 {
		result += binary.BigEndian.Uint32(data)
		data = data[4:]
	}

	for index, value := range data {
		result += uint32(value) << (24 - index*8)
	}

	return result
}
