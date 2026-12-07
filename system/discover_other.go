//go:build !linux && !darwin && !windows

package system

import (
	"context"
	"fmt"
	"runtime"
)

func discover(ctx context.Context) ([]source, error) {
	return nil, fmt.Errorf("%w: %s has no backend; use Linux with Fontconfig, macOS with Core Text, or Windows with DirectWrite", ErrUnavailable, runtime.GOOS)
}
