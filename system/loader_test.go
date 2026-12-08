package system

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coalaura/fonts"
	"github.com/coalaura/fonts/woff2"
)

type loaderBatchCase struct {
	name    string
	indices []int
	failed  int
}

func TestLoaderBatchExport(t *testing.T) {
	cases := []loaderBatchCase{
		{name: "all", indices: []int{0, 1, 2, 3}, failed: -1},
		{name: "filtered", indices: []int{1, 3}, failed: -1},
		{name: "failed first sibling", indices: []int{0, 1, 2, 3}, failed: 0},
		{name: "failed cached sibling", indices: []int{0, 1, 2, 3}, failed: 1},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			faces := loaderCollectionFixture(t)
			decompressions := 0

			loader := Loader{
				parseCollection: func(data []byte) (*woff2.CollectionDecoder, error) {
					decompressions++

					return woff2.NewCollectionDecoder(data)
				},
			}

			directory := t.TempDir()

			for position, index := range test.indices {
				face := faces[index]

				if index == test.failed {
					face.PostScriptName = "Changed-Since-Discovery"
				}

				value, err := loader.Load(face)

				// The parsed container must survive without another source read.
				if position == 0 {
					removeErr := os.Remove(face.Path)
					if removeErr != nil {
						t.Fatal(removeErr)
					}
				}

				if index == test.failed {
					if err == nil || !strings.Contains(err.Error(), "source face changed") || !strings.Contains(err.Error(), face.String()) {
						t.Fatalf("lost per-face identity error: %v", err)
					}

					continue
				}

				if err != nil {
					t.Fatal(err)
				}

				data, err := fonts.Encode(value)
				if err != nil {
					t.Fatal(err)
				}

				path := filepath.Join(directory, face.PostScriptName+".ttf")

				err = os.WriteFile(path, data, 0o600)
				if err != nil {
					t.Fatal(err)
				}

				data, err = os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}

				reopened, err := fonts.Decode(data)
				if err != nil {
					t.Fatal(err)
				}

				actual, err := metadataFace(reopened)
				if err != nil || actual.PostScriptName != face.PostScriptName || actual.Weight != face.Weight {
					t.Fatalf("export identity: %+v, want %+v: %v", actual, face, err)
				}

				mapping, err := reopened.CharacterMap()
				if err != nil || len(mapping) != 1 || mapping[rune('A'+index)] != 1 {
					t.Fatalf("member %d character map: %v, %v", index, mapping, err)
				}

				outline, err := reopened.Outline(1, nil)
				if err != nil || outline.Bounds().MaxY != float64(200+100*index) {
					t.Fatalf("member %d distinguishing outline: %v", index, err)
				}
			}

			if decompressions != 1 {
				t.Fatalf("decompressed collection %d times, want 1", decompressions)
			}

			var nextBatch Loader

			_, err := nextBatch.Load(faces[3])
			if !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("next batch reused stale container: %v", err)
			}
		})
	}
}

func TestLoaderCollectionErrors(t *testing.T) {
	faces := loaderCollectionFixture(t)
	decompressions := 0

	loader := Loader{
		parseCollection: func(data []byte) (*woff2.CollectionDecoder, error) {
			decompressions++

			return woff2.NewCollectionDecoder(data)
		},
	}

	invalid := faces[0]
	invalid.Index = 4

	_, err := loader.Load(invalid)
	if !errors.Is(err, fonts.ErrInvalid) || !strings.Contains(err.Error(), invalid.String()) {
		t.Fatalf("invalid member index: %v", err)
	}

	_, err = loader.Load(faces[1])
	if err != nil || decompressions != 1 {
		t.Fatalf("invalid index poisoned container: %d decompressions, %v", decompressions, err)
	}

	err = os.WriteFile(faces[0].Path, []byte("wOF2ttcf"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	loader.collections = nil
	decompressions = 0

	for _, face := range faces {
		_, err := loader.Load(face)
		if !errors.Is(err, fonts.ErrInvalid) || !strings.Contains(err.Error(), face.String()) {
			t.Fatalf("lost container error context: %v", err)
		}
	}

	if decompressions != 1 {
		t.Fatalf("retried invalid container %d times", decompressions)
	}
}

func loaderCollectionFixture(t *testing.T) []Face {
	t.Helper()

	styles := []string{"Regular", "Italic", "Bold", "BoldItalic"}
	weights := []uint16{400, 400, 700, 700}
	members := make([]*fonts.Font, len(styles))

	for index, style := range styles {
		outline := fonts.Outline{Segments: []fonts.Segment{
			{Op: fonts.MoveTo},
			{Op: fonts.LineTo, Points: [3]fonts.Vector{{X: 250, Y: float64(200 + 100*index)}}},
			{Op: fonts.LineTo, Points: [3]fonts.Vector{{X: 500}}},
			{Op: fonts.ClosePath},
		}}

		spec := fonts.FontSpec{
			Flavor:     fonts.TrueType,
			UnitsPerEm: 1000,
			Family:     "LoaderFixture",
			Style:      style,
			Weight:     weights[index],
			Glyphs:     []fonts.Outline{{}, outline},
			Advances:   []uint16{500, 600},
			Characters: map[rune]uint16{rune('A' + index): 1},
		}

		value, _, err := fonts.Create(spec)
		if err != nil {
			t.Fatal(err)
		}

		err = value.SetName(6, 0x409, fmt.Sprintf("LoaderFixture-%s", style))
		if err != nil {
			t.Fatal(err)
		}

		members[index] = value
	}

	data, err := woff2.EncodeCollection(&fonts.Collection{Fonts: members})
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "family.woff2")

	err = os.WriteFile(path, data, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	faces, err := readSource(source{Path: path, Index: -1})
	if err != nil {
		t.Fatal(err)
	}

	return faces
}
