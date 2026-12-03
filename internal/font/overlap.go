package font

import "slices"

type fillRectangle struct {
	bounds  OutlineBounds
	winding int
}

type fillEdge struct {
	points [4]Vector
	curved bool
}

// Portable CFF1 outlines must not depend on nonzero-winding overlap behavior.
// Without a general curve boolean operation, disjoint contour bounds are an
// inexpensive proof between contours. Within each contour, test lines exactly
// and use control hulls conservatively for curves, including possible loops.
func overlappingContourBounds(outline Outline) bool {
	boxes := make([]OutlineBounds, 0, 8)
	start := 0

	for index, segment := range outline.Segments {
		if segment.Op == MoveTo {
			start = index
		}

		if segment.Op != ClosePath {
			continue
		}

		contour := Outline{Segments: outline.Segments[start : index+1]}
		if selfIntersectingContour(contour) {
			return true
		}

		box := contour.Bounds()

		for _, previous := range boxes {
			if max(box.MinX, previous.MinX) < min(box.MaxX, previous.MaxX) && max(box.MinY, previous.MinY) < min(box.MaxY, previous.MaxY) {
				return true
			}
		}

		boxes = append(boxes, box)
	}

	return false
}

func selfIntersectingContour(contour Outline) bool {
	edges := make([]fillEdge, 0, len(contour.Segments))

	var (
		start   Vector
		current Vector
	)

	for _, segment := range contour.Segments {
		edge := fillEdge{points: [4]Vector{current, current, current, current}}

		switch segment.Op {
		case MoveTo:
			start = segment.Points[0]
			current = start

			continue
		case LineTo:
			edge.points[3] = segment.Points[0]
		case CurveTo:
			edge.curved = true
			copy(edge.points[1:], segment.Points[:])

			if !monotoneFillCurve(edge.points, true) && !monotoneFillCurve(edge.points, false) {
				return true
			}
		case ClosePath:
			edge.points[3] = start
		}

		current = edge.points[3]
		if !edge.curved && edge.points[0] == current {
			continue
		}

		for _, previous := range edges {
			if fillEdgesIntersect(previous, edge) {
				return true
			}
		}

		edges = append(edges, edge)
	}

	return false
}

func monotoneFillCurve(points [4]Vector, horizontal bool) bool {
	increasing := true
	decreasing := true

	for index := 1; index < len(points); index++ {
		delta := points[index].Y - points[index-1].Y

		if horizontal {
			delta = points[index].X - points[index-1].X
		}

		increasing = increasing && delta >= 0
		decreasing = decreasing && delta <= 0
	}

	first := points[0].Y
	last := points[3].Y

	if horizontal {
		first = points[0].X
		last = points[3].X
	}

	return first != last && (increasing || decreasing)
}

func fillEdgesIntersect(first, second fillEdge) bool {
	firstBounds := fillEdgeBounds(first)
	secondBounds := fillEdgeBounds(second)

	left := max(firstBounds.MinX, secondBounds.MinX)
	right := min(firstBounds.MaxX, secondBounds.MaxX)
	bottom := max(firstBounds.MinY, secondBounds.MinY)
	top := min(firstBounds.MaxY, secondBounds.MaxY)

	if left > right || bottom > top {
		return false
	}

	sharedEndpoint := first.points[0] == second.points[0] || first.points[0] == second.points[3] || first.points[3] == second.points[0] || first.points[3] == second.points[3]

	if first.curved || second.curved {
		return !sharedEndpoint || left != right || bottom != top
	}

	firstStart := fillCross(first.points[0], first.points[3], second.points[0])
	firstEnd := fillCross(first.points[0], first.points[3], second.points[3])
	secondStart := fillCross(second.points[0], second.points[3], first.points[0])
	secondEnd := fillCross(second.points[0], second.points[3], first.points[3])

	if firstStart == 0 && firstEnd == 0 {
		return left < right || bottom < top
	}

	return !sharedEndpoint && firstStart*firstEnd <= 0 && secondStart*secondEnd <= 0
}

func fillEdgeBounds(edge fillEdge) OutlineBounds {
	bounds := OutlineBounds{MinX: edge.points[0].X, MinY: edge.points[0].Y, MaxX: edge.points[0].X, MaxY: edge.points[0].Y}

	for index := 1; index < len(edge.points); index++ {
		point := edge.points[index]

		bounds.MinX = min(bounds.MinX, point.X)
		bounds.MinY = min(bounds.MinY, point.Y)
		bounds.MaxX = max(bounds.MaxX, point.X)
		bounds.MaxY = max(bounds.MaxY, point.Y)
	}

	return bounds
}

func fillCross(start, end, point Vector) float64 {
	return (end.X-start.X)*(point.Y-start.Y) - (end.Y-start.Y)*(point.X-start.X)
}

// Axis-aligned rectangles can be partitioned exactly into disjoint cells.
// Summing signed winding also handles holes and oppositely wound rectangles.
func removeRectangleOverlaps(outline Outline) (Outline, bool) {
	if len(outline.Segments)%5 != 0 || len(outline.Segments) > 160 {
		return Outline{}, false
	}

	rectangles := make([]fillRectangle, 0, len(outline.Segments)/5)
	horizontal := make([]float64, 0, cap(rectangles)*2)
	vertical := make([]float64, 0, cap(rectangles)*2)

	for offset := 0; offset < len(outline.Segments); offset += 5 {
		segments := outline.Segments[offset : offset+5]
		if segments[0].Op != MoveTo || segments[4].Op != ClosePath {
			return Outline{}, false
		}

		area := 0.0

		for index := range 4 {
			if index > 0 && segments[index].Op != LineTo {
				return Outline{}, false
			}

			current := segments[index].Points[0]
			next := segments[(index+1)%4].Points[0]

			if (current.X == next.X) == (current.Y == next.Y) {
				return Outline{}, false
			}

			area += current.X*next.Y - next.X*current.Y
		}

		if area == 0 {
			return Outline{}, false
		}

		contour := Outline{Segments: segments}
		bounds := contour.Bounds()
		winding := 1

		if area < 0 {
			winding = -1
		}

		rectangles = append(rectangles, fillRectangle{bounds: bounds, winding: winding})
		horizontal = append(horizontal, bounds.MinX, bounds.MaxX)
		vertical = append(vertical, bounds.MinY, bounds.MaxY)
	}

	slices.Sort(horizontal)
	slices.Sort(vertical)

	horizontal = slices.Compact(horizontal)
	vertical = slices.Compact(vertical)

	result := Outline{Segments: make([]Segment, 0, (len(horizontal)-1)*(len(vertical)-1)*5)}

	for row := 1; row < len(vertical); row++ {
		for column := 1; column < len(horizontal); column++ {
			left := horizontal[column-1]
			right := horizontal[column]
			bottom := vertical[row-1]
			top := vertical[row]
			winding := 0

			for _, rectangle := range rectangles {
				if left >= rectangle.bounds.MinX && right <= rectangle.bounds.MaxX && bottom >= rectangle.bounds.MinY && top <= rectangle.bounds.MaxY {
					winding += rectangle.winding
				}
			}

			if winding == 0 {
				continue
			}

			result.Segments = append(result.Segments,
				Segment{Op: MoveTo, Points: [3]Vector{{X: left, Y: bottom}}},
				Segment{Op: LineTo, Points: [3]Vector{{X: right, Y: bottom}}},
				Segment{Op: LineTo, Points: [3]Vector{{X: right, Y: top}}},
				Segment{Op: LineTo, Points: [3]Vector{{X: left, Y: top}}},
				Segment{Op: ClosePath},
			)
		}
	}

	return result, true
}
