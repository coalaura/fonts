package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coalaura/fonts"
	"github.com/coalaura/fonts/system"
	"github.com/coalaura/fonts/woff2"
	"github.com/urfave/cli/v3"
)

type exportBatchCase struct {
	name    string
	flags   []string
	indices []int
}

type exportMissingCase struct {
	flags   []string
	family  string
	missing string
}

func TestExportFamilyBatch(t *testing.T) {
	faces := exportFamilyFixture(t, t.TempDir(), "ttf")

	cases := []exportBatchCase{
		{name: "all", flags: []string{"--all"}, indices: []int{0, 1, 2, 3}},
		{name: "all weight", flags: []string{"--all", "--weight", "400"}, indices: []int{2, 3}},
		{name: "style alias", flags: []string{"--style", "all"}, indices: []int{0, 1, 2, 3}},
		{name: "weight alias", flags: []string{"--weight", "all"}, indices: []int{0, 1, 2, 3}},
		{name: "list", flags: []string{"--weight", " 400, 700,400 "}, indices: []int{0, 1, 2, 3}},
		{name: "deduplicated list", flags: []string{"--weight", "400,400"}, indices: []int{2, 3}},
		{name: "exact style", flags: []string{"--weight", "400,400", "--style", "iTaLiC"}, indices: []int{2}},
		{name: "all exact style", flags: []string{"--all", "--style", "bOlD iTaLiC"}, indices: []int{1}},
		{name: "alias exact style", flags: []string{"--weight", "all", "--style", "Regular"}, indices: []int{3}},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			directory := t.TempDir()

			args := []string{"--to", "woff2", "--woff2-quality", "0", "--out-dir", directory}
			args = append(args, test.flags...)
			args = append(args, "bAtChFiXtUrE")

			stderr, err := runBatchFixtureExport(t, faces, 1, args...)
			if err != nil {
				t.Fatalf("export: %v, %s", err, stderr)
			}

			assertExportFamily(t, directory, "woff2", faces, test.indices)
		})
	}
}

func TestExportBatchValidation(t *testing.T) {
	faces := exportFamilyFixture(t, t.TempDir(), "ttf")
	invalid := []string{"", " ", "0", "1001", "-1", "1.5", "400,", ",400", "400, ,700", "all,400", "400,all", "all,all", "400,1001", "65536", "bold"}

	for _, weight := range invalid {
		t.Run(weight, func(t *testing.T) {
			directory := t.TempDir()

			_, err := runBatchFixtureExport(t, faces, 0, "--to", "ttf", "--out-dir", directory, "--weight", weight, "BatchFixture")
			if err == nil || !strings.Contains(err.Error(), "weight") {
				t.Fatalf("invalid weight accepted: %v", err)
			}

			assertDirectoryEntries(t, directory)
		})
	}

	cases := []exportMissingCase{
		{flags: []string{"--weight", "400,100,200,700"}, family: "BatchFixture", missing: "requested weights: 100, 200"},
		{flags: []string{"--all", "--weight", "300"}, family: "BatchFixture", missing: "requested weights: 300"},
		{flags: []string{"--weight", "400,700", "--style", "Italic"}, family: "BatchFixture", missing: "requested weights: 700"},
		{flags: []string{"--all", "--style", "Bold Ital"}, family: "BatchFixture", missing: "installed font not found"},
		{flags: []string{"--all"}, family: "Batch", missing: "installed font not found"},
		{flags: []string{"--all"}, family: faces[0].PostScriptName, missing: "installed font not found"},
	}

	for _, test := range cases {
		directory := t.TempDir()

		args := []string{"--to", "ttf", "--out-dir", directory}
		args = append(args, test.flags...)
		args = append(args, test.family)

		_, err := runBatchFixtureExport(t, faces, 1, args...)
		if !errors.Is(err, system.ErrNotFound) || !strings.Contains(err.Error(), test.missing) {
			t.Fatalf("missing selection diagnostic for %v: %v", args, err)
		}

		assertDirectoryEntries(t, directory)
	}
}

func TestExportBatchCollections(t *testing.T) {
	formats := []string{"ttc", "otc", "woff2"}

	for _, format := range formats {
		t.Run(format, func(t *testing.T) {
			directory := t.TempDir()
			faces := exportFamilyFixture(t, t.TempDir(), format)

			stderr, err := runBatchFixtureExport(t, faces, 1, "--to", "woff", "--woff-quality", "0", "--out-dir", directory, "--all", "BatchFixture")
			if err != nil {
				t.Fatalf("collection export: %v, %s", err, stderr)
			}

			assertExportFamily(t, directory, "woff", faces, []int{0, 1, 2, 3})
		})
	}
}

func TestExportBatchCollisions(t *testing.T) {
	faces := exportFamilyFixture(t, t.TempDir(), "ttc")
	faces[0].PostScriptName = "Same/Name"
	faces[1].PostScriptName = "Same?Name"

	directory := t.TempDir()

	stderr, err := runBatchFixtureExport(t, faces, 1, "--to", "ttf", "--out-dir", directory, "--all", "BatchFixture")
	if err == nil || err.Error() != "2 input(s) failed" || strings.Count(stderr, "duplicate batch destination") != 2 {
		t.Fatalf("collision diagnostic: %v, %s", err, stderr)
	}

	if !strings.Contains(stderr, faces[0].String()+" and "+faces[1].String()) {
		t.Fatalf("missing both source identities: %s", stderr)
	}

	if strings.Contains(stderr, "source face changed") {
		t.Fatalf("colliding sources loaded before preflight: %s", stderr)
	}

	assertExportFamily(t, directory, "ttf", faces, []int{2, 3})

	faces = exportFamilyFixture(t, t.TempDir(), "ttf")

	directory = t.TempDir()
	existing := filepath.Join(directory, faces[0].PostScriptName+".ttf")
	writeCLIFile(t, existing, []byte("keep existing destination"))

	stderr, err = runBatchFixtureExport(t, faces, 1, "--to", "ttf", "--out-dir", directory, "--all", "BatchFixture")
	if err == nil || !strings.Contains(stderr, "output already exists") || string(readCLIFile(t, existing)) != "keep existing destination" {
		t.Fatalf("existing destination: %v, %s", err, stderr)
	}

	decodeCLIFile(t, filepath.Join(directory, faces[3].PostScriptName+".ttf"))
}

func TestExportBatchWOFF2SelectionAndFailure(t *testing.T) {
	faces := exportFamilyFixture(t, t.TempDir(), "woff2")
	faces[0].Style = "Changed since discovery"

	directory := t.TempDir()

	stderr, err := runBatchFixtureExport(t, faces, 1, "--to", "ttf", "--out-dir", directory, "--all", "--weight", "400", "--strict", "BatchFixture")
	if err != nil {
		t.Fatalf("filtered collection export: %v, %s", err, stderr)
	}

	assertExportFamily(t, directory, "ttf", faces, []int{2, 3})

	directory = t.TempDir()

	stderr, err = runBatchFixtureExport(t, faces, 1, "--to", "ttf", "--out-dir", directory, "--all", "--strict", "BatchFixture")
	if err == nil || err.Error() != "1 input(s) failed" || !strings.Contains(stderr, faces[0].String()) || !strings.Contains(stderr, "source face changed") {
		t.Fatalf("collection sibling failure: %v, %s", err, stderr)
	}

	assertExportFamily(t, directory, "ttf", faces, []int{1, 2, 3})
}

func TestExportBatchPerFaceFailures(t *testing.T) {
	faces := exportFamilyFixture(t, t.TempDir(), "ttf")
	data := readCLIFile(t, faces[0].Path)
	writeCLIFile(t, faces[0].Path, append(data, 0, 0, 0, 0))
	faces[1].Path = filepath.Join(t.TempDir(), "missing.ttf")

	directory := t.TempDir()

	stderr, err := runBatchFixtureExport(t, faces, 1, "--to", "ttf", "--out-dir", directory, "--all", "--strict", "BatchFixture")
	if err == nil || err.Error() != "2 input(s) failed" || !strings.Contains(stderr, "strict conversion refused") || !strings.Contains(stderr, faces[1].String()) {
		t.Fatalf("per-face errors: %v, %s", err, stderr)
	}

	if strings.Index(stderr, faces[0].String()) > strings.Index(stderr, faces[1].String()) {
		t.Fatalf("discovery order changed: %s", stderr)
	}

	assertExportFamily(t, directory, "ttf", faces, []int{2, 3})
}

func exportFamilyFixture(t *testing.T, directory, format string) []system.Face {
	t.Helper()

	styles := []string{"Bold", "Bold Italic", "Italic", "Regular"}
	weights := []uint16{700, 700, 400, 400}
	faces := make([]system.Face, len(styles))
	members := make([]*fonts.Font, len(styles))
	flavor := fonts.TrueType

	if format == "otc" {
		flavor = fonts.CFF
	}

	for index, style := range styles {
		value := exportFixture(t, "BatchFixture", rune('A'+index), float64(200+100*index), flavor)

		info, err := value.Info()
		if err != nil {
			t.Fatal(err)
		}

		info.Subfamily = style
		info.Weight = weights[index]

		if strings.Contains(style, "Italic") {
			info.Style = fonts.Italic
		}

		err = value.SetInfo(*info)
		if err != nil {
			t.Fatal(err)
		}

		name := "BatchFixture-" + strings.ReplaceAll(style, " ", "")

		err = value.SetName(6, 0x409, name)
		if err != nil {
			t.Fatal(err)
		}

		members[index] = value
		faces[index] = system.Face{Family: "BatchFixture", Style: style, Weight: weights[index], PostScriptName: name, Path: filepath.Join(directory, "family."+format), Index: index}

		if format == "ttf" {
			faces[index].Path = filepath.Join(directory, name+".ttf")
			faces[index].Index = 0

			data, err := fonts.Encode(value)
			if err != nil {
				t.Fatal(err)
			}

			writeCLIFile(t, faces[index].Path, data)
		}
	}

	if format != "ttf" {
		encode := fonts.EncodeCollection

		if format == "woff2" {
			encode = woff2.EncodeCollection
		}

		data, err := encode(&fonts.Collection{Fonts: members})
		if err != nil {
			t.Fatal(err)
		}

		writeCLIFile(t, faces[0].Path, data)
	}

	return faces
}

func assertExportFamily(t *testing.T, directory, format string, faces []system.Face, indices []int) {
	t.Helper()

	names := make([]string, 0, len(indices))

	for _, index := range indices {
		face := faces[index]
		name := face.PostScriptName + "." + format
		names = append(names, name)

		value := decodeCLIFile(t, filepath.Join(directory, name))

		info, err := value.Info()
		if err != nil || info.Family != face.Family || info.Subfamily != face.Style || info.Weight != face.Weight {
			t.Fatalf("wrong exported identity for %s: %v, %v", name, info, err)
		}

		namesTable, err := value.Names()
		if err != nil {
			t.Fatal(err)
		}

		found := false

		for _, record := range namesTable.Records {
			if record.NameID == 6 {
				text, err := record.Text()
				if err == nil && text == face.PostScriptName {
					found = true
				}
			}
		}

		if !found {
			t.Fatalf("missing exported PostScript name %s", face.PostScriptName)
		}

		mapping, err := value.CharacterMap()
		if err != nil || mapping[rune('A'+index)] != 1 {
			t.Fatalf("wrong exported character for %s: %v, %v", name, mapping, err)
		}

		outline, err := value.Outline(1, nil)
		if err != nil || outline.Bounds().MaxY != float64(200+100*index) {
			t.Fatalf("wrong exported outline for %s: %v", name, err)
		}
	}

	assertDirectoryEntries(t, directory, names...)
}

func runBatchFixtureExport(t *testing.T, faces []system.Face, discoveries int, args ...string) (string, error) {
	t.Helper()

	app := command()

	var stderr bytes.Buffer

	app.ErrWriter = &stderr
	calls := 0

	for _, child := range app.Commands {
		if child.Name == "export" {
			child.Action = func(ctx context.Context, command *cli.Command) error {
				return exportInstalled(ctx, command, func(context.Context, system.Query) (system.Face, error) {
					t.Error("batch export attempted single-face lookup")

					return system.Face{}, fmt.Errorf("unexpected lookup")
				}, func(context.Context) ([]system.Face, error) {
					calls++

					return faces, nil
				})
			}
		}
	}

	err := app.Run(t.Context(), append([]string{"fonts", "export"}, args...))

	if calls != discoveries {
		t.Fatalf("discovered %d times, want %d", calls, discoveries)
	}

	return stderr.String(), err
}
