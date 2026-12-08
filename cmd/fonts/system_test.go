package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/coalaura/fonts"
	"github.com/coalaura/fonts/system"
	"github.com/urfave/cli/v3"
)

func TestExportSecondCollectionFace(t *testing.T) {
	flavors := []fonts.Flavor{fonts.TrueType, fonts.CFF}
	formats := []string{"ttf", "otf", "woff", "woff2"}

	for _, flavor := range flavors {
		first := exportFixture(t, "FirstFixture", 'A', 200, flavor)
		second := exportFixture(t, "SecondFixture", 'B', 700, flavor)

		data, err := fonts.EncodeCollection(&fonts.Collection{Fonts: []*fonts.Font{first, second}})
		if err != nil {
			t.Fatal(err)
		}

		path := filepath.Join(t.TempDir(), "collection.ttc")
		writeCLIFile(t, path, data)

		face := system.Face{Family: "SecondFixture", Style: "Regular", Weight: 400, PostScriptName: "SecondFixture-Regular", Path: path, Index: 1}

		for _, format := range formats {
			t.Run(fmt.Sprintf("%08x/%s", flavor, format), func(t *testing.T) {
				directory := t.TempDir()
				args := []string{"--to", format, "--out-dir", directory}

				if format == "woff" {
					args = append(args, "--woff-quality", "0")
				}

				if format == "woff2" {
					args = append(args, "--woff2-quality", "0")
				}

				args = append(args, "--style", "Regular", "--weight", "400", face.PostScriptName)

				_, err := runFixtureExport(t, face, args...)
				if err != nil {
					t.Fatal(err)
				}

				output := filepath.Join(directory, face.PostScriptName+"."+format)
				value := decodeCLIFile(t, output)

				info, err := value.Info()
				if err != nil || info.Family != "SecondFixture" {
					t.Fatalf("wrong collection name: %v, %v", info, err)
				}

				mapping, err := value.CharacterMap()
				if err != nil || mapping['B'] != 1 || mapping['A'] != 0 {
					t.Fatalf("wrong collection glyph mapping: %v, %v", mapping, err)
				}

				outline, err := value.Outline(mapping['B'], nil)
				if err != nil || outline.Bounds().MaxY != 700 {
					t.Fatalf("wrong collection outline: %v, %v", outline.Bounds(), err)
				}

				before := readCLIFile(t, output)
				_, err = runFixtureExport(t, face, args...)

				if err == nil || !bytes.Equal(before, readCLIFile(t, output)) {
					t.Fatalf("existing destination overwritten: %v", err)
				}
			})
		}
	}
}

func TestExportVariableFace(t *testing.T) {
	path := filepath.Join("..", "..", "testdata", "fraunces", "Fraunces-Variable.ttf")
	source := decodeCLIFile(t, path)

	before, err := source.Variations()
	if err != nil || len(before.Axes) == 0 || len(before.Instances) == 0 {
		t.Fatalf("fixture needs axes and named instances: %v", err)
	}

	// Give the fixture a stable query/output name, retaining every variation table.
	err = source.SetName(6, 0x409, "VariableFixture")
	if err != nil {
		t.Fatal(err)
	}

	data, err := fonts.Encode(source)
	if err != nil {
		t.Fatal(err)
	}

	path = filepath.Join(t.TempDir(), "variable.ttf")
	writeCLIFile(t, path, data)

	face := system.Face{PostScriptName: "VariableFixture", Path: path}

	directory := t.TempDir()

	_, err = runFixtureExport(t, face, "--to", "woff2", "--woff2-quality", "4", "--out-dir", directory, face.PostScriptName)
	if err != nil {
		t.Fatal(err)
	}

	value := decodeCLIFile(t, filepath.Join(directory, "VariableFixture.woff2"))

	after, err := value.Variations()
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("axes or instances changed: %v", err)
	}

	beforeNames, _ := source.Table("name")
	afterNames, _ := value.Table("name")

	if !bytes.Equal(beforeNames, afterNames) {
		t.Fatal("axis or instance names changed")
	}

	info, err := source.Info()
	if err != nil {
		t.Fatal(err)
	}

	face.Family = info.Family
	face.Style = info.Subfamily
	face.Weight = info.Weight
	directory = t.TempDir()
	weightList := fmt.Sprintf("%d,%d", info.Weight, info.Weight)

	_, err = runBatchFixtureExport(t, []system.Face{face}, 1, "--to", "woff2", "--out-dir", directory, "--weight", weightList, face.Family)
	if err != nil {
		t.Fatal(err)
	}

	assertDirectoryEntries(t, directory, "VariableFixture.woff2")
	value = decodeCLIFile(t, filepath.Join(directory, "VariableFixture.woff2"))

	after, err = value.Variations()
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("batch changed axes or instances: %v", err)
	}

	directory = t.TempDir()
	weightList = fmt.Sprintf("%d,%d", info.Weight, info.Weight+1)

	_, err = runBatchFixtureExport(t, []system.Face{face}, 1, "--to", "ttf", "--out-dir", directory, "--weight", weightList, face.Family)
	if !errors.Is(err, system.ErrNotFound) {
		t.Fatalf("matched a non-default variable weight: %v", err)
	}

	assertDirectoryEntries(t, directory)
}

func TestExportDefaultDirectoryAndStrict(t *testing.T) {
	value := exportFixture(t, "DefaultFixture", 'A', 700, fonts.TrueType)

	data, err := fonts.Encode(value)
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "source.ttf")

	// Extra source padding cannot survive normalized export.
	writeCLIFile(t, path, append(data, 0, 0, 0, 0))

	face := system.Face{PostScriptName: "DefaultFixture-Regular", Path: path}

	t.Chdir(t.TempDir())

	stderr, err := runFixtureExport(t, face, "--to", "woff2", "--strict", face.PostScriptName)
	if err == nil || !strings.Contains(err.Error()+stderr, "normalized SFNT table padding") {
		t.Fatalf("strict did not reject padding loss: %v, %s", err, stderr)
	}

	assertMissing(t, "DefaultFixture-Regular.woff2")

	stderr, err = runFixtureExport(t, face, "--to", "woff2", face.PostScriptName)
	if err != nil || !strings.Contains(stderr, "normalized SFNT table padding") {
		t.Fatalf("missing loss reporting: %v, %s", err, stderr)
	}

	decodeCLIFile(t, "DefaultFixture-Regular.woff2")
}

func TestExportValidationAndAmbiguity(t *testing.T) {
	face := system.Face{Family: "Fixture", Style: "Regular", Weight: 400, PostScriptName: "Fixture-Regular", Path: "fixture.ttc", Index: 1}

	invalid := [][]string{
		{"--to", "svg", "Fixture"},
		{"--to", "ttf"},
		{"--to", "ttf", "One", "Two"},
		{"--to", "ttf", "--weight", "0", "Fixture"},
		{"--to", "ttf", "--weight", "1001", "Fixture"},
		{"--to", "ttf", "--woff-quality", "4", "Fixture"},
		{"--to", "woff", "--woff2-quality", "4", "Fixture"},
		{"--to", "woff2", "--woff2-quality", "12", "Fixture"},
	}

	for _, args := range invalid {
		_, err := runFixtureExport(t, face, args...)
		if err == nil {
			t.Fatalf("accepted %v", args)
		}
	}

	app := command()

	for _, child := range app.Commands {
		if child.Name == "export" {
			child.Action = func(ctx context.Context, command *cli.Command) error {
				return exportInstalled(ctx, command, func(ctx context.Context, query system.Query) (system.Face, error) {
					return system.Face{}, &system.AmbiguousError{Query: query, Faces: []system.Face{face, face}}
				}, nil)
			}
		}
	}

	err := app.Run(t.Context(), []string{"fonts", "export", "--to", "ttf", "Fixture"})
	if !errors.Is(err, system.ErrAmbiguous) || !strings.Contains(err.Error(), "weight 400") || !strings.Contains(err.Error(), "Fixture-Regular") || !strings.Contains(err.Error(), "fixture.ttc#1") || !strings.Contains(err.Error(), "--all") {
		t.Fatalf("missing refinement details: %v", err)
	}
}

func exportFixture(t *testing.T, family string, character rune, height float64, flavor fonts.Flavor) *fonts.Font {
	t.Helper()

	outline := fonts.Outline{Segments: []fonts.Segment{
		{Op: fonts.MoveTo, Points: [3]fonts.Vector{{X: 0, Y: 0}}},
		{Op: fonts.LineTo, Points: [3]fonts.Vector{{X: 250, Y: height}}},
		{Op: fonts.LineTo, Points: [3]fonts.Vector{{X: 500, Y: 0}}},
		{Op: fonts.ClosePath},
	}}

	spec := fonts.FontSpec{
		Flavor:     flavor,
		UnitsPerEm: 1000,
		Family:     family,
		Style:      "Regular",
		Glyphs:     []fonts.Outline{{}, outline},
		Advances:   []uint16{500, 600},
		Characters: map[rune]uint16{character: 1},
	}

	value, _, err := fonts.Create(spec)
	if err != nil {
		t.Fatal(err)
	}

	return value
}

func runFixtureExport(t *testing.T, face system.Face, args ...string) (string, error) {
	t.Helper()

	app := command()

	var stderr bytes.Buffer

	app.ErrWriter = &stderr

	for _, child := range app.Commands {
		if child.Name == "export" {
			child.Action = func(ctx context.Context, command *cli.Command) error {
				return exportInstalled(ctx, command, func(ctx context.Context, query system.Query) (system.Face, error) {
					if query.Name != face.PostScriptName || query.Style != "" && query.Style != face.Style || query.Weight != 0 && query.Weight != face.Weight {
						t.Fatalf("unexpected query: %v", query)
					}

					return face, nil
				}, nil)
			}
		}
	}

	arguments := append([]string{"fonts", "export"}, args...)

	err := app.Run(t.Context(), arguments)
	return stderr.String(), err
}
