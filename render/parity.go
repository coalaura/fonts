package render

import (
	"cmp"
	"image"
	"math"
	"slices"
)

type parityPoint struct {
	x float64
	y float64
}

type parityEdge struct {
	start parityPoint
	end   parityPoint
	slope float64
}

type parityCrossing struct {
	x     float64
	slope float64
}

// Parity must be evaluated before averaging coverage: folding a pixel's
// accumulated winding coverage loses self-intersections within that pixel.
// Split rows at vertices and edge intersections, then integrate the linear
// boundaries exactly. Even a stroke thinner than a subpixel sample survives.
type parityRasterizer struct {
	edges     []parityEdge
	active    []parityEdge
	crossings []parityCrossing
	coverage  []float64
	current   parityPoint
	start     parityPoint
}

func (raster *parityRasterizer) reset() {
	raster.edges = raster.edges[:0]
}

func (raster *parityRasterizer) moveTo(pointX, pointY float64) {
	raster.current = parityPoint{x: pointX, y: pointY}
	raster.start = raster.current
}

func (raster *parityRasterizer) lineTo(pointX, pointY float64) {
	end := parityPoint{x: pointX, y: pointY}
	if raster.current.y != end.y {
		edge := parityEdge{start: raster.current, end: end}
		if edge.start.y > edge.end.y {
			edge.start, edge.end = edge.end, edge.start
		}

		edge.slope = (edge.end.x - edge.start.x) / (edge.end.y - edge.start.y)
		raster.edges = append(raster.edges, edge)
	}

	raster.current = end
}

func (raster *parityRasterizer) closePath() {
	raster.lineTo(raster.start.x, raster.start.y)
}

func (raster *parityRasterizer) cubeTo(firstX, firstY, secondX, secondY, endX, endY float64, depth int) {
	start := raster.current

	firstError := math.Hypot(firstX-(2*start.x+endX)/3, firstY-(2*start.y+endY)/3)
	secondError := math.Hypot(secondX-(start.x+2*endX)/3, secondY-(start.y+2*endY)/3)

	if max(firstError, secondError) <= 0.0625 || depth == 16 {
		raster.lineTo(endX, endY)

		return
	}

	leftX := (start.x + firstX) / 2
	leftY := (start.y + firstY) / 2

	middleX := (firstX + secondX) / 2
	middleY := (firstY + secondY) / 2

	rightX := (secondX + endX) / 2
	rightY := (secondY + endY) / 2

	innerLeftX := (leftX + middleX) / 2
	innerLeftY := (leftY + middleY) / 2

	innerRightX := (middleX + rightX) / 2
	innerRightY := (middleY + rightY) / 2

	centerX := (innerLeftX + innerRightX) / 2
	centerY := (innerLeftY + innerRightY) / 2

	raster.cubeTo(leftX, leftY, innerLeftX, innerLeftY, centerX, centerY, depth+1)
	raster.cubeTo(innerRightX, innerRightY, rightX, rightY, endX, endY, depth+1)
}

func (raster *parityRasterizer) draw(mask *image.Alpha) {
	width := mask.Rect.Dx()
	if cap(raster.coverage) < width+1 {
		raster.coverage = make([]float64, width+1)
	} else {
		raster.coverage = raster.coverage[:width+1]
	}

	if cap(raster.crossings) < len(raster.edges) {
		raster.crossings = make([]parityCrossing, 0, len(raster.edges))
	}

	slices.SortFunc(raster.edges, compareParityEdges)

	raster.active = raster.active[:0]
	next := 0

	for row := range mask.Rect.Dy() {
		clear(raster.coverage)

		for bottom := float64(row); bottom < float64(row+1); {
			// Sweep vertex events rather than rescanning every flattened edge
			// in the row at every interval. Only currently live edges participate.
			active := raster.active[:0]
			top := float64(row + 1)

			for _, edge := range raster.active {
				if edge.end.y > bottom {
					active = append(active, edge)
					top = min(top, edge.end.y)
				}
			}

			for next < len(raster.edges) && raster.edges[next].start.y <= bottom {
				edge := raster.edges[next]
				if edge.end.y > bottom {
					active = append(active, edge)
					top = min(top, edge.end.y)
				}

				next++
			}

			if next < len(raster.edges) {
				top = min(top, raster.edges[next].start.y)
			}

			raster.active = active

			for index, edge := range active {
				for _, other := range active[:index] {
					if edge.slope == other.slope {
						continue
					}

					left := edge.start.x + (bottom-edge.start.y)*edge.slope
					right := other.start.x + (bottom-other.start.y)*other.slope

					intersection := bottom + (right-left)/(edge.slope-other.slope)
					if intersection > bottom+1e-10 && intersection < top {
						top = intersection
					}
				}
			}

			height := top - bottom
			position := (top + bottom) / 2
			raster.crossings = raster.crossings[:0]

			for _, edge := range raster.active {
				crossing := edge.start.x + (position-edge.start.y)*edge.slope
				raster.crossings = append(raster.crossings, parityCrossing{x: crossing, slope: edge.slope})
			}

			slices.SortFunc(raster.crossings, compareParityCrossings)

			for index := 0; index+1 < len(raster.crossings); index += 2 {
				left := raster.crossings[index]
				right := raster.crossings[index+1]
				raster.coverEdge(left.x-left.slope*height/2, left.x+left.slope*height/2, height)
				raster.coverEdge(right.x-right.slope*height/2, right.x+right.slope*height/2, -height)
			}

			bottom = top
		}

		coverage := 0.0

		for column, delta := range raster.coverage[:width] {
			coverage += delta
			mask.Pix[row*mask.Stride+column] = uint8(math.Round(max(0, min(1, coverage)) * 255))
		}
	}
}

func (raster *parityRasterizer) coverEdge(start, end, height float64) {
	left := min(start, end)
	right := max(start, end)
	width := len(raster.coverage) - 1
	first := max(0, min(width, int(math.Floor(left))))
	last := max(0, min(width, int(math.Ceil(right))))
	previous := 0.0

	if first+1 == last && left >= 0 && right <= float64(width) {
		coverage := height * (float64(last) - (left+right)/2)
		raster.coverage[first] += coverage
		raster.coverage[last] += height - coverage

		return
	}

	if right-left < 1e-10 {
		position := max(0, min(float64(width), (left+right)/2))
		column := int(position)
		fraction := position - float64(column)
		raster.coverage[column] += height * (1 - fraction)

		if column < width {
			raster.coverage[column+1] += height * fraction
		}

		return
	}

	// Integrate the area to the right of a linear edge. Difference storage
	// makes fully covered interior spans constant-time regardless of width.
	for column := first; column < last; column++ {
		low := max(left, float64(column))
		high := min(right, float64(column+1))
		area := max(0, min(right, float64(column))-left)

		if high > low {
			area += (high - low) * (float64(column+1) - (low+high)/2)
		}

		coverage := height * area / (right - left)
		raster.coverage[column] += coverage - previous
		previous = coverage
	}

	if last <= width {
		raster.coverage[last] += height - previous
	}
}

func compareParityEdges(left, right parityEdge) int {
	return cmp.Compare(left.start.y, right.start.y)
}

func compareParityCrossings(left, right parityCrossing) int {
	return cmp.Compare(left.x, right.x)
}
