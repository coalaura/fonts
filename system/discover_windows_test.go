package system

import (
	"runtime"
	"strings"
	"syscall"
	"testing"
	"unsafe"
)

func TestDirectWriteUnresolvedFile(t *testing.T) {
	file := &comObject{vtable: new([64]uintptr)}

	file.vtable[2] = syscall.NewCallback(func(object *comObject) uintptr {
		return 0
	})

	file.vtable[3] = syscall.NewCallback(func(object *comObject, key *unsafe.Pointer, size *uint32) uintptr {
		return 0x80070005
	})

	face := &comObject{vtable: new([64]uintptr)}
	face.vtable[2] = file.vtable[2]

	face.vtable[4] = syscall.NewCallback(func(object *comObject, count *uint32, files **comObject) uintptr {
		*count = 1

		if files != nil {
			*files = file
		}

		return 0
	})

	face.vtable[5] = syscall.NewCallback(func(object *comObject) uintptr {
		return 3
	})

	nativeFont := &comObject{vtable: new([64]uintptr)}

	nativeFont.vtable[13] = syscall.NewCallback(func(object *comObject, result **comObject) uintptr {
		*result = face

		return 0
	})

	item := source{Family: "Unavailable", Style: "Regular", PostScriptName: "Unavailable-Regular", Weight: 400}
	sources, err := resolveFontSources(nativeFont, &item)
	runtime.KeepAlive(nativeFont)

	if err != nil || len(sources) != 1 || sources[0].Index != 3 || sources[0].loadError == nil {
		t.Fatalf("unresolved DirectWrite member: %v, %v", sources, err)
	}

	sources = append(sources, fixtureSource(t, t.TempDir(), "Regular", 400))

	faces, err := listSources(t.Context(), sources)
	if err != nil || len(faces) != 2 {
		t.Fatalf("unresolved file stopped discovery: %v, %v", faces, err)
	}

	unavailable, err := find(faces, Query{PostScriptName: item.PostScriptName})
	if err != nil {
		t.Fatal(err)
	}

	_, err = unavailable.Load()
	if err == nil || !strings.Contains(err.Error(), "HRESULT 0x80070005") || !strings.Contains(err.Error(), item.PostScriptName) {
		t.Fatalf("lost specific DirectWrite error: %v", err)
	}

	healthy, err := find(faces, Query{PostScriptName: "DiscoveryFixture-Regular"})
	if err != nil {
		t.Fatal(err)
	}

	assertFaceExport(t, healthy)
}

func TestDirectWritePostScriptNameIdentifier(t *testing.T) {
	names := &comObject{vtable: new([64]uintptr)}

	names.vtable[2] = syscall.NewCallback(func(object *comObject) uintptr {
		return 0
	})

	names.vtable[3] = syscall.NewCallback(func(object *comObject) uintptr {
		return 0
	})

	var identifier uintptr

	nativeFont := &comObject{vtable: new([64]uintptr)}

	nativeFont.vtable[8] = syscall.NewCallback(func(object *comObject, result **comObject) uintptr {
		*result = names

		return 0
	})

	nativeFont.vtable[9] = syscall.NewCallback(func(object *comObject, requested uintptr, result **comObject, exists *int32) uintptr {
		identifier = requested
		*exists = 0

		return 0
	})

	_, _, err := nativeFontNames(nativeFont)
	runtime.KeepAlive(nativeFont)

	if err != nil || identifier != 17 {
		t.Fatalf("requested informational string %d: %v", identifier, err)
	}
}
