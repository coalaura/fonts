package font

import (
	"encoding/binary"
	"fmt"
)

type FeatureCondition struct {
	AxisIndex uint16
	Minimum   float64
	Maximum   float64
}

type FeatureSubstitution struct {
	FeatureIndex     uint16
	LookupIndices    []uint16
	ParametersOffset uint16
}

type FeatureVariation struct {
	Conditions    []FeatureCondition
	Substitutions []FeatureSubstitution
}

func readFeatureVariations(data []byte, features, lookups int) ([]FeatureVariation, error) {
	if len(data) < 8 || binary.BigEndian.Uint32(data) != 0x10000 {
		return nil, fmt.Errorf("%w: feature variations header", ErrInvalid)
	}

	count := BoundedUint32(data[4:])
	if count > (len(data)-8)/8 {
		return nil, ErrInvalid
	}

	result := make([]FeatureVariation, count)

	for index := range result {
		conditions := BoundedUint32(data[8+index*8:])
		substitutions := BoundedUint32(data[12+index*8:])

		if conditions > len(data)-2 || substitutions > len(data)-6 {
			return nil, ErrInvalid
		}

		if conditions != 0 {
			conditionCount := int(binary.BigEndian.Uint16(data[conditions:]))
			if conditionCount > (len(data)-conditions-2)/4 {
				return nil, ErrInvalid
			}

			result[index].Conditions = make([]FeatureCondition, conditionCount)

			for condition := range result[index].Conditions {
				offset := conditions + BoundedUint32(data[conditions+2+condition*4:])
				if offset > len(data)-8 {
					return nil, ErrInvalid
				}

				if binary.BigEndian.Uint16(data[offset:]) != 1 {
					return nil, fmt.Errorf("%w: feature variation condition format", ErrUnsupported)
				}

				value := FeatureCondition{AxisIndex: binary.BigEndian.Uint16(data[offset+2:]), Minimum: float64(int16(binary.BigEndian.Uint16(data[offset+4:]))) / 16384, Maximum: float64(int16(binary.BigEndian.Uint16(data[offset+6:]))) / 16384}
				if value.Minimum > value.Maximum || value.Minimum < -1 || value.Maximum > 1 {
					return nil, ErrInvalid
				}

				result[index].Conditions[condition] = value
			}
		}

		if substitutions == 0 {
			continue
		}

		if binary.BigEndian.Uint32(data[substitutions:]) != 0x10000 {
			return nil, ErrInvalid
		}

		substitutionCount := int(binary.BigEndian.Uint16(data[substitutions+4:]))
		if substitutionCount > (len(data)-substitutions-6)/6 {
			return nil, ErrInvalid
		}

		result[index].Substitutions = make([]FeatureSubstitution, substitutionCount)

		for replacement := range result[index].Substitutions {
			record := data[substitutions+6+replacement*6:]

			feature := binary.BigEndian.Uint16(record)
			offset := substitutions + BoundedUint32(record[2:])

			if int(feature) >= features || offset > len(data)-4 {
				return nil, ErrInvalid
			}

			lookupCount := int(binary.BigEndian.Uint16(data[offset+2:]))
			if lookupCount > (len(data)-offset-4)/2 {
				return nil, ErrInvalid
			}

			value := FeatureSubstitution{FeatureIndex: feature, ParametersOffset: binary.BigEndian.Uint16(data[offset:]), LookupIndices: make([]uint16, lookupCount)}

			for lookup := range value.LookupIndices {
				value.LookupIndices[lookup] = binary.BigEndian.Uint16(data[offset+4+lookup*2:])
				if int(value.LookupIndices[lookup]) >= lookups {
					return nil, ErrInvalid
				}
			}

			result[index].Substitutions[replacement] = value
		}
	}

	return result, nil
}
