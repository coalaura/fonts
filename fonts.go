// Package fonts provides a shared editable OpenType model and format detection.
// The ttf, otf, woff and woff2 packages expose codecs for the same Font.
package fonts

import (
	"fmt"
	"io"

	"github.com/coalaura/fonts/internal/font"
	"github.com/coalaura/fonts/internal/sfnt"
	"github.com/coalaura/fonts/otf"
	"github.com/coalaura/fonts/ttf"
	"github.com/coalaura/fonts/woff"
	"github.com/coalaura/fonts/woff2"
)

const (
	TrueType  = font.TrueType
	CFF       = font.CFF
	MoveTo    = font.MoveTo
	LineTo    = font.LineTo
	CurveTo   = font.CurveTo
	ClosePath = font.ClosePath
	Upright   = font.Upright
	Italic    = font.Italic
	Oblique   = font.Oblique
)

type Font = font.Font
type Flavor = font.Flavor
type Tag = font.Tag
type Collection = font.Collection
type Decoder = font.Decoder
type Encoder = font.Encoder
type Codec = font.Codec
type Metric = font.Metric
type Names = font.Names
type NameRecord = font.NameRecord
type Bounds = font.Bounds
type Point = font.Point
type Component = font.Component
type TrueTypeGlyph = font.TrueTypeGlyph
type Axis = font.Axis
type Instance = font.Instance
type Variations = font.Variations
type RegionAxis = font.RegionAxis
type Region = font.Region
type Layout = font.Layout
type Script = font.Script
type Language = font.Language
type Feature = font.Feature
type Lookup = font.Lookup
type LayoutBody = font.LayoutBody
type LayoutField = font.LayoutField
type FeatureCondition = font.FeatureCondition
type FeatureSubstitution = font.FeatureSubstitution
type FeatureVariation = font.FeatureVariation
type PathOp = font.PathOp
type Vector = font.Vector
type Segment = font.Segment
type Outline = font.Outline
type OutlineBounds = font.OutlineBounds
type ConvertOptions = font.ConvertOptions
type ConversionReport = font.ConversionReport
type FontSpec = font.FontSpec
type Info = font.Info
type FontStyle = font.FontStyle

var (
	ErrInvalid           = font.ErrInvalid
	ErrUnsupported       = font.ErrUnsupported
	ErrOutlineConversion = font.ErrOutlineConversion
	ErrCollection        = font.ErrCollection
	ErrLimit             = font.ErrLimit
	ErrUnrepresentable   = font.ErrUnrepresentable
	ErrLossyConversion   = font.ErrLossyConversion
)

// New creates an empty font. Required tables must be supplied before encoding.
func New(flavor Flavor) *Font {
	return font.New(flavor)
}

func Create(spec FontSpec) (*Font, *ConversionReport, error) {
	return font.Create(spec)
}

func Decode(data []byte) (*Font, error) {
	if len(data) < 4 {
		return nil, fmt.Errorf("%w: font signature", ErrInvalid)
	}

	if string(data[:4]) == "wOF2" {
		return woff2.Decode(data)
	}

	if string(data[:4]) == "wOFF" {
		return woff.Decode(data)
	}

	if string(data[:4]) == "OTTO" {
		return otf.Decode(data)
	}

	return ttf.Decode(data)
}

// Encode writes an uncompressed SFNT, preserving the font's outline flavor.
func Encode(value *Font) ([]byte, error) {
	return sfnt.Encode(value)
}

func Read(reader io.Reader) (*Font, error) {
	data, err := io.ReadAll(io.LimitReader(reader, font.MaxSize+1))
	if err != nil {
		return nil, err
	}

	if len(data) > font.MaxSize {
		return nil, ErrLimit
	}

	return Decode(data)
}

func DecodeCollection(data []byte) (*Collection, error) {
	if len(data) >= 4 && string(data[:4]) == "wOF2" {
		return woff2.DecodeCollection(data)
	}

	return sfnt.DecodeCollection(data)
}

func EncodeCollection(value *Collection) ([]byte, error) {
	return sfnt.EncodeCollection(value)
}
