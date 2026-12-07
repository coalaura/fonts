package system

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

func discover(ctx context.Context) ([]source, error) {
	// Fontconfig encodes named-instance IDs in the high 16 bits of index.
	// Discovery exposes the complete variable face, not those instances.
	// shescape quotes control characters as well as delimiters. cescape leaves
	// literal tabs/newlines untouched, so it cannot frame records safely.
	command := exec.CommandContext(ctx, "fc-list", "--format", "%{file|shescape}\t%{index|shescape}\t%{family[0]|shescape}\t%{style[0]|shescape}\t%{postscriptname[0]|shescape}\n")
	output, err := command.Output()

	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	if err != nil {
		return nil, fmt.Errorf("%w: Fontconfig fc-list: %v; install fontconfig and ensure fc-list is on PATH", ErrUnavailable, err)
	}

	return parseFontconfig(string(output))
}

func parseFontconfig(output string) ([]source, error) {
	sources := make([]source, 0, strings.Count(output, "\n"))

	for output != "" {
		var fields [5]string

		for position := range fields {
			var err error

			fields[position], output, err = fontconfigField(output)
			if err != nil {
				return nil, err
			}

			separator := byte('\t')

			if position == len(fields)-1 {
				separator = '\n'
			}

			if len(output) == 0 || output[0] != separator {
				return nil, fmt.Errorf("%w: unexpected fc-list field delimiter", ErrUnavailable)
			}

			output = output[1:]
		}

		if fields[0] == "" {
			return nil, fmt.Errorf("%w: empty Fontconfig path", ErrUnavailable)
		}

		index, err := strconv.ParseUint(fields[1], 10, 32)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid Fontconfig face index %q", ErrUnavailable, fields[1])
		}

		sources = append(sources, source{Path: fields[0], Index: int(index & 0xffff), Family: fields[2], Style: fields[3], PostScriptName: fields[4]})
	}

	return sources, nil
}

// Decode only Fontconfig's single-quoted shescape grammar; never invoke a shell.
func fontconfigField(output string) (string, string, error) {
	if !strings.HasPrefix(output, "'") {
		return "", "", fmt.Errorf("%w: unquoted Fontconfig field", ErrUnavailable)
	}

	output = output[1:]

	var text strings.Builder

	for {
		end := strings.IndexByte(output, '\'')
		if end < 0 {
			return "", "", fmt.Errorf("%w: unterminated Fontconfig field", ErrUnavailable)
		}

		part := output[:end]

		output = output[end+1:]
		if !strings.HasPrefix(output, `\''`) {
			if text.Len() == 0 {
				return part, output, nil
			}

			text.WriteString(part)

			return text.String(), output, nil
		}

		text.WriteString(part)
		text.WriteByte('\'')

		output = output[3:]
	}
}
