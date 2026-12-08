package system

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/coalaura/fonts"
	"github.com/coalaura/fonts/woff2"
)

func BenchmarkListWOFF2Collection(b *testing.B) {
	data, err := os.ReadFile("../testdata/source-serif-4/SourceSerif4Variable-Roman.ttf")
	if err != nil {
		b.Fatal(err)
	}

	value, err := fonts.Decode(data)
	if err != nil {
		b.Fatal(err)
	}

	members := make([]*fonts.Font, 8)

	for index := range members {
		members[index] = value
	}

	data, err = woff2.EncodeCollection(&fonts.Collection{Fonts: members})
	if err != nil {
		b.Fatal(err)
	}

	path := filepath.Join(b.TempDir(), "eight-faces.woff2")

	err = os.WriteFile(path, data, 0o600)
	if err != nil {
		b.Fatal(err)
	}

	sources := make([]source, len(members))

	for index := range sources {
		sources[index] = source{Path: path, Index: index}
	}

	b.ReportAllocs()

	for b.Loop() {
		faces, err := listSources(b.Context(), sources)
		if err != nil || len(faces) != len(sources) {
			b.Fatalf("collection scan: %d faces, %v", len(faces), err)
		}

		for _, face := range faces {
			if face.loadError != nil {
				b.Fatal(face.loadError)
			}
		}
	}
}
