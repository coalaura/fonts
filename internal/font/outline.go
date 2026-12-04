package font

import (
	"fmt"
	"math"
)

type PathOp uint8

const (
	MoveTo PathOp = iota
	LineTo
	CurveTo
	ClosePath
)

type Vector struct {
	X float64
	Y float64
}

// Segment uses Points[0] for moves and lines, and all three points for cubic
// curves. Quadratic source curves are elevated exactly to cubics.
type Segment struct {
	Op     PathOp
	Points [3]Vector
}

type Outline struct {
	Segments []Segment
}

type OutlineBounds struct {
	MinX float64
	MinY float64
	MaxX float64
	MaxY float64
}

type outlineVariation struct {
	region   Region
	deltas   []Segment
	phantoms [4]Vector
}

type variableOutline struct {
	outline    Outline
	variations []outlineVariation
}

type expandedGlyph struct {
	phantoms  [2]Vector
	points    []Vector
	onCurve   []bool
	endPoints []uint16
}

// Bounds computes tight, unhinted curve bounds. Empty outlines have zero bounds.
func (outline *Outline) Bounds() OutlineBounds {
	var (
		result      OutlineBounds
		initialized bool
		current     Vector
	)

	for _, segment := range outline.Segments {
		if segment.Op == ClosePath {
			continue
		}

		if !initialized {
			point := segment.Points[0]
			result = OutlineBounds{MinX: point.X, MinY: point.Y, MaxX: point.X, MaxY: point.Y}
			initialized = true
		}

		if segment.Op == CurveTo {
			end := segment.Points[2]
			extendBounds(&result, end)
			curveBounds(&result, current, segment.Points)
			current = end
		} else {
			current = segment.Points[0]
			extendBounds(&result, current)
		}
	}

	return result
}

// Outline returns an unhinted outline in font units at the specified design
// coordinates. A nil map selects the default instance. The result is independent
// of the font; changing it does not change the stored glyph.
func (font *Font) Outline(glyph uint16, coordinates map[Tag]float64) (*Outline, error) {
	if int(glyph) >= font.GlyphCount() {
		return nil, fmt.Errorf("%w: glyph index", ErrInvalid)
	}

	normalized, err := font.NormalizeCoordinates(coordinates)
	if err != nil {
		return nil, err
	}

	if font.flavor == CFF {
		cff, cffErr := font.cff()
		if cffErr != nil {
			return nil, cffErr
		}

		weights := make([]float64, 0)

		if cff.store != nil {
			weights = make([]float64, len(cff.store.regions))

			for index, region := range cff.store.regions {
				weights[index] = region.Scalar(normalized)
			}
		}

		return cff.outline(glyph, weights, 0)
	}

	expanded, err := font.expandGlyph(glyph, normalized, nil, 0)
	if err != nil {
		return nil, err
	}

	return expanded.outline(), nil
}

func (glyph *expandedGlyph) outline() *Outline {
	result := &Outline{Segments: make([]Segment, 0, len(glyph.points)+len(glyph.endPoints)*2)}
	start := 0

	for _, endpoint := range glyph.endPoints {
		end := int(endpoint)
		first := glyph.points[start]
		last := glyph.points[end]
		initial := first
		index := start + 1
		count := end - start

		if !glyph.onCurve[start] {
			if glyph.onCurve[end] {
				initial = last
				index = start
			} else {
				initial = midpoint(last, first)
				index = start
				count = end - start + 1
			}
		}

		result.Segments = append(result.Segments, Segment{Op: MoveTo, Points: [3]Vector{initial}})
		current := initial

		var (
			control Vector
			pending bool
		)

		for position := 0; position < count; position++ {
			point := glyph.points[index+position]

			if glyph.onCurve[index+position] {
				if pending {
					result.Segments = append(result.Segments, quadratic(current, control, point))
					pending = false
				} else {
					result.Segments = append(result.Segments, Segment{Op: LineTo, Points: [3]Vector{point}})
				}

				current = point
			} else {
				if pending {
					middle := midpoint(control, point)
					result.Segments = append(result.Segments, quadratic(current, control, middle))
					current = middle
				}

				control = point
				pending = true
			}
		}

		if pending {
			result.Segments = append(result.Segments, quadratic(current, control, initial))
		}

		result.Segments = append(result.Segments, Segment{Op: ClosePath})
		start = end + 1
	}

	return result
}

func (font *Font) expandGlyph(glyphID uint16, coordinates []float64, selected Region, depth int) (*expandedGlyph, error) {
	operation := &metricOperation{font: font}
	return operation.expandGlyph(glyphID, coordinates, selected, depth)
}

func (operation *metricOperation) expandGlyph(glyphID uint16, coordinates []float64, selected Region, depth int) (*expandedGlyph, error) {
	if depth > 32 {
		return nil, fmt.Errorf("%w: composite glyph recursion", ErrInvalid)
	}

	glyph, tuples, err := operation.nativeGlyph(glyphID)
	if err != nil {
		return nil, err
	}

	count := len(glyph.Points)

	if len(glyph.Components) > 0 {
		count = len(glyph.Components)
	}

	deltas := applyGlyphDeltas(glyph, tuples, coordinates, selected)

	if deltas == nil {
		deltas = make([]Vector, count+4)
	}

	result := &expandedGlyph{points: make([]Vector, len(glyph.Points)), onCurve: make([]bool, len(glyph.Points)), endPoints: append([]uint16(nil), glyph.EndPoints...)}

	if len(operation.metrics) != 0 {
		result.phantoms = horizontalGlyphPhantoms(glyph, operation.metrics[glyphID], deltas)
	}

	for index, point := range glyph.Points {
		result.points[index] = Vector{X: float64(point.X) + deltas[index].X, Y: float64(point.Y) + deltas[index].Y}
		result.onCurve[index] = point.OnCurve
	}

	for index, component := range glyph.Components {
		child, childErr := operation.expandGlyph(component.GlyphID, coordinates, selected, depth+1)
		if childErr != nil {
			return nil, childErr
		}

		// USE_MY_METRICS inherits both untransformed points; the last flag wins.
		if component.Flags&0x200 != 0 {
			result.phantoms = child.phantoms
		}

		if len(result.points)+len(child.points) > 65535 {
			return nil, ErrLimit
		}

		matrix := component.Transform

		for pointIndex, point := range child.points {
			child.points[pointIndex] = Vector{X: (float64(matrix[0])*point.X + float64(matrix[2])*point.Y) / 16384, Y: (float64(matrix[1])*point.X + float64(matrix[3])*point.Y) / 16384}
		}

		translation := Vector{}

		if component.Flags&ComponentXY != 0 {
			translation = Vector{X: float64(component.Argument1), Y: float64(component.Argument2)}
			translation = addVector(translation, deltas[index])

			if component.Flags&0x800 != 0 {
				translation = Vector{X: (float64(matrix[0])*translation.X + float64(matrix[2])*translation.Y) / 16384, Y: (float64(matrix[1])*translation.X + float64(matrix[3])*translation.Y) / 16384}
			}
		} else {
			if component.Argument1 < 0 || int(component.Argument1) >= len(result.points) || component.Argument2 < 0 || int(component.Argument2) >= len(child.points) {
				return nil, fmt.Errorf("%w: composite point attachment", ErrInvalid)
			}

			translation = subtractVector(result.points[component.Argument1], child.points[component.Argument2])
		}

		for pointIndex := range child.points {
			child.points[pointIndex] = addVector(child.points[pointIndex], translation)
		}

		for _, endpoint := range child.endPoints {
			result.endPoints = append(result.endPoints, uint16(len(result.points))+endpoint)
		}

		result.points = append(result.points, child.points...)
		result.onCurve = append(result.onCurve, child.onCurve...)
	}

	return result, nil
}

func quadratic(start, control, end Vector) Segment {
	return Segment{Op: CurveTo, Points: [3]Vector{addVector(start, scaleVector(subtractVector(control, start), 2.0/3)), addVector(end, scaleVector(subtractVector(control, end), 2.0/3)), end}}
}

func midpoint(left, right Vector) Vector {
	return Vector{X: (left.X + right.X) / 2, Y: (left.Y + right.Y) / 2}
}

func addVector(left, right Vector) Vector {
	return Vector{X: left.X + right.X, Y: left.Y + right.Y}
}

func subtractVector(left, right Vector) Vector {
	return Vector{X: left.X - right.X, Y: left.Y - right.Y}
}

func scaleVector(value Vector, factor float64) Vector {
	return Vector{X: value.X * factor, Y: value.Y * factor}
}

func vectorLength(value Vector) float64 {
	return math.Hypot(value.X, value.Y)
}

func extendBounds(bounds *OutlineBounds, point Vector) {
	bounds.MinX = min(bounds.MinX, point.X)
	bounds.MinY = min(bounds.MinY, point.Y)
	bounds.MaxX = max(bounds.MaxX, point.X)
	bounds.MaxY = max(bounds.MaxY, point.Y)
}

func curveBounds(bounds *OutlineBounds, start Vector, points [3]Vector) {
	for axis := range 2 {
		first := start.X
		second := points[0].X
		third := points[1].X
		fourth := points[2].X

		if axis == 1 {
			first = start.Y
			second = points[0].Y
			third = points[1].Y
			fourth = points[2].Y
		}

		quadraticCoefficient := -first + 3*second - 3*third + fourth
		linear := 2 * (first - 2*second + third)
		constant := second - first
		roots := [2]float64{-1, -1}

		if math.Abs(quadraticCoefficient) < 1e-12 {
			if linear != 0 {
				roots[0] = -constant / linear
			}
		} else {
			discriminant := linear*linear - 4*quadraticCoefficient*constant
			if discriminant >= 0 {
				root := math.Sqrt(discriminant)
				roots[0] = (-linear + root) / (2 * quadraticCoefficient)
				roots[1] = (-linear - root) / (2 * quadraticCoefficient)
			}
		}

		for _, parameter := range roots {
			if parameter > 0 && parameter < 1 {
				inverse := 1 - parameter
				point := addVector(scaleVector(start, inverse*inverse*inverse), addVector(scaleVector(points[0], 3*inverse*inverse*parameter), addVector(scaleVector(points[1], 3*inverse*parameter*parameter), scaleVector(points[2], parameter*parameter*parameter))))
				extendBounds(bounds, point)
			}
		}
	}
}
