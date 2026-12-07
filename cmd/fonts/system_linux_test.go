package main

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coalaura/fonts"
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

	config := filepath.Join(directory, "fonts.conf")

	t.Setenv("XDG_CACHE_HOME", t.TempDir())

	writeCLIFile(t, config, []byte(`<?xml version="1.0"?><!DOCTYPE fontconfig SYSTEM "fonts.dtd"><fontconfig><dir prefix="relative">.</dir><cachedir prefix="xdg">fontconfig</cachedir></fontconfig>`))

	t.Setenv("FONTCONFIG_FILE", config)

	binary := filepath.Join(t.TempDir(), "fonts")
	buildCLI(t, binary, "")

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

	_, stderr = runCLI(t, binary, false, "export", "--to", "ttf", "MissingFixture")
	if !strings.Contains(stderr, "installed font not found") {
		t.Fatalf("missing font: %q", stderr)
	}
}
