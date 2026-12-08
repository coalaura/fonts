package system

import (
	"errors"
	"slices"
	"testing"
)

func TestLookupPostScriptFamilyPrecedence(t *testing.T) {
	family := []Face{
		{Family: "SharedName", Style: "Regular", PostScriptName: "Family-Regular", Path: "family.ttc", Index: 0},
		{Family: "SharedName", Style: "Bold", PostScriptName: "Family-Bold", Path: "family.ttc", Index: 1},
	}

	exact := Face{Family: "OtherFamily", Style: "Regular", PostScriptName: "SharedName", Path: "exact.ttc", Index: 2}
	faces := append(slices.Clone(family), exact)

	selected, err := find(faces, Query{Name: "SharedName"})
	if err != nil || selected != exact {
		t.Fatalf("PostScript match lost precedence: %+v, %v", selected, err)
	}

	_, err = find(faces, Query{Name: "SharedName", Style: "Bold"})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("filtered PostScript lookup fell back to family: %v", err)
	}

	duplicate := exact
	duplicate.Path = "duplicate.woff2"
	duplicate.Index = 4

	faces = append(faces, duplicate)

	_, err = find(faces, Query{Name: "SharedName"})

	var ambiguous *AmbiguousError

	if !errors.As(err, &ambiguous) || !slices.Equal(ambiguous.Faces, []Face{exact, duplicate}) {
		t.Fatalf("PostScript ambiguity included family candidates: %v", err)
	}

	_, err = find(faces, Query{Family: "SharedName"})
	if !errors.As(err, &ambiguous) || !slices.Equal(ambiguous.Faces, family) {
		t.Fatalf("explicit family lookup: %v", err)
	}
}
