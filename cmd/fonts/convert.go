package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/coalaura/fonts"
	"github.com/coalaura/fonts/woff"
	"github.com/coalaura/fonts/woff2"
	"github.com/urfave/cli/v3"
)

type conversion struct {
	input  string
	output string
	err    error
}

func convertCommand(ctx context.Context, command *cli.Command) error {
	format, quality, err := conversionSettings(command)
	if err != nil {
		return err
	}

	inputs := command.Args().Slice()
	if len(inputs) == 0 {
		return fmt.Errorf("convert requires at least one input file")
	}

	jobs := planConversions(inputs, command.String("out-dir"), format)
	failed := 0

	for _, job := range jobs {
		err := job.err
		if err == nil {
			err = ctx.Err()
		}

		if err == nil {
			err = convertFileWithQuality(job, format, command.Bool("strict"), command.Root().ErrWriter, quality)
		}

		if err != nil {
			fmt.Fprintf(command.Root().ErrWriter, "%s: %v\n", job.input, err)
			failed++
		}
	}

	if failed != 0 {
		return fmt.Errorf("%d input(s) failed", failed)
	}

	return nil
}

func conversionSettings(command *cli.Command) (string, int, error) {
	format := command.String("to")
	if format != "ttf" && format != "otf" && format != "woff" && format != "woff2" {
		return "", 0, fmt.Errorf("unsupported output format %q: expected ttf, otf, woff or woff2", format)
	}

	quality := command.Int("woff2-quality")
	if quality < 0 || quality > 11 {
		return "", 0, fmt.Errorf("woff2-quality must be between 0 and 11")
	}

	if command.IsSet("woff2-quality") && format != "woff2" {
		return "", 0, fmt.Errorf("woff2-quality requires WOFF2 output")
	}

	woffQuality := command.Int("woff-quality")
	if woffQuality < 0 || woffQuality > 9 {
		return "", 0, fmt.Errorf("woff-quality must be between 0 and 9")
	}

	if command.IsSet("woff-quality") && format != "woff" {
		return "", 0, fmt.Errorf("woff-quality requires WOFF output")
	}

	if format == "woff" {
		quality = woffQuality
	}

	return format, quality, nil
}

func planConversions(inputs []string, directory, format string) []conversion {
	jobs := make([]conversion, len(inputs))
	inputPaths := make(map[string]bool, len(inputs))
	inputFiles := make([]os.FileInfo, 0, len(inputs))
	destinations := make(map[string]int, len(inputs))

	for _, input := range inputs {
		canonical, err := canonicalPath(input)
		if err == nil {
			inputPaths[canonical] = true
		}

		info, err := os.Stat(input)
		if err == nil {
			inputFiles = append(inputFiles, info)
		}
	}

	for index, input := range inputs {
		parent := directory
		if parent == "" {
			parent = filepath.Dir(input)
		}

		base := filepath.Base(input)
		output := filepath.Join(parent, strings.TrimSuffix(base, filepath.Ext(base))+"."+format)

		job := &jobs[index]
		job.input = input
		job.output = output

		canonical, err := canonicalPath(output)
		if err != nil {
			job.err = err

			continue
		}

		if previous, exists := destinations[canonical]; exists {
			job.err = fmt.Errorf("duplicate batch destination %s", output)
			jobs[previous].err = job.err
		} else {
			destinations[canonical] = index
		}

		if inputPaths[canonical] {
			job.err = fmt.Errorf("output aliases an input: %s", output)

			continue
		}

		info, err := os.Lstat(output)
		if err == nil {
			job.err = fmt.Errorf("output already exists: %s", output)

			for _, inputInfo := range inputFiles {
				if os.SameFile(info, inputInfo) {
					job.err = fmt.Errorf("output aliases an input: %s", output)

					break
				}
			}
		} else if !os.IsNotExist(err) {
			job.err = err
		}
	}

	checkBatchDestinations(jobs)

	return jobs
}

func convertFile(job conversion, format string, strict bool, stderr io.Writer) error {
	quality := 9

	if format == "woff" {
		quality = 6
	}

	return convertFileWithQuality(job, format, strict, stderr, quality)
}

func convertFileWithQuality(job conversion, format string, strict bool, stderr io.Writer, quality int) error {
	input, err := os.Open(job.input)
	if err != nil {
		return err
	}

	defer input.Close()
	reader := bufio.NewReader(input)

	header, _ := reader.Peek(8)
	if len(header) >= 4 && (string(header[:4]) == "ttcf" || len(header) >= 8 && string(header[:4]) == "wOF2" && string(header[4:8]) == "ttcf") {
		return fmt.Errorf("font collections are not supported; extract an individual font first")
	}

	font, err := fonts.Read(reader)
	if err != nil {
		return err
	}

	return convertFontWithQuality(job, font, format, strict, stderr, quality)
}

func convertFontWithQuality(job conversion, font *fonts.Font, format string, strict bool, stderr io.Writer, quality int) error {
	var err error

	losses := make([]string, 0, 4)
	losses = append(losses, font.SFNTLayoutChanges()...)

	metadata, private := font.WOFFMetadata()

	if format != "woff" && format != "woff2" {
		major, minor := font.WOFFVersion()
		if major != 1 || minor != 0 {
			losses = append(losses, fmt.Sprintf("discarded WOFF wrapper version %d.%d", major, minor))
		}

		if len(metadata) != 0 {
			losses = append(losses, "discarded WOFF metadata")
		}

		if len(private) != 0 {
			losses = append(losses, "discarded WOFF private data")
		}
	}

	if font.HasTable("DSIG") {
		losses = append(losses, "removed DSIG table")
	}

	flavor := font.Flavor()

	switch format {
	case "ttf":
		flavor = fonts.TrueType
	case "otf":
		flavor = fonts.CFF
	}

	if flavor != font.Flavor() {
		var report *fonts.ConversionReport

		font, report, err = font.Convert(flavor, fonts.ConvertOptions{})
		if report != nil {
			for _, loss := range report.Losses {
				if !slices.Contains(losses, loss) {
					losses = append(losses, loss)
				}
			}
		}
	}

	for _, loss := range losses {
		fmt.Fprintf(stderr, "%s: loss: %s\n", job.input, loss)
	}

	if err != nil {
		return err
	}

	if strict && len(losses) != 0 {
		return fmt.Errorf("strict conversion refused: %w", fonts.ErrLossyConversion)
	}

	var output []byte

	switch format {
	case "woff":
		output, err = woff.EncodeWithQuality(font, quality)
	case "woff2":
		output, err = woff2.EncodeWithQuality(font, quality)
	default:
		output, err = fonts.Encode(font)
	}

	if err != nil {
		return err
	}

	return writeAtomic(job.output, output)
}

func canonicalPath(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}

	parent := absolute
	suffix := ""

	for {
		resolved, resolveErr := filepath.EvalSymlinks(parent)
		if resolveErr == nil {
			return filepath.Join(resolved, suffix), nil
		}

		if !os.IsNotExist(resolveErr) || filepath.Dir(parent) == parent {
			return "", resolveErr
		}

		suffix = filepath.Join(filepath.Base(parent), suffix)
		parent = filepath.Dir(parent)
	}
}

func writeAtomic(path string, data []byte) error {
	directory := filepath.Dir(path)

	err := os.MkdirAll(directory, 0755)
	if err != nil {
		return err
	}

	output, err := os.CreateTemp(directory, ".fonts-*")
	if err != nil {
		return err
	}

	defer os.Remove(output.Name())
	defer output.Close()

	_, err = output.Write(data)
	if err != nil {
		return err
	}

	err = output.Sync()
	if err != nil {
		return err
	}

	err = output.Close()
	if err != nil {
		return err
	}

	return publishNoReplace(output.Name(), path)
}
