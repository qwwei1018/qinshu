//go:build !windows

package dict

import (
	"fmt"
	"os"
)

type mappedFile struct {
	data []byte
}

func openMappedFile(path string) (*mappedFile, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.Size() < desktopHeaderSize || info.Size() > maxDesktopQDictSize {
		return nil, fmt.Errorf("invalid desktop dict cache size: %d", info.Size())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return &mappedFile{data: data}, nil
}

func (m *mappedFile) Close() {
	if m == nil {
		return
	}
	m.data = nil
}
