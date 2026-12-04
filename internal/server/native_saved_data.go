package server

import (
	"fmt"
	"os"
	"path/filepath"

	"mc-go/internal/world"
)

func readNativeSavedDataPayload(path string) (map[string]any, error) {
	root, err := readPlayerGzipNBT(path)
	if err != nil {
		return nil, err
	}
	compound, _ := root.(map[string]any)
	data, ok := compound["data"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("missing saved data compound")
	}
	return data, nil
}

// writeNativeSavedDataPayload publishes a complete 26.2 SavedData file
// by replacing the destination after encoding succeeds.
func writeNativeSavedDataPayload(path string, data map[string]any) error {
	temp, err := os.CreateTemp(filepath.Dir(path), ".saved-data-*")
	if err != nil {
		return err
	}
	name := temp.Name()
	defer os.Remove(name)
	modeErr := temp.Chmod(0o644)
	closeErr := temp.Close()
	if modeErr != nil {
		return modeErr
	}
	if closeErr != nil {
		return closeErr
	}
	root := map[string]any{"DataVersion": int32(world.DataVersion26_2), "data": data}
	if err := writePlayerGzipNBT(name, root); err != nil {
		return err
	}
	return os.Rename(name, path)
}
