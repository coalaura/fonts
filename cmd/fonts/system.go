package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/coalaura/fonts/system"
	"github.com/urfave/cli/v3"
)

func listCommand(ctx context.Context, command *cli.Command) error {
	if command.Args().Len() != 0 {
		return fmt.Errorf("list accepts only --family NAME")
	}

	faces, err := system.List(ctx)
	if err != nil {
		return err
	}

	writer := tabwriter.NewWriter(command.Root().Writer, 0, 4, 2, ' ', 0)

	fmt.Fprintln(writer, "FAMILY\tSTYLE\tWEIGHT\tPOSTSCRIPT NAME\tSOURCE")

	family := command.String("family")

	for _, face := range faces {
		if family != "" && !strings.EqualFold(face.Family, family) {
			continue
		}

		fmt.Fprintf(writer, "%s\t%s\t%d\t%s\t%s#%d\n", face.Family, face.Style, face.Weight, face.PostScriptName, face.Path, face.Index)
	}

	return writer.Flush()
}

func exportCommand(ctx context.Context, command *cli.Command) error {
	return exportInstalled(ctx, command, system.Find)
}

func exportInstalled(ctx context.Context, command *cli.Command, find func(context.Context, system.Query) (system.Face, error)) error {
	format, quality, err := conversionSettings(command)
	if err != nil {
		return err
	}

	if command.Args().Len() != 1 {
		return fmt.Errorf("export requires one PostScript name or family name (quote names containing spaces)")
	}

	weight := command.Uint("weight")
	if weight > 1000 || command.IsSet("weight") && weight == 0 {
		return fmt.Errorf("weight must be between 1 and 1000")
	}

	query := system.Query{Name: command.Args().First(), Style: command.String("style"), Weight: uint16(weight)}

	face, err := find(ctx, query)
	if err != nil {
		return err
	}

	return exportFace(ctx, command, face, format, quality)
}

func exportFace(ctx context.Context, command *cli.Command, face system.Face, format string, quality int) error {
	directory := command.String("out-dir")
	if directory == "" {
		directory = "."
	}

	name := face.PostScriptName
	if name == "" {
		name = fmt.Sprintf("%s-%s-%d", face.Family, face.Style, face.Index)
	}

	// Font names are untrusted metadata, not filesystem paths. Restrict the
	// filename to portable ASCII and escape Windows device names.
	name = strings.Map(exportNameRune, name)
	if name == "" {
		name = "font"
	}

	upper := strings.ToUpper(name)

	device := upper == "CON" || upper == "PRN" || upper == "AUX" || upper == "NUL"
	numberedDevice := len(upper) == 4 && (upper[:3] == "COM" || upper[:3] == "LPT") && upper[3] >= '1' && upper[3] <= '9'

	if device || numberedDevice {
		name = "_" + name
	}

	output := filepath.Join(directory, name+"."+format)

	job := conversion{input: face.String(), output: output}
	jobs := []conversion{job}

	checkBatchDestinations(jobs)

	if jobs[0].err != nil {
		return jobs[0].err
	}

	font, err := face.Load()
	if err != nil {
		return err
	}

	err = ctx.Err()
	if err != nil {
		return err
	}

	return convertFontWithQuality(job, font, format, command.Bool("strict"), command.Root().ErrWriter, quality)
}

func exportNameRune(character rune) rune {
	if character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' || character >= '0' && character <= '9' || character == '-' || character == '_' {
		return character
	}

	return '_'
}
