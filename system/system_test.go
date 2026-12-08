package system

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/coalaura/fonts"
	"github.com/coalaura/fonts/woff2"
)

type lookupCase struct {
	name       string
	query      Query
	postscript string
	wantError  error
}

func TestLookupFixtures(t *testing.T) {
	directory := t.TempDir()

	regular := fixtureSource(t, directory, "Regular", 400)
	bold := fixtureSource(t, directory, "Bold", 700)
	italic := fixtureSource(t, directory, "Italic", 400)

	sources := []source{bold, regular, italic, regular}

	faces, err := listSources(t.Context(), sources)
	if err != nil {
		t.Fatal(err)
	}

	if len(faces) != 3 || faces[0].Style != "Bold" || faces[1].Style != "Italic" || faces[2].Style != "Regular" {
		t.Fatalf("unordered or duplicate faces: %v", faces)
	}

	reversed := []source{regular, italic, bold}

	again, err := listSources(t.Context(), reversed)
	if err != nil || !slices.Equal(faces, again) {
		t.Fatalf("order depends on backend: %v, %v", again, err)
	}

	cases := []lookupCase{
		{name: "exact", query: Query{PostScriptName: "DiscoveryFixture-Bold"}, postscript: "DiscoveryFixture-Bold"},
		{name: "auto exact", query: Query{Name: "DiscoveryFixture-Regular"}, postscript: "DiscoveryFixture-Regular"},
		{name: "ambiguous", query: Query{Family: "DiscoveryFixture"}, wantError: ErrAmbiguous},
		{name: "weight ambiguous", query: Query{Family: "DiscoveryFixture", Weight: 400}, wantError: ErrAmbiguous},
		{name: "missing", query: Query{Name: "Not Installed"}, wantError: ErrNotFound},
		{name: "style", query: Query{Family: "discoveryfixture", Style: "italic"}, postscript: "DiscoveryFixture-Italic"},
		{name: "weight", query: Query{Name: "DiscoveryFixture", Weight: 700}, postscript: "DiscoveryFixture-Bold"},
		{name: "both", query: Query{Family: "DiscoveryFixture", Style: "Regular", Weight: 400}, postscript: "DiscoveryFixture-Regular"},
		{name: "no style substitution", query: Query{Family: "DiscoveryFixture", Style: "Oblique"}, wantError: ErrNotFound},
		{name: "no weight substitution", query: Query{Family: "DiscoveryFixture", Weight: 600}, wantError: ErrNotFound},
		{name: "exact filtered", query: Query{PostScriptName: "DiscoveryFixture-Bold", Style: "Regular"}, wantError: ErrNotFound},
		{name: "postscript case", query: Query{PostScriptName: "discoveryfixture-bold"}, wantError: ErrNotFound},
	}

	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			face, err := find(faces, item.query)
			if !errors.Is(err, item.wantError) {
				t.Fatalf("find: %v, want %v", err, item.wantError)
			}

			if item.wantError != nil {
				if errors.Is(err, ErrAmbiguous) {
					var ambiguous *AmbiguousError

					if !errors.As(err, &ambiguous) || len(ambiguous.Faces) < 2 || !strings.Contains(err.Error(), ambiguous.Faces[0].Path) {
						t.Fatalf("missing ambiguity candidates: %v", err)
					}
				}

				return
			}

			if face.PostScriptName != item.postscript {
				t.Fatalf("selected %v", face)
			}

			value, err := face.Load()
			if err != nil {
				t.Fatal(err)
			}

			info, err := value.Info()
			if err != nil || info.Family != face.Family || info.Subfamily != face.Style || info.Weight != face.Weight {
				t.Fatalf("changed identity: %v, %v", info, err)
			}
		})
	}
}

func TestMetadataDoesNotDecodeOutlines(t *testing.T) {
	item := fixtureSource(t, t.TempDir(), "Regular", 400)

	data, err := os.ReadFile(item.Path)
	if err != nil {
		t.Fatal(err)
	}

	count := int(binary.BigEndian.Uint16(data[4:]))

	for index := range count {
		record := data[12+index*16:]
		if string(record[:4]) == "glyf" {
			binary.BigEndian.PutUint32(record[8:], uint32(len(data)+100))
		}
	}

	err = os.WriteFile(item.Path, data, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	faces, err := listSources(t.Context(), []source{item})
	if err != nil || len(faces) != 1 || faces[0].loadError != nil || faces[0].PostScriptName != "DiscoveryFixture-Regular" {
		t.Fatalf("outline corruption affected metadata: %v, %v", faces, err)
	}

	face, err := find(faces, Query{Name: "DiscoveryFixture-Regular"})
	if err != nil {
		t.Fatal(err)
	}

	_, err = face.Load()
	if err == nil || !strings.Contains(err.Error(), face.PostScriptName) || !strings.Contains(err.Error(), face.Path) {
		t.Fatalf("load must identify the broken source: %v", err)
	}
}

func TestCollectionMemberMetadataAndLoading(t *testing.T) {
	directory := t.TempDir()

	first := fixtureSource(t, directory, "Regular", 400)
	second := fixtureSource(t, directory, "Bold", 700)

	firstFont, err := (Face{Path: first.Path}).Load()
	if err != nil {
		t.Fatal(err)
	}

	secondFont, err := (Face{Path: second.Path}).Load()
	if err != nil {
		t.Fatal(err)
	}

	data, err := fonts.EncodeCollection(&fonts.Collection{Fonts: []*fonts.Font{firstFont, secondFont}})
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(directory, "fixture.ttc")

	err = os.WriteFile(path, data, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	faces, err := listSources(t.Context(), []source{{Path: path, Index: -1}})
	if err != nil || len(faces) != 2 {
		t.Fatalf("collection metadata: %v, %v", faces, err)
	}

	face, err := find(faces, Query{PostScriptName: "DiscoveryFixture-Bold"})
	if err != nil || face.Index != 1 || face.Path != path {
		t.Fatalf("lost collection identity: %v, %v", face, err)
	}

	// An invalid first member must not prevent loading the selected second one.
	firstOffset := binary.BigEndian.Uint32(data[12:])
	binary.BigEndian.PutUint32(data[firstOffset:], 0)

	err = os.WriteFile(path, data, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	_, err = face.Load()
	if err != nil {
		t.Fatal(err)
	}

	// Repeat discovery after corruption, keeping the healthy member's real index.
	broken := source{Path: path, Index: 0, Family: "DiscoveryFixture", Style: "Regular", PostScriptName: "DiscoveryFixture-Regular"}
	failingSources := [][]source{{{Path: path, Index: -1}}, {broken, {Path: path, Index: 1}}}

	for _, sources := range failingSources {
		faces, err = listSources(t.Context(), sources)
		if err != nil || len(faces) != 2 {
			t.Fatalf("failed sibling discarded collection: %v, %v", faces, err)
		}

		face, err = find(faces, Query{PostScriptName: "DiscoveryFixture-Bold"})
		if err != nil || face.Index != 1 {
			t.Fatalf("healthy sibling lost: %v, %v", face, err)
		}

		assertFaceExport(t, face)
	}

	failed, err := find(faces, Query{PostScriptName: broken.PostScriptName})
	if err != nil {
		t.Fatal(err)
	}

	_, err = failed.Load()
	if err == nil || !strings.Contains(err.Error(), "face 0") || !strings.Contains(err.Error(), broken.PostScriptName) {
		t.Fatalf("lost specific member failure: %v", err)
	}
}

func TestWOFF2CollectionSources(t *testing.T) {
	directory := t.TempDir()

	items := []source{fixtureSource(t, directory, "Regular", 400), fixtureSource(t, directory, "Bold", 700)}
	members := make([]*fonts.Font, 0, len(items))

	for _, item := range items {
		value, err := (Face{Path: item.Path}).Load()
		if err != nil {
			t.Fatal(err)
		}

		members = append(members, value)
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

	indices := []int{-1, 0, 1}
	names := []string{"DiscoveryFixture-Regular", "DiscoveryFixture-Bold"}
	weights := []uint16{400, 700}

	for _, index := range indices {
		faces, err := readSource(source{Path: path, Index: index})
		if err != nil {
			t.Fatal(err)
		}

		count := 1

		if index == -1 {
			count = 2
		}

		if len(faces) != count {
			t.Fatalf("index %d: got %d members, want %d", index, len(faces), count)
		}

		for position, face := range faces {
			expected := index

			if index == -1 {
				expected = position
			}

			if face.Index != expected || face.PostScriptName != names[expected] || face.Weight != weights[expected] {
				t.Fatalf("wrong WOFF2 member: %+v", face)
			}

			assertFaceExport(t, face)
		}
	}

	invalidIndices := []int{-2, 2, int(^uint(0) >> 1)}

	for _, index := range invalidIndices {
		_, err = readSource(source{Path: path, Index: index})
		if !errors.Is(err, fonts.ErrInvalid) {
			t.Fatalf("invalid WOFF2 index %d: %v", index, err)
		}
	}
}

func TestNativeNameFallback(t *testing.T) {
	item := fixtureSource(t, t.TempDir(), "Regular", 400)

	value, err := (Face{Path: item.Path}).Load()
	if err != nil {
		t.Fatal(err)
	}

	// A Macintosh Roman name table: the file reader retains these bytes but
	// intentionally does not decode this platform's text encoding.
	texts := []string{"NativeFamily", "NativeStyle", "NativeFamily-NativeStyle"}
	ids := []uint16{1, 2, 6}

	names := make([]byte, 6+12*len(texts))
	binary.BigEndian.PutUint16(names[2:], uint16(len(texts)))
	binary.BigEndian.PutUint16(names[4:], uint16(len(names)))

	storage := len(names)

	for index, text := range texts {
		record := names[6+12*index:]
		binary.BigEndian.PutUint16(record, 1)
		binary.BigEndian.PutUint16(record[6:], ids[index])
		binary.BigEndian.PutUint16(record[8:], uint16(len(text)))
		binary.BigEndian.PutUint16(record[10:], uint16(len(names)-storage))

		names = append(names, text...)
	}

	err = value.SetTable("name", names)
	if err != nil {
		t.Fatal(err)
	}

	data, err := fonts.Encode(value)
	if err != nil {
		t.Fatal(err)
	}

	err = os.WriteFile(item.Path, data, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	item.Family = texts[0]
	item.Style = texts[1]
	item.PostScriptName = texts[2]

	faces, err := listSources(t.Context(), []source{item})
	if err != nil || len(faces) != 1 {
		t.Fatalf("native fallback: %v, %v", faces, err)
	}

	face, err := find(faces, Query{Family: item.Family, Style: item.Style, Weight: 400})
	if err != nil || face.PostScriptName != item.PostScriptName {
		t.Fatalf("native names lost: %v, %v", face, err)
	}

	assertFaceExport(t, face)

	// An equally undecodable replacement must not compare equal just because
	// the OS descriptor still supplies the same display names.
	names[len(names)-1] ^= 1

	err = value.SetTable("name", names)
	if err != nil {
		t.Fatal(err)
	}

	data, err = fonts.Encode(value)
	if err != nil {
		t.Fatal(err)
	}

	err = os.WriteFile(item.Path, data, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	_, err = face.Load()
	if err == nil || !strings.Contains(err.Error(), "changed since discovery") {
		t.Fatalf("native fallback hid source replacement: %v", err)
	}
}

func TestNativeWeightFallback(t *testing.T) {
	item := fixtureSource(t, t.TempDir(), "Regular", 400)
	item.Weight = 400

	value, err := (Face{Path: item.Path}).Load()
	if err != nil {
		t.Fatal(err)
	}

	os2, _ := value.Table("OS/2")
	binary.BigEndian.PutUint16(os2[4:], 0)

	err = value.SetTable("OS/2", os2)
	if err != nil {
		t.Fatal(err)
	}

	data, err := fonts.Encode(value)
	if err != nil {
		t.Fatal(err)
	}

	err = os.WriteFile(item.Path, data, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	faces, err := listSources(t.Context(), []source{item})
	if err != nil || len(faces) != 1 || faces[0].Weight != 400 {
		t.Fatalf("native weight fallback: %v, %v", faces, err)
	}

	assertFaceExport(t, faces[0])

	// Even replacing zero with the native fallback value changes the source.
	weights := []uint16{400, 700}

	for _, weight := range weights {
		binary.BigEndian.PutUint16(os2[4:], weight)

		err = value.SetTable("OS/2", os2)
		if err != nil {
			t.Fatal(err)
		}

		data, err = fonts.Encode(value)
		if err != nil {
			t.Fatal(err)
		}

		err = os.WriteFile(item.Path, data, 0o600)
		if err != nil {
			t.Fatal(err)
		}

		_, err = faces[0].Load()
		if err == nil || !strings.Contains(err.Error(), "changed since discovery") {
			t.Fatalf("native fallback hid changed weight %d: %v", weight, err)
		}
	}
}

func TestUnresolvedNativeSources(t *testing.T) {
	healthy := fixtureSource(t, t.TempDir(), "Regular", 400)
	failure := errors.New("backing file resolver failed")

	sources := []source{
		{Family: "Unavailable", PostScriptName: "Unavailable-One", Index: -1, loadError: failure},
		{Family: "Unavailable", PostScriptName: "Unavailable-Two", Index: -1, loadError: failure},
		healthy,
	}

	faces, err := listSources(t.Context(), sources)
	if err != nil || len(faces) != 3 {
		t.Fatalf("unresolved native faces lost: %v, %v", faces, err)
	}

	names := []string{"Unavailable-One", "Unavailable-Two"}

	for _, name := range names {
		face, err := find(faces, Query{PostScriptName: name})
		if err != nil {
			t.Fatal(err)
		}

		_, err = face.Load()
		if !errors.Is(err, failure) || !strings.Contains(err.Error(), name) {
			t.Fatalf("resolver error lost: %v", err)
		}
	}

	face, err := find(faces, Query{PostScriptName: "DiscoveryFixture-Regular"})
	if err != nil {
		t.Fatal(err)
	}

	assertFaceExport(t, face)
}

func TestUnavailableSourceAndReplacement(t *testing.T) {
	item := fixtureSource(t, t.TempDir(), "Regular", 400)

	faces, err := listSources(t.Context(), []source{item})
	if err != nil {
		t.Fatal(err)
	}

	face := faces[0]
	face.PostScriptName = "ReplacedName"

	_, err = face.Load()
	if err == nil || !strings.Contains(err.Error(), "changed since discovery") {
		t.Fatalf("identity replacement not detected: %v", err)
	}

	err = os.Remove(item.Path)
	if err != nil {
		t.Fatal(err)
	}

	item.Family = "Unavailable"
	item.PostScriptName = "Unavailable-Regular"

	faces, err = listSources(t.Context(), []source{item})

	if err != nil || len(faces) != 1 || faces[0].Family != item.Family {
		t.Fatalf("unreadable font dropped: %v, %v", faces, err)
	}

	_, err = faces[0].Load()
	if err == nil || !strings.Contains(err.Error(), item.PostScriptName) || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unreadable font error: %v", err)
	}
}

func TestCanceledDiscovery(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := List(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestNativeDiscovery(t *testing.T) {
	if os.Getenv("FONTS_NATIVE_TEST") != "1" {
		t.Skip("set FONTS_NATIVE_TEST=1 for the platform discovery smoke test")
	}

	faces, err := List(t.Context())
	if err != nil || len(faces) == 0 {
		t.Fatalf("native discovery: %d faces, %v", len(faces), err)
	}

	if runtime.GOOS == "darwin" {
		face, err := Find(t.Context(), Query{PostScriptName: "HelveticaNeue-Light"})
		if err != nil {
			t.Fatal(err)
		}

		if face.Family != "Helvetica Neue" || face.PostScriptName != "HelveticaNeue-Light" || face.Style != "Light" || face.Weight != 300 {
			t.Fatalf("wrong Core Text identity: %+v", face)
		}

		data, err := os.ReadFile(face.Path)
		if err != nil || len(data) < 4 || string(data[:4]) != "ttcf" {
			t.Fatalf("known installed face is not a readable TTC: %s, %v", face, err)
		}

		value, err := face.Load()
		if err != nil {
			t.Fatal(err)
		}

		actual, err := metadataFace(value)
		if err != nil || actual.PostScriptName != "HelveticaNeue-Light" || actual.Style != "Light" || actual.Weight != 300 {
			t.Fatalf("wrong installed TTC identity: %v, %v", actual, err)
		}

		assertFaceExport(t, face)

		t.Logf("exported and reopened known installed TTC member: %s", face)
	}

	for index, face := range faces {
		if index > 0 && compareFaces(faces[index-1], face) > 0 {
			t.Fatal("native listing is not sorted")
		}

		if face.PostScriptName == "" {
			continue
		}

		selected, err := Find(t.Context(), Query{PostScriptName: face.PostScriptName})
		if errors.Is(err, ErrAmbiguous) {
			continue
		}

		if err != nil {
			t.Fatal(err)
		}

		value, err := selected.Load()
		if err != nil {
			t.Log(err)

			continue
		}

		if value.GlyphCount() == 0 || selected.Path != face.Path || selected.Index != face.Index {
			t.Fatal("native source identity or glyphs lost")
		}

		t.Logf("discovered %d faces; loaded %s", len(faces), selected.String())

		return
	}

	t.Fatal("no uniquely identifiable native face could be loaded")
}

func fixtureSource(t *testing.T, directory, style string, weight uint16) source {
	t.Helper()

	spec := fonts.FontSpec{
		Flavor:     fonts.TrueType,
		UnitsPerEm: 1000,
		Family:     "DiscoveryFixture",
		Style:      style,
		Weight:     weight,
		Glyphs:     []fonts.Outline{{}, {}},
		Advances:   []uint16{500, 600},
		Characters: map[rune]uint16{'A': 1},
	}

	value, _, err := fonts.Create(spec)
	if err != nil {
		t.Fatal(err)
	}

	data, err := fonts.Encode(value)
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(directory, style+".ttf")

	err = os.WriteFile(path, data, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	return source{Path: path}
}

func assertFaceExport(t *testing.T, face Face) {
	t.Helper()

	value, err := face.Load()
	if err != nil {
		t.Fatal(err)
	}

	data, err := fonts.Encode(value)
	if err != nil {
		t.Fatal(err)
	}

	reopened, err := fonts.Decode(data)
	if err != nil {
		t.Fatal(err)
	}

	before, err := metadataFace(value)
	if err != nil {
		t.Fatal(err)
	}

	after, err := metadataFace(reopened)
	if err != nil || before != after || value.GlyphCount() != reopened.GlyphCount() {
		t.Fatalf("export identity changed: %v, %v, %v", before, after, err)
	}

	beforeInfo, err := value.Info()
	if err != nil {
		t.Fatal(err)
	}

	afterInfo, err := reopened.Info()
	if err != nil || !reflect.DeepEqual(beforeInfo, afterInfo) {
		t.Fatalf("embedded export metadata changed: %v, %v, %v", beforeInfo, afterInfo, err)
	}

	beforeNames, err := value.Names()
	if err != nil {
		t.Fatal(err)
	}

	afterNames, err := reopened.Names()
	if err != nil || !reflect.DeepEqual(beforeNames, afterNames) {
		t.Fatalf("embedded export names changed: %v", err)
	}

	beforeMap, err := value.CharacterMap()
	if err != nil {
		t.Fatal(err)
	}

	afterMap, err := reopened.CharacterMap()
	if err != nil || !reflect.DeepEqual(beforeMap, afterMap) {
		t.Fatalf("export character mapping changed: %v", err)
	}

	for glyphID := range value.GlyphCount() {
		beforeGlyph, err := value.Outline(uint16(glyphID), nil)
		if err != nil {
			t.Fatal(err)
		}

		afterGlyph, err := reopened.Outline(uint16(glyphID), nil)
		if err != nil || !reflect.DeepEqual(beforeGlyph, afterGlyph) {
			t.Fatalf("export glyph %d changed: %v", glyphID, err)
		}
	}
}
