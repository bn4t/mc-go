package server

import "testing"

func TestAttributeMetadataMatchesRegisteredDefaultsAndSyncPolicy(t *testing.T) {
	if len(attributeInfo) != 40 || len(attributeInfo) != len(attrRegisteredDefaults) {
		t.Fatalf("attribute registry counts: metadata=%d defaults=%d", len(attributeInfo), len(attrRegisteredDefaults))
	}
	for name, info := range attributeInfo {
		value, ok := attrRegisteredDefaults[name]
		if !ok || value != info.defaultValue {
			t.Errorf("%s registered default %v/%v, metadata %v", name, value, ok, info.defaultValue)
		}
		if attrSyncable[name] != info.clientSync {
			t.Errorf("%s sync policy differs from native metadata", name)
		}
	}
	for name := range attrSyncable {
		if _, ok := attributeInfo[name]; !ok {
			t.Errorf("unknown syncable attribute %s", name)
		}
	}
}

func TestEntityAttributeSupplierMembership(t *testing.T) {
	if len(entityAttrBases) != 93 || len(livingAttrMembers) != 26 {
		t.Fatalf("26.2: %d suppliers and %d shared living attributes", len(entityAttrBases), len(livingAttrMembers))
	}
	count := 0
	for kind, bases := range entityAttrBases {
		count += len(bases)
		for _, name := range livingAttrMembers {
			if _, ok := bases[name]; !ok {
				t.Errorf("%s is missing %s", kind, name)
			}
		}
		for name := range bases {
			if _, ok := attributeInfo[name]; !ok {
				t.Errorf("%s carries unknown attribute %s", kind, name)
			}
		}
	}
	if count != 2619 {
		t.Errorf("supplier entries = %d, want 2619", count)
	}
	for _, kind := range []string{"camel", "camel_husk"} {
		bases := entityAttrBases[kind]
		if len(bases) != 28 || bases["follow_range"] != 16 || bases["tempt_range"] != 10 ||
			bases["safe_fall_distance"] != 6 || bases["fall_damage_multiplier"] != .5 {
			t.Errorf("%s supplier = %v", kind, bases)
		}
	}
	stand := entityAttrBases["armor_stand"]
	if len(stand) != 26 || stand["movement_speed"] != .7 || stand["step_height"] != 0 {
		t.Errorf("armor stand supplier = %v", stand)
	}
}
