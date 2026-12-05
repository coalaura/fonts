package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"

	"github.com/coalaura/fonts"
	"github.com/coalaura/fonts/render"
	"github.com/urfave/cli/v3"
)

type specimenStyle struct {
	source      *fonts.Font
	name        string
	coordinates map[fonts.Tag]float64
	faces       map[int]*render.Face
}

func (style *specimenStyle) face(size int) (*render.Face, error) {
	if face, exists := style.faces[size]; exists {
		return face, nil
	}

	face, err := render.NewFace(style.source, render.Options{PixelsPerEm: float64(size), Coordinates: style.coordinates})
	if err != nil {
		return nil, err
	}

	if style.faces == nil {
		style.faces = make(map[int]*render.Face, 8)
	}

	style.faces[size] = face

	return face, nil
}

func (style *specimenStyle) close() {
	for _, face := range style.faces {
		face.Close()
	}
}

func renderCommand(ctx context.Context, command *cli.Command) error {
	inputs := command.Args().Slice()
	if len(inputs) == 0 {
		return fmt.Errorf("render requires at least one font file")
	}

	output := command.String("output")
	if output == "" {
		output = strings.TrimSuffix(inputs[0], filepath.Ext(inputs[0])) + ".png"
	}

	_, err := os.Lstat(output)
	if err == nil {
		return fmt.Errorf("output already exists: %s", output)
	}

	if !os.IsNotExist(err) {
		return err
	}

	styles := make([]specimenStyle, 0, len(inputs)*3)

	var (
		family   string
		designer string
		producer string
		metadata strings.Builder
	)

	metadata.WriteString("TYPE SPECIMEN")
	monospace := false

	for index, path := range inputs {
		err = ctx.Err()
		if err != nil {
			return err
		}

		input, openErr := os.Open(path)
		if openErr != nil {
			return openErr
		}

		source, decodeErr := fonts.Read(input)
		closeErr := input.Close()

		if decodeErr != nil {
			return fmt.Errorf("%s: %w", path, decodeErr)
		}

		if closeErr != nil {
			return fmt.Errorf("%s: %w", path, closeErr)
		}

		info, infoErr := source.Info()
		if infoErr != nil {
			return fmt.Errorf("%s: %w", path, infoErr)
		}

		if strings.TrimSpace(info.Family) == "" {
			return fmt.Errorf("%s: missing family name", path)
		}

		if index > 0 && !strings.EqualFold(strings.TrimSpace(info.Family), strings.TrimSpace(family)) {
			return fmt.Errorf("%s: family %q does not match %q", path, info.Family, family)
		}

		variations, variationErr := source.Variations()
		if variationErr != nil {
			return variationErr
		}

		if index == 0 {
			family = info.Family
			designer = specimenName(source, 9)
			producer = specimenName(source, 8)

			post, _ := source.Table("post")

			monospace = len(post) >= 16 && binary.BigEndian.Uint32(post[12:]) != 0
			if monospace {
				metadata.WriteString("  /  MONOSPACE")
			}

			if len(variations.Axes) > 0 {
				metadata.WriteString("  /  VARIABLE")
			}

			for _, axis := range variations.Axes {
				if axis.Tag == "wght" {
					fmt.Fprintf(&metadata, "  /  WEIGHT %g-%g", axis.Minimum, axis.Maximum)
				}
			}
		}

		styles = append(styles, specimenStyles(source, info.Subfamily, variations)...)
	}

	sheet, err := makeSpecimen(styles, family, designer, producer, metadata.String(), monospace)
	if err != nil {
		return err
	}

	err = ctx.Err()
	if err != nil {
		return err
	}

	var encoded bytes.Buffer

	err = png.Encode(&encoded, sheet)
	if err != nil {
		return err
	}

	return writeAtomic(output, encoded.Bytes())
}

func specimenStyles(source *fonts.Font, name string, variations *fonts.Variations) []specimenStyle {
	if name == "" {
		name = "Default"
	}

	styles := []specimenStyle{{source: source, name: name}}

	if len(variations.Axes) == 0 {
		return styles
	}

	axisIndex := 0

	for index, axis := range variations.Axes {
		if axis.Tag == "wght" {
			axisIndex = index

			break
		}
	}

	axis := variations.Axes[axisIndex]
	extremes := []float64{axis.Minimum, axis.Maximum}

	for _, value := range extremes {
		if value == axis.Default {
			continue
		}

		coordinates := map[fonts.Tag]float64{axis.Tag: value}
		label := fmt.Sprintf("%s %g", axis.Tag, value)

		for _, instance := range variations.Instances {
			matches := true

			for index, coordinate := range instance.Coordinates {
				expected := variations.Axes[index].Default

				if index == axisIndex {
					expected = value
				}

				if coordinate != expected {
					matches = false
				}
			}

			if matches {
				instanceName := specimenName(source, instance.NameID)
				if instanceName != "" {
					label = instanceName
				}

				break
			}
		}

		styles = append(styles, specimenStyle{source: source, name: label, coordinates: coordinates})
	}

	return styles
}

func specimenName(source *fonts.Font, id uint16) string {
	names, err := source.Names()
	if err != nil {
		return ""
	}

	result := ""

	for _, record := range names.Records {
		if record.NameID != id {
			continue
		}

		text, textErr := record.Text()
		if textErr != nil || text == "" {
			continue
		}

		result = text

		if record.LanguageID == 0x409 {
			break
		}
	}

	return result
}
