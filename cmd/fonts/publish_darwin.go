package main

import (
	"os"
	"syscall"
	"unsafe"
)

const (
	darwinRenameatxTrap    = 488
	darwinCurrentDirectory = ^uintptr(1) // AT_FDCWD (-2).
	darwinRenameExclusive  = 4
)

func publishNoReplace(source, destination string) error {
	from, err := syscall.BytePtrFromString(source)
	if err != nil {
		return err
	}

	to, err := syscall.BytePtrFromString(destination)
	if err != nil {
		return err
	}

	// Darwin's renameatx_np(RENAME_EXCL) atomically refuses existing names,
	// including on filesystems without hard links. Both Darwin ABIs use trap 488.
	_, _, errno := syscall.Syscall6(darwinRenameatxTrap, darwinCurrentDirectory, uintptr(unsafe.Pointer(from)), darwinCurrentDirectory, uintptr(unsafe.Pointer(to)), darwinRenameExclusive, 0)
	if errno == 0 {
		return nil
	}

	if errno == syscall.ENOSYS || errno == syscall.EINVAL || errno == syscall.ENOTSUP {
		return os.Link(source, destination)
	}

	return &os.LinkError{Op: "publish", Old: source, New: destination, Err: errno}
}
