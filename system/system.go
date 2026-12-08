// Package system discovers installed fonts without decoding their outlines.
package system

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/coalaura/fonts"
)

// Face identifies a complete installed face, never a synthesized style or a
// variable-font instance. Index is the zero-based TTC/OTC or WOFF2 member index.
// Path and Index remain the source identity when Load is called.
type Face struct {
	Family         string
	Style          string
	Weight         uint16
	PostScriptName string
	Path           string
	Index          int
	loadError      error
	nameDigest     [32]byte
	nativeFamily   string
	nativeStyle    string
	nativePSName   string
	nativeWeight   uint16
	embeddedWeight uint16
}

// Query selects an exact PostScript name or family. Name tries PostScript first,
// then family; Family and PostScriptName select explicitly. Specify only one.
// Style is an exact subfamily name (case-insensitive); Weight is an OpenType
// weight from 1 to 1000. Empty Style and zero Weight leave those filters unset.
type Query struct {
	Name           string
	Family         string
	PostScriptName string
	Style          string
	Weight         uint16
}

// AmbiguousError includes every matching source in deterministic order.
type AmbiguousError struct {
	Query Query
	Faces []Face
}

type source struct {
	Path           string
	Index          int
	Family         string
	Style          string
	Weight         uint16
	PostScriptName string
	loadError      error
}

var (
	ErrNotFound    = errors.New("installed font not found")
	ErrAmbiguous   = errors.New("installed font is ambiguous")
	ErrUnavailable = errors.New("installed-font discovery unavailable")
)

func (err *AmbiguousError) Error() string {
	var message strings.Builder

	fmt.Fprintf(&message, "%v: %q", ErrAmbiguous, queryName(err.Query))

	for _, face := range err.Faces {
		fmt.Fprintf(&message, "\n  %s", face.String())
	}

	return message.String()
}

func (err *AmbiguousError) Unwrap() error {
	return ErrAmbiguous
}

func (face Face) String() string {
	return fmt.Sprintf("%s | %s | weight %d | %s | %s#%d", face.Family, face.Style, face.Weight, face.PostScriptName, face.Path, face.Index)
}

// Load reads the original source and selected collection member, preserving all
// variation axes and named instances. Errors identify the face and its source.
func (face Face) Load() (*fonts.Font, error) {
	if face.loadError != nil {
		return nil, fmt.Errorf("load %s: %w", face.String(), face.loadError)
	}

	value, err := loadFace(face)
	if err != nil {
		return nil, fmt.Errorf("load %s: %w", face.String(), err)
	}

	return value, nil
}

// List returns installed faces sorted by family, style, weight, PostScript name,
// path and index. It reads only directories and metadata tables, not outlines.
// Faces whose native metadata is available but whose source cannot be read are
// retained; Load explains the failure for that particular face.
func List(ctx context.Context) ([]Face, error) {
	err := ctx.Err()
	if err != nil {
		return nil, err
	}

	sources, err := discover(ctx)
	if err != nil {
		return nil, err
	}

	return listSources(ctx, sources)
}

// Find resolves a query without font substitution or outline decoding.
func Find(ctx context.Context, query Query) (Face, error) {
	err := validateQuery(query)
	if err != nil {
		return Face{}, err
	}

	faces, err := List(ctx)
	if err != nil {
		return Face{}, err
	}

	return find(faces, query)
}

func find(faces []Face, query Query) (Face, error) {
	err := validateQuery(query)
	if err != nil {
		return Face{}, err
	}

	postscript := query.PostScriptName
	family := query.Family

	if query.Name != "" {
		family = query.Name

		for _, face := range faces {
			if face.PostScriptName == query.Name {
				postscript = query.Name

				break
			}
		}
	}

	matches := make([]Face, 0, 1)

	for _, face := range faces {
		nameMatches := strings.EqualFold(face.Family, family)

		if postscript != "" {
			nameMatches = face.PostScriptName == postscript
		}

		if !nameMatches || query.Style != "" && !strings.EqualFold(face.Style, query.Style) || query.Weight != 0 && face.Weight != query.Weight {
			continue
		}

		matches = append(matches, face)
	}

	if len(matches) == 0 {
		return Face{}, fmt.Errorf("%w: %q (style %q, weight %d)", ErrNotFound, queryName(query), query.Style, query.Weight)
	}

	if len(matches) > 1 {
		return Face{}, &AmbiguousError{Query: query, Faces: matches}
	}

	return matches[0], nil
}

func listSources(ctx context.Context, sources []source) ([]Face, error) {
	var scanner sourceScanner

	return listScannedSources(ctx, sources, &scanner)
}

func listScannedSources(ctx context.Context, sources []source, scanner *sourceScanner) ([]Face, error) {
	faces := make([]Face, 0, len(sources))
	seen := make(map[sourceKey]bool, len(sources))

	for _, item := range sources {
		err := ctx.Err()
		if err != nil {
			return nil, err
		}

		key := sourceKey{path: item.Path, index: item.Index}
		if item.Path != "" && seen[key] {
			continue
		}

		if item.Path != "" {
			seen[key] = true
		}

		entries, err := scanner.readSource(item)
		if err != nil {
			face := Face{Family: item.Family, Style: item.Style, Weight: item.Weight, PostScriptName: item.PostScriptName, Path: item.Path, Index: item.Index, loadError: err}
			faces = append(faces, face)

			continue
		}

		faces = append(faces, entries...)
	}

	slices.SortFunc(faces, compareFaces)

	return faces, nil
}

func validateQuery(query Query) error {
	count := 0
	names := [...]string{query.Name, query.Family, query.PostScriptName}

	for _, name := range names {
		if name != "" {
			count++
		}
	}

	if count != 1 || query.Weight > 1000 {
		return fmt.Errorf("specify exactly one Name, Family or PostScriptName and a weight from 1 to 1000 (or zero for any weight)")
	}

	return nil
}

func queryName(query Query) string {
	if query.PostScriptName != "" {
		return query.PostScriptName
	}

	if query.Family != "" {
		return query.Family
	}

	return query.Name
}

func compareFaces(left, right Face) int {
	if left.Family != right.Family {
		return strings.Compare(left.Family, right.Family)
	}

	if left.Style != right.Style {
		return strings.Compare(left.Style, right.Style)
	}

	if left.Weight != right.Weight {
		return int(left.Weight) - int(right.Weight)
	}

	if left.PostScriptName != right.PostScriptName {
		return strings.Compare(left.PostScriptName, right.PostScriptName)
	}

	if left.Path != right.Path {
		return strings.Compare(left.Path, right.Path)
	}

	return left.Index - right.Index
}
