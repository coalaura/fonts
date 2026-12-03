package font

// reverseOutline reverses each closed contour and its Bezier controls. It also
// operates on delta paths, so the topology is identical at every instance.
func reverseOutline(outline *Outline) {
	result := make([]Segment, 0, len(outline.Segments))

	for start := 0; start < len(outline.Segments); {
		end := start + 1

		for end < len(outline.Segments) && outline.Segments[end].Op != ClosePath {
			end++
		}

		if end >= len(outline.Segments) {
			return
		}

		last := outline.Segments[end-1]
		position := last.Points[0]

		if last.Op == CurveTo {
			position = last.Points[2]
		}

		result = append(result, Segment{Op: MoveTo, Points: [3]Vector{position}})

		for index := end - 1; index > start; index-- {
			segment := outline.Segments[index]
			previous := outline.Segments[index-1]
			position = previous.Points[0]

			if previous.Op == CurveTo {
				position = previous.Points[2]
			}

			if segment.Op == CurveTo {
				segment.Points = [3]Vector{segment.Points[1], segment.Points[0], position}
			} else {
				segment.Points = [3]Vector{position}
			}

			result = append(result, segment)
		}

		result = append(result, Segment{Op: ClosePath})
		start = end + 1
	}

	outline.Segments = result
}
