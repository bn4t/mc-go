package server

import (
	"fmt"
	"sort"

	"mc-go/internal/protocol"
)

const itemTagRegistry = "minecraft:item"
const beaconPaymentTag = "minecraft:beacon_payment_items"

func (s *Server) loadConfigurationItemTags() error {
	packTags := s.loadFolderResourceTags("item")
	if len(packTags) == 0 {
		return nil
	}
	bodies := make(map[int32][]byte)
	var beaconPayments map[int32]bool
	var itemTags map[string][]string
	for _, version := range SupportedVersions() {
		profile, ok := s.javaProfileFor(version.Protocol)
		if !ok {
			return fmt.Errorf("missing Java profile %d", version.Protocol)
		}
		domain := builtinDomain(version.Protocol, itemTagRegistry)
		body, resolved, err := overlayConfigurationItemTags(profile.config.tags, domain, packTags)
		if err != nil {
			return fmt.Errorf("protocol %d configuration item tags: %w", version.Protocol, err)
		}
		bodies[version.Protocol] = body
		if version.Protocol == ProtocolVersion {
			// The canonical 776 item handles are the ones used by ItemStack.
			itemTags = resolved
			members := resolved[beaconPaymentTag]
			beaconPayments = make(map[int32]bool, len(members))
			for _, name := range members {
				beaconPayments[domain.byName[name]] = true
			}
		}
	}
	s.configTagBodies = bodies
	s.configItemTags = itemTags
	s.beaconSpec.beaconPayments = beaconPayments
	return nil
}

type capturedRegistryTags struct {
	start, end int
	order      []string
	entries    map[string][]resourceTagEntry
}

// Read the ordered item lists and their byte range. Other registry groups can
// be retained byte-for-byte when the item group changes.
func readCapturedItemTags(body []byte, domain *javaBuiltinDomain) (capturedRegistryTags, error) {
	if domain == nil {
		return capturedRegistryTags{}, fmt.Errorf("missing item wire IDs")
	}
	return readCapturedRegistryTags(body, itemTagRegistry, domain.names)
}

func readCapturedRegistryTags(body []byte, registryKey string, names []string) (capturedRegistryTags, error) {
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
		return capturedRegistryTags{}, err
	}
	var group capturedRegistryTags
	for range groups {
		start := len(body) - r.Remaining()
		registry, err := r.String()
		if err != nil {
			return group, err
		}
		tags, err := count("tag", 2)
		if err != nil {
			return group, err
		}
		matched := registry == registryKey
		if matched {
			if group.entries != nil {
				return group, fmt.Errorf("duplicate tag group %s", registryKey)
			}
			group.start = start
			group.entries = make(map[string][]resourceTagEntry, tags)
		}
		for range tags {
			name, err := r.String()
			if err != nil {
				return group, err
			}
			members, err := count("member", 1)
			if err != nil {
				return group, err
			}
			var entries []resourceTagEntry
			if matched {
				if _, duplicate := group.entries[name]; duplicate {
					return group, fmt.Errorf("duplicate tag %q", name)
				}
				entries = make([]resourceTagEntry, 0, members)
			}
			for range members {
				id, err := r.VarInt()
				if err != nil {
					return group, err
				}
				if matched {
					if id < 0 || int(id) >= len(names) {
						return group, fmt.Errorf("tag %s has unknown %s ID %d", name, registryKey, id)
					}
					entries = append(entries, resourceTagEntry{id: names[id], required: true})
				}
			}
			if matched {
				group.order = append(group.order, name)
				group.entries[name] = entries
			}
		}
		if matched {
			group.end = len(body) - r.Remaining()
		}
	}
	if group.entries == nil || r.Remaining() != 0 {
		return group, fmt.Errorf("missing %s group or trailing Update Tags bytes", registryKey)
	}
	return group, nil
}

func overlayConfigurationItemTags(body []byte, domain *javaBuiltinDomain, packTags map[string]resourceTagDefinition) ([]byte, map[string][]string, error) {
	if domain == nil {
		return nil, nil, fmt.Errorf("missing item wire IDs")
	}
	return overlayConfigurationRegistryTags(body, itemTagRegistry, domain.names, domain.byName, packTags)
}

func overlayConfigurationRegistryTags(body []byte, registryKey string, names []string, ids map[string]int32, packTags map[string]resourceTagDefinition) ([]byte, map[string][]string, error) {
	group, err := readCapturedRegistryTags(body, registryKey, names)
	if err != nil {
		return nil, nil, err
	}
	updated, resolved := overlayCapturedRegistryTags(body, registryKey, group, ids, packTags)
	return updated, resolved, nil
}

func overlayCapturedRegistryTags(body []byte, registryKey string, group capturedRegistryTags, ids map[string]int32, packTags map[string]resourceTagDefinition) ([]byte, map[string][]string) {
	var added []string
	for name := range packTags {
		if _, exists := group.entries[name]; !exists {
			added = append(added, name)
		}
	}
	sort.Strings(added)
	applyResourceTagDefinitions(group.entries, packTags)
	resolved := resolveResourceTags(group.entries, ids)

	var updated protocol.Buffer
	updated.Grow(len(body))
	updated.Raw(body[:group.start])
	updated.String(registryKey)
	updated.VarInt(int32(len(resolved)))
	for _, name := range append(group.order, added...) {
		members, exists := resolved[name]
		if !exists {
			continue
		}
		updated.String(name)
		updated.VarInt(int32(len(members)))
		for _, member := range members {
			updated.VarInt(ids[member])
		}
	}
	updated.Raw(body[group.end:])
	return updated.Bytes(), resolved
}
