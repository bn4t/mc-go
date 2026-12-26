//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/conformance"
)

// Looking up an attribute can create an instance. Inspect the save
// directly before any attribute commands, after an unrelated reload,
// and on both sides of removing and reassigning the owner.
func TestWolfSavedAttributesParity(t *testing.T) {
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		const id = "[I;2,1,1,4]"
		const owned = ",Owner:" + id
		const wild = `[{id:"minecraft:max_health",base:8.0d}]`
		const custom = `[{id:"minecraft:max_health",base:13.0d}]`
		const scale = `[{id:"minecraft:scale",base:0.4d}]`
		const edited = "commands.data.entity.modified"
		for i, tc := range []struct{ fields, owner, attributes, health string }{
			{"", "", wild, "8.0f"},
			{owned, id, "[]", "8.0f"},
			{",Owner:[I;0,0,0,0]", "[I;0,0,0,0]", "[]", "8.0f"},
			{",Owner:RelGuest", relPlayerUUID("RelGuest"), "[]", "8.0f"},
			{",Owner:Unknown", relPlayerUUID("unknown"), "[]", "8.0f"},
			{",Owner:[I;1,2,3]", "", wild, "8.0f"},
			{",Owner:8b", "", wild, "8.0f"},
			{owned + ",attributes:[]", id, "[]", "8.0f"},
			{owned + ",attributes:" + custom, id, custom, "13.0f"},
			{owned + ",Health:36f", id, "[]", "8.0f"},
			{",Health:20f", "", wild, "8.0f"},
			{owned + ",attributes:" + scale, id, scale, "8.0f"},
		} {
			tag := fmt.Sprintf("Wolf%d", i)
			sel := "@e[tag=" + tag + ",limit=1]"
			get := "data get entity " + sel + " "
			relReplies(t, d, fmt.Sprintf("summon wolf 7 -59 8 {Tags:[%s],NoAI:1b%s}", tag, tc.fields), "commands.summon.success")
			relData(t, d, get+"attributes", tc.attributes)
			relData(t, d, get+"Health", tc.health)
			removal := edited
			if tc.owner == "" {
				relReplies(t, d, get+"Owner", "arguments.nbtpath.nothing_found")
				removal = "commands.data.merge.failed"
			} else {
				relData(t, d, get+"Owner", tc.owner)
			}
			relReplies(t, d, "data merge entity "+sel+" {Silent:1b}", edited)
			relData(t, d, get+"attributes", tc.attributes)
			relReplies(t, d, "data remove entity "+sel+" Owner", removal)
			checkWild := func() {
				t.Helper()
				if tc.attributes == scale {
					// Independent attribute instances have no fixed iteration order.
					relData(t, d, get+`attributes[{id:"minecraft:max_health"}].base`, "8.0d")
					relData(t, d, get+`attributes[{id:"minecraft:scale"}].base`, "0.4d")
				} else {
					relData(t, d, get+"attributes", wild)
				}
			}
			checkWild()
			relReplies(t, d, "data modify entity "+sel+" Owner set value [I;1,5,3,4]", edited)
			checkWild()
		}
	})
}

func TestOwnedWolfPassengerParity(t *testing.T) {
	compareRiderRecords(t, []riderFieldCase{
		{"wolf", ",Owner:[I;2,1,1,4],Sitting:1b,CollarColor:4b", []string{"Owner: [I; 2, 1, 1, 4]", "Sitting: 1b", "CollarColor: 4b", "attributes: []"}},
		{"wolf", ",Owner:[I;2,1,1,4],Health:36f", []string{"Health: 8.0f", "attributes: []"}},
		{"wolf", "", []string{`attributes: [{id: "minecraft:max_health", base: 8.0d}]`}},
	})
}

// A decoded owner keeps the supplied base. A malformed owner causes
// the same wild reset as an absent tag, after the health value is read.
func TestWolfMalformedOwnerHealthParity(t *testing.T) {
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		const custom = `[{id:"minecraft:max_health",base:20.0d}]`
		const wild = `[{id:"minecraft:max_health",base:8.0d}]`
		for i, tc := range []struct{ field, id string }{
			{"", ""},
			{",Owner:[I;1,2,3,4]", "[I;1,2,3,4]"},
			{",Owner:[I;1,2,3]", ""},
			{",Owner:8b", ""},
			{",Owner:Unknown", relPlayerUUID("unknown")},
			{",Owner:''", ""},
			{",Owner:'123456789012345678'", ""},
			{",Owner:[1,2,3,4]", "[I;1,2,3,4]"},
		} {
			tag := fmt.Sprintf("XWolf%d", i)
			sel := "@e[tag=" + tag + ",limit=1]"
			get := "data get entity " + sel + " "
			relReplies(t, d, "summon wolf 7 -59 8 {Tags:["+tag+"],NoAI:1b,attributes:"+custom+",Health:40f"+tc.field+"}", "commands.summon.success")
			after := "8.0f"
			if tc.id == "" {
				relData(t, d, get+"attributes", wild)
				relReplies(t, d, get+"Owner", "arguments.nbtpath.nothing_found")
			} else {
				relData(t, d, get+"attributes", custom)
				relData(t, d, get+"Owner", tc.id)
				after = "20.0f"
			}
			relData(t, d, get+"Health", "20.0f")
			relReplies(t, d, "data modify entity "+sel+" Owner set value [I;1,2]", "commands.data.entity.modified")
			relData(t, d, get+"attributes", wild)
			relData(t, d, get+"Health", after)
			relReplies(t, d, get+"Owner", "arguments.nbtpath.nothing_found")
		}
	})
}
