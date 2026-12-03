// Package ttf decodes and encodes OpenType fonts with TrueType outlines.
package ttf

import (
	"fmt"

	"github.com/coalaura/fonts/internal/font"
	"github.com/coalaura/fonts/internal/sfnt"
)

type Codec struct{}

func (Codec) Decode(data []byte) (*font.Font, error) {
	return Decode(data)
}

func (Codec) Encode(value *font.Font) ([]byte, error) {
	return Encode(value)
}

func Decode(data []byte) (*font.Font, error) {
	value, err := sfnt.Decode(data)
	if err != nil {
		return nil, err
	}

	if value.Flavor() != font.TrueType {
		return nil, fmt.Errorf("%w: expected TrueType outlines", font.ErrInvalid)
	}

	return value, nil
}

func Encode(value *font.Font) ([]byte, error) {
	if value == nil {
		return nil, font.ErrInvalid
	}

	if value.Flavor() != font.TrueType {
		return nil, font.ErrOutlineConversion
	}

	return sfnt.Encode(value)
}

func DecodeCollection(data []byte) (*font.Collection, error) {
	return sfnt.DecodeCollection(data)
}

func EncodeCollection(value *font.Collection) ([]byte, error) {
	return sfnt.EncodeCollection(value)
}
