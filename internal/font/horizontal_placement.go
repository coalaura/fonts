package font

import (
	"encoding/binary"
	"fmt"
	"math"
	"slices"
)

// An explicit LSB map places the outline relative to its combined minimum,
// which is a piecewise linear envelope, not the sum of regional minima.
func (operation *metricOperation) correctHorizontalPlacement(glyph uint16, regions []Region, outline *variableOutline) error {
	data := operation.font.tables["HVAR"]
	if operation.horizontal == nil || binary.BigEndian.Uint32(data[12:]) == 0 || len(regions) == 0 {
		return nil
	}

	base, err := operation.expandGlyph(glyph, nil, nil, 0)
	if err != nil || len(base.points) == 0 {
		return err
	}

	minimum := horizontalMinimum(base)
	deltas := make([][]float64, len(regions))
	minima := make([]float64, len(regions))
	leftmost := 0

	for index, point := range base.points {
		if point.X == minimum {
			leftmost = index

			break
		}
	}

	for index, region := range regions {
		varied, expandErr := operation.expandGlyph(glyph, nil, region, 0)
		if expandErr != nil {
			return expandErr
		}

		minima[index] = horizontalMinimum(varied) - minimum
		deltas[index] = make([]float64, len(base.points))

		for point := range base.points {
			deltas[index][point] = varied.points[point].X - base.points[point].X
		}
	}

	stable := true

	for point := range base.points {
		difference := base.points[point].X - minimum

		for _, delta := range deltas {
			difference += min(0, delta[point]-delta[leftmost])
		}

		stable = stable && difference >= 0
	}

	if stable {
		return nil
	}

	axis := -1
	knots := []float64{-1, 0, 1}

	for index, region := range regions {
		uniform := true

		for _, delta := range deltas[index] {
			uniform = uniform && delta == deltas[index][leftmost]
		}

		if uniform {
			continue
		}

		for axisIndex, support := range region {
			if support.Peak == 0 {
				continue
			}

			if axis != -1 && axis != axisIndex {
				return fmt.Errorf("%w: multi-axis horizontal minimum envelope", ErrUnrepresentable)
			}

			axis = axisIndex
			knots = append(knots, support.Start, support.Peak, support.End)
		}
	}

	if axis == -1 {
		return nil
	}

	slices.Sort(knots)
	knots = slices.Compact(knots)

	coordinates := make([]float64, len(regions[0]))
	left := make([]float64, len(base.points))
	right := make([]float64, len(base.points))
	breaks := append([]float64(nil), knots...)

	for interval := 1; interval < len(knots); interval++ {
		start := knots[interval-1]
		end := knots[interval]

		coordinates[axis] = start

		horizontalPositions(left, base, deltas, regions, coordinates)

		coordinates[axis] = end

		horizontalPositions(right, base, deltas, regions, coordinates)

		// Walk the lower envelope of affine point trajectories in this interval.
		fraction := 0.0

		for fraction < 1 {
			active := 0

			for point := 1; point < len(left); point++ {
				value := left[point] + fraction*(right[point]-left[point])
				current := left[active] + fraction*(right[active]-left[active])

				if value < current-1e-8 || (math.Abs(value-current) < 1e-8 && right[point]-left[point] < right[active]-left[active]) {
					active = point
				}
			}

			next := 1.0

			for point := range left {
				slope := (right[active] - left[active]) - (right[point] - left[point])
				if slope <= 0 {
					continue
				}

				crossing := (left[point] - left[active]) / slope
				if crossing > fraction+1e-10 && crossing < next {
					next = crossing
				}
			}

			if next < 1 {
				knot := start + next*(end-start)
				if math.Abs(knot*16384-math.Round(knot*16384)) > 1e-8 {
					return fmt.Errorf("%w: horizontal minimum breakpoint is not F2DOT14", ErrUnrepresentable)
				}

				breaks = append(breaks, math.Round(knot*16384)/16384)
				if len(breaks) > 4095 {
					return ErrLimit
				}
			}

			fraction = next
		}
	}

	slices.Sort(breaks)
	breaks = slices.Compact(breaks)

	for index, knot := range breaks {
		if knot == 0 {
			continue
		}

		coordinates[axis] = knot
		horizontalPositions(left, base, deltas, regions, coordinates)
		predicted := minimum

		for region, delta := range minima {
			predicted += delta * regions[region].Scalar(coordinates)
		}

		correction := predicted - slices.Min(left)
		if math.Abs(correction) < 1e-8 {
			continue
		}

		support := RegionAxis{Start: knot, Peak: knot, End: knot}

		if index > 0 {
			support.Start = breaks[index-1]
		}

		if index+1 < len(breaks) {
			support.End = breaks[index+1]
		}

		region := make(Region, len(coordinates))
		region[axis] = support
		variation := outlineVariation{region: region, deltas: make([]Segment, len(outline.outline.Segments))}

		for segment, original := range outline.outline.Segments {
			variation.deltas[segment].Op = original.Op
		}

		translated := Outline{Segments: variation.deltas}
		translateOutline(&translated, Vector{X: correction})
		outline.variations = append(outline.variations, variation)
	}

	return nil
}

func horizontalPositions(destination []float64, base *expandedGlyph, deltas [][]float64, regions []Region, coordinates []float64) {
	for point := range destination {
		destination[point] = base.points[point].X
	}

	for index, region := range regions {
		scalar := region.Scalar(coordinates)

		for point, delta := range deltas[index] {
			destination[point] += delta * scalar
		}
	}
}
