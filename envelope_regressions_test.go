package fonts_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestIndependentVariableEnvelopes(t *testing.T) {
	directory := t.TempDir()

	python := independentTool(t, "PYTHON", "python3")
	runIndependent(t, python, "-B", "testdata/envelope_regressions.py", "prepare", directory)

	binary := filepath.Join(directory, "fonts")
	runIndependent(t, "go", "build", "-o", binary, "./cmd/fonts")

	names := []string{"crossing-vertical", "crossing-advance", "crossing-origin", "crossing-bearing", "crossing-duplicate", "start-peak", "peak-end", "two-axis", "overlap", "overlap-override", "isolated"}
	modes := []string{"ordinary", "strict"}

	for _, name := range names {
		for _, mode := range modes {
			t.Run(name+"/"+mode, func(t *testing.T) {
				input := filepath.Join(directory, name+".ttf")
				output := filepath.Join(t.TempDir(), name+".otf")
				arguments := []string{"convert", "--to", "otf", "--out-dir", filepath.Dir(output)}

				if mode == "strict" {
					arguments = append(arguments, "--strict")
				}

				arguments = append(arguments, input)
				runIndependent(t, binary, arguments...)

				command := exec.Command(python, "-B", "testdata/envelope_regressions.py", name, input, output)
				measurements, err := command.CombinedOutput()
				t.Logf("independent measurements:\n%s", measurements)

				if err != nil {
					t.Fatalf("independent envelopes: %v", err)
				}
			})
		}
	}

	t.Run("unrepresentable", func(t *testing.T) {
		input := filepath.Join(directory, "fractional-break.ttf")
		output := filepath.Join(t.TempDir(), "fractional-break.otf")

		command := exec.Command(binary, "convert", "--strict", "--to", "otf", "--out-dir", filepath.Dir(output), input)
		message, err := command.CombinedOutput()

		if err == nil || !strings.Contains(string(message), "not F2DOT14") {
			t.Fatalf("unrepresentable envelope: %v\n%s", err, message)
		}

		_, err = os.Stat(output)
		if !os.IsNotExist(err) {
			t.Fatalf("failed strict conversion published output: %v", err)
		}
	})
}
