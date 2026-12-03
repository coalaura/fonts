package font

import (
	"encoding/binary"
	"fmt"
	"sort"
	"unicode/utf16"
)

type NameRecord struct {
	PlatformID uint16
	EncodingID uint16
	LanguageID uint16
	NameID     uint16
	Value      []byte
}

type Names struct {
	Records      []NameRecord
	LanguageTags []string
}

func (record NameRecord) Text() (string, error) {
	if record.PlatformID == 0 || record.PlatformID == 3 {
		return decodeUTF16(record.Value)
	}

	return "", fmt.Errorf("%w: name encoding %d/%d; raw Value is available", ErrUnsupported, record.PlatformID, record.EncodingID)
}

func (font *Font) Names() (*Names, error) {
	data := font.tables["name"]
	if len(data) < 6 {
		return nil, fmt.Errorf("%w: name header", ErrInvalid)
	}

	format := binary.BigEndian.Uint16(data)
	count := int(binary.BigEndian.Uint16(data[2:]))
	storage := int(binary.BigEndian.Uint16(data[4:]))

	if format > 1 || count > (len(data)-6)/12 || storage > len(data) || storage < 6+count*12 {
		return nil, fmt.Errorf("%w: name directory", ErrInvalid)
	}

	result := &Names{Records: make([]NameRecord, count)}

	for index := range result.Records {
		record := data[6+index*12:]

		length := int(binary.BigEndian.Uint16(record[8:]))
		offset := storage + int(binary.BigEndian.Uint16(record[10:]))

		if offset > len(data)-length {
			return nil, fmt.Errorf("%w: name string bounds", ErrInvalid)
		}

		result.Records[index] = NameRecord{
			PlatformID: binary.BigEndian.Uint16(record),
			EncodingID: binary.BigEndian.Uint16(record[2:]),
			LanguageID: binary.BigEndian.Uint16(record[4:]),
			NameID:     binary.BigEndian.Uint16(record[6:]),
			Value:      append([]byte(nil), data[offset:offset+length]...),
		}
	}

	if format == 1 {
		offset := 6 + count*12
		if offset > len(data)-2 {
			return nil, fmt.Errorf("%w: language tag count", ErrInvalid)
		}

		languages := int(binary.BigEndian.Uint16(data[offset:]))
		offset += 2

		if languages > (len(data)-offset)/4 || storage < offset+languages*4 {
			return nil, fmt.Errorf("%w: language tag directory", ErrInvalid)
		}

		result.LanguageTags = make([]string, languages)

		for index := range result.LanguageTags {
			length := int(binary.BigEndian.Uint16(data[offset+index*4:]))
			start := storage + int(binary.BigEndian.Uint16(data[offset+index*4+2:]))

			if start > len(data)-length {
				return nil, fmt.Errorf("%w: language tag bounds", ErrInvalid)
			}

			text, err := decodeUTF16(data[start : start+length])
			if err != nil {
				return nil, err
			}

			result.LanguageTags[index] = text
		}
	}

	return result, nil
}

// SetName replaces or adds a Unicode name without removing other languages or
// name IDs referenced by layout and variation tables.
func (font *Font) SetName(nameID, languageID uint16, text string) error {
	names, err := font.Names()
	if err != nil {
		return err
	}

	value := encodeUTF16(text)
	found := false

	for index := range names.Records {
		record := &names.Records[index]
		if record.NameID == nameID && record.LanguageID == languageID && record.PlatformID == 3 && (record.EncodingID == 1 || record.EncodingID == 10) {
			record.Value = value
			found = true
		}
	}

	if !found {
		names.Records = append(names.Records, NameRecord{PlatformID: 3, EncodingID: 1, LanguageID: languageID, NameID: nameID, Value: value})
	}

	data, err := encodeNames(names)
	if err != nil {
		return err
	}

	return font.SetTable("name", data)
}

func encodeNames(names *Names) ([]byte, error) {
	if len(names.Records) > 65535 || len(names.LanguageTags) > 32768 {
		return nil, ErrLimit
	}

	sort.SliceStable(names.Records, func(left, right int) bool {
		first := names.Records[left]
		second := names.Records[right]

		if first.PlatformID != second.PlatformID {
			return first.PlatformID < second.PlatformID
		}

		if first.EncodingID != second.EncodingID {
			return first.EncodingID < second.EncodingID
		}

		if first.LanguageID != second.LanguageID {
			return first.LanguageID < second.LanguageID
		}

		return first.NameID < second.NameID
	})

	storage := 6 + len(names.Records)*12

	if len(names.LanguageTags) > 0 {
		storage += 2 + len(names.LanguageTags)*4
	}

	if storage > 65535 {
		return nil, ErrLimit
	}

	result := make([]byte, storage)
	binary.BigEndian.PutUint16(result[2:], uint16(len(names.Records)))
	binary.BigEndian.PutUint16(result[4:], uint16(storage))

	for index, record := range names.Records {
		if len(record.Value) > 65535 || len(result)-storage > 65535 {
			return nil, ErrLimit
		}

		entry := result[6+index*12:]
		binary.BigEndian.PutUint16(entry, record.PlatformID)
		binary.BigEndian.PutUint16(entry[2:], record.EncodingID)
		binary.BigEndian.PutUint16(entry[4:], record.LanguageID)
		binary.BigEndian.PutUint16(entry[6:], record.NameID)
		binary.BigEndian.PutUint16(entry[8:], uint16(len(record.Value)))
		binary.BigEndian.PutUint16(entry[10:], uint16(len(result)-storage))

		result = append(result, record.Value...)
	}

	if len(names.LanguageTags) > 0 {
		binary.BigEndian.PutUint16(result, 1)
		offset := 6 + len(names.Records)*12
		binary.BigEndian.PutUint16(result[offset:], uint16(len(names.LanguageTags)))

		for index, tag := range names.LanguageTags {
			value := encodeUTF16(tag)
			if len(value) > 65535 || len(result)-storage > 65535 {
				return nil, ErrLimit
			}

			entry := result[offset+2+index*4:]
			binary.BigEndian.PutUint16(entry, uint16(len(value)))
			binary.BigEndian.PutUint16(entry[2:], uint16(len(result)-storage))

			result = append(result, value...)
		}
	}

	return result, nil
}

func decodeUTF16(data []byte) (string, error) {
	if len(data)%2 != 0 {
		return "", fmt.Errorf("%w: UTF-16 length", ErrInvalid)
	}

	units := make([]uint16, len(data)/2)

	for index := range units {
		units[index] = binary.BigEndian.Uint16(data[index*2:])
	}

	return string(utf16.Decode(units)), nil
}

func encodeUTF16(text string) []byte {
	units := utf16.Encode([]rune(text))
	result := make([]byte, len(units)*2)

	for index, unit := range units {
		binary.BigEndian.PutUint16(result[index*2:], unit)
	}

	return result
}
