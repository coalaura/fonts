package font

import "testing"

func TestCFFUnsignedCounts(t *testing.T) {
	cases := [][]byte{
		{0x80, 0, 0, 0, 1, 1},
		{0xff, 0xff, 0xff, 0xff, 1, 1},
		{0, 0, 0, 1, 4, 0, 0, 0, 1, 0x80, 0, 0, 0},
		{0, 0, 0, 1, 4, 0, 0, 0, 1, 0xff, 0xff, 0xff, 0xff},
	}

	for _, data := range cases {
		_, _, err := cffIndex(data, 0, true)
		if err == nil {
			t.Fatalf("accepted overflowing CFF INDEX: %x", data)
		}
	}
}

func TestExpertCharsetNames(t *testing.T) {
	for offset := 1; offset <= 2; offset++ {
		charset, err := readCharset(nil, offset, 3)
		if err != nil {
			t.Fatal(err)
		}

		if charset[0] != 0 || charset[1] != 1 || charset[2] != uint16(227+offset*2) {
			t.Fatalf("Expert charset %d: %v", offset, charset)
		}
	}
}

func FuzzLayoutBodies(f *testing.F) {
	f.Add(byte(0), []byte{0, 1, 0, 6, 0, 1, 0, 1, 0, 1, 0, 1})
	f.Add(byte(1), []byte{0, 2, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 255, 255, 255, 255})
	f.Add(byte(2), []byte{0, 1, 0, 0, 255, 255})

	f.Fuzz(func(t *testing.T, selector byte, data []byte) {
		if len(data) > 65536 {
			return
		}

		kinds := []string{"SingleSubst", "PairPos", "MarkBasePos", "MarkLigPos", "ChainContextSubst", "LigatureSubst", "ContextPos", "CursivePos", "ReverseChainSingleSubst"}

		reader := layoutBodyReader{
			data:      data,
			remaining: 1 << 20,
		}

		reader.body(kinds[int(selector)%len(kinds)], 0, 0, 0, 0)
	})
}
