//go:build windows

package dict

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

type mappedFile struct {
	data []byte
	hMap syscall.Handle
	addr uintptr
}

func openMappedFile(path string) (*mappedFile, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	size := info.Size()
	if size < desktopHeaderSize || size > maxDesktopQDictSize {
		return nil, fmt.Errorf("invalid desktop dict cache size: %d", size)
	}

	hMap, err := syscall.CreateFileMapping(
		syscall.Handle(f.Fd()),
		nil,
		syscall.PAGE_READONLY,
		0,
		0,
		nil,
	)
	if err != nil {
		return nil, fmt.Errorf("CreateFileMapping failed: %w", err)
	}

	addr, err := syscall.MapViewOfFile(hMap, syscall.FILE_MAP_READ, 0, 0, 0)
	if err != nil {
		_ = syscall.CloseHandle(hMap)
		return nil, fmt.Errorf("MapViewOfFile failed: %w", err)
	}

	var ptr *byte
	*(*uintptr)(unsafe.Pointer(&ptr)) = addr
	data := unsafe.Slice(ptr, int(size))
	return &mappedFile{
		data: data,
		hMap: hMap,
		addr: addr,
	}, nil
}

func (m *mappedFile) Close() {
	if m == nil {
		return
	}
	m.data = nil
	if m.addr != 0 {
		_ = syscall.UnmapViewOfFile(m.addr)
		m.addr = 0
	}
	if m.hMap != 0 {
		_ = syscall.CloseHandle(m.hMap)
		m.hMap = 0
	}
}
