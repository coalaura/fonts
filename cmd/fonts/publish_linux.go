package main

import (
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

const (
	linuxCurrentDirectory = ^uintptr(99) // AT_FDCWD (-100).
	linuxRenameNoReplace  = 1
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

	// renameat2 works on FAT and exFAT, which cannot hard-link a completed file.
	// The pointer conversions stay in the syscall expression to keep them alive.
	_, _, errno := syscall.Syscall6(renameat2Trap(), linuxCurrentDirectory, uintptr(unsafe.Pointer(from)), linuxCurrentDirectory, uintptr(unsafe.Pointer(to)), linuxRenameNoReplace, 0)
	if errno == 0 {
		return nil
	}

	if errno == syscall.ENOSYS || errno == syscall.EINVAL || errno == syscall.EOPNOTSUPP {
		// Older kernels/filesystems may only support no-replace through hard links.
		// Never fall back to ordinary rename, which can overwrite a racing writer.
		return os.Link(source, destination)
	}

	return &os.LinkError{Op: "publish", Old: source, New: destination, Err: errno}
}

func renameat2Trap() uintptr {
	// Linux syscall ABI numbers; syscall is frozen and omits renameat2 on some
	// architectures. Keep this table aligned with Linux's unistd headers.
	switch runtime.GOARCH {
	case "amd64":
		return 316
	case "386":
		return 353
	case "arm":
		return 382
	case "arm64", "loong64", "riscv64":
		return 276
	case "mips", "mipsle":
		return 4351
	case "mips64", "mips64le":
		return 5311
	case "ppc64", "ppc64le":
		return 357
	case "s390x":
		return 347
	default:
		return ^uintptr(0)
	}
}
