package fonts_test

import (
	"bytes"
	"io"
	"testing"

	"github.com/coalaura/fonts"
)

func BenchmarkReadMetadata(b *testing.B) {
	fixtures := metadataFixtures(b)
	fixtures = append(fixtures, metadataFixture{name: "WOFF2-early", data: orderedMetadataWOFF2(b, true)})
	fixtures = append(fixtures, metadataFixture{name: "WOFF2-late", data: orderedMetadataWOFF2(b, false)})

	for _, fixture := range fixtures {
		b.Run(fixture.name, func(b *testing.B) {
			b.Run("metadata", func(b *testing.B) {
				reader := &metadataCountingReader{reader: bytes.NewReader(fixture.data)}

				b.ReportAllocs()

				for b.Loop() {
					_, err := fonts.ReadMetadata(reader, int64(len(fixture.data)))
					if err != nil {
						b.Fatal(err)
					}
				}

				b.ReportMetric(float64(reader.bytes)/float64(b.N), "read-B/op")
			})

			b.Run("full", func(b *testing.B) {
				reader := &metadataCountingReader{reader: bytes.NewReader(fixture.data)}

				b.ReportAllocs()

				for b.Loop() {
					value, err := fonts.Read(io.NewSectionReader(reader, 0, int64(len(fixture.data))))
					if err != nil {
						b.Fatal(err)
					}

					_, err = value.Info()
					if err != nil {
						b.Fatal(err)
					}

					_, err = value.Variations()
					if err != nil {
						b.Fatal(err)
					}
				}

				b.ReportMetric(float64(reader.bytes)/float64(b.N), "read-B/op")
			})
		})
	}
}
