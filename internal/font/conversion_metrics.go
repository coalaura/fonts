package font

import (
	"encoding/binary"
	"fmt"
	"math"
	"slices"
)

// Metric maps and native TrueType placement can disagree. A CFF outline cannot
// preserve both positions; report the conflict before strict conversion returns.
func (operation *metricOperation) conversionMetricLosses(glyph uint16, regions []Region, outline *variableOutline, report *ConversionReport) error {
	if !operation.font.HasTable("glyf") {
		return nil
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
		topmost          int
		maximum          float64
		inverted         expandedGlyph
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
		maximum = base.points[0].Y
		inverted.points = make([]Vector, len(base.points))
		verticalDeltas = make([][]float64, len(regions))

		for point, position := range base.points {
			inverted.points[point].X = -position.Y

			if position.Y > maximum {
				maximum = position.Y
				topmost = point
			}
		}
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
				bearingDeltas[index] += varied.points[topmost].Y - maximum
				verticalDeltas[index] = make([]float64, len(base.points))

				for point := range base.points {
					verticalDeltas[index][point] = base.points[point].Y - varied.points[point].Y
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
		bearingBase := maximum + float64(operation.verticalMetrics[glyph].Bearing) - base.phantoms[2].Y
		stable := len(base.points) == 0 || horizontalMinimumStable(&inverted, verticalDeltas, regions, topmost)

		if !stable || !placementFunctionZero(bearingBase, regions, bearingDeltas) {
			report.Losses = append(report.Losses, fmt.Sprintf("glyph %d: conflicting VVAR top side bearing and vertical origin envelope", glyph))
		}
	}

	return nil
}

func placementFunctionZero(base float64, regions []Region, deltas []float64) bool {
	active := make([]Region, 0, len(regions))

	for index, delta := range deltas {
		if delta != 0 {
			active = append(active, regions[index])
		}
	}

	if len(active) == 0 {
		return math.Abs(base) < 1e-8
	}

	grid, vertices := placementGrid(active)
	if vertices == 0 {
		return false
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
			return false
		}
	}

	return true
}
