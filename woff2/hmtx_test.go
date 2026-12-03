package woff2

import (
	"bytes"
	"encoding/binary"
	"os"
	"strconv"
	"testing"

	"github.com/coalaura/fonts/internal/font"
	"github.com/coalaura/fonts/internal/sfnt"
)

func TestReconstructHmtx(t *testing.T) {
	data, err := os.ReadFile("../testdata/source-serif-4/SourceSerif4-Regular.ttf")
	if err != nil {
		t.Fatal(err)
	}

	value, err := sfnt.Decode(data)
	if err != nil {
		t.Fatal(err)
	}

	metrics, err := value.Metrics(false)
	if err != nil {
		t.Fatal(err)
	}

	tags := []font.Tag{"head", "hhea", "maxp", "glyf", "loca"}
	tables := make(map[font.Tag][]byte, len(tags))

	for _, tag := range tags {
		tables[tag], _ = value.Table(tag)
	}

	count := len(metrics) - 1
	binary.BigEndian.PutUint16(tables["hhea"][34:], uint16(count))
	expected := make([]byte, 0, count*4+2)

	for index, metric := range metrics {
		if index < count {
			expected = binary.BigEndian.AppendUint16(expected, metric.Advance)
		}

		expected = binary.BigEndian.AppendUint16(expected, uint16(metric.Bearing))
	}

	for flags := byte(1); flags <= 3; flags++ {
		t.Run(strconv.Itoa(int(flags)), func(t *testing.T) {
			transformed := make([]byte, 1, 1+len(metrics)*4)
			transformed[0] = flags

			for _, metric := range metrics[:count] {
				transformed = binary.BigEndian.AppendUint16(transformed, metric.Advance)
			}

			if flags&1 == 0 {
				for _, metric := range metrics[:count] {
					transformed = binary.BigEndian.AppendUint16(transformed, uint16(metric.Bearing))
				}
			}

			if flags&2 == 0 {
				for _, metric := range metrics[count:] {
					transformed = binary.BigEndian.AppendUint16(transformed, uint16(metric.Bearing))
				}
			}

			actual, err := reconstructHmtx(transformed, tables)
			if err != nil || !bytes.Equal(actual, expected) {
				t.Fatalf("reconstruct hmtx: %v", err)
			}

			_, err = reconstructHmtx(transformed[:len(transformed)-1], tables)
			if err == nil {
				t.Fatal("accepted truncated transform")
			}

			_, err = reconstructHmtx(append(transformed, 0), tables)
			if err == nil {
				t.Fatal("accepted trailing data")
			}
		})
	}

	invalid := [][]byte{nil, {0}, {4}, {255}}

	for _, data := range invalid {
		_, err = reconstructHmtx(data, tables)
		if err == nil {
			t.Fatal("accepted invalid transform flags")
		}
	}
}
