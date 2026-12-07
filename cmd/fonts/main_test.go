package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/coalaura/fonts"
	"github.com/coalaura/fonts/woff2"
)

func TestBuiltCLI(t *testing.T) {
	binary := buildCLI(t, "")

	stdout, stderr := runCLI(t, binary, true, "--version")
	if !strings.Contains(stdout, "dev") || stderr != "" {
		t.Fatalf("dev version: %q, %q", stdout, stderr)
	}

	t.Run("format matrix", func(t *testing.T) {
		families := []string{"SourceSerif4-Regular", "SourceSerif4Variable-Roman"}
		inputs := []string{"ttf", "otf", "ttf.woff2", "otf.woff2"}
		outputs := []string{"ttf", "otf", "woff", "woff2"}

		for _, family := range families {
			for _, inputFormat := range inputs {
				for _, outputFormat := range outputs {
					t.Run(family+"/"+inputFormat+"/"+outputFormat, func(t *testing.T) {
						directory := t.TempDir()
						// An unrelated extension verifies content-based detection.
						input := filepath.Join(directory, "input.data")

						data := readCLIFile(t, filepath.Join("..", "..", "testdata", "source-serif-4", family+"."+inputFormat))
						writeCLIFile(t, input, data)

						runCLI(t, binary, true, "convert", "--to", outputFormat, input)

						output := decodeCLIFile(t, filepath.Join(directory, "input."+outputFormat))
						source := decodeCLIFile(t, input)

						flavor := source.Flavor()

						switch outputFormat {
						case "ttf":
							flavor = fonts.TrueType
						case "otf":
							flavor = fonts.CFF
						}

						if output.Flavor() != flavor || output.IsVariable() != source.IsVariable() || output.GlyphCount() != source.GlyphCount() {
							t.Fatal("outline flavor, variations or glyph IDs changed")
						}

						before, _ := source.Table("cmap")
						after, _ := output.Table("cmap")

						if !bytes.Equal(before, after) {
							t.Fatal("Unicode mappings changed")
						}
					})
				}
			}
		}
	})

	source := readCLIFile(t, filepath.Join("..", "..", "testdata", "source-serif-4", "SourceSerif4-Regular.ttf"))

	t.Run("woff2 quality", func(t *testing.T) {
		directory := t.TempDir()
		input := filepath.Join(directory, "input.ttf")

		writeCLIFile(t, input, source)

		face := decodeCLIFile(t, input)
		qualities := []int{0, 9, 11}

		var levelNine []byte

		for _, quality := range qualities {
			outputDirectory := t.TempDir()
			output := filepath.Join(outputDirectory, "input.woff2")

			runCLI(t, binary, true, "convert", "--to", "woff2", "--woff2-quality", strconv.Itoa(quality), "--out-dir", outputDirectory, input)

			expected, err := woff2.EncodeWithQuality(face, quality)
			if err != nil || !bytes.Equal(readCLIFile(t, output), expected) {
				t.Fatalf("quality %d not applied: %v", quality, err)
			}

			if quality == 9 {
				levelNine = readCLIFile(t, output)
			}
		}

		defaultOutput := filepath.Join(directory, "input.woff2")
		runCLI(t, binary, true, "convert", "--to", "woff2", input)

		if !bytes.Equal(readCLIFile(t, defaultOutput), levelNine) {
			t.Fatal("default quality is not 9")
		}

		invalid := []string{"-1", "12", "invalid"}

		for _, quality := range invalid {
			outputDirectory := t.TempDir()
			output := filepath.Join(outputDirectory, "input.woff2")

			runCLI(t, binary, false, "convert", "--to", "woff2", "--woff2-quality", quality, "--out-dir", outputDirectory, input)

			assertMissing(t, output)
		}

		formats := []string{"ttf", "otf"}

		for _, format := range formats {
			for _, quality := range qualities {
				outputDirectory := t.TempDir()
				output := filepath.Join(outputDirectory, "input."+format)

				_, stderr := runCLI(t, binary, false, "convert", "--to", format, "--woff2-quality", strconv.Itoa(quality), "--out-dir", outputDirectory, input)
				if !strings.Contains(stderr, "woff2-quality requires WOFF2") {
					t.Fatalf("missing format validation: %s", stderr)
				}

				assertMissing(t, output)
			}
		}
	})

	t.Run("restrictive umask", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("umask is a Unix permission mechanism")
		}

		directory := t.TempDir()
		input := filepath.Join(directory, "private.ttf")

		writeCLIFile(t, input, source)

		process := exec.Command("sh", "-c", "umask 077; exec \"$@\"", "sh", binary, "convert", "--to", "woff2", input)

		output, err := process.CombinedOutput()
		if err != nil {
			t.Fatalf("convert under umask 077: %v: %s", err, output)
		}

		info, err := os.Stat(filepath.Join(directory, "private.woff2"))
		if err != nil {
			t.Fatal(err)
		}

		if info.Mode().Perm() != 0600 {
			t.Fatalf("output permissions: %04o, want 0600", info.Mode().Perm())
		}
	})

	t.Run("batch and collisions", func(t *testing.T) {
		directory := t.TempDir()
		input := filepath.Join(directory, "good.ttf")
		bad := filepath.Join(directory, "bad.ttf")

		writeCLIFile(t, input, source)
		writeCLIFile(t, bad, []byte("invalid font"))

		_, stderr := runCLI(t, binary, false, "convert", "--to", "woff2", bad, input)
		if !strings.Contains(stderr, bad) {
			t.Fatal("missing failed input filename")
		}

		output := filepath.Join(directory, "good.woff2")
		original := readCLIFile(t, output)

		runCLI(t, binary, false, "convert", "--to", "woff2", input)

		if !bytes.Equal(original, readCLIFile(t, output)) {
			t.Fatal("existing output overwritten")
		}

		runCLI(t, binary, false, "convert", "--to", "ttf", input)

		if !bytes.Equal(source, readCLIFile(t, input)) {
			t.Fatal("input overwritten")
		}

		other := filepath.Join(directory, "good.other")
		writeCLIFile(t, other, source)

		outDir := filepath.Join(directory, "duplicates")
		runCLI(t, binary, false, "convert", "--to", "otf", "--out-dir", outDir, input, other)

		assertMissing(t, filepath.Join(outDir, "good.otf"))

		// A destination that is another batch input must be refused as well.
		runCLI(t, binary, false, "convert", "--to", "ttf", other, input)

		if !bytes.Equal(source, readCLIFile(t, input)) {
			t.Fatal("another batch input overwritten")
		}

		links := []string{"symbolic", "hard"}

		for _, kind := range links {
			alias := filepath.Join(directory, kind+".ttf")
			aliasOutput := filepath.Join(directory, kind+".otf")

			writeCLIFile(t, alias, source)

			var err error

			if kind == "symbolic" {
				err = os.Symlink(alias, aliasOutput)
			} else {
				err = os.Link(alias, aliasOutput)
			}

			if err != nil {
				t.Fatal(err)
			}

			_, stderr = runCLI(t, binary, false, "convert", "--to", "otf", alias)
			if !strings.Contains(stderr, "output aliases an input") {
				t.Fatalf("%s alias not identified: %s", kind, stderr)
			}

			if !bytes.Equal(source, readCLIFile(t, alias)) {
				t.Fatal("aliased input overwritten")
			}
		}
	})

	t.Run("strict and container losses", func(t *testing.T) {
		directory := t.TempDir()
		input := filepath.Join(directory, "signed.ttf")

		writeCLIFile(t, input, source)

		_, stderr := runCLI(t, binary, false, "convert", "--strict", "--to", "woff2", input)
		if !strings.Contains(stderr, "removed DSIG table") || !strings.Contains(stderr, input+": loss:") {
			t.Fatalf("missing DSIG loss: %s", stderr)
		}

		assertMissing(t, filepath.Join(directory, "signed.woff2"))

		runCLI(t, binary, false, "convert", "--strict", "--to", "otf", input)
		assertMissing(t, filepath.Join(directory, "signed.otf"))

		font := decodeCLIFile(t, input)
		font.SetWOFFMetadata([]byte("<metadata version=\"1.0\"/>"), []byte("private"))

		encoded, err := woff2.Encode(font)
		if err != nil {
			t.Fatal(err)
		}

		web := filepath.Join(directory, "web.woff2")
		writeCLIFile(t, web, encoded)

		_, stderr = runCLI(t, binary, false, "convert", "--strict", "--to", "ttf", web)
		if !strings.Contains(stderr, "discarded WOFF metadata") || !strings.Contains(stderr, "discarded WOFF private data") {
			t.Fatalf("missing container losses: %s", stderr)
		}

		assertMissing(t, filepath.Join(directory, "web.ttf"))

		runCLI(t, binary, true, "convert", "--to", "ttf", web)

		outDir := filepath.Join(directory, "retained")
		runCLI(t, binary, true, "convert", "--strict", "--to", "woff2", "--out-dir", outDir, web)

		restored := decodeCLIFile(t, filepath.Join(outDir, "web.woff2"))

		metadata, private := restored.WOFFMetadata()
		if string(metadata) != "<metadata version=\"1.0\"/>" || string(private) != "private" {
			t.Fatal("WOFF2 container data lost")
		}

		clean := filepath.Join(directory, "web.ttf")
		runCLI(t, binary, true, "convert", "--strict", "--to", "ttf", "--out-dir", outDir, clean)

		_, stderr = runCLI(t, binary, false, "convert", "--strict", "--to", "otf", clean)
		if !strings.Contains(stderr, "loss:") || strings.Contains(stderr, "DSIG") || !strings.Contains(stderr, "strict conversion refused") {
			t.Fatalf("missing outline conversion losses: %s", stderr)
		}

		assertMissing(t, filepath.Join(directory, "web.otf"))
	})

	t.Run("collections and arguments", func(t *testing.T) {
		font, err := fonts.Decode(source)
		if err != nil {
			t.Fatal(err)
		}

		collection := &fonts.Collection{Fonts: []*fonts.Font{font}}
		encoders := []func(*fonts.Collection) ([]byte, error){fonts.EncodeCollection, woff2.EncodeCollection}

		for _, encode := range encoders {
			data, encodeErr := encode(collection)
			if encodeErr != nil {
				t.Fatal(encodeErr)
			}

			input := filepath.Join(t.TempDir(), "collection.data")
			writeCLIFile(t, input, data)

			_, stderr := runCLI(t, binary, false, "convert", "--to", "otf", input)
			if !strings.Contains(stderr, "collections are not supported") {
				t.Fatalf("unclear collection error: %s", stderr)
			}
		}

		runCLI(t, binary, false, "convert", "--to", "ttf")
		runCLI(t, binary, false, "convert", "--to", "invalid", "font.ttf")
		runCLI(t, binary, false, "convert", "font.ttf")
	})

	binary = buildCLI(t, "v1.2.3")

	stdout, stderr = runCLI(t, binary, true, "--version")
	if !strings.Contains(stdout, "v1.2.3") || strings.Contains(stdout, "dev") || stderr != "" {
		t.Fatalf("tagged version: %q, %q", stdout, stderr)
	}
}

func TestAtomicNoReplace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "font.ttf")
	writeCLIFile(t, path, []byte("original"))

	err := writeAtomic(path, []byte("replacement"))
	if err == nil || string(readCLIFile(t, path)) != "original" {
		t.Fatalf("late destination collision: %v", err)
	}

	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 {
		t.Fatalf("temporary output leaked: %v", err)
	}
}

func buildCLI(t *testing.T, tag string) string {
	t.Helper()

	name := "fonts"

	if runtime.GOOS == "windows" {
		name += ".exe"
	}

	path := filepath.Join(t.TempDir(), name)
	arguments := []string{"build", "-o", path}

	if tag != "" {
		arguments = append(arguments, "-ldflags", "-X main.version="+tag)
	}

	arguments = append(arguments, ".")

	output, err := exec.Command("go", arguments...).CombinedOutput()
	if err != nil {
		t.Fatalf("build: %v: %s", err, output)
	}

	return path
}

func runCLI(t *testing.T, binary string, success bool, arguments ...string) (string, string) {
	t.Helper()

	command := exec.Command(binary, arguments...)

	var (
		stdout bytes.Buffer
		stderr bytes.Buffer
	)

	command.Stdout = &stdout
	command.Stderr = &stderr

	err := command.Run()
	if (err == nil) != success {
		t.Fatalf("%v: %v\nstdout: %s\nstderr: %s", arguments, err, &stdout, &stderr)
	}

	return stdout.String(), stderr.String()
}

func readCLIFile(t *testing.T, path string) []byte {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	return data
}

func writeCLIFile(t *testing.T, path string, data []byte) {
	t.Helper()

	err := os.WriteFile(path, data, 0644)
	if err != nil {
		t.Fatal(err)
	}
}

func decodeCLIFile(t *testing.T, path string) *fonts.Font {
	t.Helper()

	font, err := fonts.Decode(readCLIFile(t, path))
	if err != nil {
		t.Fatal(err)
	}

	return font
}

func assertMissing(t *testing.T, path string) {
	t.Helper()

	_, err := os.Lstat(path)
	if !os.IsNotExist(err) {
		t.Fatalf("unexpected output %s: %v", path, err)
	}
}
