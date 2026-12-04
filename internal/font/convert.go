package font

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
)

type ConvertOptions struct {
	// Tolerance is the maximum cubic-to-quadratic approximation error in font
	// units, before integer quantization. Zero selects 0.25 font units.
	Tolerance float64
	// Strict rejects any reported information loss or geometric approximation.
	Strict bool
}

type ConversionReport struct {
	OutlineApproximation   float64
	CoordinateQuantization float64
	DroppedTables          []Tag
	HintsRemoved           bool
	GlyphNamesRegenerated  bool
	Losses                 []string
}

type quadraticOutline struct {
	points    []Vector
	onCurve   []bool
	endPoints []uint16
	deltas    [][]Vector
}

// Convert preserves glyph IDs, layout and variation axes while changing the
// outline representation. Same-flavor conversion is a deep copy. Cross-flavor
// conversion removes native hints and reports geometric approximation and
// quantization separately. It never silently freezes a variable font.
func (font *Font) Convert(flavor Flavor, options ConvertOptions) (*Font, *ConversionReport, error) {
	result, report, err := font.convert(flavor, options)
	if errors.Is(err, ErrUnsupported) {
		return nil, report, fmt.Errorf("%w: %w", ErrUnrepresentable, err)
	}

	return result, report, err
}

func (font *Font) convert(flavor Flavor, options ConvertOptions) (*Font, *ConversionReport, error) {
	if flavor != TrueType && flavor != CFF {
		return nil, nil, fmt.Errorf("%w: target flavor", ErrUnsupported)
	}

	if flavor == font.flavor {
		return font.Clone(), &ConversionReport{}, nil
	}

	err := font.Validate()
	if err != nil {
		return nil, nil, err
	}

	if !font.HasTable("glyf") && !font.HasTable("CFF ") && !font.HasTable("CFF2") {
		return nil, nil, fmt.Errorf("%w: bitmap-only font has no convertible outlines", ErrUnrepresentable)
	}

	tolerance := options.Tolerance
	if tolerance == 0 {
		tolerance = 0.25
	}

	if tolerance <= 0 || math.IsNaN(tolerance) || math.IsInf(tolerance, 0) {
		return nil, nil, fmt.Errorf("%w: conversion tolerance", ErrInvalid)
	}

	if font.HasTable("VARC") {
		return nil, nil, fmt.Errorf("%w: VARC outline conversion", ErrUnsupported)
	}

	variations, err := font.Variations()
	if err != nil {
		return nil, nil, err
	}

	operation, err := font.metricOperation(true)
	if err != nil {
		return nil, nil, err
	}

	cff := operation.cff

	var regions []Region

	if font.flavor == CFF {
		if cff.store != nil {
			regions = cff.store.regions
		}
	} else {
		regions, err = operation.gvarRegions()
		if err != nil {
			return nil, nil, err
		}
	}

	stores := []*variationStore{operation.horizontal, operation.vertical}

	for _, store := range stores {
		if store != nil {
			for _, region := range store.regions {
				regions = appendRegion(regions, region)
			}
		}
	}

	for _, region := range regions {
		if len(region) != len(variations.Axes) {
			return nil, nil, fmt.Errorf("%w: outline variation axis count", ErrInvalid)
		}
	}

	outlines := make([]variableOutline, font.GlyphCount())
	report := &ConversionReport{}

	for index := range outlines {
		outline, outlineErr := operation.variableOutline(uint16(index), regions)
		if outlineErr != nil {
			return nil, nil, fmt.Errorf("glyph %d: %w", index, outlineErr)
		}

		outlines[index] = *outline

		err = operation.conversionMetricLosses(uint16(index), regions, outline, report)
		if err != nil {
			return nil, report, err
		}

		if options.Strict && len(report.Losses) > 0 {
			return nil, report, ErrLossyConversion
		}

		reverseOutline(&outlines[index].outline)

		for variation := range outlines[index].variations {
			reversed := Outline{Segments: outlines[index].variations[variation].deltas}
			reverseOutline(&reversed)

			outlines[index].variations[variation].deltas = reversed.Segments
		}
	}

	result := font.Clone()

	if flavor == CFF && len(variations.Axes) == 0 {
		unresolvedOverlap := false

		for index := range outlines {
			if overlappingContourBounds(outlines[index].outline) {
				merged, exact := removeRectangleOverlaps(outlines[index].outline)
				if exact {
					outlines[index].outline = merged

					continue
				}

				unresolvedOverlap = true
			}
		}

		if unresolvedOverlap {
			report.Losses = append(report.Losses, "potential filled-geometry loss: unresolved contour overlaps are unsafe for portable CFF1 fill")
		}
	}

	report.HintsRemoved, err = font.hasNativeHints()
	if err != nil {
		return nil, nil, err
	}

	glyphNames, err := font.GlyphNames()
	if err != nil {
		return nil, nil, err
	}

	if flavor == CFF {
		metrics, metricErr := font.MetricsAt(false, nil)
		if metricErr != nil {
			return nil, nil, metricErr
		}

		err = result.SetMetrics(false, metrics)
		if err != nil {
			return nil, nil, err
		}

		if font.HasTable("vmtx") {
			metrics, metricErr = font.MetricsAt(true, nil)
			if metricErr != nil {
				return nil, nil, metricErr
			}

			err = result.SetMetrics(true, metrics)
			if err != nil {
				return nil, nil, err
			}
		}
	}

	result.flavor = flavor
	result.signature = uint32(flavor)

	maximumRegions := 0

	for _, outline := range outlines {
		maximumRegions = max(maximumRegions, len(outline.variations))
	}

	if flavor == CFF {
		if font.IsVariable() && !font.HasTable("HVAR") {
			result.tables["HVAR"], err = encodeMetricVariations(operation, outlines, len(variations.Axes), false)
			if err != nil {
				return nil, nil, err
			}
		}

		if font.HasTable("vmtx") {
			result.tables["VORG"], err = operation.verticalOriginsTable()
			if err != nil {
				return nil, nil, err
			}

			if font.IsVariable() {
				result.tables["VVAR"], err = encodeMetricVariations(operation, outlines, len(variations.Axes), true)
				if err != nil {
					return nil, nil, err
				}
			}
		}

		err = result.installCFF(outlines, len(variations.Axes))

		report.CoordinateQuantization = math.Sqrt(0.5) * float64(maximumRegions+1) / 65536
		report.GlyphNamesRegenerated = !font.IsVariable() && len(glyphNames) == 0 && len(outlines) <= 65145
	} else {
		err = result.installTrueType(outlines, len(variations.Axes), tolerance)

		report.OutlineApproximation = tolerance
		// Each independently rounded base or delta point contributes at most
		// sqrt(0.5) font units. Region scalars are in [0, 1].
		report.CoordinateQuantization = math.Sqrt(0.5) * float64(maximumRegions+1)
	}

	if err != nil {
		return nil, nil, err
	}

	approximate, quantized, err := encodingLoss(outlines, flavor, tolerance)
	if err != nil {
		return nil, nil, err
	}

	if !approximate {
		report.OutlineApproximation = 0
	}

	if !quantized {
		report.CoordinateQuantization = 0
	}

	drop := []Tag{"DSIG", "fpgm", "prep", "cvt ", "cvar", "gasp", "LTSH", "hdmx", "VDMX"}

	if flavor == CFF {
		drop = append(drop, "glyf", "loca", "gvar")
	} else {
		drop = append(drop, "CFF ", "CFF2", "VORG")
	}

	for _, tag := range drop {
		if font.HasTable(tag) {
			report.DroppedTables = append(report.DroppedTables, tag)
			delete(result.tables, tag)
		}
	}

	post := result.tables["post"]

	if len(glyphNames) > 0 && (flavor == TrueType || font.IsVariable()) {
		err = result.installGlyphNames(glyphNames)
		if err != nil {
			return nil, nil, err
		}
	} else if len(post) >= 32 {
		result.tables["post"] = append([]byte(nil), post[:32]...)
		binary.BigEndian.PutUint32(result.tables["post"], 0x30000)
	}

	err = font.repairPointReferences(result)
	if err != nil {
		return nil, nil, err
	}

	err = result.Validate()
	if err != nil {
		return nil, nil, err
	}

	font.recordLosses(result, report)

	if options.Strict && len(report.Losses) > 0 {
		return nil, report, ErrLossyConversion
	}

	return result, report, nil
}

func (operation *metricOperation) gvarRegions() ([]Region, error) {
	regions := make([]Region, 0, 16)

	for glyphID := range operation.font.GlyphCount() {
		_, tuples, err := operation.nativeGlyph(uint16(glyphID))
		if err != nil {
			return nil, err
		}

		for _, tuple := range tuples {
			regions = appendRegion(regions, tuple.region)
		}

		if len(regions) > 4095 {
			return nil, ErrLimit
		}
	}

	return regions, nil
}

func (operation *metricOperation) verticalOriginsTable() ([]byte, error) {
	metrics := operation.verticalMetrics
	data := make([]byte, 8, 8+len(metrics)*4)
	binary.BigEndian.PutUint16(data, 1)
	binary.BigEndian.PutUint16(data[6:], uint16(len(metrics)))

	for index := range metrics {
		phantoms, glyphErr := operation.glyphPhantoms(uint16(index), nil, nil, 0)
		if glyphErr != nil {
			return nil, glyphErr
		}

		origin := int(phantoms[2].Y)
		if origin < -32768 || origin > 32767 {
			return nil, fmt.Errorf("%w: vertical origin range", ErrUnsupported)
		}

		data = binary.BigEndian.AppendUint16(data, uint16(index))
		data = binary.BigEndian.AppendUint16(data, uint16(int16(origin)))
	}

	return data, nil
}

func (operation *metricOperation) variableOutline(glyph uint16, regions []Region) (*variableOutline, error) {
	cff := operation.cff
	weights := make([]float64, len(regions))

	var (
		base *Outline
		err  error
	)

	origin := 0.0

	if cff != nil {
		base, err = cff.outline(glyph, weights, 0)
	} else {
		var expanded *expandedGlyph

		expanded, err = operation.expandGlyph(glyph, nil, nil, 0)
		if err == nil {
			base = expanded.outline()
			origin, err = operation.horizontalOrigin(glyph, expanded, nil, nil)
		}
	}

	if err != nil {
		return nil, err
	}

	if cff == nil {
		translateOutline(base, Vector{X: -origin})
	}

	result := &variableOutline{outline: *base, variations: make([]outlineVariation, 0, len(regions))}

	for index, region := range regions {
		var varied *Outline

		variedOrigin := origin

		if cff != nil {
			weights[index] = 1
			varied, err = cff.outline(glyph, weights, 0)
			weights[index] = 0
		} else {
			var expanded *expandedGlyph

			expanded, err = operation.expandGlyph(glyph, nil, region, 0)
			if err == nil {
				varied = expanded.outline()
				variedOrigin, err = operation.horizontalOrigin(glyph, expanded, nil, region)
			}
		}

		if err != nil {
			return nil, err
		}

		existing := -1

		for variation := range result.variations {
			if regionsEqual(result.variations[variation].region, region) {
				existing = variation

				break
			}
		}

		var phantoms [4]Vector

		// CFF2 can list the same region more than once. Its outline blends add,
		// but metricDeltas already returns the total metric contribution.
		if existing == -1 {
			phantoms, err = operation.metricDeltas(glyph, region)
			if err != nil {
				return nil, err
			}
		}

		if cff == nil {
			translateOutline(varied, Vector{X: -variedOrigin})
		}

		// Converted glyph coordinates use the horizontal origin as zero.
		phantoms[1].X -= phantoms[0].X
		phantoms[0].X = 0

		if len(varied.Segments) != len(base.Segments) {
			return nil, fmt.Errorf("%w: variable outline topology", ErrUnsupported)
		}

		nonzero := false

		for segmentIndex := range varied.Segments {
			segment := &varied.Segments[segmentIndex]
			original := &base.Segments[segmentIndex]

			if segment.Op != original.Op {
				return nil, fmt.Errorf("%w: variable outline topology", ErrUnsupported)
			}

			for point := range segment.Points {
				segment.Points[point] = subtractVector(segment.Points[point], original.Points[point])
				nonzero = nonzero || math.Abs(segment.Points[point].X) > 1e-8 || math.Abs(segment.Points[point].Y) > 1e-8
			}
		}

		if nonzero || phantoms != [4]Vector{} {
			if existing == -1 {
				result.variations = append(result.variations, outlineVariation{region: region, deltas: varied.Segments, phantoms: phantoms})

				continue
			}

			for segment := range varied.Segments {
				for point, delta := range varied.Segments[segment].Points {
					original := &result.variations[existing].deltas[segment].Points[point]
					*original = addVector(*original, delta)
				}
			}
		}
	}

	if cff == nil {
		err = operation.correctHorizontalPlacement(glyph, regions, result)
		if err != nil {
			return nil, err
		}
	}

	return result, nil
}

func (font *Font) installTrueType(outlines []variableOutline, axes int, tolerance float64) error {
	metrics, err := font.Metrics(false)
	if err != nil {
		return err
	}

	var vertical []Metric

	if font.HasTable("vmtx") {
		vertical, err = font.Metrics(true)
		if err != nil {
			return err
		}
	}

	var origins []int16

	vorg := font.tables["VORG"]
	if len(vertical) > 0 && len(vorg) > 0 {
		if len(vorg) < 8 || int(binary.BigEndian.Uint16(vorg[6:])) > (len(vorg)-8)/4 {
			return fmt.Errorf("%w: VORG", ErrInvalid)
		}

		origins = make([]int16, len(outlines))

		for index := range origins {
			origins[index] = int16(binary.BigEndian.Uint16(vorg[4:]))
		}

		for record := range int(binary.BigEndian.Uint16(vorg[6:])) {
			glyph := int(binary.BigEndian.Uint16(vorg[8+record*4:]))
			if glyph >= len(origins) {
				return fmt.Errorf("%w: VORG glyph", ErrInvalid)
			}

			origins[glyph] = int16(binary.BigEndian.Uint16(vorg[10+record*4:]))
		}
	}

	glyf := make([]byte, 0, len(outlines)*100)
	loca := make([]byte, (len(outlines)+1)*4)
	variationBlocks := make([][]byte, len(outlines))
	sharedPeaks, sharedIndices := sharedVariationPeaks(outlines)

	var (
		maxPoints    int
		maxContours  int
		globalBounds Bounds
		initialized  bool
	)

	for index, outline := range outlines {
		converted, err := quadratize(outline, tolerance)
		if err != nil {
			return fmt.Errorf("glyph %d: %w", index, err)
		}

		glyph := &TrueTypeGlyph{EndPoints: converted.endPoints, Points: make([]Point, len(converted.points))}

		for pointIndex, point := range converted.points {
			x := math.Round(point.X)
			y := math.Round(point.Y)

			if x < -32768 || x > 32767 || y < -32768 || y > 32767 {
				return fmt.Errorf("%w: TrueType coordinate range", ErrUnsupported)
			}

			glyph.Points[pointIndex] = Point{X: int16(x), Y: int16(y), OnCurve: converted.onCurve[pointIndex]}

			if pointIndex == 0 {
				glyph.Bounds = Bounds{XMin: int16(x), YMin: int16(y), XMax: int16(x), YMax: int16(y)}
			} else {
				glyph.Bounds.XMin = min(glyph.Bounds.XMin, int16(x))
				glyph.Bounds.YMin = min(glyph.Bounds.YMin, int16(y))
				glyph.Bounds.XMax = max(glyph.Bounds.XMax, int16(x))
				glyph.Bounds.YMax = max(glyph.Bounds.YMax, int16(y))
			}
		}

		if len(glyph.Points) > 0 {
			if !initialized {
				globalBounds = glyph.Bounds
				initialized = true
			} else {
				globalBounds.XMin = min(globalBounds.XMin, glyph.Bounds.XMin)
				globalBounds.YMin = min(globalBounds.YMin, glyph.Bounds.YMin)
				globalBounds.XMax = max(globalBounds.XMax, glyph.Bounds.XMax)
				globalBounds.YMax = max(globalBounds.YMax, glyph.Bounds.YMax)
			}
		}
		// CFF outlines are relative to the glyph origin. A glyf glyph's left
		// phantom point is xMin - lsb, so keep that origin at zero even when
		// approximation changes the bounding box.
		metrics[index].Bearing = glyph.Bounds.XMin

		if len(vertical) > 0 {
			origin := math.Ceil(outline.outline.Bounds().MaxY) + float64(vertical[index].Bearing)

			if origins != nil {
				origin = float64(origins[index])
			}

			bearing := origin - float64(glyph.Bounds.YMax)
			if bearing < -32768 || bearing > 32767 {
				return fmt.Errorf("%w: vertical bearing range", ErrUnsupported)
			}

			vertical[index].Bearing = int16(bearing)
		}

		encoded, err := EncodeGlyph(glyph)
		if err != nil {
			return err
		}

		binary.BigEndian.PutUint32(loca[index*4:], uint32(len(glyf)))

		glyf = append(glyf, encoded...)
		if len(glyf)%2 != 0 {
			glyf = append(glyf, 0)
		}

		if len(glyf) > MaxSize {
			return ErrLimit
		}

		maxPoints = max(maxPoints, len(glyph.Points))
		maxContours = max(maxContours, len(glyph.EndPoints))

		if len(outline.variations) > 0 {
			variationBlocks[index], err = encodeGlyphVariations(outline.variations, converted.deltas, len(glyph.Points), sharedIndices)
			if err != nil {
				return err
			}
		}
	}

	binary.BigEndian.PutUint32(loca[len(outlines)*4:], uint32(len(glyf)))

	font.tables["glyf"] = glyf
	font.tables["loca"] = loca

	maxp := make([]byte, 32)
	binary.BigEndian.PutUint32(maxp, 0x10000)
	binary.BigEndian.PutUint16(maxp[4:], uint16(len(outlines)))
	binary.BigEndian.PutUint16(maxp[6:], uint16(maxPoints))
	binary.BigEndian.PutUint16(maxp[8:], uint16(maxContours))
	binary.BigEndian.PutUint16(maxp[14:], 1)

	font.tables["maxp"] = maxp

	head := font.tables["head"]
	binary.BigEndian.PutUint16(head[50:], 1)
	binary.BigEndian.PutUint16(head[16:], binary.BigEndian.Uint16(head[16:])&^0x1c)
	binary.BigEndian.PutUint16(head[36:], uint16(globalBounds.XMin))
	binary.BigEndian.PutUint16(head[38:], uint16(globalBounds.YMin))
	binary.BigEndian.PutUint16(head[40:], uint16(globalBounds.XMax))
	binary.BigEndian.PutUint16(head[42:], uint16(globalBounds.YMax))

	if axes > 0 {
		sharedOffset := 20 + (len(outlines)+1)*4
		dataOffset := sharedOffset + len(sharedPeaks)
		size := dataOffset

		for _, block := range variationBlocks {
			size += len(block)
		}

		if size > MaxSize {
			return ErrLimit
		}

		gvar := make([]byte, size)
		binary.BigEndian.PutUint32(gvar, 0x10000)
		binary.BigEndian.PutUint16(gvar[4:], uint16(axes))
		binary.BigEndian.PutUint16(gvar[6:], uint16(len(sharedIndices)))
		binary.BigEndian.PutUint32(gvar[8:], uint32(sharedOffset))
		binary.BigEndian.PutUint16(gvar[12:], uint16(len(outlines)))
		binary.BigEndian.PutUint16(gvar[14:], 1)
		binary.BigEndian.PutUint32(gvar[16:], uint32(dataOffset))
		copy(gvar[sharedOffset:], sharedPeaks)

		offset := 0

		for index, block := range variationBlocks {
			binary.BigEndian.PutUint32(gvar[20+index*4:], uint32(offset))
			copy(gvar[dataOffset+offset:], block)
			offset += len(block)
		}

		binary.BigEndian.PutUint32(gvar[20+len(outlines)*4:], uint32(offset))
		font.tables["gvar"] = gvar
	}

	err = font.SetMetrics(false, metrics)
	if err != nil {
		return err
	}

	if axes > 0 {
		binary.BigEndian.PutUint16(head[16:], binary.BigEndian.Uint16(head[16:])|2)
	}

	if len(vertical) > 0 {
		return font.SetMetrics(true, vertical)
	}

	return nil
}

func quadratize(outline variableOutline, tolerance float64) (*quadraticOutline, error) {
	result := &quadraticOutline{points: make([]Vector, 0, len(outline.outline.Segments)*2), onCurve: make([]bool, 0, len(outline.outline.Segments)*2), deltas: make([][]Vector, len(outline.variations))}

	for index := range result.deltas {
		result.deltas[index] = make([]Vector, 0, len(outline.outline.Segments)*2)
	}

	current := make([]Vector, len(outline.variations)+1)
	points := make([][4]Vector, len(current))
	boundaryScalars := curveBoundaryScalars(outline.variations)
	open := false

	for index, segment := range outline.outline.Segments {
		for variant := range points {
			variantSegment := segment

			if variant > 0 {
				variantSegment = outline.variations[variant-1].deltas[index]
			}

			points[variant] = [4]Vector{current[variant], variantSegment.Points[0], variantSegment.Points[1], variantSegment.Points[2]}
		}

		switch segment.Op {
		case MoveTo, LineTo:
			if segment.Op == MoveTo {
				if open {
					return nil, fmt.Errorf("%w: unclosed contour", ErrInvalid)
				}

				open = true
			}

			for variant := range current {
				current[variant] = points[variant][1]
			}

			appendQuadraticPoint(result, current, true)
		case CurveTo:
			err := approximateCurve(result, points, boundaryScalars, tolerance, 0)
			if err != nil {
				return nil, err
			}

			for variant := range current {
				current[variant] = points[variant][3]
			}
		case ClosePath:
			if !open || len(result.points) == 0 || len(result.points) > 65535 {
				return nil, fmt.Errorf("%w: contour closure or point limit", ErrInvalid)
			}

			result.endPoints = append(result.endPoints, uint16(len(result.points)-1))
			open = false
		}
	}

	if open || len(result.endPoints) > 32767 {
		return nil, fmt.Errorf("%w: contour count or closure", ErrInvalid)
	}

	return result, nil
}

func approximateCurve(result *quadraticOutline, curves [][4]Vector, boundaryScalars [][]float64, tolerance float64, depth int) error {
	if depth > 16 || len(result.points) > 65532 {
		return ErrLimit
	}

	storage := make([]Vector, 2*len(curves))
	controls := storage[:len(curves)]
	errors := storage[len(curves):]
	errorBound := 0.0

	for index, curve := range curves {
		control := scaleVector(subtractVector(scaleVector(addVector(curve[1], curve[2]), 3), addVector(curve[0], curve[3])), 0.25)
		controls[index] = control

		// The difference is D*t*(1-t)*(1-2*t)/2, whose maximum
		// magnitude is |D|/(12*sqrt(3)), before coordinate rounding.
		errors[index] = addVector(subtractVector(curve[3], curve[0]), scaleVector(subtractVector(curve[1], curve[2]), 3))
		errorBound += vectorLength(errors[index]) / (12 * math.Sqrt(3))
	}

	if boundaryScalars != nil {
		errorBound = 0

		for _, scalars := range boundaryScalars {
			difference := errors[0]

			for index, scalar := range scalars {
				difference = addVector(difference, scaleVector(errors[index+1], scalar))
			}

			errorBound = max(errorBound, vectorLength(difference)/(12*math.Sqrt(3)))
		}
	}

	if errorBound <= tolerance {
		appendQuadraticPoint(result, controls, false)

		for index, curve := range curves {
			controls[index] = curve[3]
		}

		appendQuadraticPoint(result, controls, true)

		return nil
	}

	left := make([][4]Vector, len(curves))
	right := make([][4]Vector, len(curves))

	for index, curve := range curves {
		first := midpoint(curve[0], curve[1])
		second := midpoint(curve[1], curve[2])
		third := midpoint(curve[2], curve[3])

		fourth := midpoint(first, second)
		fifth := midpoint(second, third)
		middle := midpoint(fourth, fifth)

		left[index] = [4]Vector{curve[0], first, fourth, middle}
		right[index] = [4]Vector{middle, fifth, third, curve[3]}
	}

	err := approximateCurve(result, left, boundaryScalars, tolerance, depth+1)
	if err != nil {
		return err
	}

	return approximateCurve(result, right, boundaryScalars, tolerance, depth+1)
}

func curveBoundaryScalars(variations []outlineVariation) [][]float64 {
	if len(variations) == 0 {
		return nil
	}

	boundaries := make([]float64, 0, 3+3*len(variations))
	boundaries = append(boundaries, -1, 0, 1)

	for _, variation := range variations {
		if len(variation.region) != 1 {
			return nil
		}

		axis := variation.region[0]
		if axis.Peak == 0 {
			continue
		}

		// Interior endpoint peaks jump from zero to one. Use the triangle
		// bound for these and malformed/non-tent regions instead.
		if axis.Start > axis.Peak || axis.Peak > axis.End || (axis.Start < 0 && axis.End > 0) || (axis.Start == axis.Peak && axis.Start != -1) || (axis.End == axis.Peak && axis.End != 1) {
			return nil
		}

		boundaries = append(boundaries, axis.Start, axis.Peak, axis.End)
	}

	slices.Sort(boundaries)
	boundaries = slices.Compact(boundaries)

	// Between region boundaries the error vector is affine in the axis
	// coordinate; its norm is convex, so a maximum occurs at a boundary.
	result := make([][]float64, len(boundaries))
	storage := make([]float64, len(boundaries)*len(variations))

	for index, boundary := range boundaries {
		result[index] = storage[index*len(variations) : (index+1)*len(variations)]
		coordinate := []float64{boundary}

		for variant, variation := range variations {
			result[index][variant] = variation.region.Scalar(coordinate)
		}
	}

	return result
}

func appendQuadraticPoint(result *quadraticOutline, values []Vector, onCurve bool) {
	result.points = append(result.points, values[0])
	result.onCurve = append(result.onCurve, onCurve)

	for index := range result.deltas {
		result.deltas[index] = append(result.deltas[index], values[index+1])
	}
}

func appendRegion(regions []Region, region Region) []Region {
	for _, existing := range regions {
		if regionsEqual(existing, region) {
			return regions
		}
	}

	return append(regions, region)
}
