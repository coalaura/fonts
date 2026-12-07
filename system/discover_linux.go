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
	command := exec.CommandContext(ctx, "fc-list", "--format", "%{file}\t%{index}\t%{family[0]}\t%{style[0]}\t%{postscriptname}\n")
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

	for line := range strings.SplitSeq(output, "\n") {
		if line == "" {
			continue
		}

		fields := strings.Split(line, "\t")
		if len(fields) != 5 || fields[0] == "" {
			return nil, fmt.Errorf("%w: unexpected fc-list record %q; paths and names must not contain tabs or newlines", ErrUnavailable, line)
		}

		index, err := strconv.ParseUint(fields[1], 10, 32)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid Fontconfig face index %q", ErrUnavailable, fields[1])
		}

		sources = append(sources, source{Path: fields[0], Index: int(index & 0xffff), Family: fields[2], Style: fields[3], PostScriptName: fields[4]})
	}

	return sources, nil
}
