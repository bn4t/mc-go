//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type motionInputTrial struct {
	raw    string
	value  [3]float64
	packet string
}

// Invalid vectors reset all three axes. The speed check on a
// successfully loaded vector is independent for each component.
func TestEntityMotionLoadParity(t *testing.T) {
	measureLoadedMotion(t, []motionInputTrial{
		{`[10d,-10d,9.999999999999998d]`, [3]float64{10, -10, 9.999999999999998}, "f6fffffc000302"},
		{`[10.000000000000002d,0.5d,-10.5d]`, [3]float64{0, 0.5, 0}, "f9ff7fff7ffd"},
		{`[0.25d,30d,3.141592653589793d]`, [3]float64{0.25, 0, 3.141592653589793}, "fc1fe484fffe01"},
		{`[1d,2d]`, [3]float64{0, 0, 0}, "00"},
		{`[1d,2d,3d,4d]`, [3]float64{1, 2, 3}, "a3aafffdaaa6"},
		{`[1,2,3]`, [3]float64{1, 2, 3}, "a3aafffdaaa6"},
		{`[1.00001f,10f,-10f]`, [3]float64{1.0000100135803223, 10, -10}, "2e330001fffa02"},
		{`[I;1,-2,3]`, [3]float64{1, -2, 3}, "a3aafffc5556"},
		{`[B;1b,2b,3b]`, [3]float64{1, 2, 3}, "a3aafffdaaa6"},
		{`[1d,"x",2d]`, [3]float64{0, 0, 0}, "00"},
	}, "[-11d,10d,1.0625d]", [3]float64{0, 10, 1.0625})
}

// Verify the entire packed value, including any extended scale.
// The edit also checks that a short list clears live velocity.
func TestEntityMotionPairingParity(t *testing.T) {
	measureLoadedMotion(t, []motionInputTrial{
		{`[0.000115d,0.000119d,0.000112d]`, [3]float64{0.000115, 0.000119, 0.000112}, "090080030006"},
		{`[0.123456789d,-0.67654321d,1.11111d]`, [3]float64{0.123456789, -0.67654321, 1.11111}, "921fc71aa966"},
		{`[2.00003d,3.125918d,1d]`, [3]float64{2.00003, 3.125918, 1}, "fcff9fffc80a01"},
		{`[0.999999d,0.25d,0.125d]`, [3]float64{0.999999, 0.25, 0.125}, "f1ff8fff3fff"},
		{`[1.0d,0.25d,0.125d]`, [3]float64{1, 0.25, 0.125}, "f1ff8fff3fff"},
		{`[1.000001d,0.25d,0.125d]`, [3]float64{1.000001, 0.25, 0.125}, "faff87ff1ffe"},
	}, "[6d,2d]", [3]float64{})
}

func measureLoadedMotion(t *testing.T, trials []motionInputTrial, merge string, after [3]float64) {
	withWindCoverServers(t, func(t *testing.T, d *respawnBlockDriver) {
		d.require("tp @s 8.5 132 8.5", "commands.teleport.success.location.single")
		c := &combatClock{t: t, peer: d.client, age: d.frozenAge}
		c.advance(5)
		const sel = "@e[tag=FlightV,limit=1]"
		read := func() [3]float64 {
			t.Helper()
			fields := c.command("data get entity "+sel+" Motion", "commands.data.entity.query")
			if len(fields) != 2 {
				t.Fatalf("missing Motion %v", fields)
			}
			return parseMotionBB(t, playerRotationTextBB(fields[1]))
		}
		kinds := []string{
			"wind_charge", "breeze_wind_charge", "arrow", "trident", "spectral_arrow", "snowball", "egg", "ender_pearl",
			"fireball", "small_fireball", "wither_skull", "dragon_fireball", "experience_bottle", "splash_potion", "firework_rocket",
			"llama_spit", "shulker_bullet", "tnt", "armor_stand", "pig", "item", "oak_boat", "minecart",
		}
		for _, kind := range kinds {
			for i, l := range trials {
				if i >= 3 && kind != "wind_charge" && kind != "arrow" && kind != "pig" {
					break
				}
				var id int32
				var packet string
				c.observe = func(q conformance.Packet) {
					if q.ID != server.IDPlaySpawnEntity {
						return
					}
					got, ok := dfDecodeSpawn(q.Data)
					if !ok {
						t.Fatal("bad spawn")
					}
					if got.typ != mustEType(t, kind) {
						return
					}
					if id != 0 || got.eid <= 0 || got.x != 8.5 || got.y != 140.5 || got.z != 8.5 {
						t.Fatalf("%s %s pairing %+v", kind, l.raw, got)
					}
					id = got.eid
					r := protocol.NewPacketReader(q.Data)
					r.VarInt()
					r.UUID()
					r.VarInt()
					r.Read(24)
					start := len(q.Data) - r.Remaining()
					if _, _, _, err := r.ReadLpVec3(); err != nil {
						t.Fatal(err)
					}
					packet = fmt.Sprintf("%x", q.Data[start:len(q.Data)-r.Remaining()])
				}
				extra := ""
				if kind == "item" {
					extra = `,Item:{id:"minecraft:paper",count:1}`
				}
				c.command(fmt.Sprintf("summon %s 8.5 140.5 8.5 {Tags:[FlightV],Motion:%s%s}", kind, l.raw, extra), "commands.summon.success")
				if got := read(); got != l.value || packet != l.packet {
					t.Fatalf("%s %s motion %v spawn %s want %v %s", kind, l.raw, got, packet, l.value, l.packet)
				}
				c.command("data merge entity "+sel+" {Motion:"+merge+"}", "commands.data.entity.modified")
				if got := read(); got != after {
					t.Fatalf("%s %s after %s got %v want %v", kind, l.raw, merge, got, after)
				}
				c.observe = nil
				c.command("kill "+sel, "commands.kill.success.single")
			}
		}
	})
}
