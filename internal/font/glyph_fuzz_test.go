package font

import "testing"

func FuzzTrueTypeGlyph(f *testing.F) {
	glyph := TrueTypeGlyph{
		Bounds:    Bounds{XMin: 0, YMin: 0, XMax: 500, YMax: 700},
		EndPoints: []uint16{2},
		Points:    []Point{{X: 0, Y: 0, OnCurve: true}, {X: 250, Y: 700, OnCurve: false}, {X: 500, Y: 0, OnCurve: true}},
	}

	data, err := EncodeGlyph(&glyph)
	if err != nil {
		f.Fatal(err)
	}

	f.Add(data)
	f.Add([]byte{})

	f.Fuzz(func(t *testing.T, data []byte) {
		glyph, err := DecodeGlyph(data, 65535)
		if err != nil {
			return
		}

		encoded, err := EncodeGlyph(glyph)
		if err != nil {
			return
		}

		_, err = DecodeGlyph(encoded, 65535)
		if err != nil {
			t.Fatalf("encoded decoded glyph is invalid: %v", err)
		}
	})
}

func FuzzType2Program(f *testing.F) {
	f.Add([]byte{14}, false)
	f.Add([]byte{139, 139, 21, 239, 239, 5, 14}, false)
	f.Add([]byte{139, 139, 21, 239, 239, 5}, true)

	f.Fuzz(func(t *testing.T, program []byte, cff2 bool) {
		version := 1

		if cff2 {
			version = 2
		}

		font := cffFont{
			version:     version,
			charstrings: [][]byte{program},
			private:     []cffPrivate{{matrix: [6]float64{1, 0, 0, 1, 0, 0}}},
			selection:   []uint16{0},
		}

		_, _ = font.outline(0, nil, 0)
	})
}
