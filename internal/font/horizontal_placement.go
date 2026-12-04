package font

import (
	"encoding/binary"
	"fmt"
	"math"
	"slices"
)

type placementCoordinate struct {
	value float64
	side  int
}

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

	if stable || horizontalMinimumStable(base, deltas, regions, leftmost) {
		// Isolated region evaluations can have a different minimum even when
		// this point stays leftmost at every reachable variation coordinate.
		for index, region := range regions {
			outline.translateVariation(region, minima[index]-deltas[index][leftmost])
		}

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
	sides := make([]int, len(coordinates))
	left := make([]float64, len(base.points))
	right := make([]float64, len(base.points))
	breaks := append([]float64(nil), knots...)

	for interval := 1; interval < len(knots); interval++ {
		start := knots[interval-1]
		end := knots[interval]

		coordinates[axis] = start
		sides[axis] = 1

		horizontalPositions(left, base, deltas, regions, coordinates, sides)

		coordinates[axis] = end
		sides[axis] = -1

		horizontalPositions(right, base, deltas, regions, coordinates, sides)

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
		coordinates[axis] = knot
		corrections := [3]float64{}

		for side := -1; side <= 1; side++ {
			sides[axis] = side
			horizontalPositions(left, base, deltas, regions, coordinates, sides)
			predicted := minimum

			for region, delta := range minima {
				predicted += delta * placementScalar(regions[region], coordinates, sides)
			}

			corrections[side+1] = predicted - slices.Min(left)
		}

		before := corrections[0]
		exact := corrections[1]
		after := corrections[2]
		start := knot
		end := knot

		if index > 0 {
			start = breaks[index-1]
		}

		if index+1 < len(breaks) {
			end = breaks[index+1]
		}

		if math.Abs(before-exact) < 1e-8 && math.Abs(after-exact) < 1e-8 {
			err = outline.addHorizontalCorrection(axis, len(coordinates), RegionAxis{Start: start, Peak: knot, End: end}, exact)
			if err != nil {
				return err
			}

			continue
		}

		// One-sided tents preserve jumps. Their shared peak is counted twice,
		// so an isolated peak supplies only the remaining exact-boundary value.
		if start != knot {
			err = outline.addHorizontalCorrection(axis, len(coordinates), RegionAxis{Start: start, Peak: knot, End: knot}, before)
			if err != nil {
				return err
			}

			exact -= before
		}

		if end != knot {
			err = outline.addHorizontalCorrection(axis, len(coordinates), RegionAxis{Start: knot, Peak: knot, End: end}, after)
			if err != nil {
				return err
			}

			exact -= after
		}

		err = outline.addHorizontalCorrection(axis, len(coordinates), RegionAxis{Start: knot, Peak: knot, End: knot}, exact)
		if err != nil {
			return err
		}
	}

	return nil
}

func (outline *variableOutline) addHorizontalCorrection(axis, axes int, support RegionAxis, correction float64) error {
	if math.Abs(correction) < 1e-8 {
		return nil
	}

	if support.Peak == 0 {
		return fmt.Errorf("%w: horizontal correction at default coordinate", ErrUnrepresentable)
	}

	region := make(Region, axes)
	region[axis] = support

	outline.translateVariation(region, correction)

	return nil
}

func (outline *variableOutline) translateVariation(region Region, correction float64) {
	if math.Abs(correction) < 1e-8 {
		return
	}

	for index := range outline.variations {
		variation := &outline.variations[index]
		if regionsEqual(region, variation.region) {
			translated := Outline{Segments: variation.deltas}
			translateOutline(&translated, Vector{X: correction})

			return
		}
	}

	variation := outlineVariation{region: region, deltas: make([]Segment, len(outline.outline.Segments))}

	for segment, original := range outline.outline.Segments {
		variation.deltas[segment].Op = original.Op
	}

	translated := Outline{Segments: variation.deltas}
	translateOutline(&translated, Vector{X: correction})
	outline.variations = append(outline.variations, variation)
}

func horizontalMinimumStable(base *expandedGlyph, deltas [][]float64, regions []Region, leftmost int) bool {
	active := make([]Region, 0, len(regions))

	for index, region := range regions {
		for _, delta := range deltas[index] {
			if delta != deltas[index][leftmost] {
				active = append(active, region)

				break
			}
		}
	}

	if len(active) == 0 {
		return true
	}

	grid, vertices := placementGrid(active)
	if vertices == 0 {
		return false
	}

	coordinates := make([]float64, len(grid))
	sides := make([]int, len(grid))
	positions := make([]float64, len(base.points))

	// Point differences are multi-affine between support knots. Their extrema
	// occur at reachable cell corners, including both limits of a jump.
	for vertex := range vertices {
		placementVertex(grid, vertex, coordinates, sides)
		horizontalPositions(positions, base, deltas, regions, coordinates, sides)

		for _, position := range positions {
			if position < positions[leftmost]-1e-8 {
				return false
			}
		}
	}

	return true
}

func placementGrid(regions []Region) ([][]placementCoordinate, int) {
	grid := make([][]placementCoordinate, len(regions[0]))
	vertices := 1

	for axis := range grid {
		knots := []float64{-1, 0, 1}
		active := false

		for _, region := range regions {
			if region[axis].Peak == 0 {
				continue
			}

			active = true
			knots = append(knots, region[axis].Start, region[axis].Peak, region[axis].End)
		}

		if !active {
			grid[axis] = []placementCoordinate{{}}

			continue
		}

		slices.Sort(knots)
		knots = slices.Compact(knots)
		grid[axis] = make([]placementCoordinate, 0, len(knots)*3)

		for _, knot := range knots {
			grid[axis] = append(grid[axis], placementCoordinate{value: knot})

			if knot > -1 {
				grid[axis] = append(grid[axis], placementCoordinate{value: knot, side: -1})
			}

			if knot < 1 {
				grid[axis] = append(grid[axis], placementCoordinate{value: knot, side: 1})
			}
		}

		if len(grid[axis]) > 4096/vertices {
			return nil, 0
		}

		vertices *= len(grid[axis])
	}

	return grid, vertices
}

func placementVertex(grid [][]placementCoordinate, vertex int, coordinates []float64, sides []int) {
	for axis, values := range grid {
		coordinate := values[vertex%len(values)]
		coordinates[axis] = coordinate.value
		sides[axis] = coordinate.side
		vertex /= len(values)
	}
}

func placementScalar(region Region, coordinates []float64, sides []int) float64 {
	for axis, support := range region {
		if support.Peak == 0 || support.Start > support.Peak || support.Peak > support.End || (support.Start < 0 && support.End > 0) {
			continue
		}

		if coordinates[axis] == support.Peak {
			if (sides[axis] < 0 && support.Start == support.Peak) || (sides[axis] > 0 && support.End == support.Peak) {
				return 0
			}
		}
	}

	return region.Scalar(coordinates)
}

func horizontalPositions(destination []float64, base *expandedGlyph, deltas [][]float64, regions []Region, coordinates []float64, sides []int) {
	for point := range destination {
		destination[point] = base.points[point].X
	}

	for index, region := range regions {
		scalar := placementScalar(region, coordinates, sides)

		for point, delta := range deltas[index] {
			destination[point] += delta * scalar
		}
	}
}
