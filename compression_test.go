package fonts_test

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/coalaura/fonts"
	"github.com/coalaura/fonts/otf"
	"github.com/coalaura/fonts/woff2"
)

type compressionFixture struct {
	base          string
	baselineBytes int
	hosted        bool
}

func TestSourceSerifCFFCompression(t *testing.T) {
	data, err := os.ReadFile("testdata/source-serif-4/SourceSerif4-Regular.ttf")
	if err != nil {
		t.Fatal(err)
	}

	face, err := fonts.Decode(data)
	if err != nil {
		t.Fatal(err)
	}

	converted, _, err := face.Convert(fonts.CFF, fonts.ConvertOptions{})
	if err != nil {
		t.Fatal(err)
	}

	encoded, err := otf.Encode(converted)
	if err != nil {
		t.Fatal(err)
	}

	version010Bytes := 869300
	if len(encoded)*100 > version010Bytes*60 {
		t.Fatalf("OTF size %d must be at least 40%% below v0.1.0 (%d)", len(encoded), version010Bytes)
	}
}

func TestSameFlavorCFFDataPreserved(t *testing.T) {
	names := []string{"SourceSerif4-Regular.otf", "SourceSerif4Variable-Roman.otf"}

	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile("testdata/source-serif-4/" + name)
			if err != nil {
				t.Fatal(err)
			}

			face, err := fonts.Decode(data)
			if err != nil {
				t.Fatal(err)
			}

			converted, _, err := face.Convert(fonts.CFF, fonts.ConvertOptions{})
			if err != nil {
				t.Fatal(err)
			}

			encoded, err := otf.Encode(converted)
			if err != nil {
				t.Fatal(err)
			}

			decoded, err := fonts.Decode(encoded)
			if err != nil {
				t.Fatal(err)
			}

			tag := fonts.Tag("CFF ")

			if face.IsVariable() {
				tag = "CFF2"
			}

			before, _ := face.Table(tag)
			after, _ := decoded.Table(tag)

			if len(before) == 0 || !bytes.Equal(before, after) {
				t.Fatalf("same-flavor encoding changed %s data", tag)
			}
		})
	}
}

func TestCompressionIndependentReaders(t *testing.T) {
	python := independentTool(t, "PYTHON", "python3")
	harfbuzz := independentTool(t, "HB_SHAPE", "hb-shape")
	google := independentTool(t, "WOFF2_DECOMPRESS", "woff2_decompress")

	fixtures := []compressionFixture{{base: "testdata/source-serif-4/SourceSerif4-Regular", baselineBytes: 869300}}
	directory := os.Getenv("COMIC_CODE_DIR")

	if directory != "" {
		fixtures = append(fixtures,
			compressionFixture{base: filepath.Join(directory, "comiccode-regular"), baselineBytes: 12771100, hosted: true},
			compressionFixture{base: filepath.Join(directory, "comiccode-italic"), baselineBytes: 13607624, hosted: true},
		)
	}

	conversions := []string{"otf-to-ttf", "ttf-to-otf", "otf-to-woff2-11"}

	for _, fixture := range fixtures {
		for _, conversion := range conversions {
			t.Run(filepath.Base(fixture.base)+"/"+conversion, func(t *testing.T) {
				extension := ".otf"
				flavor := fonts.TrueType
				suffix := ".ttf"

				switch conversion {
				case "ttf-to-otf":
					extension = ".ttf"
					flavor = fonts.CFF
					suffix = ".otf"
				case "otf-to-woff2-11":
					flavor = fonts.CFF
					suffix = ".woff2"
				}

				sourcePath := fixture.base + extension

				data, err := os.ReadFile(sourcePath)
				if err != nil {
					t.Fatal(err)
				}

				face, err := fonts.Decode(data)
				if err != nil {
					t.Fatal(err)
				}

				converted, report, err := face.Convert(flavor, fonts.ConvertOptions{})
				if err != nil {
					t.Fatal(err)
				}

				var encoded []byte

				if suffix == ".woff2" {
					encoded, err = woff2.EncodeWithQuality(converted, 11)
				} else {
					encoded, err = fonts.Encode(converted)
				}

				if err != nil {
					t.Fatal(err)
				}

				if conversion == "ttf-to-otf" && len(encoded)*100 > fixture.baselineBytes*60 {
					t.Errorf("OTF size %d must be at least 40%% below v0.1.0 (%d)", len(encoded), fixture.baselineBytes)
				}

				if fixture.hosted && conversion != "ttf-to-otf" {
					hosted, statErr := os.Stat(fixture.base + suffix)
					if statErr != nil {
						t.Fatal(statErr)
					}

					limit := hosted.Size()

					if suffix == ".woff2" {
						limit = limit * 101 / 100
					}

					if int64(len(encoded)) > limit {
						t.Errorf("output size %d exceeds hosted-font target %d", len(encoded), limit)
					}
				}

				output := filepath.Join(t.TempDir(), "converted"+suffix)

				err = os.WriteFile(output, encoded, 0o600)
				if err != nil {
					t.Fatal(err)
				}

				if suffix == ".woff2" {
					message, commandErr := exec.Command(google, output).CombinedOutput()
					if commandErr != nil {
						t.Fatalf("Google WOFF2: %v\n%s", commandErr, message)
					}

					output = output[:len(output)-len(suffix)] + ".ttf"
				}

				budget := report.OutlineApproximation + report.CoordinateQuantization + 0.001

				message, err := exec.Command(python, "testdata/check_compression.py", sourcePath, output, fmt.Sprint(budget), harfbuzz).CombinedOutput()
				if err != nil {
					t.Fatalf("FontTools/HarfBuzz: %v\n%s", err, message)
				}
			})
		}
	}
}
