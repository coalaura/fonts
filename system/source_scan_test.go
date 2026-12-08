package system

import (
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/coalaura/fonts"
	"github.com/coalaura/fonts/internal/font"
	"github.com/coalaura/fonts/internal/woff2dir"
	"github.com/coalaura/fonts/woff2"
)

func TestWOFF2CollectionScan(t *testing.T) {
	directory := t.TempDir()
	item := fixtureSource(t, directory, "Regular", 400)

	value, err := (Face{Path: item.Path}).Load()
	if err != nil {
		t.Fatal(err)
	}

	// Valid empty names and zero embedded weight require per-record fallbacks.
	err = value.SetTable("name", []byte{0, 0, 0, 0, 0, 6})
	if err != nil {
		t.Fatal(err)
	}

	os2, _ := value.Table("OS/2")
	binary.BigEndian.PutUint16(os2[4:], 0)

	err = value.SetTable("OS/2", os2)
	if err != nil {
		t.Fatal(err)
	}

	members := make([]*fonts.Font, 8)

	for index := range members {
		members[index] = value
	}

	data, err := woff2.EncodeCollection(&fonts.Collection{Fonts: members})
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(directory, "collection.woff2")

	err = os.WriteFile(path, data, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	sources := []source{
		{Path: path, Index: 6, Family: "Native", Style: "Regular", PostScriptName: "Native-Regular", Weight: 400},
		{Path: path, Index: 2, Family: "Native", Style: "Bold", PostScriptName: "Native-Bold", Weight: 700},
	}

	sources = append(sources, sources[0])
	passes := 0

	readMetadata := func(reader io.ReaderAt, size int64) ([]map[font.Tag][]byte, error) {
		passes++

		return woff2dir.ReadCollectionMetadata(reader, size)
	}

	scanner := sourceScanner{readCollectionMetadata: readMetadata}

	faces, err := listScannedSources(t.Context(), sources, &scanner)
	if err != nil || len(faces) != 2 || passes != 1 {
		t.Fatalf("scan: %d faces, %d metadata passes, %v", len(faces), passes, err)
	}

	var loader Loader

	for position, face := range faces {
		expected := sources[1-position]
		if face.Path != expected.Path || face.Index != expected.Index || face.Family != expected.Family || face.Style != expected.Style || face.PostScriptName != expected.PostScriptName || face.Weight != expected.Weight {
			t.Fatalf("lost selected identity or native fallback: %+v, want %+v", face, expected)
		}

		assertFaceExport(t, face)

		_, err := loader.Load(face)
		if err != nil {
			t.Fatalf("cached load lost native metadata fallback: %v", err)
		}
	}

	changed := faces[1]
	changed.nameDigest[0] ^= 1

	_, err = loader.Load(changed)
	if err == nil || !strings.Contains(err.Error(), "changed since discovery") {
		t.Fatalf("cached load skipped embedded name identity: %v", err)
	}

	changed = faces[1]
	changed.embeddedWeight = 500

	_, err = loader.Load(changed)
	if err == nil || !strings.Contains(err.Error(), "changed since discovery") {
		t.Fatalf("cached native fallback hid changed embedded weight: %v", err)
	}

	slices.Reverse(sources)

	scanner = sourceScanner{readCollectionMetadata: readMetadata}

	reversed, err := listScannedSources(t.Context(), sources, &scanner)
	if err != nil || !slices.Equal(faces, reversed) || passes != 2 {
		t.Fatalf("scan ordering or lifetime: %v, %d passes, %v", reversed, passes, err)
	}

	// Replace the collection at the same path; the next scan must see new bytes.
	binary.BigEndian.PutUint16(os2[4:], 500)

	err = value.SetTable("OS/2", os2)
	if err != nil {
		t.Fatal(err)
	}

	data, err = woff2.EncodeCollection(&fonts.Collection{Fonts: members})
	if err != nil {
		t.Fatal(err)
	}

	err = os.WriteFile(path, data, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	updated, err := listSources(t.Context(), sources)
	if err != nil || len(updated) != len(faces) {
		t.Fatalf("replacement scan: %v, %v", updated, err)
	}

	for _, face := range updated {
		if face.Weight != 500 {
			t.Fatalf("scan reused stale metadata: %+v", face)
		}

		assertFaceExport(t, face)
	}

	_, err = faces[0].Load()
	if err == nil || !strings.Contains(err.Error(), "changed since discovery") {
		t.Fatalf("old face accepted replacement: %v", err)
	}

	t.Run("member errors", func(t *testing.T) {
		passes := 0

		scanner := sourceScanner{
			readCollectionMetadata: func(reader io.ReaderAt, size int64) ([]map[font.Tag][]byte, error) {
				passes++

				tables, err := woff2dir.ReadCollectionMetadata(reader, size)
				if err != nil {
					return nil, err
				}

				// Simulate malformed metadata in just one directory member.
				tables[6]["name"] = []byte{0}

				return tables, nil
			},
		}

		items := append(slices.Clone(sources), source{Path: path, Index: 8}, source{Path: path, Index: -2})

		faces, err := listScannedSources(t.Context(), items, &scanner)
		if err != nil || len(faces) != 4 || passes != 1 {
			t.Fatalf("member scan: %d faces, %d metadata passes, %v", len(faces), passes, err)
		}

		for _, face := range faces {
			if face.Index == 2 {
				assertFaceExport(t, face)

				continue
			}

			_, err := face.Load()
			if !errors.Is(err, fonts.ErrInvalid) {
				t.Fatalf("face %d lost metadata/index error: %v", face.Index, err)
			}

			if face.Index == 6 && (face.PostScriptName != "Native-Regular" || face.Weight != 400 || !strings.Contains(err.Error(), "face 6")) {
				t.Fatalf("lost failed member fallback or error context: %+v, %v", face, err)
			}
		}
	})
}

func TestWOFF2CollectionScanErrors(t *testing.T) {
	path := filepath.Join(t.TempDir(), "collection.woff2")

	err := os.WriteFile(path, []byte("wOF2ttcf"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	passes := 0

	scanner := sourceScanner{
		readCollectionMetadata: func(reader io.ReaderAt, size int64) ([]map[font.Tag][]byte, error) {
			passes++

			return nil, fs.ErrPermission
		},
	}

	sources := []source{
		{Path: path, Index: 1, Family: "Second"},
		{Path: path, Index: 0, Family: "First"},
		{Path: path, Index: 2, Family: "Native error", loadError: fs.ErrNotExist},
	}

	faces, err := listScannedSources(t.Context(), sources, &scanner)
	if err != nil || len(faces) != 3 || passes != 1 {
		t.Fatalf("failed scan: %d faces, %d metadata passes, %v", len(faces), passes, err)
	}

	for _, face := range faces {
		expected := error(fs.ErrPermission)

		if face.Index == 2 {
			expected = fs.ErrNotExist
		}

		_, err = face.Load()
		if !errors.Is(err, expected) {
			t.Fatalf("face %d lost its error: %v", face.Index, err)
		}
	}
}
