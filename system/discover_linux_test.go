package system

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coalaura/fonts"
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
	sources, err := parseFontconfig("'/fixture.ttf'\t'131073'\t'Family'\t'Bold'\t'Family-Bold'\n")
	if err != nil || len(sources) != 1 || sources[0].Index != 1 {
		t.Fatalf("named instance was not reduced to its complete face: %v, %v", sources, err)
	}
}

func TestFontconfigEscapedRecords(t *testing.T) {
	output := "'/path/with\tand\nline\\slash\"quote.ttf'\t'0'\t'Family\tName'\t'Style\nName'\t'PS\\Name'\n"

	sources, err := parseFontconfig(output)
	if err != nil || len(sources) != 1 {
		t.Fatalf("escaped record: %v, %v", sources, err)
	}

	item := sources[0]
	if item.Path != "/path/with\tand\nline\\slash\"quote.ttf" || item.Family != "Family\tName" || item.Style != "Style\nName" || item.PostScriptName != "PS\\Name" {
		t.Fatalf("escaped fields did not round trip: %#v", item)
	}
}

func TestFontconfigNativeEscaping(t *testing.T) {
	directory := t.TempDir()
	item := fixtureSource(t, directory, "Regular", 400)

	value, err := (Face{Path: item.Path}).Load()
	if err != nil {
		t.Fatal(err)
	}

	family := "Family\tTab\nNewline\\Slash\"Quote'Apostrophe"

	err = value.SetName(1, 0x409, family)
	if err != nil {
		t.Fatal(err)
	}

	err = value.SetName(16, 0x409, family)
	if err != nil {
		t.Fatal(err)
	}

	data, err := fonts.Encode(value)
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(directory, "file\twith\ncontrols\\and\"quotes'apostrophe.ttf")

	err = os.Rename(item.Path, path)
	if err != nil {
		t.Fatal(err)
	}

	err = os.WriteFile(path, data, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	config := filepath.Join(directory, "fonts.conf")

	err = os.WriteFile(config, []byte(`<fontconfig><dir prefix="relative">.</dir><cachedir prefix="xdg">fontconfig</cachedir></fontconfig>`), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("FONTCONFIG_FILE", config)

	sources, err := discover(t.Context())
	if err != nil || len(sources) != 1 || sources[0].Path != path || sources[0].Family != family {
		t.Fatalf("Fontconfig native round trip: %#v, %v", sources, err)
	}

	face, err := Find(t.Context(), Query{Family: family})
	if err != nil || !strings.Contains(face.Path, "\n") {
		t.Fatalf("escaped font lookup: %v, %v", face, err)
	}

	assertFaceExport(t, face)
}

func TestDiscoveryUnavailable(t *testing.T) {
	t.Setenv("PATH", t.TempDir())

	_, err := List(t.Context())
	if !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}
