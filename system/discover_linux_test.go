package system

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestFontconfigFixtureDiscovery(t *testing.T) {
	directory := t.TempDir()

	fixtureSource(t, directory, "Regular", 400)
	fixtureSource(t, directory, "Bold", 700)

	config := filepath.Join(directory, "fonts.conf")

	// Relative paths are resolved relative to the config file, avoiding XML
	// interpolation of a temporary directory supplied by the environment.
	t.Setenv("XDG_CACHE_HOME", t.TempDir())

	err := os.WriteFile(config, []byte(`<?xml version="1.0"?><!DOCTYPE fontconfig SYSTEM "fonts.dtd"><fontconfig><dir prefix="relative">.</dir><cachedir prefix="xdg">fontconfig</cachedir></fontconfig>`), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("FONTCONFIG_FILE", config)

	faces, err := List(t.Context())
	if errors.Is(err, ErrUnavailable) {
		t.Skipf("Fontconfig runtime dependency unavailable: %v", err)
	}

	if err != nil || len(faces) != 2 {
		t.Fatalf("isolated discovery: %v, %v", faces, err)
	}

	face, err := Find(t.Context(), Query{Name: "DiscoveryFixture", Weight: 700})
	if err != nil || face.Style != "Bold" {
		t.Fatalf("native fixture lookup: %v, %v", face, err)
	}

	_, err = Find(t.Context(), Query{Name: "DiscoveryFixture"})
	if !errors.Is(err, ErrAmbiguous) {
		t.Fatal(err)
	}

	_, err = Find(t.Context(), Query{Name: "Definitely Missing"})
	if !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

func TestFontconfigNamedInstanceIndex(t *testing.T) {
	sources, err := parseFontconfig("/fixture.ttf\t131073\tFamily\tBold\tFamily-Bold\n")
	if err != nil || len(sources) != 1 || sources[0].Index != 1 {
		t.Fatalf("named instance was not reduced to its complete face: %v, %v", sources, err)
	}
}

func TestDiscoveryUnavailable(t *testing.T) {
	t.Setenv("PATH", t.TempDir())

	_, err := List(t.Context())
	if !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}
