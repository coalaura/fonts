package main

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coalaura/fonts"
	"github.com/coalaura/fonts/woff"
	"github.com/coalaura/fonts/woff2"
)

func TestBuiltSystemCLI(t *testing.T) {
	_, err := exec.LookPath("fc-list")
	if err != nil {
		t.Skip("Fontconfig runtime dependency unavailable")
	}

	directory := t.TempDir()
	first := exportFixture(t, "FirstFixture", 'A', 200, fonts.TrueType)
	second := exportFixture(t, "SecondFixture", 'B', 700, fonts.TrueType)

	data, err := fonts.EncodeCollection(&fonts.Collection{Fonts: []*fonts.Font{first, second}})
	if err != nil {
		t.Fatal(err)
	}

	writeCLIFile(t, filepath.Join(directory, "collection.ttc"), data)

	encoders := map[string]func(*fonts.Font) ([]byte, error){"woff": woff.Encode, "woff2": woff2.Encode}

	for format, encode := range encoders {
		value := exportFixture(t, "Wrapper"+format, 'W', 600, fonts.TrueType)

		info, err := value.Info()
		if err != nil {
			t.Fatal(err)
		}

		info.Weight = 700

		err = value.SetInfo(*info)
		if err != nil {
			t.Fatal(err)
		}

		data, err := encode(value)
		if err != nil {
			t.Fatal(err)
		}

		writeCLIFile(t, filepath.Join(directory, "wrapper\t\n"+format+"."+format), data)
	}

	config := filepath.Join(directory, "fonts.conf")

	t.Setenv("XDG_CACHE_HOME", t.TempDir())

	writeCLIFile(t, config, []byte(`<?xml version="1.0"?><!DOCTYPE fontconfig SYSTEM "fonts.dtd"><fontconfig><dir prefix="relative">.</dir><cachedir prefix="xdg">fontconfig</cachedir></fontconfig>`))

	t.Setenv("FONTCONFIG_FILE", config)

	binary := buildCLI(t, "")

	stdout, stderr := runCLI(t, binary, true, "list", "--family", "SecondFixture")
	if !strings.Contains(stdout, "SecondFixture-Regular") || !strings.Contains(stdout, "collection.ttc#1") || strings.Contains(stdout, "FirstFixture") || stderr != "" {
		t.Fatalf("filtered listing: %q, %q", stdout, stderr)
	}

	output := t.TempDir()

	runCLI(t, binary, true, "export", "--to", "ttf", "--out-dir", output, "SecondFixture-Regular")

	value := decodeCLIFile(t, filepath.Join(output, "SecondFixture-Regular.ttf"))

	mapping, err := value.CharacterMap()
	if err != nil || mapping['B'] != 1 || mapping['A'] != 0 {
		t.Fatalf("wrong native collection selection: %v, %v", mapping, err)
	}

	for format := range encoders {
		name := "Wrapper" + format + "-Regular"
		stdout, _ := runCLI(t, binary, true, "list", "--family", "Wrapper"+format)

		if !strings.Contains(stdout, name) || !strings.Contains(stdout, "700") {
			t.Fatalf("wrapper listing: %q", stdout)
		}

		runCLI(t, binary, true, "export", "--to", "ttf", "--weight", "700", "--out-dir", output, name)

		value := decodeCLIFile(t, filepath.Join(output, name+".ttf"))

		info, err := value.Info()
		if err != nil || info.Family != "Wrapper"+format || info.Weight != 700 {
			t.Fatalf("wrapper export identity: %v, %v", info, err)
		}

		mapping, err := value.CharacterMap()
		if err != nil || mapping['W'] != 1 {
			t.Fatalf("wrapper export glyphs: %v, %v", mapping, err)
		}
	}

	_, stderr = runCLI(t, binary, false, "export", "--to", "ttf", "MissingFixture")
	if !strings.Contains(stderr, "installed font not found") {
		t.Fatalf("missing font: %q", stderr)
	}
}
