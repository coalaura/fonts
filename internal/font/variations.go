package font

import (
	"encoding/binary"
	"fmt"
	"math"
)

type Axis struct {
	Tag     Tag
	Minimum float64
	Default float64
	Maximum float64
	Flags   uint16
	NameID  uint16
}

type Instance struct {
	NameID           uint16
	Flags            uint16
	Coordinates      []float64
	PostScriptNameID uint16
}

type Variations struct {
	Axes      []Axis
	Instances []Instance
}

type RegionAxis struct {
	Start float64
	Peak  float64
	End   float64
}

type Region []RegionAxis

type variationData struct {
	indices []uint16
	deltas  [][]int32
}

type variationStore struct {
	regions []Region
	data    []variationData
}

func (font *Font) Variations() (*Variations, error) {
	data, exists := font.tables["fvar"]
	if !exists {
		return &Variations{}, nil
	}

	if len(data) < 16 || binary.BigEndian.Uint32(data) != 0x10000 {
		return nil, fmt.Errorf("%w: fvar header", ErrInvalid)
	}

	offset := int(binary.BigEndian.Uint16(data[4:]))
	axisCount := int(binary.BigEndian.Uint16(data[8:]))
	axisSize := int(binary.BigEndian.Uint16(data[10:]))
	instanceCount := int(binary.BigEndian.Uint16(data[12:]))
	instanceSize := int(binary.BigEndian.Uint16(data[14:]))

	if offset < 16 || offset > len(data) || axisSize < 20 || axisCount > (len(data)-offset)/axisSize || axisCount > 256 {
		return nil, fmt.Errorf("%w: fvar axis records", ErrInvalid)
	}

	result := &Variations{Axes: make([]Axis, axisCount), Instances: make([]Instance, instanceCount)}
	seen := make(map[Tag]bool, axisCount)

	for index := range result.Axes {
		record := data[offset+index*axisSize:]

		axis := Axis{
			Tag:     Tag(record[:4]),
			Minimum: fixed(record[4:]),
			Default: fixed(record[8:]),
			Maximum: fixed(record[12:]),
			Flags:   binary.BigEndian.Uint16(record[16:]),
			NameID:  binary.BigEndian.Uint16(record[18:]),
		}

		if seen[axis.Tag] || axis.Minimum > axis.Default || axis.Default > axis.Maximum {
			return nil, fmt.Errorf("%w: fvar axis range or duplicate tag", ErrInvalid)
		}

		result.Axes[index] = axis
		seen[axis.Tag] = true
	}

	offset += axisCount * axisSize
	if instanceSize < 4+axisCount*4 || instanceCount > (len(data)-offset)/instanceSize {
		return nil, fmt.Errorf("%w: fvar instance records", ErrInvalid)
	}

	for index := range result.Instances {
		record := data[offset+index*instanceSize:]

		instance := Instance{
			NameID:           binary.BigEndian.Uint16(record),
			Flags:            binary.BigEndian.Uint16(record[2:]),
			Coordinates:      make([]float64, axisCount),
			PostScriptNameID: 0xffff,
		}

		for axis := range instance.Coordinates {
			instance.Coordinates[axis] = fixed(record[4+axis*4:])
		}

		if instanceSize >= 6+axisCount*4 {
			instance.PostScriptNameID = binary.BigEndian.Uint16(record[4+axisCount*4:])
		}

		result.Instances[index] = instance
	}

	return result, nil
}

// NormalizeCoordinates clamps design coordinates, normalizes around each axis
// default, and applies the font's avar mapping.
func (font *Font) NormalizeCoordinates(coordinates map[Tag]float64) ([]float64, error) {
	variations, err := font.Variations()
	if err != nil {
		return nil, err
	}

	normalized := make([]float64, len(variations.Axes))

	for tag, coordinate := range coordinates {
		found := false

		for _, axis := range variations.Axes {
			found = found || axis.Tag == tag
		}

		if !found || math.IsNaN(coordinate) || math.IsInf(coordinate, 0) {
			return nil, fmt.Errorf("%w: unknown axis or invalid coordinate %s", ErrInvalid, tag)
		}
	}

	for index, axis := range variations.Axes {
		value := axis.Default

		if supplied, exists := coordinates[axis.Tag]; exists {
			value = max(axis.Minimum, min(axis.Maximum, supplied))
		}

		if value < axis.Default {
			normalized[index] = (value - axis.Default) / (axis.Default - axis.Minimum)
		} else if value > axis.Default {
			normalized[index] = (value - axis.Default) / (axis.Maximum - axis.Default)
		}
	}

	avar, exists := font.tables["avar"]
	if !exists {
		return normalized, nil
	}

	if len(avar) < 8 || binary.BigEndian.Uint16(avar[6:]) != uint16(len(normalized)) {
		return nil, fmt.Errorf("%w: avar header", ErrInvalid)
	}

	if binary.BigEndian.Uint32(avar) != 0x10000 {
		return nil, fmt.Errorf("%w: avar version", ErrUnsupported)
	}

	offset := 8

	for axis := range normalized {
		if offset > len(avar)-2 {
			return nil, fmt.Errorf("%w: avar map count", ErrInvalid)
		}

		count := int(binary.BigEndian.Uint16(avar[offset:]))
		offset += 2

		if count < 3 || count > (len(avar)-offset)/4 {
			return nil, fmt.Errorf("%w: avar segment map", ErrInvalid)
		}

		coordinate := normalized[axis]
		previousFrom := -2.0
		previousTo := -2.0
		mapped := false

		for index := range count {
			from := f2dot14(avar[offset+index*4:])
			to := f2dot14(avar[offset+index*4+2:])

			if from <= previousFrom || from < -1 || from > 1 || to < -1 || to > 1 {
				return nil, fmt.Errorf("%w: avar segment ordering", ErrInvalid)
			}

			if !mapped && coordinate <= from {
				if index == 0 {
					normalized[axis] = to
				} else {
					normalized[axis] = previousTo + (to-previousTo)*(coordinate-previousFrom)/(from-previousFrom)
				}

				mapped = true
			}

			previousFrom = from
			previousTo = to
		}

		offset += count * 4
	}

	return normalized, nil
}

func (region Region) Scalar(coordinates []float64) float64 {
	if len(region) != len(coordinates) {
		return 0
	}

	scalar := 1.0

	for index, axis := range region {
		coordinate := coordinates[index]

		if axis.Peak == 0 || axis.Start > axis.Peak || axis.Peak > axis.End || (axis.Start < 0 && axis.End > 0) {
			continue
		}

		if coordinate == axis.Peak {
			continue
		}

		if coordinate <= axis.Start || coordinate >= axis.End {
			return 0
		}

		if coordinate < axis.Peak {
			scalar *= (coordinate - axis.Start) / (axis.Peak - axis.Start)
		} else {
			scalar *= (axis.End - coordinate) / (axis.End - axis.Peak)
		}
	}

	return scalar
}

func parseVariationStore(data []byte) (*variationStore, error) {
	if len(data) < 8 || binary.BigEndian.Uint16(data) != 1 {
		return nil, fmt.Errorf("%w: item variation store", ErrInvalid)
	}

	regionOffset := int(binary.BigEndian.Uint32(data[2:]))
	count := int(binary.BigEndian.Uint16(data[6:]))

	if count > (len(data)-8)/4 || regionOffset > len(data)-4 || regionOffset < 8+count*4 {
		return nil, fmt.Errorf("%w: variation store offsets", ErrInvalid)
	}

	regionData := data[regionOffset:]
	axes := int(binary.BigEndian.Uint16(regionData))
	regions := int(binary.BigEndian.Uint16(regionData[2:]))

	if axes > 256 || (axes > 0 && regions > (len(regionData)-4)/(axes*6)) {
		return nil, fmt.Errorf("%w: variation regions", ErrInvalid)
	}

	result := &variationStore{regions: make([]Region, regions), data: make([]variationData, count)}
	offset := 4

	for index := range result.regions {
		region := make(Region, axes)

		for axis := range region {
			region[axis] = RegionAxis{Start: f2dot14(regionData[offset:]), Peak: f2dot14(regionData[offset+2:]), End: f2dot14(regionData[offset+4:])}
			offset += 6
		}

		result.regions[index] = region
	}

	for index := range result.data {
		position := int(binary.BigEndian.Uint32(data[8+index*4:]))
		if position > len(data)-6 {
			return nil, fmt.Errorf("%w: variation data offset", ErrInvalid)
		}

		block := data[position:]
		items := int(binary.BigEndian.Uint16(block))
		wordCount := int(binary.BigEndian.Uint16(block[2:]))
		longWords := wordCount&0x8000 != 0

		wordCount &= 0x7fff
		regionCount := int(binary.BigEndian.Uint16(block[4:]))

		if wordCount > regionCount || regionCount > (len(block)-6)/2 {
			return nil, fmt.Errorf("%w: variation data counts", ErrInvalid)
		}

		entry := &result.data[index]
		entry.indices = make([]uint16, regionCount)

		for region := range entry.indices {
			entry.indices[region] = binary.BigEndian.Uint16(block[6+region*2:])
			if int(entry.indices[region]) >= regions {
				return nil, fmt.Errorf("%w: variation region index", ErrInvalid)
			}
		}

		offset = 6 + regionCount*2
		rowSize := regionCount + wordCount

		if longWords {
			rowSize *= 2
		}

		if rowSize > 0 && items > (len(block)-offset)/rowSize {
			return nil, fmt.Errorf("%w: variation delta array", ErrInvalid)
		}

		if uint64(items)*uint64(regionCount) > MaxSize/4 {
			return nil, ErrLimit
		}

		entry.deltas = make([][]int32, items)

		for item := range entry.deltas {
			deltas := make([]int32, regionCount)

			for region := range deltas {
				width := 1

				if region < wordCount {
					width = 2
				}

				if longWords {
					width *= 2
				}

				switch width {
				case 1:
					deltas[region] = int32(int8(block[offset]))
				case 2:
					deltas[region] = int32(int16(binary.BigEndian.Uint16(block[offset:])))
				case 4:
					deltas[region] = int32(binary.BigEndian.Uint32(block[offset:]))
				}

				offset += width
			}

			entry.deltas[item] = deltas
		}
	}

	return result, nil
}

func fixed(data []byte) float64 {
	return float64(int32(binary.BigEndian.Uint32(data))) / 65536
}

func f2dot14(data []byte) float64 {
	return float64(int16(binary.BigEndian.Uint16(data))) / 16384
}
