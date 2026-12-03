package main

import (
	"os"
	"syscall"
)

func publishNoReplace(source, destination string) error {
	// syscall.Rename uses MoveFileW, which refuses existing destinations, unlike
	// os.Rename's MoveFileExW(MOVEFILE_REPLACE_EXISTING). Siblings stay on-volume.
	err := syscall.Rename(source, destination)
	if err != nil {
		return &os.LinkError{Op: "publish", Old: source, New: destination, Err: err}
	}

	return nil
}
