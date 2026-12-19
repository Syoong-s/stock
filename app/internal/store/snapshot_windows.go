package store

import (
	"errors"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

// openSnapshot lets another writer replace a file while a reader holds the
// previous generation. Go's ordinary Windows open does not share deletion.
func openSnapshot(path string) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(h), path), nil
}

// replaceSnapshot retries short sharing conflicts caused by readers such as
// indexers. It never deletes the previous version to force a replacement.
func replaceSnapshot(old, new string) error {
	err := os.Rename(old, new)
	for _, ms := range []int{8, 20, 50, 120} {
		if !errors.Is(err, windows.ERROR_ACCESS_DENIED) && !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
			break
		}
		time.Sleep(time.Duration(ms) * time.Millisecond)
		err = os.Rename(old, new)
	}
	return err
}
