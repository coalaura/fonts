package fonts_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/coalaura/fonts"
	"github.com/coalaura/fonts/woff2"
)

type shapingCase struct {
	Text      string             `json:"text"`
	Direction string             `json:"direction"`
	Script    string             `json:"script"`
	Language  string             `json:"language"`
	Features  map[string]int     `json:"features"`
	Axes      map[string]float64 `json:"axes"`
}

type shapedGlyph struct {
	Glyph    int `json:"g"`
	Cluster  int `json:"cl"`
	XAdvance int `json:"ax"`
	YAdvance int `json:"ay"`
	XOffset  int `json:"dx"`
	YOffset  int `json:"dy"`
}

func TestIndependentReaders(t *testing.T) {
	google := independentTool(t, "WOFF2_DECOMPRESS", "woff2_decompress")
	harfbuzz := independentTool(t, "HB_SHAPE", "hb-shape")
	python := independentTool(t, "PYTHON", "python3")

	expectationData, err := os.ReadFile("testdata/expectations.json")
	if err != nil {
		t.Fatal(err)
	}

	var expectations outlineExpectations

	err = json.Unmarshal(expectationData, &expectations)
	if err != nil {
		t.Fatal(err)
	}

	paths, err := filepath.Glob("testdata/*/*")
	if err != nil {
		t.Fatal(err)
	}

	for _, path := range paths {
		extension := filepath.Ext(path)
		if extension != ".ttf" && extension != ".otf" && extension != ".woff2" {
			continue
		}

		t.Run(filepath.Base(path), func(t *testing.T) {
			data, readErr := os.ReadFile(path)
			if readErr != nil {
				t.Fatal(readErr)
			}

			source, decodeErr := fonts.Decode(data)
			if decodeErr != nil {
				t.Fatal(decodeErr)
			}

			flavors := []fonts.Flavor{fonts.TrueType, fonts.CFF}

			for _, flavor := range flavors {
				converted, report, convertErr := source.Convert(flavor, fonts.ConvertOptions{Tolerance: 0.1})
				if convertErr != nil {
					t.Fatal(convertErr)
				}

				output, encodeErr := woff2.Encode(converted)
				if encodeErr != nil {
					t.Fatal(encodeErr)
				}

				directory := t.TempDir()
				filename := filepath.Join(directory, "font.woff2")

				writeErr := os.WriteFile(filename, output, 0o600)
				if writeErr != nil {
					t.Fatal(writeErr)
				}

				command := exec.Command(google, filename)

				message, commandErr := command.CombinedOutput()
				if commandErr != nil {
					t.Errorf("flavor %x Google WOFF2: %v\n%s", flavor, commandErr, message)

					continue
				}

				t.Run(fmt.Sprintf("OTS-%x", flavor), func(t *testing.T) {
					ots := independentTool(t, "OTS_SANITIZE", "ots-sanitize")
					command := exec.Command(ots, filename, filepath.Join(directory, "sanitized.ttf"))

					message, commandErr := command.CombinedOutput()
					if commandErr != nil {
						t.Errorf("flavor %x OTS: %v\n%s", flavor, commandErr, message)
					}
				})

				decoded := filepath.Join(directory, "font.ttf")
				key := "fonts/" + strings.TrimPrefix(filepath.ToSlash(path), "testdata/")

				for name, golden := range expectations.Expected[key].Shape {
					checkShaping(t, harfbuzz, decoded, name, expectations.Cases[name], golden)
				}

				native, nativeErr := fonts.Encode(source)
				if nativeErr != nil {
					t.Fatal(nativeErr)
				}

				nativePath := filepath.Join(directory, "source.ttf")

				writeErr = os.WriteFile(nativePath, native, 0o600)
				if writeErr != nil {
					t.Fatal(writeErr)
				}

				budget := report.OutlineApproximation + report.CoordinateQuantization + 0.001
				command = exec.Command(python, "testdata/check_conversion.py", nativePath, decoded, key, fmt.Sprint(budget))

				message, commandErr = command.CombinedOutput()
				if commandErr != nil {
					t.Errorf("independent geometry/metrics: %v\n%s", commandErr, message)
				}
			}
		})
	}
}

func checkShaping(t *testing.T, executable, path, name string, sample shapingCase, golden [][]json.RawMessage) {
	t.Helper()

	features := make([]string, 0, len(sample.Features))

	for tag, value := range sample.Features {
		features = append(features, fmt.Sprintf("%s=%d", tag, value))
	}

	slices.Sort(features)

	axes := make([]string, 0, len(sample.Axes))

	for tag, value := range sample.Axes {
		axes = append(axes, fmt.Sprintf("%s=%g", tag, value))
	}

	slices.Sort(axes)

	arguments := []string{path, sample.Text, "--output-format=json", "--no-glyph-names", "--utf8-clusters", "--direction=" + sample.Direction, "--script=" + sample.Script, "--language=" + sample.Language, "--features=" + strings.Join(features, ","), "--variations=" + strings.Join(axes, ",")}

	output, err := exec.Command(executable, arguments...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v: %s", name, err, output)
	}

	var actual []shapedGlyph

	err = json.Unmarshal(output, &actual)
	if err != nil {
		t.Fatal(err)
	}

	if len(actual) != len(golden) {
		t.Fatalf("%s: glyph count %d != %d", name, len(actual), len(golden))
	}

	for index, glyph := range actual {
		values := []int{glyph.Glyph, glyph.Cluster, glyph.XAdvance, glyph.YAdvance, glyph.XOffset, glyph.YOffset}
		columns := []int{0, 2, 3, 4, 5, 6}

		for field, column := range columns {
			var expected int

			err = json.Unmarshal(golden[index][column], &expected)
			if err != nil {
				t.Fatal(err)
			}

			if values[field] != expected {
				t.Errorf("%s glyph %d column %d: %d != golden %d", name, index, column, values[field], expected)
			}
		}
	}
}

func independentTool(t *testing.T, environment, name string) string {
	t.Helper()

	path := os.Getenv(environment)
	if path == "" {
		var err error

		path, err = exec.LookPath(name)
		if err != nil {
			if os.Getenv("FONTS_INTEGRATION") != "" {
				t.Fatalf("required independent reader %s: %v", name, err)
			}

			t.Skipf("independent reader %s not installed", name)
		}
	}

	if environment == "PYTHON" {
		command := exec.Command(path, "-c", "import fontTools; assert fontTools.__version__ == '4.69.1', fontTools.__version__")

		output, err := command.CombinedOutput()
		if err != nil {
			if os.Getenv("FONTS_INTEGRATION") != "" {
				t.Fatalf("required FontTools 4.69.1: %v\n%s", err, output)
			}

			t.Skipf("independent reader requires FontTools 4.69.1: %v\n%s", err, output)
		}
	}

	return path
}
