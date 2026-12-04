package woff

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/coalaura/fonts/internal/font"
)

const (
	maxEntityDepth      = 32
	maxEntityCount      = 1024
	maxEntityReferences = 10000
	maxEntityBytes      = 1 << 20
)

type metadataEntities struct {
	values     map[string]string
	active     map[string]bool
	references int
	remaining  int
	external   bool
}

func (entities *metadataEntities) expand(output *bytes.Buffer, data string, attribute byte, depth int) error {
	if depth > maxEntityDepth {
		return font.ErrLimit
	}

	inTag := false
	quote := attribute

	for offset := 0; offset < len(data); {
		remaining := data[offset:]
		length := 1
		replacement := remaining[:1]

		if quote == 0 && !inTag && (strings.HasPrefix(remaining, "<!--") || strings.HasPrefix(remaining, "<![CDATA[") || strings.HasPrefix(remaining, "<?")) {
			prefix := 4
			suffix := "-->"

			if strings.HasPrefix(remaining, "<![CDATA[") {
				prefix = 9
				suffix = "]]>"
			} else if strings.HasPrefix(remaining, "<?") {
				prefix = 2
				suffix = "?>"
			}

			end := strings.Index(remaining[prefix:], suffix)
			if end < 0 {
				return font.ErrInvalid
			}

			length = prefix + end + len(suffix)
			replacement = remaining[:length]
		} else {
			switch data[offset] {
			case '&':
				if inTag && quote == 0 {
					return font.ErrInvalid
				}

				end := strings.IndexByte(remaining, ';')
				if end < 0 {
					return font.ErrInvalid
				}

				name := remaining[1:end]
				length = end + 1
				replacement = remaining[:length]

				if name != "amp" && name != "lt" && name != "gt" && name != "apos" && name != "quot" && !strings.HasPrefix(name, "#") {
					value, exists := entities.values[name]
					if !exists && entities.external {
						return fmt.Errorf("%w: WOFF metadata external subset", font.ErrUnsupported)
					}

					if !exists || entities.active[name] {
						return font.ErrInvalid
					}

					if value == "\x00" {
						return fmt.Errorf("%w: WOFF metadata external entity", font.ErrUnsupported)
					}

					entities.references++
					if entities.references > maxEntityReferences {
						return font.ErrLimit
					}

					entities.active[name] = true
					start := output.Len()
					err := entities.expand(output, value, quote, depth+1)
					delete(entities.active, name)

					if err != nil {
						return err
					}

					if quote == 0 && !validEntityFragment(output.Bytes()[start:]) {
						return font.ErrInvalid
					}

					offset += length

					continue
				}
			case '<':
				if quote != 0 || strings.HasPrefix(remaining, "<!") {
					return font.ErrInvalid
				}

				inTag = true
			case '>':
				if quote == 0 {
					inTag = false
				}
			case '\'', '"':
				if attribute != 0 {
					if data[offset] == '\'' {
						replacement = "&apos;"
					} else {
						replacement = "&quot;"
					}
				} else if inTag {
					switch quote {
					case 0:
						quote = data[offset]
					case data[offset]:
						quote = 0
					}
				}
			}
		}

		if depth != 0 {
			if len(replacement) > entities.remaining {
				return font.ErrLimit
			}

			entities.remaining -= len(replacement)
		}

		output.WriteString(replacement)
		offset += length
	}

	if inTag || quote != attribute {
		return font.ErrInvalid
	}

	return nil
}

// Expansion is only a validation view; the container retains the original XML.
// No resolver is installed or invoked, including for external DTD subsets.
func expandMetadata(data []byte) ([]byte, error) {
	decoder := xml.NewDecoder(bytes.NewReader(data))

	for {
		start := decoder.InputOffset()
		if bytes.HasPrefix(data[start:], []byte("<!DOCTYPE")) {
			end, err := metadataDoctypeEnd(data[start:])
			if err != nil {
				return metadataExpansionError(err)
			}

			entities, err := parseMetadataEntities(string(data[start+2 : start+int64(end)-1]))
			if err != nil {
				return metadataExpansionError(err)
			}

			var output bytes.Buffer

			output.Grow(len(data))
			output.Write(data[:start])

			err = entities.expand(&output, string(data[start+int64(end):]), 0, 0)
			if err != nil {
				return metadataExpansionError(err)
			}

			return output.Bytes(), nil
		}

		token, err := decoder.RawToken()
		if err != nil {
			return data, nil
		}

		switch token.(type) {
		case xml.StartElement:
			return data, nil
		case xml.Directive:
			return nil, nil
		}
	}
}

// encoding/xml counts angle brackets inside DTD processing instructions as
// declarations. Scan the original bytes so PI contents cannot hide the DTD end.
func metadataDoctypeEnd(data []byte) (int, error) {
	var (
		quote  byte
		subset bool
	)

	for offset := len("<!DOCTYPE"); offset < len(data); offset++ {
		character := data[offset]

		if quote != 0 {
			if character == quote {
				quote = 0
			}

			continue
		}

		rest := data[offset:]
		if bytes.HasPrefix(rest, []byte("<?")) || bytes.HasPrefix(rest, []byte("<!--")) {
			suffix := []byte("?>")
			prefix := 2

			if rest[1] == '!' {
				suffix = []byte("-->")
				prefix = 4
			}

			end := bytes.Index(rest[prefix:], suffix)
			if end < 0 {
				return 0, font.ErrInvalid
			}

			offset += prefix + end + len(suffix) - 1

			continue
		}

		switch character {
		case '\'', '"':
			quote = character
		case '[':
			subset = true
		case ']':
			subset = false
		case '>':
			if !subset {
				return offset + 1, nil
			}
		}
	}

	return 0, font.ErrInvalid
}

func parseMetadataEntities(directive string) (*metadataEntities, error) {
	for _, character := range directive {
		if !validXMLCharacter(uint32(character)) {
			return nil, font.ErrInvalid
		}
	}

	rest, ok := strings.CutPrefix(directive, "DOCTYPE")
	if !ok || len(rest) == 0 || !xmlSpace(rest[0]) {
		return nil, font.ErrInvalid
	}

	name, rest := declarationWord(rest)
	if name != "metadata" {
		return nil, font.ErrInvalid
	}

	entities := &metadataEntities{
		values:    make(map[string]string),
		active:    make(map[string]bool),
		remaining: maxEntityBytes,
	}

	rest = strings.Trim(rest, " \t\r\n")

	if strings.HasPrefix(rest, "SYSTEM") || strings.HasPrefix(rest, "PUBLIC") {
		entities.external = true

		kind, after := declarationWord(rest)

		_, rest, ok = declarationLiteral(after)
		if !ok {
			return nil, font.ErrInvalid
		}

		if kind == "PUBLIC" {
			_, rest, ok = declarationLiteral(rest)
			if !ok {
				return nil, font.ErrInvalid
			}
		}
	}

	rest = strings.Trim(rest, " \t\r\n")
	if rest == "" {
		return entities, nil
	}

	if !strings.HasPrefix(rest, "[") || !strings.HasSuffix(rest, "]") {
		return nil, font.ErrInvalid
	}

	rest = rest[1 : len(rest)-1]

	for {
		rest = strings.Trim(rest, " \t\r\n")
		if rest == "" {
			return entities, nil
		}

		if strings.HasPrefix(rest, "<!--") {
			end := strings.Index(rest[4:], "-->")
			if end < 0 || strings.Contains(rest[4:4+end], "--") {
				return nil, font.ErrInvalid
			}

			rest = rest[7+end:]

			continue
		}

		if strings.HasPrefix(rest, "<?") {
			decoder := xml.NewDecoder(strings.NewReader(rest))

			token, err := decoder.RawToken()
			if err != nil {
				return nil, font.ErrInvalid
			}

			instruction, ok := token.(xml.ProcInst)
			if !ok || strings.EqualFold(instruction.Target, "xml") {
				return nil, font.ErrInvalid
			}

			rest = rest[decoder.InputOffset():]

			continue
		}

		if !strings.HasPrefix(rest, "<!ENTITY") {
			if strings.HasPrefix(rest, "<!ELEMENT") || strings.HasPrefix(rest, "<!ATTLIST") || strings.HasPrefix(rest, "<!NOTATION") || strings.HasPrefix(rest, "%") {
				return nil, fmt.Errorf("%w: WOFF metadata DTD declaration", font.ErrUnsupported)
			}

			return nil, font.ErrInvalid
		}

		rest = rest[len("<!ENTITY"):]
		if len(rest) == 0 || !xmlSpace(rest[0]) {
			return nil, font.ErrInvalid
		}

		name, rest = declarationWord(rest)
		if name == "%" {
			return nil, fmt.Errorf("%w: WOFF metadata parameter entity", font.ErrUnsupported)
		}

		if !validEntityName(name) {
			return nil, font.ErrInvalid
		}

		value, after, literal := declarationLiteral(rest)
		if !literal {
			kind, afterKind := declarationWord(rest)
			if kind != "SYSTEM" && kind != "PUBLIC" {
				return nil, font.ErrInvalid
			}

			_, after, ok = declarationLiteral(afterKind)
			if !ok {
				return nil, font.ErrInvalid
			}

			if kind == "PUBLIC" {
				_, after, ok = declarationLiteral(after)
				if !ok {
					return nil, font.ErrInvalid
				}
			}

			// External entities remain unresolved, even if they name local files.
			value = ""

			kind, afterKind = declarationWord(after)
			if kind == "NDATA" {
				if len(after) == 0 || !xmlSpace(after[0]) || len(afterKind) == 0 || !xmlSpace(afterKind[0]) {
					return nil, font.ErrInvalid
				}

				notation, end := declarationWord(afterKind)
				if !validEntityName(notation) || !strings.HasPrefix(strings.TrimLeft(end, " \t\r\n"), ">") {
					return nil, font.ErrInvalid
				}

				return nil, fmt.Errorf("%w: WOFF metadata unparsed entity", font.ErrUnsupported)
			}
		} else if strings.Contains(value, "%") {
			return nil, fmt.Errorf("%w: WOFF metadata parameter entity", font.ErrUnsupported)
		}

		after = strings.Trim(after, " \t\r\n")
		if !strings.HasPrefix(after, ">") {
			return nil, font.ErrInvalid
		}

		if _, exists := entities.values[name]; !exists {
			if len(entities.values) >= maxEntityCount {
				return nil, font.ErrLimit
			}

			if literal {
				value, err := normalizeEntityValue(value)
				if err != nil {
					return nil, err
				}

				entities.values[name] = value
			} else {
				entities.values[name] = "\x00"
			}
		}

		rest = after[1:]
	}
}

func metadataExpansionError(err error) ([]byte, error) {
	if errors.Is(err, font.ErrInvalid) {
		return nil, nil
	}

	return nil, err
}

func validEntityName(name string) bool {
	if name == "" {
		return false
	}

	decoder := xml.NewDecoder(strings.NewReader("<" + name + "/>"))

	token, err := decoder.RawToken()
	if err != nil {
		return false
	}

	element, ok := token.(xml.StartElement)
	if !ok || len(element.Attr) != 0 {
		return false
	}

	_, err = decoder.RawToken()
	if err != nil {
		return false
	}

	_, err = decoder.RawToken()

	return errors.Is(err, io.EOF)
}

func validEntityFragment(data []byte) bool {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	stack := make([]xml.Name, 0, 8)

	for {
		token, err := decoder.RawToken()
		if errors.Is(err, io.EOF) {
			return len(stack) == 0
		}

		if err != nil {
			return false
		}

		switch token := token.(type) {
		case xml.StartElement:
			stack = append(stack, token.Name)
		case xml.EndElement:
			if len(stack) == 0 || stack[len(stack)-1] != token.Name {
				return false
			}

			stack = stack[:len(stack)-1]
		case xml.Directive:
			return false
		}
	}
}

func normalizeEntityValue(value string) (string, error) {
	value = strings.ReplaceAll(value, "\r\n", "\n")
	value = strings.ReplaceAll(value, "\r", "\n")

	if !strings.Contains(value, "&#") {
		return value, nil
	}

	var output strings.Builder

	output.Grow(len(value))

	for {
		start := strings.Index(value, "&#")
		if start < 0 {
			output.WriteString(value)

			return output.String(), nil
		}

		output.WriteString(value[:start])
		value = value[start+2:]

		end := strings.IndexByte(value, ';')
		if end < 0 {
			return "", font.ErrInvalid
		}

		digits := value[:end]
		base := 10

		if strings.HasPrefix(digits, "x") {
			base = 16
			digits = digits[1:]
		}

		character, err := strconv.ParseUint(digits, base, 32)
		if err != nil || !validXMLCharacter(uint32(character)) {
			return "", font.ErrInvalid
		}

		output.WriteRune(rune(character))
		value = value[end+1:]
	}
}

func validXMLCharacter(character uint32) bool {
	return character == 9 || character == 10 || character == 13 || character >= 0x20 && character <= 0xd7ff || character >= 0xe000 && character <= 0xfffd || character >= 0x10000 && character <= 0x10ffff
}

func declarationWord(data string) (string, string) {
	data = strings.TrimLeft(data, " \t\r\n")
	end := 0

	for end < len(data) && !xmlSpace(data[end]) && !strings.ContainsRune("[>'\"", rune(data[end])) {
		end++
	}

	return data[:end], data[end:]
}

func declarationLiteral(data string) (string, string, bool) {
	if len(data) == 0 || !xmlSpace(data[0]) {
		return "", data, false
	}

	data = strings.TrimLeft(data, " \t\r\n")
	if len(data) == 0 || data[0] != '\'' && data[0] != '"' {
		return "", data, false
	}

	end := strings.IndexByte(data[1:], data[0])
	if end < 0 {
		return "", data, false
	}

	return data[1 : 1+end], data[2+end:], true
}

func xmlSpace(value byte) bool {
	return value == ' ' || value == '\t' || value == '\r' || value == '\n'
}
