package world

import (
	"errors"
	"os"
	"path/filepath"
)

// WriteNativeWithBackup replaces a native metadata file and preserves the
// previous bytes at path + "_old". Callers serialize writes to the same path.
func WriteNativeWithBackup(path string, data []byte) error {
	const pattern = ".native-*.tmp"
	dir := filepath.Dir(path)
	next, err := StageNativeFile(dir, pattern, data)
	if err != nil {
		return err
	}
	defer os.Remove(next)

	// Keep the current primary in place through backup publication,
	// so either replacement can fail without losing the active file.
	previous, err := os.ReadFile(path)
	if err == nil {
		backup, err := StageNativeFile(dir, pattern, previous)
		if err != nil {
			return err
		}
		defer os.Remove(backup)
		if err := os.Rename(backup, path+"_old"); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Rename(next, path)
}

// StageNativeFile writes a new file in dir and removes any partial file on error.
func StageNativeFile(dir, pattern string, data []byte) (string, error) {
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", err
	}
	_, writeErr := f.Write(data)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}
