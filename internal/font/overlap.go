package font

import "slices"

type fillRectangle struct {
	bounds  OutlineBounds
	winding int
}

// Portable CFF1 outlines must not depend on nonzero-winding overlap behavior.
// Without a general curve boolean operation, disjoint contour bounds are an
// inexpensive proof that a fill-rule change cannot expose an overlapping area.
// Report uncertain cases conservatively, including coincident contours.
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
