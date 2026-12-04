package render

import (
	"cmp"
	"image"
	"math"
	"slices"
)

const paritySamples = 16

type parityPoint struct {
	x float64
	y float64
}

type parityEdge struct {
	start parityPoint
	end   parityPoint
	slope float64
}

// Parity must be evaluated before averaging coverage: folding a pixel's
// accumulated winding coverage loses self-intersections within that pixel.
// Scanlines use exact horizontal coverage and stratified vertical samples.
type parityRasterizer struct {
	edges     []parityEdge
	active    []parityEdge
	crossings []float64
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

	if max(firstError, secondError) <= 0.03125 || depth == 16 {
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
		raster.crossings = make([]float64, 0, len(raster.edges))
	}

	slices.SortFunc(raster.edges, compareParityEdges)

	raster.active = raster.active[:0]
	next := 0

	for row := range mask.Rect.Dy() {
		clear(raster.coverage)
		// Keep only edges intersecting this pixel row; curved outlines can have
		// many flattened edges, but each subscanline usually crosses very few.
		active := raster.active[:0]

		for _, edge := range raster.active {
			if edge.end.y > float64(row) {
				active = append(active, edge)
			}
		}

		for next < len(raster.edges) && raster.edges[next].start.y < float64(row+1) {
			active = append(active, raster.edges[next])
			next++
		}

		raster.active = active

		for sample := range paritySamples {
			position := float64(row) + (float64(sample)+0.5)/paritySamples
			raster.crossings = raster.crossings[:0]

			for _, edge := range raster.active {
				if position >= edge.start.y && position < edge.end.y {
					crossing := edge.start.x + (position-edge.start.y)*edge.slope
					raster.crossings = append(raster.crossings, crossing)
				}
			}

			slices.Sort(raster.crossings)

			for index := 0; index+1 < len(raster.crossings); index += 2 {
				left := max(0, raster.crossings[index])
				right := min(float64(width), raster.crossings[index+1])
				raster.cover(left, right)
			}
		}

		coverage := 0.0

		for column, delta := range raster.coverage[:width] {
			coverage += delta
			mask.Pix[row*mask.Stride+column] = uint8(math.Round(max(0, min(1, coverage/paritySamples)) * 255))
		}
	}
}

func (raster *parityRasterizer) cover(left, right float64) {
	if left >= right {
		return
	}

	first := int(left)
	last := int(math.Ceil(right)) - 1

	if first == last {
		raster.coverage[first] += right - left
		raster.coverage[first+1] -= right - left

		return
	}

	// Difference accumulation makes each span constant-time, independent of
	// its width. A single prefix sum resolves all subscanlines of the row.
	firstCoverage := float64(first+1) - left
	lastCoverage := right - float64(last)

	raster.coverage[first] += firstCoverage
	raster.coverage[first+1] += 1 - firstCoverage
	raster.coverage[last] += lastCoverage - 1
	raster.coverage[last+1] -= lastCoverage
}

func compareParityEdges(left, right parityEdge) int {
	return cmp.Compare(left.start.y, right.start.y)
}
