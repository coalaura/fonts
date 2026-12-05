package fonts_test

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coalaura/fonts"
)

type metricRegression struct {
	name   string
	metric string
	glyphs []int
	reason string
}

func TestIndependentVariableMetrics(t *testing.T) {
	cases := []metricRegression{
		{name: "hvar-conflict", metric: "HVAR advance width", glyphs: []int{2, 3}},
		{name: "vvar-conflict", metric: "VVAR advance height", glyphs: []int{2, 3}},
		{name: "hvar-matching"},
		{name: "vvar-matching"},
		{name: "hvar-equivalent"},
		{name: "vvar-equivalent"},
		{name: "top-switch"},
		{name: "top-between-peaks", metric: "VVAR top side bearing", glyphs: []int{1}},
	}

	checkMetricRegressions(t, cases)
}

func TestIndependentFourAxisVerticalMetrics(t *testing.T) {
	cases := []metricRegression{{name: "top-four-axis"}}
	checkMetricRegressions(t, cases)
}

func TestIndependentFreeTypeVerticalBearing(t *testing.T) {
	cases := []metricRegression{{name: "top-bearing-dip"}}
	checkMetricRegressions(t, cases)
}

func TestIndependentVerticalVerificationBudget(t *testing.T) {
	cases := []metricRegression{{name: "top-budget", metric: "VVAR top side bearing", glyphs: []int{1}, reason: "verification budget exhausted"}}
	checkMetricRegressions(t, cases)
}

func checkMetricRegressions(t *testing.T, cases []metricRegression) {
	t.Helper()

	directory := t.TempDir()

	python := independentTool(t, "PYTHON", "python3")
	independentTool(t, "HB_SHAPE", "hb-shape")

	runIndependent(t, python, "-B", "testdata/metric_regressions.py", "prepare", directory)

	binary := filepath.Join(directory, "fonts")
	runIndependent(t, "go", "build", "-o", binary, "./cmd/fonts")

	modes := []bool{false, true}

	for _, regression := range cases {
		for _, strict := range modes {
			t.Run(fmt.Sprintf("%s/strict=%t", regression.name, strict), func(t *testing.T) {
				input := filepath.Join(directory, regression.name+".ttf")
				source := fixture(t, input)

				conflict := len(regression.glyphs) != 0
				reason := regression.reason

				if reason == "" {
					reason = "conflicting"
				}

				converted, report, err := source.Convert(fonts.CFF, fonts.ConvertOptions{Strict: strict})

				if strict && conflict {
					if !errors.Is(err, fonts.ErrLossyConversion) || converted != nil {
						t.Fatalf("strict conversion: font=%v report=%+v err=%v", converted, report, err)
					}
				} else if err != nil || converted == nil {
					t.Fatalf("conversion: font=%v report=%+v err=%v", converted, report, err)
				}

				expectedGlyphs := regression.glyphs

				if strict && conflict {
					expectedGlyphs = expectedGlyphs[:1]
				}

				if report == nil || len(report.Losses) != len(expectedGlyphs) {
					t.Fatalf("expected losses for glyphs %v, got %+v", regression.glyphs, report)
				}

				for index, glyph := range expectedGlyphs {
					if !strings.Contains(report.Losses[index], fmt.Sprintf("glyph %d:", glyph)) || !strings.Contains(report.Losses[index], regression.metric) || !strings.Contains(report.Losses[index], reason) {
						t.Fatalf("missing glyph/metric identification: %q", report.Losses[index])
					}

					if regression.reason != "" && (!strings.Contains(report.Losses[index], "could not verify") || strings.Contains(report.Losses[index], "conflicting")) {
						t.Fatalf("unverified metric reported as a conflict: %q", report.Losses[index])
					}
				}

				if converted != nil {
					data, encodeErr := fonts.Encode(converted)
					if encodeErr != nil {
						t.Fatal(encodeErr)
					}

					libraryOutput := filepath.Join(t.TempDir(), "library.otf")
					writeTestFile(t, libraryOutput, data)

					if regression.name == "top-bearing-dip" {
						checkDippingVerticalMetrics(t, source, fixture(t, libraryOutput))
					}

					runIndependent(t, python, "-B", "testdata/metric_regressions.py", regression.name, input, libraryOutput)
				}

				output := filepath.Join(t.TempDir(), regression.name+".otf")
				arguments := []string{"convert", "--to", "otf", "--out-dir", filepath.Dir(output)}

				if strict {
					arguments = append(arguments, "--strict")
				}

				arguments = append(arguments, input)

				command := exec.Command(binary, arguments...)
				message, err := command.CombinedOutput()

				t.Logf("CLI:\n%s", message)

				if conflict {
					if !strings.Contains(string(message), regression.metric) || !strings.Contains(string(message), reason) {
						t.Fatalf("CLI missing metric diagnostic: %v\n%s", err, message)
					}

					if regression.reason != "" && (!strings.Contains(string(message), "glyph 1:") || !strings.Contains(string(message), "could not verify") || strings.Contains(string(message), "conflicting")) {
						t.Fatalf("CLI missing unverified glyph diagnostic: %v\n%s", err, message)
					}
				} else if strings.Contains(string(message), "loss:") {
					t.Fatalf("unexpected CLI loss:\n%s", message)
				}

				if strict && conflict {
					if err == nil {
						t.Fatal("strict CLI accepted a conflicting metric")
					}

					_, statErr := os.Stat(output)
					if !os.IsNotExist(statErr) {
						t.Fatalf("strict CLI published output: %v", statErr)
					}

					return
				}

				if err != nil || (conflict && !strings.Contains(string(message), "loss:")) {
					t.Fatalf("CLI conversion: %v\n%s", err, message)
				}

				runIndependent(t, python, "-B", "testdata/metric_regressions.py", regression.name, input, output)

				if regression.name == "top-bearing-dip" {
					checkDippingVerticalMetrics(t, source, fixture(t, output))
				}
			})
		}
	}
}

func checkDippingVerticalMetrics(t *testing.T, source, reopened *fonts.Font) {
	t.Helper()

	if !reopened.HasTable("CFF2") {
		t.Fatal("converted variable font has no CFF2 table")
	}

	weights := []float64{400, 650, 900}
	readers := []*fonts.Font{source, reopened}

	for _, weight := range weights {
		bearing := int16(500)
		height := 300.0

		if weight == 650 {
			bearing = 600
			height = 200
		}

		coordinates := map[fonts.Tag]float64{"wght": weight}

		for index, reader := range readers {
			metrics, err := reader.MetricsAt(true, coordinates)
			if err != nil {
				t.Fatal(err)
			}

			if metrics[1].Bearing != bearing || metrics[1].Advance != 1000 {
				t.Fatalf("reader %d at weight %g: metrics %+v, want bearing %d and advance 1000", index, weight, metrics[1], bearing)
			}

			outline, err := reader.Outline(1, coordinates)
			if err != nil {
				t.Fatal(err)
			}

			if outline.Bounds().MaxY != height {
				t.Fatalf("reader %d at weight %g: upper edge %g, want %g", index, weight, outline.Bounds().MaxY, height)
			}
		}
	}
}
