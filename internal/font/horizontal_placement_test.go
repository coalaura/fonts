package font

import "testing"

func TestDuplicateRegionContributions(t *testing.T) {
	region := Region{{Start: 0, Peak: 1, End: 1}}

	outline := variableOutline{
		outline: Outline{Segments: []Segment{
			{Op: MoveTo, Points: [3]Vector{{X: 50}}},
			{Op: LineTo, Points: [3]Vector{{X: 150}}},
			{Op: ClosePath},
		}},
	}

	translations := []float64{20, 30}

	for _, translation := range translations {
		variation := outlineVariation{
			region: region,
			deltas: []Segment{
				{Op: MoveTo, Points: [3]Vector{{X: translation}}},
				{Op: LineTo, Points: [3]Vector{{X: translation}}},
				{Op: ClosePath},
			},
		}

		outline.variations = append(outline.variations, variation)
	}

	program, err := encodeCharstring(outline, true, 0, 700)
	if err != nil {
		t.Fatal(err)
	}

	store := &variationStore{
		regions: []Region{region, region},
		data: []variationData{
			{indices: []uint16{0, 1}, deltas: [][]int32{{40, 60}}},
		},
	}

	operation := &metricOperation{
		font:       &Font{tables: map[Tag][]byte{"HVAR": make([]byte, 20)}},
		horizontal: store,
		cff: &cffFont{
			version:     2,
			charstrings: [][]byte{program},
			private:     []cffPrivate{{matrix: [6]float64{1, 0, 0, 1, 0, 0}}},
			selection:   []uint16{0},
			store:       store,
		},
	}

	converted, err := operation.variableOutline(0, store.regions)
	if err != nil {
		t.Fatal(err)
	}

	if len(converted.variations) != 1 {
		t.Fatalf("duplicate output contributions: %d", len(converted.variations))
	}

	variation := &converted.variations[0]
	if variation.deltas[0].Points[0].X != 50 || variation.phantoms[1].X != 100 {
		t.Fatalf("outline or advance applied more than once: %+v", variation)
	}

	variation.phantoms[2].Y = 100
	variation.phantoms[3].Y = -100

	err = converted.addHorizontalCorrection(0, 1, region[0], 25)
	if err != nil {
		t.Fatal(err)
	}

	if len(converted.variations) != 1 || variation.deltas[0].Points[0].X != 75 || variation.phantoms[2].Y-variation.phantoms[3].Y != 200 {
		t.Fatalf("correction replaced existing contributions: %+v", converted.variations)
	}

	encoded, err := encodeMetricVariations(operation, []variableOutline{*converted}, 1, false)
	if err != nil {
		t.Fatal(err)
	}

	result := &Font{tables: map[Tag][]byte{"HVAR": encoded}}

	metrics, err := result.metricStore("HVAR")
	if err != nil {
		t.Fatal(err)
	}

	advance, err := metricDelta(encoded, metrics, 0, 8, region)
	if err != nil {
		t.Fatal(err)
	}

	if len(metrics.regions) != 1 || advance != 100 {
		t.Fatalf("duplicate metric regions: %d, advance: %g", len(metrics.regions), advance)
	}
}
