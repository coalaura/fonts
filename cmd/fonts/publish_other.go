//go:build !linux && !darwin && !windows

package main

import "os"

func publishNoReplace(source, destination string) error {
	return os.Link(source, destination)
}
