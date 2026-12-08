package system

import (
	"context"
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

type comObject struct {
	vtable *[64]uintptr
}

var (
	dwrite        = windows.NewLazySystemDLL("dwrite.dll")
	createFactory = dwrite.NewProc("DWriteCreateFactory")
	factoryID     = windows.GUID{Data1: 0xb859ee5a, Data2: 0xd838, Data3: 0x4b5b, Data4: [8]byte{0xa2, 0xe8, 0x1a, 0xdc, 0x7d, 0x93, 0xdb, 0x48}}
	factory3ID    = windows.GUID{Data1: 0x9a1b41c3, Data2: 0xd3bb, Data3: 0x466a, Data4: [8]byte{0x87, 0xfc, 0xfe, 0x67, 0x55, 0x6a, 0x3b, 0x65}}
	localLoaderID = windows.GUID{Data1: 0xb2d9f3ec, Data2: 0xc9fe, Data3: 0x4a11, Data4: [8]byte{0xa2, 0xec, 0xd8, 0x62, 0x08, 0xf7, 0xc0, 0xa2}}
)

func (object *comObject) release() {
	syscall.SyscallN(object.vtable[2], uintptr(unsafe.Pointer(object)))
}

func discover(ctx context.Context) ([]source, error) {
	// Keep all DirectWrite interface use on the creating OS thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	err := createFactory.Find()
	if err != nil {
		return nil, fmt.Errorf("%w: load dwrite.dll: %v; Windows 10 or Windows Server 2016 or later is required", ErrUnavailable, err)
	}

	var factory *comObject

	result, _, _ := createFactory.Call(0, uintptr(unsafe.Pointer(&factoryID)), uintptr(unsafe.Pointer(&factory)))

	err = hresult(result)
	if err != nil {
		return nil, fmt.Errorf("%w: DWriteCreateFactory: %v; check the Windows DirectWrite installation", ErrUnavailable, err)
	}

	defer factory.release()

	collection, err := systemCollection(factory)
	if err != nil {
		return nil, fmt.Errorf("%w: DirectWrite system collection: %v; check the Windows font installation and restart the Windows Font Cache service", ErrUnavailable, err)
	}

	defer collection.release()

	count, _, _ := syscall.SyscallN(collection.vtable[3], uintptr(unsafe.Pointer(collection)))
	sources := make([]source, 0, count)

	for index := range count {
		err = ctx.Err()
		if err != nil {
			return nil, err
		}

		var family *comObject

		result, _, _ = syscall.SyscallN(collection.vtable[4], uintptr(unsafe.Pointer(collection)), index, uintptr(unsafe.Pointer(&family)))

		err = hresult(result)
		if err != nil {
			return nil, fmt.Errorf("%w: DirectWrite family %d: %v; check the Windows font installation and restart the Windows Font Cache service", ErrUnavailable, index, err)
		}

		entries, err := familySources(ctx, family)
		family.release()

		if err != nil {
			return nil, fmt.Errorf("DirectWrite family %d: %w; check the Windows font installation and restart the Windows Font Cache service", index, err)
		}

		sources = append(sources, entries...)
	}

	return sources, nil
}

func systemCollection(factory *comObject) (*comObject, error) {
	var modern *comObject

	result, _, _ := syscall.SyscallN(factory.vtable[0], uintptr(unsafe.Pointer(factory)), uintptr(unsafe.Pointer(&factory3ID)), uintptr(unsafe.Pointer(&modern)))

	var collection *comObject

	if int32(result) >= 0 {
		defer modern.release()

		// IDWriteFactory3 includes current-user installed fonts, but not remote fonts.
		result, _, _ = syscall.SyscallN(modern.vtable[38], uintptr(unsafe.Pointer(modern)), 0, uintptr(unsafe.Pointer(&collection)), 1)
	} else {
		result, _, _ = syscall.SyscallN(factory.vtable[3], uintptr(unsafe.Pointer(factory)), uintptr(unsafe.Pointer(&collection)), 1)
	}

	return collection, hresult(result)
}

func familySources(ctx context.Context, family *comObject) ([]source, error) {
	var names *comObject

	result, _, _ := syscall.SyscallN(family.vtable[6], uintptr(unsafe.Pointer(family)), uintptr(unsafe.Pointer(&names)))

	err := hresult(result)
	if err != nil {
		return nil, fmt.Errorf("%w: DirectWrite family names: %v", ErrUnavailable, err)
	}

	familyName, err := localizedName(names)
	names.release()

	if err != nil {
		return nil, fmt.Errorf("%w: DirectWrite family name: %v", ErrUnavailable, err)
	}

	count, _, _ := syscall.SyscallN(family.vtable[4], uintptr(unsafe.Pointer(family)))
	sources := make([]source, 0, count)

	for index := range count {
		err := ctx.Err()
		if err != nil {
			return nil, err
		}

		var nativeFont *comObject

		result, _, _ := syscall.SyscallN(family.vtable[5], uintptr(unsafe.Pointer(family)), index, uintptr(unsafe.Pointer(&nativeFont)))

		err = hresult(result)
		if err != nil {
			return nil, fmt.Errorf("%w: DirectWrite font: %v", ErrUnavailable, err)
		}

		entries, err := fontSources(nativeFont, familyName)
		nativeFont.release()

		if err != nil {
			entries = []source{{Family: familyName, Index: -1, loadError: err}}
		}

		sources = append(sources, entries...)
	}

	return sources, nil
}

func fontSources(nativeFont *comObject, familyName string) ([]source, error) {
	simulations, _, _ := syscall.SyscallN(nativeFont.vtable[10], uintptr(unsafe.Pointer(nativeFont)))
	if simulations != 0 {
		return nil, nil
	}

	style, postscript, err := nativeFontNames(nativeFont)
	weight, _, _ := syscall.SyscallN(nativeFont.vtable[4], uintptr(unsafe.Pointer(nativeFont)))
	item := source{Index: -1, Family: familyName, Style: style, Weight: uint16(weight), PostScriptName: postscript}

	if err != nil {
		item.loadError = fmt.Errorf("DirectWrite font names: %w", err)

		return []source{item}, nil
	}

	sources, err := resolveFontSources(nativeFont, &item)
	if err != nil {
		item.loadError = fmt.Errorf("DirectWrite local font source: %w", err)
		sources = append(sources, item)
	}

	return sources, nil
}

func resolveFontSources(nativeFont *comObject, item *source) ([]source, error) {
	var face *comObject

	result, _, _ := syscall.SyscallN(nativeFont.vtable[13], uintptr(unsafe.Pointer(nativeFont)), uintptr(unsafe.Pointer(&face)))

	err := hresult(result)
	if err != nil {
		return nil, err
	}

	defer face.release()

	index, _, _ := syscall.SyscallN(face.vtable[5], uintptr(unsafe.Pointer(face)))
	item.Index = int(index)

	var count uint32

	result, _, _ = syscall.SyscallN(face.vtable[4], uintptr(unsafe.Pointer(face)), uintptr(unsafe.Pointer(&count)), 0)

	err = hresult(result)
	if err != nil {
		return nil, err
	}

	if count == 0 || count > 64 {
		return nil, fmt.Errorf("invalid DirectWrite file count %d", count)
	}

	files := make([]*comObject, count)

	result, _, _ = syscall.SyscallN(face.vtable[4], uintptr(unsafe.Pointer(face)), uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&files[0])))

	err = hresult(result)
	if err != nil {
		return nil, err
	}

	return resolveFontFiles(files, item), nil
}

func resolveFontFiles(files []*comObject, item *source) []source {
	sources := make([]source, 0, len(files))

	for _, file := range files {
		path, pathError := fontFilePath(file)
		file.release()

		entry := *item
		entry.Path = path

		if pathError != nil {
			entry.loadError = fmt.Errorf("DirectWrite local font source: %w", pathError)
		}

		sources = append(sources, entry)
	}

	return sources
}

func fontFilePath(file *comObject) (string, error) {
	var (
		key    unsafe.Pointer
		size   uint32
		loader *comObject
	)

	result, _, _ := syscall.SyscallN(file.vtable[3], uintptr(unsafe.Pointer(file)), uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(&size)))

	err := hresult(result)
	if err != nil {
		return "", err
	}

	result, _, _ = syscall.SyscallN(file.vtable[4], uintptr(unsafe.Pointer(file)), uintptr(unsafe.Pointer(&loader)))

	err = hresult(result)
	if err != nil {
		return "", err
	}

	defer loader.release()

	var local *comObject

	result, _, _ = syscall.SyscallN(loader.vtable[0], uintptr(unsafe.Pointer(loader)), uintptr(unsafe.Pointer(&localLoaderID)), uintptr(unsafe.Pointer(&local)))

	err = hresult(result)
	if err != nil {
		return "", fmt.Errorf("font is not backed by a local DirectWrite file: %w", err)
	}

	defer local.release()

	var length uint32

	result, _, _ = syscall.SyscallN(local.vtable[4], uintptr(unsafe.Pointer(local)), uintptr(key), uintptr(size), uintptr(unsafe.Pointer(&length)))

	err = hresult(result)
	if err != nil {
		return "", err
	}

	if length > 32767 {
		return "", fmt.Errorf("DirectWrite path exceeds Windows path limit")
	}

	path := make([]uint16, length+1)

	result, _, _ = syscall.SyscallN(local.vtable[5], uintptr(unsafe.Pointer(local)), uintptr(key), uintptr(size), uintptr(unsafe.Pointer(&path[0])), uintptr(len(path)))

	err = hresult(result)
	if err != nil {
		return "", err
	}

	return windows.UTF16ToString(path), nil
}

func hresult(result uintptr) error {
	if int32(result) < 0 {
		return fmt.Errorf("HRESULT 0x%08x", uint32(result))
	}

	return nil
}

func nativeFontNames(nativeFont *comObject) (string, string, error) {
	var names *comObject

	result, _, _ := syscall.SyscallN(nativeFont.vtable[8], uintptr(unsafe.Pointer(nativeFont)), uintptr(unsafe.Pointer(&names)))

	err := hresult(result)
	if err != nil {
		return "", "", err
	}

	style, err := localizedName(names)
	names.release()

	if err != nil {
		return "", "", err
	}

	var exists int32

	// DWRITE_INFORMATIONAL_STRING_POSTSCRIPT_NAME (17), not FULL_NAME (16).
	result, _, _ = syscall.SyscallN(nativeFont.vtable[9], uintptr(unsafe.Pointer(nativeFont)), 17, uintptr(unsafe.Pointer(&names)), uintptr(unsafe.Pointer(&exists)))

	err = hresult(result)
	if err != nil || exists == 0 {
		return style, "", err
	}

	postscript, err := localizedName(names)
	names.release()

	return style, postscript, err
}

func localizedName(names *comObject) (string, error) {
	count, _, _ := syscall.SyscallN(names.vtable[3], uintptr(unsafe.Pointer(names)))
	if count == 0 {
		return "", nil
	}

	var length uint32

	result, _, _ := syscall.SyscallN(names.vtable[7], uintptr(unsafe.Pointer(names)), 0, uintptr(unsafe.Pointer(&length)))

	err := hresult(result)
	if err != nil {
		return "", err
	}

	if length > 65535 {
		return "", fmt.Errorf("DirectWrite name exceeds limit")
	}

	text := make([]uint16, length+1)

	result, _, _ = syscall.SyscallN(names.vtable[8], uintptr(unsafe.Pointer(names)), 0, uintptr(unsafe.Pointer(&text[0])), uintptr(len(text)))

	err = hresult(result)
	if err != nil {
		return "", err
	}

	return windows.UTF16ToString(text), nil
}
