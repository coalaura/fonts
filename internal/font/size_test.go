package font

import (
	"encoding/binary"
	"errors"
	"testing"
)

func TestValidateSizeBoundary(t *testing.T) {
	value := New(TrueType)
	table := make([]byte, 1<<20)

	var tag [4]byte

	// Share storage so aggregate limits can be tested without allocating 256 MiB.
	for index := range 256 {
		binary.BigEndian.PutUint32(tag[:], uint32(index))
		value.tables[Tag(tag[:])] = table
	}

	last := Tag(tag[:])
	value.tables[last] = table[:len(table)-4108]

	err := ValidateSize(value)
	if err != nil {
		t.Fatalf("exact size limit: %v", err)
	}

	value.metadata = []byte{1}

	err = ValidateSize(value)
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("metadata exceeds limit: %v", err)
	}

	value.metadata = nil
	value.privateData = []byte{1}

	err = ValidateSize(value)
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("private data exceeds limit: %v", err)
	}

	value.privateData = nil
	value.tables[last] = table[:len(table)-4107]

	err = ValidateSize(value)
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("padded tables exceed limit: %v", err)
	}
}

func TestValidateSizeOverflow(t *testing.T) {
	value := New(TrueType)
	table := make([]byte, 1<<20)

	var tag [4]byte

	for index := range 4095 {
		binary.BigEndian.PutUint32(tag[:], uint32(index))
		value.tables[Tag(tag[:])] = table
	}

	err := ValidateSize(value)
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("aggregate exceeds 32-bit int: %v", err)
	}

	for tag := range value.tables {
		value.tables[tag] = nil
	}

	value.tables["more"] = nil

	err = ValidateSize(value)
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("too many tables: %v", err)
	}
}
