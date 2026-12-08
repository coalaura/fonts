package main

import (
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/coalaura/fonts"
	"github.com/coalaura/fonts/system"
	"github.com/coalaura/fonts/woff"
	"github.com/coalaura/fonts/woff2"
)

func TestBuiltSystemCLI(t *testing.T) {
	_, err := exec.LookPath("fc-list")
	if err != nil {
		t.Skip("Fontconfig runtime dependency unavailable")
	}

	directory := t.TempDir()
	familyFaces := exportFamilyFixture(t, directory, "ttf")
	first := exportFixture(t, "FirstFixture", 'A', 200, fonts.TrueType)
	second := exportFixture(t, "SecondFixture", 'B', 700, fonts.TrueType)

	data, err := fonts.EncodeCollection(&fonts.Collection{Fonts: []*fonts.Font{first, second}})
	if err != nil {
		t.Fatal(err)
	}

	writeCLIFile(t, filepath.Join(directory, "collection.ttc"), data)

	collectionMembers := []*fonts.Font{
		exportFixture(t, "WOFF2First", 'C', 300, fonts.TrueType),
		exportFixture(t, "WOFF2Second", 'D', 800, fonts.TrueType),
	}

	weights := []uint16{300, 800}

	for index, member := range collectionMembers {
		info, err := member.Info()
		if err != nil {
			t.Fatal(err)
		}

		info.Weight = weights[index]

		err = member.SetInfo(*info)
		if err != nil {
			t.Fatal(err)
		}
	}

	data, err = woff2.EncodeCollection(&fonts.Collection{Fonts: collectionMembers})
	if err != nil {
		t.Fatal(err)
	}

	collectionPath := filepath.Join(directory, "collection.woff2")
	writeCLIFile(t, collectionPath, data)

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

	t.Run("family batch", func(t *testing.T) {
		output := t.TempDir()
		runCLI(t, binary, true, "export", "--to", "ttf", "--out-dir", output, "--all", "batchfixture")
		assertExportFamily(t, output, "ttf", familyFaces, []int{0, 1, 2, 3})

		output = t.TempDir()
		runCLI(t, binary, true, "export", "--to", "ttf", "--out-dir", output, "--all", "--weight", "400", "BatchFixture")
		assertExportFamily(t, output, "ttf", familyFaces, []int{2, 3})

		output = t.TempDir()

		_, stderr := runCLI(t, binary, false, "export", "--to", "ttf", "--out-dir", output, "BatchFixture")
		if !strings.Contains(stderr, "installed font is ambiguous") || !strings.Contains(stderr, "--all") {
			t.Fatalf("bare family ambiguity: %s", stderr)
		}

		_, stderr = runCLI(t, binary, false, "export", "--to", "ttf", "--out-dir", output, "--weight", "400", "BatchFixture")
		if !strings.Contains(stderr, "installed font is ambiguous") {
			t.Fatalf("single weight lost ambiguity: %s", stderr)
		}

		assertDirectoryEntries(t, output)

		runCLI(t, binary, true, "export", "--to", "ttf", "--out-dir", output, familyFaces[3].PostScriptName)
		assertExportFamily(t, output, "ttf", familyFaces, []int{3})
	})

	stdout, stderr := runCLI(t, binary, true, "list", "--family", "SecondFixture")
	if !strings.Contains(stdout, "SecondFixture-Regular") || !strings.Contains(stdout, "collection.ttc#1") || strings.Contains(stdout, "FirstFixture") || stderr != "" {
		t.Fatalf("filtered listing: %q, %q", stdout, stderr)
	}

	output := t.TempDir()

	faces, err := system.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	for index, member := range collectionMembers {
		info, err := member.Info()
		if err != nil {
			t.Fatal(err)
		}

		name := info.Family + "-Regular"
		found := false

		for _, face := range faces {
			if face.Path == collectionPath && face.Index == index && face.PostScriptName == name && face.Weight == weights[index] {
				found = true
			}
		}

		if !found {
			t.Fatalf("WOFF2 member %d missing from List: %v", index, faces)
		}

		face, err := system.Find(t.Context(), system.Query{Name: name})
		if err != nil || face.Index != index || face.Weight != weights[index] || face.Path != collectionPath {
			t.Fatalf("WOFF2 Find %s: %v, %v", name, face, err)
		}

		loaded, err := face.Load()
		if err != nil {
			t.Fatal(err)
		}

		assertWOFF2Member(t, loaded, member, name, weights[index])

		stdout, stderr := runCLI(t, binary, true, "list", "--family", info.Family)
		if !strings.Contains(stdout, name) || !strings.Contains(stdout, "collection.woff2#"+strconv.Itoa(index)) || !strings.Contains(stdout, strconv.Itoa(int(weights[index]))) || stderr != "" {
			t.Fatalf("WOFF2 collection listing: %q, %q", stdout, stderr)
		}

		runCLI(t, binary, true, "export", "--to", "ttf", "--out-dir", output, name)

		reopened := decodeCLIFile(t, filepath.Join(output, name+".ttf"))
		assertWOFF2Member(t, reopened, member, name, weights[index])
	}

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

func assertWOFF2Member(t *testing.T, actual, expected *fonts.Font, postScriptName string, weight uint16) {
	t.Helper()

	info, err := actual.Info()
	if err != nil || info.Weight != weight {
		t.Fatalf("WOFF2 member weight: %v, %v", info, err)
	}

	names, err := actual.Names()
	if err != nil {
		t.Fatal(err)
	}

	found := false

	for _, record := range names.Records {
		if record.NameID == 6 {
			text, err := record.Text()
			if err == nil && text == postScriptName {
				found = true
			}
		}
	}

	if !found {
		t.Fatalf("missing embedded PostScript name %s", postScriptName)
	}

	mapping, err := actual.CharacterMap()
	if err != nil {
		t.Fatal(err)
	}

	expectedMapping, err := expected.CharacterMap()
	if err != nil || !reflect.DeepEqual(mapping, expectedMapping) || actual.GlyphCount() != expected.GlyphCount() {
		t.Fatalf("WOFF2 member glyph mapping: %v, want %v: %v", mapping, expectedMapping, err)
	}

	for glyphID := range actual.GlyphCount() {
		glyph, err := actual.TrueTypeGlyph(uint16(glyphID))
		if err != nil {
			t.Fatal(err)
		}

		expectedGlyph, err := expected.TrueTypeGlyph(uint16(glyphID))
		if err != nil || !reflect.DeepEqual(glyph, expectedGlyph) {
			t.Fatalf("WOFF2 member glyph %d: %v, want %v: %v", glyphID, glyph, expectedGlyph, err)
		}
	}
}
