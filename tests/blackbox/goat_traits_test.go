//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"slices"
	"testing"
	"time"
)

// Both tracking packets must contain the same non-default flags.
// A kid growing into an adult changes the baby flag alone.
func TestGoatHornMetadataParity(t *testing.T) {
	runMobAirProbe(t, "GoatTags", func(p *mobAirProbe) {
		t := p.t
		p.command("gamerule minecraft:spawn_mobs false")
		for i := range 8 {
			scream, left, right := int8(i&1), int8(i>>1&1), int8(i>>2&1)
			tag := fmt.Sprintf("kid%d", i)
			fields := fmt.Sprintf("NoGravity:1b,NoAI:1b,Age:-2,IsScreamingGoat:%db,HasLeftHorn:%db,HasRightHorn:%db", scream, left, right)
			p.spawn(tag, "goat", 12.5, -60, fields)
			id := p.ids[tag]
			var packets []string
			watch := func(q conformance.Packet) {
				if q.ID != server.IDPlayEntityMetadata {
					return
				}
				r := protocol.NewPacketReader(q.Data)
				n, err := r.VarInt()
				if err != nil {
					t.Fatal(err)
				}
				if n == id {
					b, _ := r.Read(r.Remaining())
					packets = append(packets, fmt.Sprintf("%x", b))
				}
			}
			waitNoteUsePacket(t, p.ctx, p.client, "first two goat metadata packets", func(q conformance.Packet) bool { watch(q); return len(packets) >= 2 })
			pair := "0408010508010903412000000f0001100801"
			if scream != 0 {
				pair += "120801"
			}
			if left == 0 {
				pair += "130800"
			}
			if right == 0 {
				pair += "140800"
			}
			pair += "ff"
			check := func(age int32) {
				t.Helper()
				d := p.query(id, watch)
				if d["Age"] != age || d["IsScreamingGoat"] != scream || d["HasLeftHorn"] != left || d["HasRightHorn"] != right {
					t.Fatalf("kid %d age %d got %v, scream=%v horns=%v/%v", i, age, d["Age"], d["IsScreamingGoat"], d["HasLeftHorn"], d["HasRightHorn"])
				}
			}
			check(-2)
			for _, age := range []int32{-1, 0, 0} {
				p.stepWatching(1, watch)
				check(age)
			}
			if want := []string{pair, pair, "100800ff"}; !slices.Equal(packets, want) {
				t.Fatalf("kid %d metadata %v, want %v", i, packets, want)
			}
			p.command("tp @e[tag=" + tag + ",limit=1] 30.5 -60 20.5")
		}
	})
}

func TestGoatMilkSoundParity(t *testing.T) {
	const actor = "GoatP"
	const watcher = "GoatQ"
	targets := requireBlackboxFiles(t, map[string]string{"command-spam-threshold-seconds": "0", "view-distance": "3"}, map[string]string{"ops.json": opsJSONFor(actor, watcher)}, func(s *server.Server) { s.ViewDistance = 3 })
	defer targets.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			p := joinBoatViewer(t, ctx, host.addr, actor, 8.5)
			q := joinBoatViewer(t, ctx, host.addr, watcher, 5.5)
			movingBorderReply(t, p.command("tick freeze"), "commands.tick.status.frozen")
			p.command("gamemode survival")
			p.command("gamerule minecraft:spawn_mobs false")
			p.command("clear @s")
			id := p.spawnAt("goat", 10.5, -60, `["GoatMilk"]`)
			target := "@e[tag=GoatMilk,limit=1]"
			for i, command := range []string{"", "data merge entity " + target + " {IsScreamingGoat:1b}", "data remove entity " + target + " IsScreamingGoat", "data merge entity " + target + " {IsScreamingGoat:-1b}"} {
				if command != "" {
					p.command(command)
				}
				p.command("item replace entity @s weapon.mainhand with bucket")
				d := p.query(id, nil)
				if d["IsScreamingGoat"] != int8(i&1) {
					t.Fatalf("milk %d flag=%#v", i, d["IsScreamingGoat"])
				}
				checkHand := func(data map[string]any, item string) {
					t.Helper()
					list, ok := data["Inventory"].(nbt.List)
					if !ok || len(list.Items) != 1 {
						t.Fatalf("milk %d inventory %v", i, data["Inventory"])
					}
					slot, ok := list.Items[0].(map[string]any)
					if !ok || slot["id"] != "minecraft:"+item || slot["Slot"] != int8(0) || slot["count"] != int32(1) {
						t.Fatalf("milk %d got %v, want one %s", i, slot, item)
					}
				}
				checkHand(p.query(p.client.EntityID, nil), "bucket")
				q.query(id, nil)
				var heard [2][]string
				watch := func(index int) func(conformance.Packet) {
					return func(pkt conformance.Packet) {
						if pkt.ID != server.LatestVersion().IDs.PlaySound && pkt.ID != server.LatestVersion().IDs.PlaySoundEntity {
							return
						}
						if len(pkt.Data) < 8 {
							t.Fatalf("short sound %x", pkt.Data)
						}
						// The final eight bytes are a fresh random seed.
						heard[index] = append(heard[index], fmt.Sprintf("%02x=%x", pkt.ID, pkt.Data[:len(pkt.Data)-8]))
					}
				}
				var use protocol.Buffer
				use.VarInt(id)
				use.VarInt(0)
				use.Raw([]byte{0xf9, 0xff, 0x5f, 0xff, 0x2b, 0x81})
				use.Bool(false)
				sendChatWirePacket(t, p.client, server.IDPlayInteractSB, use.Bytes())
				noteUseFence(t, p.ctx, p.client, fmt.Sprintf("milk%d", i), watch(0))
				checkHand(p.query(p.client.EntityID, watch(0)), "milk_bucket")
				q.query(id, watch(1))
				// Sound holder, player source, actor coordinates, volume, pitch.
				want := [2]string{"75=e505", "75=ee05"}[i&1] + "0700000044fffffe20000000043f8000003f800000"
				if len(heard[0]) != 0 || !slices.Equal(heard[1], []string{want}) {
					t.Fatalf("milk %d got %v, want only observer %s", i, heard, want)
				}
			}
		})
	}
}

func TestGoatDamageSoundParity(t *testing.T) {
	runMobAirProbe(t, "HurtV", func(p *mobAirProbe) {
		t, c := p.t, p.client
		p.command("difficulty normal")
		p.command("gamerule minecraft:spawn_mobs false")
		p.command("gamerule minecraft:mob_drops false")
		for i := 0; i < 4; i++ {
			tag := fmt.Sprintf("goat%d", i)
			target := "@e[tag=" + tag + ",limit=1]"
			cmd := fmt.Sprintf("summon goat 10.5 -60 .5 {NoAI:1b,IsScreamingGoat:%db,Age:%d,NoGravity:1b,Tags:[%q]}", i%2, -100*(i/2), tag)
			if err := c.Command(cmd); err != nil {
				t.Fatal(err)
			}
			id := waitEntityAtBB(t, c, "goat", 10.5, -60, .5)
			d := p.query(id, nil)
			if d["IsScreamingGoat"] != int8(i%2) || d["Age"] != int32(-100*(i/2)) {
				t.Fatalf("goat %d age=%v scream=%v", i, d["Age"], d["IsScreamingGoat"])
			}
			var heard []int32
			watch := func(pkt conformance.Packet) {
				if pkt.ID != server.LatestVersion().IDs.PlaySound && pkt.ID != server.LatestVersion().IDs.PlaySoundEntity {
					return
				}
				r := protocol.NewPacketReader(pkt.Data)
				holder, err := r.VarInt()
				if err != nil {
					t.Fatal(err)
				}
				// Ignore unrelated ambient voices and the experience orb.
				switch holder - 1 {
				case 736, 738, 745, 747:
				default:
					return
				}
				source, a := r.VarInt()
				x, b := r.Int()
				y, c := r.Int()
				z, d := r.Int()
				vol, e := r.Float()
				pitch, f := r.Float()
				_, g := r.Long()
				base := float32(1)
				if i >= 2 {
					base = 1.5
				}
				if a != nil || b != nil || c != nil || d != nil || e != nil || f != nil || g != nil || r.Remaining() != 0 || pkt.ID != server.LatestVersion().IDs.PlaySound || source != 6 || x != 84 || y != -480 || z != 4 || vol != 1 || !(pitch >= base-0.2 && pitch <= base+0.2) {
					t.Fatalf("goat %d impact sound %x pitch %g", i, pkt.Data, pitch)
				}
				heard = append(heard, holder-1)
			}
			for j, action := range []string{"damage " + target + " 1", "damage " + target + " 30"} {
				if err := c.Command(action); err != nil {
					t.Fatal(err)
				}
				noteUseFence(t, p.ctx, c, fmt.Sprintf("goat%dX%d", i, j), watch)
				p.stepWatching(12, watch)
				want := [2][2]int32{{738, 736}, {747, 745}}[i%2][j]
				if !slices.Equal(heard, []int32{want}) {
					t.Fatalf("goat %d %s heard %v, want %d", i, action, heard, want)
				}
				heard = nil
			}
			p.stepWatching(21, func(conformance.Packet) {})
		}
	})
}
