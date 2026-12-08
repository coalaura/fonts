package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/coalaura/fonts/system"
	"github.com/urfave/cli/v3"
)

type exportSelection struct {
	style   string
	weights []uint16
	batch   bool
}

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
	return exportInstalled(ctx, command, system.Find, system.List)
}

func exportInstalled(ctx context.Context, command *cli.Command, find func(context.Context, system.Query) (system.Face, error), list func(context.Context) ([]system.Face, error)) error {
	format, quality, err := conversionSettings(command)
	if err != nil {
		return err
	}

	if command.Args().Len() != 1 {
		return fmt.Errorf("export requires one PostScript name or family name (quote names containing spaces)")
	}

	selection, err := parseExportSelection(command)
	if err != nil {
		return err
	}

	if selection.batch {
		faces, err := list(ctx)
		if err != nil {
			return err
		}

		faces, err = selectExportFaces(faces, command.Args().First(), selection)
		if err != nil {
			return err
		}

		return exportFaces(ctx, command, faces, format, quality)
	}

	query := system.Query{Name: command.Args().First(), Style: selection.style}

	if len(selection.weights) != 0 {
		query.Weight = selection.weights[0]
	}

	face, err := find(ctx, query)
	if err != nil {
		var ambiguous *system.AmbiguousError

		// Exact PostScript matches take precedence, even over a same-named family.
		if errors.As(err, &ambiguous) && len(ambiguous.Faces) > 1 && ambiguous.Faces[0].PostScriptName != query.Name {
			return fmt.Errorf("%w\nuse --all to export every matching face of an exact family", err)
		}

		return err
	}

	return exportFace(ctx, command, face, format, quality)
}

func exportFace(ctx context.Context, command *cli.Command, face system.Face, format string, quality int) error {
	jobs := planExports([]system.Face{face}, command.String("out-dir"), format)

	var loader system.Loader

	return exportPlannedFace(ctx, command, face, jobs[0], format, quality, &loader)
}

func exportFaces(ctx context.Context, command *cli.Command, faces []system.Face, format string, quality int) error {
	jobs := planExports(faces, command.String("out-dir"), format)
	failed := 0

	var loader system.Loader

	for index, face := range faces {
		err := exportPlannedFace(ctx, command, face, jobs[index], format, quality, &loader)
		if err != nil {
			fmt.Fprintf(command.Root().ErrWriter, "%s: %v\n", jobs[index].input, err)
			failed++
		}
	}

	if failed != 0 {
		return fmt.Errorf("%d input(s) failed", failed)
	}

	return nil
}

func exportPlannedFace(ctx context.Context, command *cli.Command, face system.Face, job conversion, format string, quality int, loader *system.Loader) error {
	if job.err != nil {
		return job.err
	}

	err := ctx.Err()
	if err != nil {
		return err
	}

	font, err := loader.Load(face)
	if err != nil {
		return err
	}

	err = ctx.Err()
	if err != nil {
		return err
	}

	return convertFontWithQuality(job, font, format, command.Bool("strict"), command.Root().ErrWriter, quality)
}

func parseExportSelection(command *cli.Command) (exportSelection, error) {
	selection := exportSelection{style: command.String("style"), batch: command.Bool("all")}
	if strings.EqualFold(selection.style, "all") {
		selection.style = ""
		selection.batch = true
	}

	if !command.IsSet("weight") {
		return selection, nil
	}

	value := strings.TrimSpace(command.String("weight"))
	if strings.EqualFold(value, "all") {
		selection.batch = true

		return selection, nil
	}

	selection.batch = selection.batch || strings.Contains(value, ",")
	selection.weights = make([]uint16, 0, strings.Count(value, ",")+1)

	for entry := range strings.SplitSeq(value, ",") {
		entry = strings.TrimSpace(entry)

		weight, err := strconv.ParseUint(entry, 10, 16)
		if err != nil || weight < 1 || weight > 1000 {
			return exportSelection{}, fmt.Errorf("invalid weight %q: weight must be between 1 and 1000; empty entries and all mixed with numbers are not allowed", entry)
		}

		if !slices.Contains(selection.weights, uint16(weight)) {
			selection.weights = append(selection.weights, uint16(weight))
		}
	}

	return selection, nil
}

func selectExportFaces(faces []system.Face, family string, selection exportSelection) ([]system.Face, error) {
	matches := make([]system.Face, 0, len(faces))
	found := make([]bool, len(selection.weights))

	for _, face := range faces {
		if !strings.EqualFold(face.Family, family) || selection.style != "" && !strings.EqualFold(face.Style, selection.style) {
			continue
		}

		if len(selection.weights) != 0 {
			index := slices.Index(selection.weights, face.Weight)
			if index < 0 {
				continue
			}

			found[index] = true
		}

		matches = append(matches, face)
	}

	var missing strings.Builder

	for index, weight := range selection.weights {
		if found[index] {
			continue
		}

		if missing.Len() != 0 {
			missing.WriteString(", ")
		}

		fmt.Fprint(&missing, weight)
	}

	if missing.Len() != 0 {
		return nil, fmt.Errorf("%w: family %q (style %q) has no matching face for requested weights: %s", system.ErrNotFound, family, selection.style, missing.String())
	}

	if len(matches) == 0 {
		return nil, fmt.Errorf("%w: family %q (style %q)", system.ErrNotFound, family, selection.style)
	}

	return matches, nil
}

func planExports(faces []system.Face, directory, format string) []conversion {
	jobs := make([]conversion, len(faces))

	for index, face := range faces {
		output := exportDestination(face, directory, format)
		job := conversion{input: face.String(), output: output}

		_, err := os.Lstat(output)
		if err == nil {
			job.err = fmt.Errorf("output already exists: %s", output)
		} else if !os.IsNotExist(err) {
			job.err = err
		}

		jobs[index] = job
	}

	checkBatchDestinations(jobs)

	return jobs
}

func exportDestination(face system.Face, directory, format string) string {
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

	return filepath.Join(directory, name+"."+format)
}

func exportNameRune(character rune) rune {
	if character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' || character >= '0' && character <= '9' || character == '-' || character == '_' {
		return character
	}

	return '_'
}
