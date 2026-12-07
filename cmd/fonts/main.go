package main

import (
	"context"
	"fmt"
	"os"

	"github.com/urfave/cli/v3"
)

var version = "dev"

func main() {
	err := command().Run(context.Background(), os.Args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)

		os.Exit(1)
	}
}

func command() *cli.Command {
	return &cli.Command{
		Name:    "fonts",
		Usage:   "Discover, export and convert fonts, and render PNG type specimens",
		Version: version,
		Commands: []*cli.Command{
			{
				Name:  "list",
				Usage: "List installed faces and their PostScript names",
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "family", Usage: "Exact family name (case-insensitive)"},
				},
				Action: listCommand,
			},
			{
				Name:      "export",
				Usage:     "Export an installed face by exact PostScript name or family",
				ArgsUsage: "NAME",
				Flags: append(conversionFlags("Output directory (default: current directory)"),
					&cli.StringFlag{Name: "style", Usage: "Exact subfamily/style name"},
					&cli.UintFlag{Name: "weight", Usage: "OpenType weight: 1-1000"},
				),
				Action: exportCommand,
			},
			{
				Name:      "render",
				Usage:     "Render a PNG type specimen from same-family font files",
				ArgsUsage: "FONT [COMPANION...]",
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "output", Aliases: []string{"o"}, Usage: "PNG path (default: beside the primary font)"},
				},
				Action: renderCommand,
			},
			{
				Name:      "convert",
				Usage:     "Convert one or more font files",
				ArgsUsage: "FILE...",
				Flags:     conversionFlags("Output directory (default: beside each input)"),
				Action:    convertCommand,
			},
		},
	}
}

func conversionFlags(directoryUsage string) []cli.Flag {
	return []cli.Flag{
		&cli.StringFlag{Name: "to", Usage: "Output format: ttf, otf, woff or woff2", Required: true},
		&cli.StringFlag{Name: "out-dir", Usage: directoryUsage},
		&cli.IntFlag{Name: "woff-quality", Value: 6, Usage: "WOFF-only zlib quality: 0-9 (0 stores tables raw)"},
		&cli.IntFlag{Name: "woff2-quality", Value: 9, Usage: "WOFF2 Brotli quality: 0-11 (11 is slower and smaller)"},
		&cli.BoolFlag{Name: "strict", Usage: "Reject reported conversion losses and geometric approximations; without explicit vertical metrics, renderers may synthesize different glyph positions after TTF/OTF conversion"},
	}
}
