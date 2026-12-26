//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// One player and one tagged mob cross both world copies. Compare the
// full saved integer as well as its three visible color bytes.
func TestWaypointNativeHandoff(t *testing.T) {
	const actor = "MapPainter"
	const tag = "@e[type=cow,tag=paint,limit=1]"
	const style = "minecraft:default"
	ownerID := server.OfflineUUID(actor)
	cowID := server.OfflineUUID("PaintedCow")
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Minute)
	defer cancel()
	var tx int32
	var cow int32
	see := func(f conformance.Packet) {
		if f.ID != server.IDPlaySpawnEntity {
			return
		}
		r := protocol.NewPacketReader(f.Data)
		id, a := r.VarInt()
		uid, b := r.UUID()
		typ, c := r.VarInt()
		if a != nil || b != nil || c != nil {
			t.Fatal("short spawn")
		}
		if uid == cowID {
			if name, _ := server.EntityTypeName(typ); name != "cow" || id <= 0 {
				t.Fatalf("cow spawn %s #%d", name, id)
			}
			cow = id
		}
	}
	icon := func(s string, color ...int32) any {
		if s == "" {
			return nil
		}
		m := map[string]any{"style": s}
		if len(color) > 0 {
			m["color"] = color[0]
		}
		return m
	}
	check := func(label string, m map[string]any, id [16]byte, want any) {
		t.Helper()
		if !reflect.DeepEqual(m["UUID"], coldMotionUUIDNBT(id)) {
			t.Fatalf("%s UUID %v, want %x", label, m["UUID"], id)
		}
		if got := m["locator_bar_icon"]; !reflect.DeepEqual(got, want) {
			t.Fatalf("%s icon %#v, want %#v", label, got, want)
		}
	}
	live := func(c *combatClock, label string, user, animal any) {
		t.Helper()
		read := func(id int32) map[string]any {
			tx++
			requestEntityDataBB(t, c.peer, tx, id)
			return readEntityDataBB(t, ctx, c.peer, tx, see)
		}
		check(label+" player", read(c.peer.EntityID), ownerID, user)
		if cow == 0 {
			t.Fatalf("%s missing cow spawn", label)
		}
		check(label+" cow", read(cow), cowID, animal)
	}
	prior := icon("test:hand", 0xffaa00)
	priorCow := icon("test:cow", 0xf243a2)
	edited := icon("demo:blue", -0xedcb23)
	editedCow := icon("demo:purple", -0x88ee78)
	exercise := func(c *combatClock) {
		t.Helper()
		for _, tc := range []struct {
			action string
			want   any
		}{
			{"color blue", icon(style, 0x5555ff)},
			{"color hex 000", icon(style, -16777216)},
			{"color hex a4f", icon(style, -5618433)},
			{"style set ridge", icon("minecraft:ridge", -5618433)},
			{"style set demo:kite", icon("demo:kite", -5618433)},
			{"color reset", icon("demo:kite")},
			{"style reset", nil},
			{"color gold", icon(style, 0xffaa00)},
			{"style set test:hand", prior},
		} {
			key := "commands.waypoint.modify." + strings.Fields(tc.action)[0]
			if tc.action == "color reset" {
				key += ".reset"
			}
			for _, target := range []string{"@s", tag} {
				c.command("waypoint modify "+target+" "+tc.action, key)
			}
			live(c, tc.action, tc.want, tc.want)
		}
		for _, tc := range []struct {
			value string
			want  any
		}{
			{`{style:"ridge",color:42}`, icon("minecraft:ridge", 42)},
			{`{style:"test:kite",color:-1}`, icon("test:kite", -1)},
			{`{style:"test:kite",color:16777216}`, icon("test:kite", 16777216)},
			{`{style:"test:kite",color:[0.1f,0.4f,0.8f]}`, icon("test:kite", -15112500)},
			{`{style:"test:kite",color:"blue"}`, icon("test:kite")},
			{`{color:123}`, nil},
			{`{style:"A:B",color:2}`, nil},
			{`{style:"minecraft:default"}`, nil},
			{`{style:"test:kite",color:[0.2f,0.4f,1.4f]}`, icon("test:kite", -13408667)},
			{`{style:"test:kite",color:[-0.1f,0.7f,0.1f]}`, icon("test:kite", -1658343)},
			{`{style:"test:kite",color:[1.0f,0.0f]}`, icon("test:kite")},
			{`{style:"test:kite",color:[0.1f,0.2f,0.3f,0.4f]}`, icon("test:kite", -15125684)},
			{`{style:"test:kite",color:[I;3,7,16]}`, icon("test:kite", -132624)},
			{`{style:"test:kite",color:[B;1b,2b,3b]}`, icon("test:kite", -259)},
			{`{style:"test:kite",color:3.9d}`, icon("test:kite", 3)},
			{`{style:"test:kite",color:-3.4f}`, icon("test:kite", -3)},
			{`{style:":kite",color:5}`, icon("minecraft:kite", 5)},
			{`{style:"test:cow",color:15877026}`, priorCow},
		} {
			c.command("data modify entity "+tag+" locator_bar_icon set value "+tc.value, "commands.data.entity.modified")
			live(c, tc.value, prior, tc.want)
		}
	}
	run := func(i int) playerFilePassBB {
		user, animal := edited, editedCow
		if i == 0 {
			user, animal = prior, priorCow
		}
		return playerFilePassBB{
			play: func(c *combatClock) {
				cow = 0
				c.observe = see
				for _, f := range c.peer.InitialPackets() {
					see(f)
				}
				if i == 0 {
					c.command("gamerule minecraft:respawn_radius 0", "commands.gamerule.set")
					c.command("setworldspawn 8 -60 8", "commands.setworldspawn.success")
					c.command("summon minecraft:cow 7.5 -60 6.5 {UUID:"+giveUUIDArray(cowID)+`,locator_bar_icon:{style:"demo:start",color:255},NoAI:1b,PersistenceRequired:1b,Tags:["paint"]}`, "commands.summon.success")
					c.command("attribute "+tag+" minecraft:waypoint_transmit_range base set 98", "commands.attribute.base_value.set.success")
					live(c, "summon", nil, icon("demo:start", 255))
					c.command("waypoint modify "+tag+" style reset", "commands.waypoint.modify.style")
					live(c, "clear initial style", nil, icon(style, 255))
					exercise(c)
				} else {
					if err := c.peer.Move(8.5, -60, 6.5, 0, 0, true); err != nil {
						t.Fatal(err)
					}
					c.command("data get entity "+tag+" locator_bar_icon", "commands.data.entity.query")
					if i == 1 {
						live(c, "Go cold input", prior, priorCow)
						for _, target := range []string{"@s", tag} {
							c.command("waypoint modify "+target+" style reset", "commands.waypoint.modify.style")
							c.command("waypoint modify "+target+" color reset", "commands.waypoint.modify.color.reset")
						}
						live(c, "Go reset", nil, nil)
						exercise(c)
						c.command("waypoint modify @s style set demo:blue", "commands.waypoint.modify.style")
						c.command("waypoint modify @s color hex 1234dd", "commands.waypoint.modify.color")
						c.command("waypoint modify "+tag+" style set demo:purple", "commands.waypoint.modify.style")
						c.command("waypoint modify "+tag+" color hex 718", "commands.waypoint.modify.color")
					}
				}
				live(c, fmt.Sprintf("pass %d", i), user, animal)
			},
			watch: func(c *combatClock, addr string) {
				c.advance(2)
				visitor := compactSaveOpen(t, ctx, addr, 776, fmt.Sprintf("WatchMap%d", i))
				defer visitor.Close()
				packets := append(visitor.InitialPackets(), capturePlayCommand(t, visitor, "help", 0x8a)...)
				var got []string
				for _, f := range packets {
					if f.ID == 0x8a {
						got = append(got, fmt.Sprintf("%x", f.Data))
					}
				}
				marker := func(id [16]byte, x int32, m any) string {
					fields := m.(map[string]any)
					color := fields["color"].(int32)
					var b protocol.Buffer
					b.VarInt(0)
					b.Bool(true)
					b.UUID(id)
					b.String(fields["style"].(string))
					b.Bool(true)
					b.Byte(byte(color >> 16))
					b.Byte(byte(color >> 8))
					b.Byte(byte(color))
					b.VarInt(1)
					b.VarInt(x)
					b.VarInt(-60)
					b.VarInt(6)
					return fmt.Sprintf("%x", b.Bytes())
				}
				want := []string{marker(ownerID, 8, user), marker(cowID, 7, animal)}
				// The two independent transmitters can be visited in either order.
				slices.Sort(got)
				slices.Sort(want)
				if !slices.Equal(got, want) {
					t.Fatalf("pass %d markers %v, want %v", i, got, want)
				}
			},
			saved: func(root string) {
				check("saved player", readPlayerSaveNBT(t, root, actor), ownerID, user)
				chunks, err := world.LoadEntityRegionChunks(world.DimensionDir(root, "minecraft:overworld"))
				if err != nil {
					t.Fatal(err)
				}
				count := 0
				for pos, rows := range chunks {
					for _, m := range rows {
						if !reflect.DeepEqual(m["UUID"], coldMotionUUIDNBT(cowID)) {
							continue
						}
						if m["id"] != "minecraft:cow" || pos != ([2]int32{}) {
							t.Fatalf("saved %s at %v", m["id"], pos)
						}
						check("saved cow", m, cowID, animal)
						count++
					}
				}
				if count != 1 {
					t.Fatalf("pass %d saved cows %d", i, count)
				}
			},
		}
	}
	exchangePlayerFileBB(t, actor, [3]playerFilePassBB{run(0), run(1), run(2)})
}
