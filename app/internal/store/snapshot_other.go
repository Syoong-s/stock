//go:build !windows

package store

import "os"

// openSnapshot retains the old inode for readers during a POSIX rename.
func openSnapshot(path string) (*os.File, error) { return os.Open(path) }

// replaceSnapshot commits a synced file on the same filesystem.
func replaceSnapshot(old, new string) error { return os.Rename(old, new) }
