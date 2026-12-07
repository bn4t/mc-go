package server

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func commandStorageID(id string) (string, bool) {
	namespace, path, qualified := strings.Cut(id, ":")
	if !qualified {
		namespace, path = "minecraft", namespace
	} else if namespace == "" {
		namespace = "minecraft"
	}
	id = namespace + ":" + path
	return id, path != "" && namespace != "." && namespace != ".." && validJavaIdentifier(id)
}

func nativeCommandStoragePath(worldDir, namespace string) string {
	return filepath.Join(worldDir, "data", namespace, "command_storage.dat")
}

func (s *Server) captureNativeCommandStorage() map[string]map[string]any {
	s.storageMu.Lock()
	defer s.storageMu.Unlock()
	snapshot := make(map[string]map[string]any, len(s.storageNamespaces))
	for namespace := range s.storageNamespaces {
		snapshot[namespace] = map[string]any{}
	}
	for id, value := range s.storage {
		if len(value) != 0 {
			namespace, path, _ := strings.Cut(id, ":")
			snapshot[namespace][path] = cloneNativeNBT(value)
		}
	}
	return snapshot
}

func writeNativeCommandStorage(worldDir string, snapshot map[string]map[string]any) error {
	for _, namespace := range slices.Sorted(maps.Keys(snapshot)) {
		path := nativeCommandStoragePath(worldDir, namespace)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := writeNativeSavedDataPayload(path, map[string]any{"contents": snapshot[namespace]}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) loadNativeCommandStorage() error {
	namespaces, err := os.ReadDir(filepath.Join(s.WorldDir, "data"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	storage := map[string]map[string]any{}
	savedNamespaces := map[string]struct{}{}
	for _, entry := range namespaces {
		namespace := entry.Name()
		if !entry.IsDir() {
			continue
		}
		if _, ok := commandStorageID(namespace + ":entry"); !ok {
			continue
		}
		path := nativeCommandStoragePath(s.WorldDir, namespace)
		data, err := readNativeSavedDataPayload(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("load command storage %s: %w", path, err)
		}
		contents, ok := data["contents"].(map[string]any)
		if !ok {
			return fmt.Errorf("load command storage %s: invalid contents", path)
		}
		savedNamespaces[namespace] = struct{}{}
		for key, value := range contents {
			id, valid := commandStorageID(namespace + ":" + key)
			compound, ok := value.(map[string]any)
			if !valid || !ok {
				return fmt.Errorf("load command storage %s: invalid entry %q", path, key)
			}
			if len(compound) != 0 {
				storage[id] = compound
			}
		}
	}
	s.storageMu.Lock()
	s.storage, s.storageNamespaces = storage, savedNamespaces
	s.storageMu.Unlock()
	return nil
}
