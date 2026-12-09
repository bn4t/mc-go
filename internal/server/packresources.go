package server

import (
	"archive/zip"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"mc-go/internal/world"
)

// folderPackSelection is fixed when a native world opens. Its roots are
// ordered from lowest to highest resource priority.
type folderPackSelection struct {
	config   world.DataPackConfig
	roots    []string
	archives []string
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
	for id := range archives {
		if enabled[id] || !disabled[id] {
			result.archives = append(result.archives, filepath.Join(dir, "datapacks", strings.TrimPrefix(id, "file/")))
		}
	}
	slices.Sort(result.archives)
	return result
}

// resolveFlatBiome resolves a saved flat generator's biome before terrain opens.
func (p *folderPackSelection) resolveFlatBiome(raw string) string {
	const fallback = "minecraft:plains"
	id, valid := reslocID(raw)
	namespace, name, _ := strings.Cut(id, ":")
	if !valid || name == "" {
		return fallback
	}
	if namespace == "" {
		namespace = "minecraft"
		id = namespace + ":" + name
	}
	loadConfigData()
	if _, ok := biomeIDs[id]; ok {
		return id
	}
	resource := "data/" + namespace + "/worldgen/biome/" + name + ".json"
	if !fs.ValidPath(resource) {
		return fallback
	}
	for _, root := range p.roots {
		if info, err := os.Stat(filepath.Join(root, filepath.FromSlash(resource))); err == nil && info.Mode().IsRegular() {
			return id
		}
	}
	for _, path := range p.archives {
		if archiveDefinesBiome(path, resource) {
			return id
		}
	}
	return fallback
}

func archiveDefinesBiome(path, resource string) bool {
	archive, err := zip.OpenReader(path)
	if err != nil {
		return false
	}
	defer archive.Close()
	var metadata, biome bool
	for _, file := range archive.File {
		if !file.Mode().IsRegular() {
			continue
		}
		switch file.Name {
		case "pack.mcmeta":
			metadata = true
		case resource:
			biome = true
		}
	}
	return metadata && biome
}

func (s *Server) folderPackRoots() []string {
	if s.folderPacks != nil {
		return s.folderPacks.roots
	}
	roots, _ := discoverPackFolders(s.WorldDir)
	return roots
}

func (s *Server) dataPackListEntries() (enabled, available []component) {
	folders := map[string]component{}
	var selected []string
	if s.folderPacks != nil {
		selected = s.folderPacks.config.Enabled
		roots, _ := discoverPackFolders(s.WorldDir)
		for _, root := range roots {
			raw, err := os.ReadFile(filepath.Join(root, "pack.mcmeta"))
			if err != nil {
				continue
			}
			var metadata struct {
				Pack struct{ Description any }
			}
			if json.Unmarshal(raw, &metadata) == nil && metadata.Pack.Description != nil {
				folders["file/"+filepath.Base(root)] = componentFromAny(metadata.Pack.Description)
			}
		}
	}
	var local []string
	for id := range s.datapacks {
		if s.folderPacks == nil || s.customPacks[id] {
			local = append(local, id)
		}
	}
	slices.Sort(local)
	seen := map[string]bool{}
	for _, id := range append(slices.Clone(selected), local...) {
		if seen[id] {
			continue
		}
		seen[id] = true
		if description, ok := folders[id]; ok {
			enabled = append(enabled, linkedDataPack(id, "world", literal(strings.TrimPrefix(id, "file/")), description, true))
		} else if !strings.HasPrefix(id, "file/") || s.customPacks[id] {
			enabled = append(enabled, dataPackComponent(id))
		}
	}
	var remaining []string
	for id := range folders {
		if !seen[id] {
			remaining = append(remaining, id)
			seen[id] = true
		}
	}
	for id := range s.customPacks {
		if !seen[id] {
			remaining = append(remaining, id)
		}
	}
	slices.Sort(remaining)
	for _, id := range remaining {
		if description, ok := folders[id]; ok {
			available = append(available, linkedDataPack(id, "world", literal(strings.TrimPrefix(id, "file/")), description, false))
		} else {
			available = append(available, linkedDataPack(id, "builtin", translatable("dataPack."+id+".name"),
				translatable("dataPack."+id+".description"), false))
		}
	}
	return enabled, available
}
