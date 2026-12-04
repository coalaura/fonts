// Package font contains the shared, container-independent OpenType model.
package font

import (
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
)

const (
	TrueType Flavor = 0x00010000
	CFF      Flavor = 0x4f54544f
	MaxSize         = 256 << 20
)

type Flavor uint32

// Tag is a four-byte OpenType table or feature identifier.
type Tag string

// Font owns its tables. Accessors return independent data, and setters copy
// their inputs. A Font may be read concurrently, but edits require exclusion.
type Font struct {
	flavor        Flavor
	signature     uint32
	layoutChanges []string
	tables        map[Tag][]byte
	tableOrder    []Tag
	metadata      []byte
	privateData   []byte
	majorVersion  uint16
	minorVersion  uint16
}

type Collection struct {
	Fonts []*Font
}

type Decoder interface {
	Decode([]byte) (*Font, error)
}

type Encoder interface {
	Encode(*Font) ([]byte, error)
}

type Codec interface {
	Decoder
	Encoder
}

var (
	ErrInvalid           = errors.New("fonts: invalid font")
	ErrUnsupported       = errors.New("fonts: unsupported font operation")
	ErrOutlineConversion = errors.New("fonts: outline conversion required")
	ErrCollection        = errors.New("fonts: collection requires DecodeCollection")
	ErrLimit             = errors.New("fonts: resource limit exceeded")
	ErrUnrepresentable   = errors.New("fonts: conversion is not representable")
	ErrLossyConversion   = errors.New("fonts: strict conversion would lose information")
)

func (font *Font) Flavor() Flavor {
	return font.flavor
}

// SFNTSignature retains the source signature independently of the outline flavor.
func (font *Font) SFNTSignature() uint32 {
	if font.signature != 0 {
		return font.signature
	}

	return uint32(font.flavor)
}

// SFNTLayoutChanges reports source layout details that an SFNT rebuild normalizes.
func (font *Font) SFNTLayoutChanges() []string {
	return slices.Clone(font.layoutChanges)
}

// SetSFNTLayoutChanges records diagnostics while source offsets are available.
func (font *Font) SetSFNTLayoutChanges(changes []string) {
	font.layoutChanges = slices.Clone(changes)
}

func (font *Font) Clone() *Font {
	result := New(font.flavor)
	result.signature = font.signature
	result.layoutChanges = slices.Clone(font.layoutChanges)

	for tag, data := range font.tables {
		result.tables[tag] = append([]byte(nil), data...)
	}

	result.SetWOFFMetadata(font.metadata, font.privateData)
	result.majorVersion = font.majorVersion
	result.minorVersion = font.minorVersion
	result.tableOrder = slices.Clone(font.tableOrder)

	return result
}

func (font *Font) Tags() []Tag {
	tags := make([]Tag, 0, len(font.tables))

	for tag := range font.tables {
		tags = append(tags, tag)
	}

	slices.Sort(tags)

	return tags
}

func (font *Font) HasTable(tag Tag) bool {
	_, exists := font.tables[tag]
	return exists
}

// TableOrder returns surviving source tables in physical order, followed by new
// tables in tag order. Fonts without a source layout use tag order throughout.
func (font *Font) TableOrder() []Tag {
	result := make([]Tag, 0, len(font.tables))
	seen := make(map[Tag]bool, len(font.tables))

	for _, tag := range font.tableOrder {
		if font.HasTable(tag) && !seen[tag] {
			result = append(result, tag)
			seen[tag] = true
		}
	}

	for _, tag := range font.Tags() {
		if !seen[tag] {
			result = append(result, tag)
		}
	}

	return result
}

// SetTableOrder records the physical layout of a decoded container.
func (font *Font) SetTableOrder(tags []Tag) {
	font.tableOrder = slices.Clone(tags)
}

func (font *Font) Table(tag Tag) ([]byte, bool) {
	data, exists := font.tables[tag]
	return append([]byte(nil), data...), exists
}

// SetTable replaces a raw table. Call Validate before relying on its contents.
// High-level setters additionally enforce their cross-table invariants.
func (font *Font) SetTable(tag Tag, data []byte) error {
	if len(tag) != 4 {
		return fmt.Errorf("%w: tag must contain four bytes", ErrInvalid)
	}

	if len(data) > MaxSize {
		return ErrLimit
	}

	font.tables[tag] = append([]byte(nil), data...)

	if tag != "DSIG" {
		delete(font.tables, "DSIG")
	}

	return nil
}

func (font *Font) DeleteTable(tag Tag) {
	delete(font.tables, tag)
	delete(font.tables, "DSIG")
}

func (font *Font) WOFFMetadata() (metadata, privateData []byte) {
	return append([]byte(nil), font.metadata...), append([]byte(nil), font.privateData...)
}

func (font *Font) SetWOFFMetadata(metadata, privateData []byte) {
	font.metadata = append([]byte(nil), metadata...)
	font.privateData = append([]byte(nil), privateData...)
}

func (font *Font) WOFFVersion() (major, minor uint16) {
	return font.majorVersion, font.minorVersion
}

func (font *Font) SetWOFFVersion(major, minor uint16) {
	font.majorVersion = major
	font.minorVersion = minor
}

func (font *Font) GlyphCount() int {
	data := font.tables["maxp"]
	if len(data) < 6 {
		return 0
	}

	return int(binary.BigEndian.Uint16(data[4:]))
}

func (font *Font) UnitsPerEm() uint16 {
	data := font.tables["head"]
	if len(data) < 20 {
		return 0
	}

	return binary.BigEndian.Uint16(data[18:])
}

func (font *Font) IsVariable() bool {
	return font.HasTable("fvar")
}

// DataSize reports the total uncompressed table and WOFF auxiliary data size.
func (font *Font) DataSize() int {
	size := len(font.metadata) + len(font.privateData)

	for _, data := range font.tables {
		size += len(data)
	}

	return size
}

func (font *Font) Validate() error {
	if font.flavor != TrueType && font.flavor != CFF {
		return fmt.Errorf("%w: SFNT flavor %08x", ErrUnsupported, font.flavor)
	}

	minimums := map[Tag]int{"head": 54, "maxp": 6, "hhea": 36, "hmtx": 4, "cmap": 4, "name": 6}

	for tag, minimum := range minimums {
		if len(font.tables[tag]) < minimum {
			return fmt.Errorf("%w: missing or truncated %s", ErrInvalid, tag)
		}
	}

	head := font.tables["head"]
	if binary.BigEndian.Uint32(head[12:]) != 0x5f0f3cf5 || font.UnitsPerEm() < 16 || font.UnitsPerEm() > 16384 {
		return fmt.Errorf("%w: head", ErrInvalid)
	}

	if font.GlyphCount() == 0 {
		return fmt.Errorf("%w: empty maxp", ErrInvalid)
	}

	_, err := font.Metrics(false)
	if err != nil {
		return err
	}

	if font.flavor == TrueType {
		if font.HasTable("CFF ") || font.HasTable("CFF2") {
			return fmt.Errorf("%w: inconsistent TrueType outline tables", ErrInvalid)
		}

		if !font.HasTable("glyf") {
			if font.HasTable("CBDT") && font.HasTable("CBLC") || font.HasTable("EBDT") && font.HasTable("EBLC") || font.HasTable("sbix") {
				return nil
			}

			return fmt.Errorf("%w: missing outline or bitmap tables", ErrInvalid)
		}

		_, err = font.GlyphOffsets()
		if err != nil {
			return err
		}
	} else if font.HasTable("glyf") || font.HasTable("CFF ") == font.HasTable("CFF2") {
		return fmt.Errorf("%w: inconsistent CFF outline tables", ErrInvalid)
	}

	return nil
}

func New(flavor Flavor) *Font {
	return &Font{flavor: flavor, tables: make(map[Tag][]byte), majorVersion: 1}
}

// BoundedUint32 validates file quantities before converting to the host int.
// The sentinel exceeds every permitted input length and is safe on 32-bit hosts.
func BoundedUint32(data []byte) int {
	value := binary.BigEndian.Uint32(data)
	if value > MaxSize {
		return MaxSize + 1
	}

	return int(value)
}

// ValidateSize checks the aggregate SFNT and optional block sizes before codecs copy or compress data.
func ValidateSize(value *Font) error {
	if value == nil {
		return ErrInvalid
	}

	if len(value.tables) > 4095 {
		return ErrLimit
	}

	total := uint64(12+16*len(value.tables)) + uint64(len(value.metadata)) + uint64(len(value.privateData))

	for _, table := range value.tables {
		total += (uint64(len(table)) + 3) &^ 3
		if total > MaxSize {
			return ErrLimit
		}
	}

	if total > MaxSize {
		return ErrLimit
	}

	return nil
}

// FromTables copies decoded tables without treating them as edits.
func FromTables(flavor Flavor, tables map[Tag][]byte) *Font {
	font := New(flavor)
	font.signature = uint32(flavor)

	if flavor == 0x74727565 {
		font.flavor = TrueType
	}

	for tag, data := range tables {
		font.tables[tag] = append([]byte(nil), data...)
	}

	return font
}
