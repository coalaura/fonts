package fonts_test

import (
	"bytes"
	"errors"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/coalaura/fonts"
	"github.com/coalaura/fonts/otf"
)

func TestNullLookupList(t *testing.T) {
	tags := []fonts.Tag{"GSUB", "GPOS"}

	for _, tag := range tags {
		font := fonts.New(fonts.TrueType)
		data := []byte{0, 1, 0, 0, 0, 10, 0, 12, 0, 0, 0, 0, 0, 0}

		err := font.SetTable(tag, data)
		if err != nil {
			t.Fatal(err)
		}

		layout, err := font.Layout(tag)
		if err != nil || len(layout.Lookups) != 0 {
			t.Fatalf("%s null list: %+v, %v", tag, layout, err)
		}

		data = append(data[:12], 0, 1, 'l', 'i', 'g', 'a', 0, 8, 0, 0, 0, 1, 0, 0)

		err = font.SetTable(tag, data)
		if err != nil {
			t.Fatal(err)
		}

		_, err = font.Layout(tag)
		if !errors.Is(err, fonts.ErrInvalid) {
			t.Fatalf("%s accepted nonexistent lookup: %v", tag, err)
		}
	}
}

func TestIndependentNullLookupFonts(t *testing.T) {
	harfbuzz := independentTool(t, "HB_SHAPE", "hb-shape")
	ots := independentTool(t, "OTS_SANITIZE", "ots-sanitize")

	fixtures := []string{"NotoSansMongolian-Regular.ttf", "NotoSansTagalog-Regular.ttf"}
	texts := []string{"\u182e\u1823\u1829\u182d\u1823\u182f", "\u1700\u1703\u1712\u1708\u1714"}

	for index, name := range fixtures {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join("testdata", "regressions", "static", name)
			source := fixture(t, path)

			tags := []fonts.Tag{"GSUB", "GPOS"}

			for _, tag := range tags {
				_, err := source.Layout(tag)
				if err != nil {
					t.Fatalf("%s: %v", tag, err)
				}
			}

			converted, report, err := source.Convert(fonts.CFF, fonts.ConvertOptions{})
			if err != nil {
				t.Fatalf("convert: %v, %+v", err, report)
			}

			encoded, err := otf.Encode(converted)
			if err != nil {
				t.Fatal(err)
			}

			output := filepath.Join(t.TempDir(), "converted.otf")
			writeTestFile(t, output, encoded)

			runIndependent(t, ots, output, filepath.Join(t.TempDir(), "sanitized.otf"))

			arguments := []string{path, texts[index], "--no-glyph-names", "--output-format=json"}

			expected, err := exec.Command(harfbuzz, arguments...).CombinedOutput()
			if err != nil {
				t.Fatalf("source shaping: %v: %s", err, expected)
			}

			arguments[0] = output

			actual, err := exec.Command(harfbuzz, arguments...).CombinedOutput()
			if err != nil || !bytes.Equal(expected, actual) {
				t.Fatalf("shaping: %v\nexpected %s\nactual %s", err, expected, actual)
			}
		})
	}
}
