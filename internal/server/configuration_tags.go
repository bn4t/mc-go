package server

import (
	"fmt"
	"sort"

	"mc-go/internal/protocol"
)

const itemTagRegistry = "minecraft:item"
const beaconPaymentTag = "minecraft:beacon_payment_items"

func (s *Server) loadConfigurationItemTags() error {
	packTags := loadFolderResourceTags(s.WorldDir, "item")
	if len(packTags) == 0 {
		return nil
	}
	bodies := make(map[int32][]byte)
	var beaconPayments map[int32]bool
	for _, version := range SupportedVersions() {
		cfg, err := javaConfigFor(version.Protocol)
		if err != nil {
			return err
		}
		domain := builtinDomain(version.Protocol, itemTagRegistry)
		body, resolved, err := overlayConfigurationItemTags(cfg.tags, domain, packTags)
		if err != nil {
			return fmt.Errorf("protocol %d configuration item tags: %w", version.Protocol, err)
		}
		bodies[version.Protocol] = body
		if version.Protocol == ProtocolVersion {
			// The canonical 776 item handles are the ones used by ItemStack.
			members := resolved[beaconPaymentTag]
			beaconPayments = make(map[int32]bool, len(members))
			for _, name := range members {
				beaconPayments[domain.byName[name]] = true
			}
		}
	}
	s.configTagBodies = bodies
	s.beaconSpec.beaconPayments = beaconPayments
	return nil
}

type capturedItemTags struct {
	start, end int
	order      []string
	entries    map[string][]resourceTagEntry
}

// Read the ordered item lists and their byte range. Other registry groups can
// be retained byte-for-byte when the item group changes.
func readCapturedItemTags(body []byte, domain *javaBuiltinDomain) (capturedItemTags, error) {
	if domain == nil {
		return capturedItemTags{}, fmt.Errorf("missing item wire IDs")
	}
	r := protocol.NewPacketReader(body)
	count := func(label string, minBytes int) (int32, error) {
		n, err := r.VarInt()
		if err != nil {
			return 0, fmt.Errorf("read %s count: %w", label, err)
		}
		if n < 0 || int(n) > r.Remaining()/minBytes {
			return 0, fmt.Errorf("invalid %s count %d", label, n)
		}
		return n, nil
	}
	groups, err := count("registry", 2)
	if err != nil {
		return capturedItemTags{}, err
	}
	var item capturedItemTags
	for range groups {
		start := len(body) - r.Remaining()
		registry, err := r.String()
		if err != nil {
			return item, err
		}
		tags, err := count("tag", 2)
		if err != nil {
			return item, err
		}
		isItem := registry == itemTagRegistry
		if isItem {
			if item.entries != nil {
				return item, fmt.Errorf("duplicate item group")
			}
			item.start = start
			item.entries = make(map[string][]resourceTagEntry, tags)
		}
		for range tags {
			name, err := r.String()
			if err != nil {
				return item, err
			}
			members, err := count("member", 1)
			if err != nil {
				return item, err
			}
			var entries []resourceTagEntry
			if isItem {
				if _, duplicate := item.entries[name]; duplicate {
					return item, fmt.Errorf("duplicate item tag %q", name)
				}
				entries = make([]resourceTagEntry, 0, members)
			}
			for range members {
				id, err := r.VarInt()
				if err != nil {
					return item, err
				}
				if isItem {
					if id < 0 || int(id) >= len(domain.names) {
						return item, fmt.Errorf("tag %s has unknown item ID %d", name, id)
					}
					entries = append(entries, resourceTagEntry{id: domain.names[id], required: true})
				}
			}
			if isItem {
				item.order = append(item.order, name)
				item.entries[name] = entries
			}
		}
		if isItem {
			item.end = len(body) - r.Remaining()
		}
	}
	if item.entries == nil || r.Remaining() != 0 {
		return item, fmt.Errorf("missing item group or trailing Update Tags bytes")
	}
	return item, nil
}

func overlayConfigurationItemTags(body []byte, domain *javaBuiltinDomain, packTags map[string]resourceTagDefinition) ([]byte, map[string][]string, error) {
	item, err := readCapturedItemTags(body, domain)
	if err != nil {
		return nil, nil, err
	}
	var added []string
	for name := range packTags {
		if _, exists := item.entries[name]; !exists {
			added = append(added, name)
		}
	}
	sort.Strings(added)
	// Captures provide ordered member lists. Nested definitions from packs
	// are resolved against those lists and any pack replacements.
	applyResourceTagDefinitions(item.entries, packTags)
	resolved := resolveResourceTags(item.entries, domain.byName)

	var updated protocol.Buffer
	updated.Grow(len(body))
	updated.Raw(body[:item.start])
	updated.String(itemTagRegistry)
	updated.VarInt(int32(len(resolved)))
	for _, name := range append(item.order, added...) {
		members, exists := resolved[name]
		if !exists {
			continue
		}
		updated.String(name)
		updated.VarInt(int32(len(members)))
		for _, member := range members {
			updated.VarInt(domain.byName[member])
		}
	}
	updated.Raw(body[item.end:])
	return updated.Bytes(), resolved, nil
}
