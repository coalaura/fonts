package font

import (
	"encoding/binary"
	"fmt"
	"math"
	"slices"
)

const (
	placementAgreement placementVerification = iota
	placementConflict
	placementBudgetExhausted
)

type placementVerification uint8

// Metric maps and native TrueType placement can disagree. A CFF outline cannot
// preserve both positions; report the conflict before strict conversion returns.
func (operation *metricOperation) conversionMetricLosses(glyph uint16, regions []Region, outline *variableOutline, report *ConversionReport) error {
	if !operation.font.HasTable("glyf") {
		return nil
	}

	err := operation.compositeAdvanceLosses(glyph, regions, report)
	if err != nil {
		return err
	}

	horizontal := operation.font.tables["HVAR"]
	vertical := operation.font.tables["VVAR"]

	checkHorizontal := operation.horizontal != nil && binary.BigEndian.Uint32(horizontal[12:]) != 0 && len(outline.outline.Segments) > 0
	checkOrigin := operation.vertical != nil && binary.BigEndian.Uint32(vertical[20:]) != 0
	checkBearing := operation.vertical != nil && binary.BigEndian.Uint32(vertical[12:]) != 0 && len(operation.verticalMetrics) > 0

	if !checkHorizontal && !checkOrigin && !checkBearing {
		return nil
	}

	regions = slices.Clone(regions)

	for _, variation := range outline.variations {
		regions = appendRegion(regions, variation.region)
	}

	base, err := operation.expandGlyph(glyph, nil, nil, 0)
	if err != nil {
		return err
	}

	var (
		horizontalDeltas []float64
		originDeltas     []float64
		bearingDeltas    []float64
		horizontalBase   float64
		first            float64
		verticalDeltas   [][]float64
	)

	if checkHorizontal {
		horizontalDeltas = make([]float64, len(regions))
		first = base.outline().Segments[0].Points[0].X
		horizontalBase = outline.outline.Segments[0].Points[0].X - first + base.phantoms[0].X
	}

	if checkOrigin {
		originDeltas = make([]float64, len(regions))
	}

	if checkBearing {
		bearingDeltas = make([]float64, len(regions))
	}

	if checkBearing && len(base.points) > 0 {
		verticalDeltas = make([][]float64, len(regions))
	}

	for index, region := range regions {
		varied, expandErr := operation.expandGlyph(glyph, nil, region, 0)
		if expandErr != nil {
			return expandErr
		}

		if checkHorizontal {
			nativeDelta := varied.outline().Segments[0].Points[0].X - first - varied.phantoms[0].X + base.phantoms[0].X
			horizontalDeltas[index] = -nativeDelta

			for _, variation := range outline.variations {
				if regionsEqual(region, variation.region) {
					horizontalDeltas[index] += variation.deltas[0].Points[0].X
				}
			}
		}

		topDelta := varied.phantoms[2].Y - base.phantoms[2].Y

		if checkOrigin {
			mapped, metricErr := metricDelta(vertical, operation.vertical, glyph, 20, region)
			if metricErr != nil {
				return metricErr
			}

			originDeltas[index] = mapped - topDelta
		}

		if checkBearing {
			mapped, metricErr := metricDelta(vertical, operation.vertical, glyph, 12, region)
			if metricErr != nil {
				return metricErr
			}

			bearingDeltas[index] = mapped - topDelta

			if len(base.points) > 0 {
				verticalDeltas[index] = make([]float64, len(base.points))

				for point := range base.points {
					verticalDeltas[index][point] = varied.points[point].Y - base.points[point].Y
				}
			}
		}
	}

	if checkHorizontal && !placementFunctionZero(horizontalBase, regions, horizontalDeltas) {
		report.Losses = append(report.Losses, fmt.Sprintf("glyph %d: conflicting HVAR left side bearing and native outline placement", glyph))
	}

	// TrueType ignores VVAR's origin map. Copying a conflicting map into CFF2
	// activates it and changes the origin, even without any outline change.
	if checkOrigin && !placementFunctionZero(0, regions, originDeltas) {
		report.Losses = append(report.Losses, fmt.Sprintf("glyph %d: conflicting VVAR vertical origin map and TrueType phantom origin", glyph))
	}

	if checkBearing {
		bearingBase := float64(operation.verticalMetrics[glyph].Bearing) - base.phantoms[2].Y

		verification := verticalEnvelopeZero(base, verticalDeltas, regions, bearingBase, bearingDeltas)

		switch verification {
		case placementConflict:
			report.Losses = append(report.Losses, fmt.Sprintf("glyph %d: conflicting VVAR top side bearing and vertical origin envelope", glyph))
		case placementBudgetExhausted:
			report.Losses = append(report.Losses, fmt.Sprintf("glyph %d: could not verify VVAR top side bearing against vertical origin envelope: verification budget exhausted", glyph))
		}
	}

	return nil
}

func (operation *metricOperation) compositeAdvanceLosses(glyph uint16, regions []Region, report *ConversionReport) error {
	if operation.horizontal == nil && operation.vertical == nil {
		return nil
	}

	selected, err := operation.metricComponent(glyph, 0)
	if err != nil || selected == glyph {
		return err
	}

	tags := []Tag{"HVAR", "VVAR"}
	deltas := make([]float64, len(regions))

	for _, tag := range tags {
		store := operation.horizontal
		metrics := operation.metrics
		metric := "advance width"

		if tag == "VVAR" {
			store = operation.vertical
			metrics = operation.verticalMetrics
			metric = "advance height"
		}

		if store == nil || len(metrics) == 0 {
			continue
		}

		data := operation.font.tables[tag]

		for index, region := range regions {
			inherited, metricErr := metricDelta(data, store, selected, 8, region)
			if metricErr != nil {
				return metricErr
			}

			emitted, metricErr := metricDelta(data, store, glyph, 8, region)
			if metricErr != nil {
				return metricErr
			}

			deltas[index] = inherited - emitted
		}

		base := float64(metrics[selected].Advance) - float64(metrics[glyph].Advance)

		if !placementFunctionZero(base, regions, deltas) {
			report.Losses = append(report.Losses, fmt.Sprintf("glyph %d: conflicting %s %s and USE_MY_METRICS component %d", glyph, tag, metric, selected))
		}
	}

	return nil
}

func (operation *metricOperation) metricComponent(glyph uint16, depth int) (uint16, error) {
	if depth > 32 {
		return 0, fmt.Errorf("%w: composite metrics recursion", ErrInvalid)
	}

	native, _, err := operation.nativeGlyph(glyph)
	if err != nil {
		return 0, err
	}

	for _, component := range slices.Backward(native.Components) {
		if component.Flags&0x200 != 0 {
			return operation.metricComponent(component.GlyphID, depth+1)
		}
	}

	return glyph, nil
}

func verticalEnvelopeZero(base *expandedGlyph, deltas [][]float64, regions []Region, bearing float64, bearingDeltas []float64) placementVerification {
	if len(base.points) == 0 {
		return verifyPlacementFunction(bearing, regions, bearingDeltas)
	}

	// Each region scalar is in [0, 1]. Independent coefficient bounds can prove
	// that a fixed upper point dominates without multiplying axis grid sizes.
	// An inconclusive bound still needs the grid, including contour switches.
	upperPoint := false
	bounded := true

	for point, position := range base.points {
		upper := position.Y + bearing
		fixed := math.Abs(upper) < 1e-8

		for index := range regions {
			delta := deltas[index][point] + bearingDeltas[index]
			upper += max(0, delta)
			fixed = fixed && delta == 0
		}

		upperPoint = upperPoint || fixed
		bounded = bounded && upper < 1e-8
	}

	if upperPoint && bounded {
		return placementAgreement
	}

	active := make([]Region, 0, len(regions))

	for index, region := range regions {
		for _, delta := range deltas[index] {
			if delta+bearingDeltas[index] != 0 {
				active = append(active, region)

				break
			}
		}
	}

	if len(active) == 0 {
		maximum := math.Inf(-1)

		for _, point := range base.points {
			maximum = max(maximum, point.Y+bearing)
		}

		if math.Abs(maximum) < 1e-8 {
			return placementAgreement
		}

		return placementConflict
	}

	grid, vertices := placementGrid(active)
	if vertices == 0 {
		return placementBudgetExhausted
	}

	// Corner checks bound every point below the origin-minus-bearing function.
	// In each support cell the gaps are multi-affine and nonnegative. A zero
	// gap at its center requires one point's gap to vanish at every corner,
	// proving equality throughout that cell even when the topmost point changes.
	// Include centers of faces/edges too, and both limits of discontinuities.
	vertices = 1

	for axis, values := range grid {
		previous := values[0].value

		for _, coordinate := range values {
			if coordinate.value > previous {
				grid[axis] = append(grid[axis], placementCoordinate{value: (previous + coordinate.value) / 2})
				previous = coordinate.value
			}
		}

		if len(grid[axis]) > 4096/vertices {
			return placementBudgetExhausted
		}

		vertices *= len(grid[axis])
	}

	coordinates := make([]float64, len(grid))
	sides := make([]int, len(grid))
	positions := make([]float64, len(base.points))

	for vertex := range vertices {
		placementVertex(grid, vertex, coordinates, sides)

		for point, position := range base.points {
			positions[point] = position.Y + bearing
		}

		for index, region := range regions {
			scalar := placementScalar(region, coordinates, sides)

			for point, delta := range deltas[index] {
				positions[point] += (delta + bearingDeltas[index]) * scalar
			}
		}

		if math.Abs(slices.Max(positions)) >= 1e-8 {
			return placementConflict
		}
	}

	return placementAgreement
}

func placementFunctionZero(base float64, regions []Region, deltas []float64) bool {
	return verifyPlacementFunction(base, regions, deltas) == placementAgreement
}

func verifyPlacementFunction(base float64, regions []Region, deltas []float64) placementVerification {
	active := make([]Region, 0, len(regions))

	for index, delta := range deltas {
		if delta != 0 {
			active = append(active, regions[index])
		}
	}

	if len(active) == 0 {
		if math.Abs(base) < 1e-8 {
			return placementAgreement
		}

		return placementConflict
	}

	grid, vertices := placementGrid(active)
	if vertices == 0 {
		return placementBudgetExhausted
	}

	coordinates := make([]float64, len(grid))
	sides := make([]int, len(grid))

	for vertex := range vertices {
		placementVertex(grid, vertex, coordinates, sides)

		value := base

		for index, delta := range deltas {
			if delta != 0 {
				value += delta * placementScalar(regions[index], coordinates, sides)
			}
		}

		if math.Abs(value) >= 1e-8 {
			return placementConflict
		}
	}

	return placementAgreement
}
