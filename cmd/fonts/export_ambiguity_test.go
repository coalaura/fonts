package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/coalaura/fonts/system"
	"github.com/urfave/cli/v3"
)

func TestExportPostScriptAmbiguity(t *testing.T) {
	families := []string{"OtherFamily", "SharedName"}

	for _, family := range families {
		t.Run(family, func(t *testing.T) {
			faces := []system.Face{
				{Family: family, PostScriptName: "SharedName", Path: "first.ttc", Index: 2},
				{Family: family, PostScriptName: "SharedName", Path: "second.woff2", Index: 4},
			}

			app := command()
			calls := 0

			for _, child := range app.Commands {
				if child.Name == "export" {
					child.Action = func(ctx context.Context, command *cli.Command) error {
						return exportInstalled(ctx, command, func(_ context.Context, query system.Query) (system.Face, error) {
							calls++

							return system.Face{}, fmt.Errorf("lookup: %w", &system.AmbiguousError{Query: query, Faces: faces})
						}, func(context.Context) ([]system.Face, error) {
							t.Fatal("ambiguity must not rescan installed fonts")

							return nil, nil
						})
					}
				}
			}

			err := app.Run(t.Context(), []string{"fonts", "export", "--to", "ttf", "SharedName"})
			if !errors.Is(err, system.ErrAmbiguous) || calls != 1 {
				t.Fatalf("lookup: %d calls, %v", calls, err)
			}

			if strings.Contains(err.Error(), "--all") || !strings.Contains(err.Error(), "first.ttc#2") || !strings.Contains(err.Error(), "second.woff2#4") {
				t.Fatalf("incorrect duplicate-installation guidance: %v", err)
			}
		})
	}
}
