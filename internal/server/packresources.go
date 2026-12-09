package server

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"mc-go/internal/world"
)

// folderPackSelection is fixed when a native world opens. Its roots are
// ordered from lowest to highest resource priority.
type folderPackSelection struct {
	config world.DataPackConfig
	roots  []string
}

func discoverPackFolders(worldDir string) (roots []string, archives map[string]bool) {
	if worldDir == "" {
		return nil, nil
	}
	dir := filepath.Join(worldDir, "datapacks")
	entries, _ := os.ReadDir(dir)
	archives = map[string]bool{}
	for _, entry := range entries {
		if !entry.IsDir() {
			if entry.Type().IsRegular() && strings.HasSuffix(entry.Name(), ".zip") {
				archives["file/"+entry.Name()] = true
			}
			continue
		}
		root := filepath.Join(dir, entry.Name())
		if _, err := os.Stat(filepath.Join(root, "pack.mcmeta")); err == nil {
			roots = append(roots, root)
		}
	}
	return roots, archives
}

func selectFolderPacks(dir string, saved *world.DataPackConfig) *folderPackSelection {
	roots, archives := discoverPackFolders(dir)
	defaults := world.DefaultDataPacks()
	if saved == nil {
		saved = &defaults
	}
	available := map[string]string{"vanilla": ""}
	for _, id := range defaults.Disabled {
		available[id] = ""
	}
	for _, root := range roots {
		available["file/"+filepath.Base(root)] = root
	}
	result := &folderPackSelection{}
	enabled := map[string]bool{}
	// Keep recorded ZIP identities available for native save handoffs.
	for _, id := range saved.Enabled {
		_, known := available[id]
		if !enabled[id] && (known || archives[id]) {
			result.config.Enabled = append(result.config.Enabled, id)
			enabled[id] = true
		}
	}
	if !enabled["vanilla"] {
		result.config.Enabled = append([]string{"vanilla"}, result.config.Enabled...)
		enabled["vanilla"] = true
	}
	disabled := map[string]bool{}
	for _, id := range saved.Disabled {
		disabled[id] = true
		if archives[id] {
			available[id] = ""
		}
	}
	for _, root := range roots {
		id := "file/" + filepath.Base(root)
		if !enabled[id] && !disabled[id] {
			result.config.Enabled = append(result.config.Enabled, id)
			enabled[id] = true
		}
	}
	for id := range available {
		if !enabled[id] {
			result.config.Disabled = append(result.config.Disabled, id)
		}
	}
	slices.Sort(result.config.Disabled)
	for _, id := range result.config.Enabled {
		if root := available[id]; root != "" {
			result.roots = append(result.roots, root)
		}
	}
	return result
}

func (s *Server) folderPackRoots() []string {
	if s.folderPacks != nil {
		return s.folderPacks.roots
	}
	roots, _ := discoverPackFolders(s.WorldDir)
	return roots
}
