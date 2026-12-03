package fonts_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coalaura/fonts"
	"github.com/coalaura/fonts/otf"
	"github.com/coalaura/fonts/ttf"
	"github.com/coalaura/fonts/woff2"
)

func TestIndependentCompositePlacementAndCarets(t *testing.T) {
	python := independentTool(t, "PYTHON", "python3")
	ots := independentTool(t, "OTS_SANITIZE", "ots-sanitize")

	directory := t.TempDir()
	runIndependent(t, python, "testdata/placement_regressions.py", "prepare", directory)

	names := []string{"composites", "caret"}

	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(directory, name+".ttf")
			source := fixture(t, path)

			converted, report, err := source.Convert(fonts.CFF, fonts.ConvertOptions{Strict: true})
			if err != nil {
				t.Fatalf("conversion: %v, report: %+v", err, report)
			}

			if len(report.Losses) != 0 {
				t.Fatalf("unexpected losses: %+v", report)
			}

			encoded, err := otf.Encode(converted)
			if err != nil {
				t.Fatal(err)
			}

			output := filepath.Join(directory, name+".otf")
			writeTestFile(t, output, encoded)

			runIndependent(t, ots, output, filepath.Join(directory, name+"-sanitized.otf"))
			runIndependent(t, python, "testdata/placement_regressions.py", name, path, output)

			if name == "composites" {
				weights := []float64{400, 650, 900}

				for _, weight := range weights {
					coordinates := map[fonts.Tag]float64{"wght": weight}

					for glyph := uint16(2); glyph <= 3; glyph++ {
						original, outlineErr := source.Outline(glyph, coordinates)
						if outlineErr != nil {
							t.Fatal(outlineErr)
						}

						result, resultErr := converted.Outline(glyph, coordinates)
						if resultErr != nil {
							t.Fatal(resultErr)
						}

						expected := 200.0

						if glyph == 2 {
							expected = 100 + (weight-400)/5
						}

						if original.Bounds().MaxX != expected || result.Bounds() != original.Bounds() {
							t.Fatalf("glyph %d at %g: source %+v, target %+v", glyph, weight, original.Bounds(), result.Bounds())
						}
					}
				}
			}
		})
	}

	font := fixture(t, filepath.Join(directory, "caret-curve.ttf"))

	converted, report, err := font.Convert(fonts.CFF, fonts.ConvertOptions{})
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(strings.Join(report.Losses, " "), "directional caret loss") {
		t.Fatalf("missing directional loss: %+v", report)
	}

	encoded, err := otf.Encode(converted)
	if err != nil {
		t.Fatal(err)
	}

	output := filepath.Join(directory, "caret-curve.otf")
	writeTestFile(t, output, encoded)

	runIndependent(t, python, "testdata/placement_regressions.py", "caret-fallback", filepath.Join(directory, "caret-curve.ttf"), output)

	_, report, err = font.Convert(fonts.CFF, fonts.ConvertOptions{Strict: true})
	if !errors.Is(err, fonts.ErrLossyConversion) || !strings.Contains(strings.Join(report.Losses, " "), "directional caret loss") {
		t.Fatalf("strict directional fallback: %v, %+v", err, report)
	}
}

func TestIndependentSynthesizedVerticalPositions(t *testing.T) {
	python := independentTool(t, "PYTHON", "python3")
	ots := independentTool(t, "OTS_SANITIZE", "ots-sanitize")

	directory := t.TempDir()
	runIndependent(t, python, "testdata/placement_regressions.py", "prepare", directory)

	names := []string{"vertical-synthesized", "vertical-explicit"}

	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			input := filepath.Join(directory, name+".ttf")
			source := fixture(t, input)
			explicit := name == "vertical-explicit"
			flavors := []fonts.Flavor{fonts.CFF, fonts.TrueType}

			for _, flavor := range flavors {
				converted, report, err := source.Convert(flavor, fonts.ConvertOptions{Strict: true})
				if err != nil || len(report.Losses) != 0 {
					t.Fatalf("strict conversion: %v, report: %+v", err, report)
				}

				if converted.HasTable("vhea") != explicit || converted.HasTable("vmtx") != explicit {
					t.Fatal("explicit vertical metrics presence changed")
				}

				data, err := fonts.Encode(converted)
				if err != nil {
					t.Fatal(err)
				}

				extension := ".otf"

				if flavor == fonts.TrueType {
					extension = "-restored.ttf"
				}

				output := filepath.Join(directory, name+extension)
				writeTestFile(t, output, data)

				runIndependent(t, ots, output, output+".sanitized")
				runIndependent(t, python, "testdata/placement_regressions.py", name, input, output)

				input = output
				source = converted
			}
		})
	}
}

func TestSetInfoIndependentStyleFlags(t *testing.T) {
	font := fixture(t, "testdata/regressions/static/OpenSans-SemiBold.ttf")

	os2, _ := font.Table("OS/2")
	binary.BigEndian.PutUint16(os2, 4)
	binary.BigEndian.PutUint16(os2[62:], 0x201)

	err := font.SetTable("OS/2", os2)
	if err != nil {
		t.Fatal(err)
	}

	info, err := font.Info()
	if err != nil {
		t.Fatal(err)
	}

	weights := []uint16{info.Weight, 650}

	for _, weight := range weights {
		info.Weight = weight

		err = font.SetInfo(*info)
		if err != nil {
			t.Fatal(err)
		}

		os2, _ = font.Table("OS/2")

		actual, infoErr := font.Info()
		if infoErr != nil {
			t.Fatal(infoErr)
		}

		if binary.BigEndian.Uint16(os2[62:])&0x201 != 0x201 || actual.Style != fonts.Oblique {
			t.Fatalf("independent style flags lost: %x, %+v", os2[62:64], actual)
		}
	}

	styles := []fonts.FontStyle{fonts.Italic, fonts.Upright, fonts.Oblique}
	selections := []uint16{1, 0, 0x200}

	for index, style := range styles {
		info.Style = style

		err = font.SetInfo(*info)
		if err != nil {
			t.Fatal(err)
		}

		os2, _ = font.Table("OS/2")

		actual, infoErr := font.Info()
		if infoErr != nil {
			t.Fatal(infoErr)
		}

		if binary.BigEndian.Uint16(os2[62:])&0x201 != selections[index] || actual.Style != style {
			t.Fatalf("intentional style change: %x, %+v", os2[62:64], actual)
		}
	}
}

func TestIndependentFullSizeCIDFont(t *testing.T) {
	python := independentTool(t, "PYTHON", "python3")
	ots := independentTool(t, "OTS_SANITIZE", "ots-sanitize")
	harfbuzz := independentTool(t, "HB_SHAPE", "hb-shape")

	path := os.Getenv("NOTO_SANS_CJK")
	if path == "" {
		path = "/usr/share/fonts/noto/NotoSansCJK-Regular.ttc"
	}

	_, err := os.Stat(path)
	if err != nil {
		if os.Getenv("FONTS_INTEGRATION") != "" {
			t.Fatal(err)
		}

		t.Skip("Noto Sans CJK fixture unavailable")
	}

	directory := t.TempDir()
	sourcePath := filepath.Join(directory, "source.otf")

	runIndependent(t, python, "testdata/placement_regressions.py", "extract", path, sourcePath)

	source := fixture(t, sourcePath)
	names, err := source.GlyphNames()

	if err != nil || len(names) != 0 || source.GlyphCount() != 65535 {
		t.Fatalf("CID glyphs/names: %d, %d, %v", source.GlyphCount(), len(names), err)
	}

	// CIDs are not glyph names, but an explicit post name remains native data.
	named := source.Clone()

	nativePost := make([]byte, 34+65535*2)
	binary.BigEndian.PutUint32(nativePost, 0x20000)
	binary.BigEndian.PutUint16(nativePost[32:], 65535)
	binary.BigEndian.PutUint16(nativePost[len(nativePost)-2:], 258)
	nativePost = append(nativePost, 6, 'n', 'a', 't', 'i', 'v', 'e')

	err = named.SetTable("post", nativePost)
	if err != nil {
		t.Fatal(err)
	}

	nativeNames, nameErr := named.GlyphNames()
	if nameErr != nil || len(nativeNames) != 65535 || nativeNames[65534] != "native" {
		t.Fatalf("explicit CID post names were lost: %v", nameErr)
	}

	converted, report, err := source.Convert(fonts.TrueType, fonts.ConvertOptions{})
	if err != nil {
		t.Fatalf("conversion: %v, %+v", err, report)
	}

	post, _ := converted.Table("post")
	if len(post) != 32 || binary.BigEndian.Uint32(post) != 0x30000 || converted.GlyphCount() != 65535 {
		t.Fatal("CID conversion did not preserve glyph IDs and name-free post")
	}

	tags := []fonts.Tag{"cmap", "GSUB", "GPOS", "GDEF", "BASE"}

	for _, tag := range tags {
		before, _ := source.Table(tag)
		after, _ := converted.Table(tag)

		if !bytes.Equal(before, after) {
			t.Fatalf("changed %s", tag)
		}
	}

	plain, err := ttf.Encode(converted)
	if err != nil {
		t.Fatal(err)
	}

	compressed, err := woff2.Encode(converted)
	if err != nil {
		t.Fatal(err)
	}

	ttfPath := filepath.Join(directory, "plain.ttf")
	woffPath := filepath.Join(directory, "web.woff2")

	writeTestFile(t, ttfPath, plain)
	writeTestFile(t, woffPath, compressed)

	runIndependent(t, ots, ttfPath, filepath.Join(directory, "sanitized.ttf"))
	runIndependent(t, ots, woffPath, filepath.Join(directory, "sanitized-web.ttf"))

	// Older Google CLI builds cap output at 30 MiB. OTS decodes this larger
	// WOFF2 with an appropriately sized buffer before validating its tables.
	outputs := []string{ttfPath, filepath.Join(directory, "sanitized-web.ttf")}

	restored, restoredReport, err := converted.Convert(fonts.CFF, fonts.ConvertOptions{})
	if err != nil {
		t.Fatalf("CID CFF1 conversion: %v, %+v", err, restoredReport)
	}

	restoredNames, err := restored.GlyphNames()
	if err != nil || len(restoredNames) != 0 || restored.GlyphCount() != 65535 || !restored.HasTable("CFF ") || restoredReport.GlyphNamesRegenerated {
		t.Fatalf("CID CFF1 glyphs/names: %v", err)
	}

	orientations := []bool{false, true}

	verticalOrigins, _ := restored.Table("VORG")
	if len(verticalOrigins) != 8+65535*4 || binary.BigEndian.Uint16(verticalOrigins[6:]) != 65535 {
		t.Fatal("missing per-glyph vertical origins")
	}

	for _, vertical := range orientations {
		originalMetrics, metricsErr := source.Metrics(vertical)
		if metricsErr != nil {
			t.Fatal(metricsErr)
		}

		trueTypeMetrics, metricsErr := converted.Metrics(vertical)
		if metricsErr != nil {
			t.Fatal(metricsErr)
		}

		restoredMetrics, metricsErr := restored.Metrics(vertical)
		if metricsErr != nil {
			t.Fatal(metricsErr)
		}

		for index, metric := range restoredMetrics {
			if metric.Advance != trueTypeMetrics[index].Advance || metric.Advance != originalMetrics[index].Advance {
				t.Fatalf("round trip changed glyph %d advance (vertical=%v)", index, vertical)
			}

			if vertical {
				native, glyphErr := converted.TrueTypeGlyph(uint16(index))
				if glyphErr != nil {
					t.Fatal(glyphErr)
				}

				identifier := binary.BigEndian.Uint16(verticalOrigins[8+index*4:])
				origin := int16(binary.BigEndian.Uint16(verticalOrigins[10+index*4:]))

				if identifier != uint16(index) || origin != native.Bounds.YMax+trueTypeMetrics[index].Bearing {
					t.Fatalf("round trip changed glyph %d vertical origin", index)
				}
			}
		}
	}

	for _, tag := range tags {
		before, _ := source.Table(tag)
		after, _ := restored.Table(tag)

		if !bytes.Equal(before, after) {
			t.Fatalf("round trip changed %s", tag)
		}
	}

	encoders := []fonts.Encoder{otf.Codec{}, woff2.Codec{}}
	extensions := []string{"otf", "woff2"}

	for index, encoder := range encoders {
		encoded, encodeErr := encoder.Encode(restored)
		if encodeErr != nil {
			t.Fatal(encodeErr)
		}

		output := filepath.Join(directory, "restored."+extensions[index])
		sanitized := filepath.Join(directory, "sanitized-restored-"+extensions[index]+".otf")

		writeTestFile(t, output, encoded)
		runIndependent(t, ots, output, sanitized)

		outputs = append(outputs, sanitized)

		if index == 0 {
			outputs = append(outputs, output)
		}
	}

	texts := []string{"\u65e5\u672c\u8a9e\u3001\u6f22\u5b57\u3002", "\u304c\u3063\u3053\u3046\u300c\u30ab\u30bf\u30ab\u30ca\u300d", "AV fi 123\uff08\uff09"}
	directions := []string{"ltr", "ttb"}

	for _, direction := range directions {
		for _, text := range texts {
			arguments := []string{sourcePath, text, "--direction=" + direction, "--language=ja", "--no-glyph-names", "--output-format=json"}

			expected, shapeErr := exec.Command(harfbuzz, arguments...).CombinedOutput()
			if shapeErr != nil {
				t.Fatalf("source shaping: %v: %s", shapeErr, expected)
			}

			for _, output := range outputs {
				arguments[0] = output

				actual, outputErr := exec.Command(harfbuzz, arguments...).CombinedOutput()
				if outputErr != nil || !bytes.Equal(expected, actual) {
					t.Fatalf("%s shaping %s: %v\nexpected %s\nactual %s", direction, output, outputErr, expected, actual)
				}
			}
		}
	}
}
