package font

import (
	"encoding/binary"
	"fmt"
	"math"
	"slices"
)

func (font *Font) repairPointReferences(result *Font) error {
	if font.HasTable("BASE") {
		err := repairBaselines(result.tables["BASE"], font.IsVariable())
		if err != nil {
			return err
		}
	}

	pointTables := []Tag{"ankr", "kerx", "lcar", "opbd", "bsln"}

	for _, tag := range pointTables {
		if font.HasTable(tag) {
			return fmt.Errorf("%w: cross-outline conversion with %s", ErrUnsupported, tag)
		}
	}

	data := result.tables["GDEF"]
	if len(data) > 0 {
		if len(data) < 12 {
			return fmt.Errorf("%w: GDEF header", ErrInvalid)
		}

		attachments := int(binary.BigEndian.Uint16(data[6:]))
		if attachments != 0 {
			preserved, attachmentErr := font.remapAttachments(result, font.tables["GDEF"], attachments)
			if attachmentErr != nil {
				return attachmentErr
			}

			if !preserved {
				binary.BigEndian.PutUint16(data[6:], 0)
			}

			data = result.tables["GDEF"]
		}

		offset := int(binary.BigEndian.Uint16(data[8:]))
		if offset != 0 {
			err := font.repairCarets(result, offset)
			if err != nil {
				return err
			}
		}
	}

	layout, err := result.Layout("GPOS")
	if err != nil {
		return err
	}

	data = result.tables["GPOS"]

	for _, lookup := range layout.Lookups {
		for _, subtable := range lookup.SubtableOffsets {
			err = repairAnchors(data, int(subtable), lookup.Type, font.IsVariable())
			if err != nil {
				return err
			}
		}
	}

	return nil
}

func (font *Font) remapAttachments(target *Font, data []byte, offset int) (bool, error) {
	if offset > len(data)-4 {
		return false, ErrInvalid
	}

	glyphs, err := coverageGlyphs(data, offset+int(binary.BigEndian.Uint16(data[offset:])))
	if err != nil {
		return false, err
	}

	count := int(binary.BigEndian.Uint16(data[offset+2:]))
	if count != len(glyphs) || count > (len(data)-offset-4)/2 {
		return false, ErrInvalid
	}

	beforeOperation, err := font.metricOperation(false)
	if err != nil {
		return false, err
	}

	afterOperation, err := target.metricOperation(false)
	if err != nil {
		return false, err
	}

	regions, err := beforeOperation.attachmentRegions()
	if err != nil {
		return false, err
	}

	// Build a new list: AttachPoint records may be shared by unrelated glyphs.
	// Source indices must stay immutable until every glyph has been remapped.
	list := make([]byte, 4+count*2)
	if len(list) > 65535 || len(target.tables["GDEF"]) > 65535 {
		return false, nil
	}

	binary.BigEndian.PutUint16(list, uint16(len(list)))
	binary.BigEndian.PutUint16(list[2:], uint16(count))
	list = binary.BigEndian.AppendUint16(list, 1)
	list = binary.BigEndian.AppendUint16(list, uint16(count))

	for _, glyph := range glyphs {
		list = binary.BigEndian.AppendUint16(list, glyph)
	}

	for index, glyph := range glyphs {
		position := offset + int(binary.BigEndian.Uint16(data[offset+4+index*2:]))

		points, pointErr := listCount(data, position, 2)
		if pointErr != nil {
			return false, pointErr
		}

		before, beforeErr := beforeOperation.attachmentPoints(glyph, nil)
		if beforeErr != nil {
			return false, beforeErr
		}

		after, afterErr := afterOperation.attachmentPoints(glyph, nil)
		if afterErr != nil {
			return false, afterErr
		}

		beforeInstances := make([][]Vector, len(regions))
		afterInstances := make([][]Vector, len(regions))

		for regionIndex, region := range regions {
			beforeInstances[regionIndex], err = beforeOperation.attachmentPoints(glyph, region)
			if err != nil {
				return false, err
			}

			afterInstances[regionIndex], err = afterOperation.attachmentPoints(glyph, region)
			if err != nil {
				return false, err
			}
		}

		remapped := make([]uint16, points)

		for point := range points {
			field := position + 2 + point*2

			original := int(binary.BigEndian.Uint16(data[field:]))
			if original >= len(before) {
				return false, ErrInvalid
			}

			found := -1

			for candidate, value := range after {
				if value == before[original] {
					matches := true

					for regionIndex := range regions {
						if beforeInstances[regionIndex][original] != afterInstances[regionIndex][candidate] {
							matches = false

							break
						}
					}

					if matches {
						found = candidate

						break
					}
				}
			}

			if found < 0 || found > 65535 {
				return false, nil
			}

			remapped[point] = uint16(found)
		}

		slices.Sort(remapped)

		if len(list) > 65535 {
			return false, nil
		}

		binary.BigEndian.PutUint16(list[4+index*2:], uint16(len(list)))
		list = binary.BigEndian.AppendUint16(list, uint16(len(remapped)))

		for _, mapped := range remapped {
			list = binary.BigEndian.AppendUint16(list, mapped)
		}
	}

	output := target.tables["GDEF"]

	start := len(output)
	if len(list) > MaxSize-start {
		return false, ErrLimit
	}

	output = append(output, list...)
	binary.BigEndian.PutUint16(output[6:], uint16(start))

	target.tables["GDEF"] = output

	return true, nil
}

func (operation *metricOperation) attachmentRegions() ([]Region, error) {
	font := operation.font
	if !font.IsVariable() {
		return nil, nil
	}

	if font.flavor == TrueType {
		return operation.gvarRegions()
	}

	cff := operation.cff
	if cff.store == nil {
		return nil, nil
	}

	return cff.store.regions, nil
}

func (operation *metricOperation) attachmentPoints(glyph uint16, region Region) ([]Vector, error) {
	font := operation.font
	if font.flavor == TrueType {
		expanded, err := operation.expandGlyph(glyph, nil, region, 0)
		if err != nil {
			return nil, err
		}

		native, _, err := operation.nativeGlyph(glyph)
		if err != nil {
			return nil, err
		}

		origin := float64(native.Bounds.XMin) - float64(operation.metrics[glyph].Bearing)

		if region != nil {
			deltas, deltaErr := operation.metricDeltas(glyph, region)
			if deltaErr != nil {
				return nil, deltaErr
			}

			origin += deltas[0].X
		}

		for index := range expanded.points {
			expanded.points[index].X -= origin
		}

		return expanded.points, nil
	}

	cff := operation.cff

	var weights []float64

	if cff.store != nil {
		weights = make([]float64, len(cff.store.regions))

		for index, candidate := range cff.store.regions {
			if region != nil && regionsEqual(candidate, region) {
				weights[index] = 1
			}
		}
	}

	outline, err := cff.outline(glyph, weights, 0)
	if err != nil {
		return nil, err
	}

	points := make([]Vector, 0, len(outline.Segments)*3)
	contourStart := 0

	for _, segment := range outline.Segments {
		if segment.Op == MoveTo {
			contourStart = len(points)
		}

		if segment.Op == ClosePath {
			// FreeType removes an explicit duplicate closing point in CFF outlines.
			if len(points) > contourStart+1 && points[len(points)-1] == points[contourStart] {
				points = points[:len(points)-1]
			}

			continue
		}

		count := 1

		if segment.Op == CurveTo {
			count = 3
		}

		points = append(points, segment.Points[:count]...)
	}

	return points, nil
}

func (font *Font) repairCarets(target *Font, offset int) error {
	data := font.tables["GDEF"]
	if offset > len(data)-4 {
		return fmt.Errorf("%w: GDEF ligature caret list", ErrInvalid)
	}

	glyphs, err := coverageGlyphs(data, offset+int(binary.BigEndian.Uint16(data[offset:])))
	if err != nil {
		return err
	}

	count := int(binary.BigEndian.Uint16(data[offset+2:]))
	if count != len(glyphs) || count > (len(data)-offset-4)/2 {
		return fmt.Errorf("%w: GDEF ligature count", ErrInvalid)
	}

	var (
		operation      *metricOperation
		afterOperation *metricOperation
		regions        []Region
		result         []byte
	)

	for index, glyphID := range glyphs {
		position := offset + int(binary.BigEndian.Uint16(data[offset+4+index*2:]))

		caretCount, countErr := listCount(data, position, 2)
		if countErr != nil {
			return countErr
		}

		pointCarets := false

		for caret := range caretCount {
			caretOffset := position + int(binary.BigEndian.Uint16(data[position+2+caret*2:]))
			if caretOffset > len(data)-4 {
				return fmt.Errorf("%w: GDEF caret offset", ErrInvalid)
			}

			if binary.BigEndian.Uint16(data[caretOffset:]) == 2 {
				pointCarets = true
			}
		}

		if !pointCarets {
			continue
		}

		if operation == nil {
			operation, err = font.metricOperation(false)
			if err != nil {
				return err
			}

			afterOperation, err = target.metricOperation(false)
			if err != nil {
				return err
			}

			regions, err = operation.attachmentRegions()
			if err != nil {
				return err
			}

			result = append([]byte(nil), target.tables["GDEF"]...)
		}

		points, glyphErr := operation.attachmentPoints(glyphID, nil)
		if glyphErr != nil {
			return glyphErr
		}
		// LigGlyph and CaretValue records can both be shared. Resolve every
		// point from the immutable source before giving this glyph its own records.
		start := len(result)
		if start-offset > 65535 {
			return fmt.Errorf("%w: GDEF ligature offset", ErrUnsupported)
		}

		binary.BigEndian.PutUint16(result[offset+4+index*2:], uint16(start-offset))
		result = binary.BigEndian.AppendUint16(result, uint16(caretCount))
		result = append(result, make([]byte, caretCount*2)...)

		for caret := range caretCount {
			caretOffset := position + int(binary.BigEndian.Uint16(data[position+2+caret*2:]))

			if len(result)-start > 65535 {
				return fmt.Errorf("%w: GDEF caret offset", ErrUnsupported)
			}

			binary.BigEndian.PutUint16(result[start+2+caret*2:], uint16(len(result)-start))

			if binary.BigEndian.Uint16(data[caretOffset:]) != 2 {
				result, err = appendCoordinateCaret(result, data, caretOffset)
				if err != nil {
					return err
				}

				continue
			}

			point := int(binary.BigEndian.Uint16(data[caretOffset+2:]))
			if point >= len(points) {
				return fmt.Errorf("%w: GDEF caret point index", ErrInvalid)
			}

			mapped := -1

			// Explicit vertical metrics preserve the origin used by directional
			// point carets. Synthesized origins differ between outline formats.
			if font.HasTable("vmtx") && target.HasTable("vmtx") {
				mapped, err = operation.remapCaretPoint(afterOperation, glyphID, point, points[point], regions)
				if err != nil {
					return err
				}
			}

			if mapped >= 0 {
				result = binary.BigEndian.AppendUint16(result, 2)
				result = binary.BigEndian.AppendUint16(result, uint16(mapped))

				continue
			}

			if font.IsVariable() {
				return fmt.Errorf("%w: variable directional GDEF caret has no stable target point", ErrUnsupported)
			}

			coordinate := math.Round(points[point].X)
			if coordinate < -32768 || coordinate > 32767 {
				return fmt.Errorf("%w: GDEF caret coordinate", ErrUnsupported)
			}

			result = binary.BigEndian.AppendUint16(result, 1)
			result = binary.BigEndian.AppendUint16(result, uint16(int16(coordinate)))
		}
	}

	if result != nil {
		target.tables["GDEF"] = result
	}

	return nil
}

func (operation *metricOperation) remapCaretPoint(target *metricOperation, glyph uint16, point int, value Vector, regions []Region) (int, error) {
	points, err := target.attachmentPoints(glyph, nil)
	if err != nil {
		return -1, err
	}

	for candidate, targetValue := range points {
		if candidate > 65535 || targetValue != value {
			continue
		}

		matches := true

		for _, region := range regions {
			before, beforeErr := operation.attachmentPoints(glyph, region)
			if beforeErr != nil {
				return -1, beforeErr
			}

			after, afterErr := target.attachmentPoints(glyph, region)
			if afterErr != nil {
				return -1, afterErr
			}

			if point >= len(before) || candidate >= len(after) || before[point] != after[candidate] {
				matches = false

				break
			}
		}

		if matches {
			return candidate, nil
		}
	}

	return -1, nil
}

func appendCoordinateCaret(destination, source []byte, offset int) ([]byte, error) {
	format := binary.BigEndian.Uint16(source[offset:])
	if format == 1 {
		return append(destination, source[offset:offset+4]...), nil
	}

	if format != 3 || offset > len(source)-6 {
		return nil, fmt.Errorf("%w: GDEF caret format", ErrInvalid)
	}

	deviceOffset := int(binary.BigEndian.Uint16(source[offset+4:]))
	if deviceOffset == 0 {
		return append(destination, source[offset:offset+6]...), nil
	}

	device := offset + deviceOffset
	if device > len(source)-6 {
		return nil, fmt.Errorf("%w: GDEF caret device", ErrInvalid)
	}

	start := int(binary.BigEndian.Uint16(source[device:]))
	end := int(binary.BigEndian.Uint16(source[device+2:]))
	deltaFormat := binary.BigEndian.Uint16(source[device+4:])
	size := 6

	if deltaFormat != 0x8000 {
		if deltaFormat < 1 || deltaFormat > 3 || end < start {
			return nil, fmt.Errorf("%w: GDEF caret device format", ErrInvalid)
		}

		size += ((end-start+1)*(1<<deltaFormat) + 15) / 16 * 2
	}

	if size > len(source)-device || len(destination)+6+size > MaxSize {
		return nil, fmt.Errorf("%w: GDEF caret device length", ErrInvalid)
	}

	destination = append(destination, source[offset:offset+4]...)
	destination = binary.BigEndian.AppendUint16(destination, 6)
	return append(destination, source[device:device+size]...), nil
}

func coverageGlyphs(data []byte, offset int) ([]uint16, error) {
	if offset < 0 || offset > len(data)-4 {
		return nil, fmt.Errorf("%w: coverage offset", ErrInvalid)
	}

	format := binary.BigEndian.Uint16(data[offset:])
	count := int(binary.BigEndian.Uint16(data[offset+2:]))

	if format == 1 {
		if count > (len(data)-offset-4)/2 {
			return nil, fmt.Errorf("%w: coverage glyphs", ErrInvalid)
		}

		result := make([]uint16, count)

		for index := range result {
			result[index] = binary.BigEndian.Uint16(data[offset+4+index*2:])
		}

		return result, nil
	}

	if format != 2 || count > (len(data)-offset-4)/6 {
		return nil, fmt.Errorf("%w: coverage ranges", ErrInvalid)
	}

	result := make([]uint16, 0, count)

	for index := range count {
		record := data[offset+4+index*6:]

		first := int(binary.BigEndian.Uint16(record))
		last := int(binary.BigEndian.Uint16(record[2:]))
		start := int(binary.BigEndian.Uint16(record[4:]))

		if last < first || start != len(result) || len(result)+last-first+1 > 65536 {
			return nil, fmt.Errorf("%w: coverage range order", ErrInvalid)
		}

		for glyph := first; glyph <= last; glyph++ {
			result = append(result, uint16(glyph))
		}
	}

	return result, nil
}

func repairAnchors(data []byte, offset int, lookupType uint16, variable bool) error {
	if offset < 0 || offset > len(data)-2 {
		return fmt.Errorf("%w: GPOS subtable offset", ErrInvalid)
	}

	if lookupType == 9 {
		if offset > len(data)-8 || binary.BigEndian.Uint16(data[offset:]) != 1 {
			return fmt.Errorf("%w: GPOS extension", ErrInvalid)
		}

		innerType := binary.BigEndian.Uint16(data[offset+2:])
		if innerType == 9 {
			return fmt.Errorf("%w: recursive GPOS extension", ErrInvalid)
		}

		return repairAnchors(data, offset+BoundedUint32(data[offset+4:]), innerType, variable)
	}

	if lookupType < 3 || lookupType > 6 {
		return nil
	}

	if binary.BigEndian.Uint16(data[offset:]) != 1 {
		return fmt.Errorf("%w: GPOS anchor subtable format", ErrInvalid)
	}

	if lookupType == 3 {
		if offset > len(data)-6 {
			return fmt.Errorf("%w: GPOS cursive header", ErrInvalid)
		}

		count := int(binary.BigEndian.Uint16(data[offset+4:]))
		if count > (len(data)-offset-6)/4 {
			return fmt.Errorf("%w: GPOS cursive records", ErrInvalid)
		}

		for index := range count * 2 {
			err := repairAnchor(data, offset, offset+6+index*2, variable)
			if err != nil {
				return err
			}
		}

		return nil
	}

	if offset > len(data)-12 {
		return fmt.Errorf("%w: GPOS mark header", ErrInvalid)
	}

	classes := int(binary.BigEndian.Uint16(data[offset+6:]))
	marks := offset + int(binary.BigEndian.Uint16(data[offset+8:]))

	markCount, err := listCount(data, marks, 4)
	if err != nil {
		return err
	}

	for mark := range markCount {
		err = repairAnchor(data, marks, marks+4+mark*4, variable)
		if err != nil {
			return err
		}
	}

	bases := offset + int(binary.BigEndian.Uint16(data[offset+10:]))

	if lookupType == 5 {
		ligatures, countErr := listCount(data, bases, 2)
		if countErr != nil {
			return countErr
		}

		for ligature := range ligatures {
			attachment := bases + int(binary.BigEndian.Uint16(data[bases+2+ligature*2:]))

			err = repairAnchorArray(data, attachment, classes, variable)
			if err != nil {
				return err
			}
		}

		return nil
	}

	return repairAnchorArray(data, bases, classes, variable)
}

func repairAnchorArray(data []byte, offset, classes int, variable bool) error {
	if classes < 1 {
		return fmt.Errorf("%w: GPOS mark class count", ErrInvalid)
	}

	count, err := listCount(data, offset, classes*2)
	if err != nil {
		return err
	}

	for index := range count * classes {
		err = repairAnchor(data, offset, offset+2+index*2, variable)
		if err != nil {
			return err
		}
	}

	return nil
}

func repairAnchor(data []byte, base, field int, variable bool) error {
	anchorOffset := int(binary.BigEndian.Uint16(data[field:]))
	if anchorOffset == 0 {
		return nil
	}

	position := base + anchorOffset
	if position > len(data)-6 {
		return fmt.Errorf("%w: GPOS anchor offset", ErrInvalid)
	}

	if binary.BigEndian.Uint16(data[position:]) == 2 {
		if variable {
			return fmt.Errorf("%w: variable point-based GPOS anchor", ErrUnsupported)
		}

		binary.BigEndian.PutUint16(data[position:], 1)
	}

	return nil
}

func repairBaselines(data []byte, variable bool) error {
	if len(data) < 8 || binary.BigEndian.Uint16(data) != 1 {
		return fmt.Errorf("%w: BASE header", ErrInvalid)
	}

	for axisIndex := range 2 {
		axis := int(binary.BigEndian.Uint16(data[4+axisIndex*2:]))
		if axis == 0 {
			continue
		}

		if axis > len(data)-4 {
			return fmt.Errorf("%w: BASE axis", ErrInvalid)
		}

		list := axis + int(binary.BigEndian.Uint16(data[axis+2:]))

		count, err := listCount(data, list, 6)
		if err != nil {
			return err
		}

		for scriptIndex := range count {
			script := list + int(binary.BigEndian.Uint16(data[list+6+scriptIndex*6:]))
			if script > len(data)-6 {
				return fmt.Errorf("%w: BASE script", ErrInvalid)
			}

			valuesOffset := int(binary.BigEndian.Uint16(data[script:]))
			if valuesOffset != 0 {
				values := script + valuesOffset

				valueCount, countErr := listCount(data, values+2, 2)
				if countErr != nil {
					return countErr
				}

				for value := range valueCount {
					err = repairBaseCoordinate(data, values, values+4+value*2, variable)
					if err != nil {
						return err
					}
				}
			}

			defaultMinMax := int(binary.BigEndian.Uint16(data[script+2:]))
			if defaultMinMax != 0 {
				err = repairMinMax(data, script+defaultMinMax, variable)
				if err != nil {
					return err
				}
			}

			languages, countErr := listCount(data, script+4, 6)
			if countErr != nil {
				return countErr
			}

			for language := range languages {
				position := script + int(binary.BigEndian.Uint16(data[script+10+language*6:]))

				err = repairMinMax(data, position, variable)
				if err != nil {
					return err
				}
			}
		}
	}

	return nil
}

func repairMinMax(data []byte, offset int, variable bool) error {
	count, err := listCount(data, offset+4, 8)
	if err != nil {
		return err
	}

	for index := range 2 {
		err = repairBaseCoordinate(data, offset, offset+index*2, variable)
		if err != nil {
			return err
		}
	}

	for index := range count {
		for field := range 2 {
			err = repairBaseCoordinate(data, offset, offset+10+index*8+field*2, variable)
			if err != nil {
				return err
			}
		}
	}

	return nil
}

func repairBaseCoordinate(data []byte, base, field int, variable bool) error {
	coordinateOffset := int(binary.BigEndian.Uint16(data[field:]))
	if coordinateOffset == 0 {
		return nil
	}

	position := base + coordinateOffset
	if position > len(data)-4 {
		return fmt.Errorf("%w: BASE coordinate", ErrInvalid)
	}

	if binary.BigEndian.Uint16(data[position:]) == 2 {
		if variable {
			return fmt.Errorf("%w: variable point-based BASE coordinate", ErrUnsupported)
		}

		binary.BigEndian.PutUint16(data[position:], 1)
	}

	return nil
}
