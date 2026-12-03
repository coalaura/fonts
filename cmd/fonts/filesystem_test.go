package main

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coalaura/fonts"
)

func TestFilesystemPublication(t *testing.T) {
	volume := os.Getenv("FONTS_TEST_VOLUME")
	if volume == "" {
		volume = t.TempDir()
	}

	directory, err := os.MkdirTemp(volume, "fonts-filesystem-*")
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		os.RemoveAll(directory)
	})

	probe := filepath.Join(directory, "CaseProbe")
	writeCLIFile(t, probe, nil)

	_, err = os.Stat(filepath.Join(directory, "caseprobe"))
	insensitive := err == nil

	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}

	err = os.Remove(probe)
	if err != nil {
		t.Fatal(err)
	}

	expected := os.Getenv("FONTS_TEST_CASE")
	if expected != "" && expected != "sensitive" && expected != "insensitive" {
		t.Fatal("FONTS_TEST_CASE must be sensitive or insensitive")
	}

	if expected != "" && insensitive != (expected == "insensitive") {
		t.Fatalf("unexpected filesystem case sensitivity: insensitive=%v", insensitive)
	}

	t.Logf("volume %s: case-insensitive=%v", volume, insensitive)

	binary := filepath.Join(t.TempDir(), "fonts.exe")
	buildCLI(t, binary, "")

	source := readCLIFile(t, filepath.Join("..", "..", "testdata", "source-serif-4", "SourceSerif4-Regular.ttf"))

	inputs := t.TempDir()
	upper := filepath.Join(inputs, "Foo.ttf")
	lower := filepath.Join(inputs, "foo.otf")

	writeCLIFile(t, upper, source)
	writeCLIFile(t, lower, readCLIFile(t, filepath.Join("..", "..", "testdata", "source-serif-4", "SourceSerif4-Regular.otf")))

	t.Run("invalid output name", func(t *testing.T) {
		unsigned, err := fonts.Encode(decodeCLIFile(t, upper))
		if err != nil {
			t.Fatal(err)
		}

		longInput := filepath.Join(inputs, strings.Repeat("x", 250)+".ttf")
		goodInput := filepath.Join(inputs, "good.ttf")

		writeCLIFile(t, longInput, unsigned)
		writeCLIFile(t, goodInput, unsigned)

		orders := []string{"invalid first", "invalid last"}

		for _, order := range orders {
			t.Run(order, func(t *testing.T) {
				output := filepath.Join(directory, order)

				first := longInput
				second := goodInput

				if order == "invalid last" {
					first = goodInput
					second = longInput
				}

				_, stderr := runCLI(t, binary, false, "convert", "--to", "woff2", "--out-dir", output, first, second)
				if !strings.Contains(stderr, longInput) || strings.Contains(stderr, goodInput) || !strings.Contains(stderr, "1 input(s) failed") {
					t.Fatalf("only the invalid output name must fail: %s", stderr)
				}

				decodeCLIFile(t, filepath.Join(output, "good.woff2"))
				assertDirectoryEntries(t, output, "good.woff2")
			})
		}

		t.Run("case collisions after invalid name", func(t *testing.T) {
			output := filepath.Join(directory, "invalid-case")
			_, stderr := runCLI(t, binary, false, "convert", "--to", "woff2", "--out-dir", output, longInput, upper, lower)

			if insensitive {
				if strings.Count(stderr, "duplicate batch destination") != 2 || !strings.Contains(stderr, "3 input(s) failed") {
					t.Fatalf("case collisions must still be detected: %s", stderr)
				}

				assertDirectoryEntries(t, output)
			} else {
				if !strings.Contains(stderr, "1 input(s) failed") {
					t.Fatalf("only the invalid output name must fail: %s", stderr)
				}

				decodeCLIFile(t, filepath.Join(output, "Foo.woff2"))
				decodeCLIFile(t, filepath.Join(output, "foo.woff2"))

				assertDirectoryEntries(t, output, "Foo.woff2", "foo.woff2")
			}
		})
	})

	t.Run("unavailable output directory", func(t *testing.T) {
		output := filepath.Join(directory, "blocked-directory")
		writeCLIFile(t, output, source)

		_, stderr := runCLI(t, binary, false, "convert", "--to", "woff2", "--out-dir", output, upper, lower)
		if !strings.Contains(stderr, upper) || !strings.Contains(stderr, lower) || !strings.Contains(stderr, "2 input(s) failed") {
			t.Fatalf("both inputs must fail for an unavailable directory: %s", stderr)
		}

		if !bytes.Equal(source, readCLIFile(t, output)) {
			t.Fatal("blocking file changed")
		}
	})

	t.Run("case collisions", func(t *testing.T) {
		output := filepath.Join(directory, "case")
		_, stderr := runCLI(t, binary, !insensitive, "convert", "--to", "woff2", "--out-dir", output, upper, lower)

		if insensitive {
			if strings.Count(stderr, "duplicate batch destination") != 2 {
				t.Fatalf("both inputs must fail preflight: %s", stderr)
			}

			assertDirectoryEntries(t, output)
		} else {
			decodeCLIFile(t, filepath.Join(output, "Foo.woff2"))
			decodeCLIFile(t, filepath.Join(output, "foo.woff2"))

			assertDirectoryEntries(t, output, "Foo.woff2", "foo.woff2")
		}
	})

	t.Run("single output and overwrite", func(t *testing.T) {
		output := filepath.Join(directory, "single")
		runCLI(t, binary, true, "convert", "--to", "woff2", "--out-dir", output, upper)

		path := filepath.Join(output, "Foo.woff2")

		original := readCLIFile(t, path)
		decodeCLIFile(t, path)

		runCLI(t, binary, false, "convert", "--to", "woff2", "--out-dir", output, upper)

		if !bytes.Equal(original, readCLIFile(t, path)) {
			t.Fatal("existing output changed")
		}

		assertDirectoryEntries(t, output, "Foo.woff2")
	})

	t.Run("destination created after preflight", func(t *testing.T) {
		output := filepath.Join(directory, "late")

		jobs := planConversions([]string{upper}, output, "woff2")
		if jobs[0].err != nil {
			t.Fatal(jobs[0].err)
		}

		process := publicationProcess(jobs[0].output, "other process", "create")

		result, processErr := process.CombinedOutput()
		if processErr != nil {
			t.Fatalf("late creator: %v: %s", processErr, result)
		}

		err := convertFile(jobs[0], "woff2", false, io.Discard)
		if !os.IsExist(err) || string(readCLIFile(t, jobs[0].output)) != "other process" {
			t.Fatalf("late destination overwritten: %v", err)
		}

		assertDirectoryEntries(t, output, "Foo.woff2")
	})

	t.Run("failed conversion cleanup", func(t *testing.T) {
		bad := filepath.Join(inputs, "bad.ttf")
		writeCLIFile(t, bad, []byte("not a font"))

		output := filepath.Join(directory, "failure")
		runCLI(t, binary, false, "convert", "--to", "woff2", "--out-dir", output, bad)

		assertDirectoryEntries(t, output)

		blocked := filepath.Join(output, "blocked.woff2")

		err := os.Mkdir(blocked, 0700)
		if err != nil {
			t.Fatal(err)
		}

		err = writeAtomic(blocked, source)
		if err == nil {
			t.Fatal("published over a directory")
		}

		assertDirectoryEntries(t, output, "blocked.woff2")
	})

	t.Run("concurrent publishers", func(t *testing.T) {
		output := filepath.Join(directory, "race")

		err := os.Mkdir(output, 0700)
		if err != nil {
			t.Fatal(err)
		}

		path := filepath.Join(output, "font.woff2")
		first := publicationProcess(path, "first", "publish")
		second := publicationProcess(path, "second", "publish")

		err = first.Start()
		if err != nil {
			t.Fatal(err)
		}

		err = second.Start()
		if err != nil {
			first.Wait()
			t.Fatal(err)
		}

		firstErr := first.Wait()
		secondErr := second.Wait()

		if (firstErr == nil) == (secondErr == nil) {
			t.Fatalf("expected one successful publisher: %v, %v", firstErr, secondErr)
		}

		winner := "first"

		if secondErr == nil {
			winner = "second"
		}

		if string(readCLIFile(t, path)) != winner {
			t.Fatal("winner's output changed")
		}

		assertDirectoryEntries(t, output, "font.woff2")
	})
}

func TestPublicationProcess(t *testing.T) {
	path := os.Getenv("FONTS_PUBLICATION_PATH")
	if path == "" {
		return
	}

	data := []byte(os.Getenv("FONTS_PUBLICATION_DATA"))

	var err error

	if os.Getenv("FONTS_PUBLICATION_MODE") == "create" {
		err = os.WriteFile(path, data, 0600)
	} else {
		err = writeAtomic(path, data)
	}

	if err != nil {
		t.Fatal(err)
	}
}

func publicationProcess(path, data, mode string) *exec.Cmd {
	process := exec.Command(os.Args[0], "-test.run=^TestPublicationProcess$")
	process.Env = append(os.Environ(), "FONTS_PUBLICATION_PATH="+path, "FONTS_PUBLICATION_DATA="+data, "FONTS_PUBLICATION_MODE="+mode)

	return process
}

func assertDirectoryEntries(t *testing.T, path string, names ...string) {
	t.Helper()

	entries, err := os.ReadDir(path)
	if err != nil {
		t.Fatal(err)
	}

	if len(entries) != len(names) {
		t.Fatalf("unexpected entries in %s: %v", path, entries)
	}

	for index, name := range names {
		if entries[index].Name() != name {
			t.Fatalf("unexpected entry: %s, want %s", entries[index].Name(), name)
		}
	}
}
