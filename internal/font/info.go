package font

import (
	"encoding/binary"
	"fmt"
	"math"
	"strings"
)

const (
	Upright FontStyle = iota
	Italic
	Oblique
)

type FontStyle uint8

// Info describes the default face, not a particular variable-font instance.
type Info struct {
	Family    string
	Subfamily string
	Weight    uint16
	Width     uint16
	Style     FontStyle
}

func (font *Font) Info() (*Info, error) {
	names, err := font.Names()
	if err != nil {
		return nil, err
	}

	return font.info(names)
}

func (font *Font) info(names *Names) (*Info, error) {
	os2 := font.tables["OS/2"]
	head := font.tables["head"]

	if len(os2) < 64 || len(head) < 46 {
		return nil, fmt.Errorf("%w: face metadata", ErrInvalid)
	}

	result := &Info{Weight: binary.BigEndian.Uint16(os2[4:]), Width: binary.BigEndian.Uint16(os2[6:])}
	result.Family = preferredName(names, 16)

	if result.Family == "" {
		result.Family = preferredName(names, 1)
	}

	result.Subfamily = preferredName(names, 17)
	if result.Subfamily == "" {
		result.Subfamily = preferredName(names, 2)
	}

	selection := binary.BigEndian.Uint16(os2[62:])
	if binary.BigEndian.Uint16(os2) >= 4 && selection&0x200 != 0 {
		result.Style = Oblique
	} else if selection&1 != 0 {
		result.Style = Italic
	}

	return result, nil
}

// SetInfo updates default-face names, OS/2 selection/class fields, head style,
// post slant and the horizontal caret slope atomically. Edits must agree with
// existing variation-axis defaults.
func (font *Font) SetInfo(info Info) error {
	if info.Family == "" || info.Subfamily == "" || info.Weight < 1 || info.Weight > 1000 || info.Width < 1 || info.Width > 9 || info.Style > Oblique {
		return fmt.Errorf("%w: face metadata", ErrInvalid)
	}

	if len(font.tables["OS/2"]) < 78 || len(font.tables["head"]) < 54 || len(font.tables["post"]) < 32 || len(font.tables["hhea"]) < 36 {
		return fmt.Errorf("%w: face metadata tables", ErrInvalid)
	}

	previous, err := font.Info()
	if err != nil {
		return err
	}

	variations, err := font.Variations()
	if err != nil {
		return err
	}

	widths := [...]float64{50, 62.5, 75, 87.5, 100, 112.5, 125, 150, 200}

	for _, axis := range variations.Axes {
		conflict := false

		switch axis.Tag {
		case "wght":
			conflict = float64(info.Weight) != math.Round(axis.Default)
		case "wdth":
			closest := 0

			for index, width := range widths {
				if math.Abs(width-axis.Default) < math.Abs(widths[closest]-axis.Default) {
					closest = index
				}
			}

			conflict = int(info.Width) != closest+1
		case "ital":
			conflict = (info.Style == Italic) != (axis.Default != 0)
		case "slnt":
			conflict = (axis.Default != 0 && info.Style == Upright) || (axis.Default == 0 && info.Style == Oblique)
		}

		if conflict {
			return fmt.Errorf("%w: metadata conflicts with %s axis default", ErrInvalid, axis.Tag)
		}
	}

	result := font.Clone()

	os2 := result.tables["OS/2"]
	if info.Style == Oblique && binary.BigEndian.Uint16(os2) < 4 {
		os2 = append(os2, make([]byte, max(0, 96-len(os2)))...)
		binary.BigEndian.PutUint16(os2, 4)

		result.tables["OS/2"] = os2
	}

	binary.BigEndian.PutUint16(os2[4:], info.Weight)
	binary.BigEndian.PutUint16(os2[6:], info.Width)

	selection := binary.BigEndian.Uint16(os2[62:]) &^ 0x60

	if info.Style != previous.Style {
		selection &^= 0x201
	}

	style := binary.BigEndian.Uint16(result.tables["head"][44:]) &^ 3

	if info.Weight >= 700 {
		selection |= 0x20
		style |= 1
	}

	if info.Style == Italic {
		selection |= 1
		style |= 2
	} else if info.Style == Oblique {
		selection |= 0x200
		style |= 2
	} else if info.Weight < 700 {
		selection |= 0x40
	}

	binary.BigEndian.PutUint16(os2[62:], selection)
	binary.BigEndian.PutUint16(result.tables["head"][44:], style)

	angle := int32(binary.BigEndian.Uint32(result.tables["post"][4:]))

	if info.Style == Upright {
		angle = 0
	} else if angle == 0 {
		angle = -12 * 65536
	}

	for _, axis := range variations.Axes {
		if axis.Tag == "slnt" {
			angle = int32(math.Round(axis.Default * 65536))
		}
	}

	binary.BigEndian.PutUint32(result.tables["post"][4:], uint32(angle))

	rise := uint16(1)
	run := int16(0)

	if angle != 0 {
		rise = 1000

		slope := math.Tan(-float64(angle)/65536*math.Pi/180) * 1000
		if math.Abs(slope) > 32767 {
			return fmt.Errorf("%w: caret slope", ErrUnrepresentable)
		}

		run = int16(math.Round(slope))
	}

	binary.BigEndian.PutUint16(result.tables["hhea"][18:], rise)
	binary.BigEndian.PutUint16(result.tables["hhea"][20:], uint16(run))

	nameIDs := []uint16{1, 16, 2, 17, 4}
	values := []string{info.Family, info.Family, info.Subfamily, info.Subfamily, info.Family + " " + info.Subfamily}
	changed := []bool{info.Family != previous.Family, info.Family != previous.Family, info.Subfamily != previous.Subfamily, info.Subfamily != previous.Subfamily, info.Family != previous.Family || info.Subfamily != previous.Subfamily}

	for index, nameID := range nameIDs {
		if !changed[index] {
			continue
		}

		err := result.SetName(nameID, 0x409, values[index])
		if err != nil {
			return err
		}
	}

	delete(result.tables, "DSIG")
	*font = *result

	return nil
}

func preferredName(names *Names, id uint16) string {
	result := ""

	for _, record := range names.Records {
		if record.NameID != id || (record.PlatformID != 0 && record.PlatformID != 3) {
			continue
		}

		value, err := record.Text()
		if err != nil {
			continue
		}

		result = value

		if record.LanguageID == 0x409 {
			break
		}
	}

	return result
}

func inferredStyle(style string) FontStyle {
	style = strings.ToLower(style)
	if strings.Contains(style, "oblique") {
		return Oblique
	}

	if strings.Contains(style, "italic") {
		return Italic
	}

	return Upright
}
