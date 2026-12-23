//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Empty boats decay on world ticks. A player's boat also decays on
// frozen frames, including exactly once per frame during a paced step.
func TestBoatHurtPaddleWireParity(t *testing.T) {
	const driver, attacker, late = "HurtDriver", "HurtPlayer", "HurtLate"
	hosts := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": opsJSONFor(driver, attacker, late)}, nil)
	defer hosts.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", hosts.vanilla}, {"mc-go", hosts.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			a := joinBoatViewer(t, ctx, host.addr, driver, .5)
			w := joinBoatViewer(t, ctx, host.addr, attacker, 3.5)
			a.command("setworldspawn -4 -60 -4")
			a.command("gamerule minecraft:respawn_radius 0")
			movingBorderReply(t, a.command("tick freeze"), "commands.tick.status.frozen")
			age := a.age()
			movingBorderReply(t, w.command("gamemode survival"), "commands.gamemode.success.self")
			if hands := queryNoteUseHands(t, ctx, w.client, 74); hands != [2]noteUseStack{} {
				t.Fatal(hands)
			}
			a.command("scoreboard objectives add rowing minecraft.custom:minecraft.play_time")
			a.command("scoreboard objectives setdisplay sidebar rowing")
			boat := summonTeleportBoat(t, ctx, w.client, [3]float64{1.5, -60, .5})
			movingBorderReply(t, a.command("ride @s mount @e[tag=TeleportBoat,limit=1]"), "commands.ride.mount.success")
			waitTeleportPassengers(t, ctx, w.client, boat, []int32{a.client.EntityID}, nil)
			var frame int32
			var got []string
			var updates []int32
			read := func(p conformance.Packet) {
				r := protocol.NewPacketReader(p.Data)
				switch p.ID {
				case server.IDPlayUpdateScore:
					name, x := r.String()
					obj, y := r.String()
					n, z := r.VarInt()
					if x != nil || y != nil || z != nil {
						t.Fatal("invalid score")
					}
					if name == attacker && obj == "rowing" {
						if frame != 0 && n != frame+1 {
							t.Fatalf("frame %d after %d", n, frame)
						}
						frame = n
					}
				case server.IDPlayEntityMetadata:
					id, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					if id == boat {
						updates = append(updates, frame)
						got = append(got, fmt.Sprintf("%x", p.Data[len(p.Data)-r.Remaining():]))
					}
				case server.IDPlayTagQueryCB:
					got = append(got, "query")
				case server.LatestVersion().IDs.PlaySetPassengers:
					if seats, ok := teleportPassengerList(t, p, boat); ok {
						got = append(got, fmt.Sprint(seats))
					}
				}
			}
			frames := func(n int32) {
				target := frame + n
				waitNoteUsePacket(t, ctx, w.client, "attacker frames", func(p conformance.Packet) bool { read(p); return frame >= target })
			}
			check := func(label string, want ...string) {
				t.Helper()
				w.query(boat, func(p conformance.Packet) {
					if p.ID != server.IDPlayTagQueryCB {
						read(p)
					}
				})
				frames(5)
				t.Logf("%s frame=%d frames=%v updates=%v", label, frame, updates, got)
				for i := 1; i < len(updates); i++ {
					if updates[i] != updates[i-1]+1 {
						t.Errorf("%s nonconsecutive metadata frames %v", label, updates)
						break
					}
				}
				updates = nil
				if !slices.Equal(got, want) {
					t.Errorf("%s got %v want %v", label, got, want)
				}
				got = nil
			}
			frames(1)
			frames(10)
			got, updates = nil, nil
			sendChatWirePacket(t, a.client, server.IDPlayPaddleBoatSB, []byte{1, 1})
			a.query(boat, nil)
			check("paddles", "0b08010c0801ff")
			movingBorderReply(t, a.command("ride @s dismount"), "commands.ride.dismount.success")
			check("dismount", "[]")
			sendChatWirePacket(t, w.client, server.IDPlayAttackSB, protocol.AppendVarInt(nil, boat))
			w.query(boat, read)
			check("first hit", "query", "08010a0901ffffffff0f0a0341200000ff")
			// A stationary viewer may have no entity spawns yet. Cross a
			// section boundary and keep the entire admission stream.
			t.Run("pairing", func(t *testing.T) {
				viewer := compactSaveOpen(t, ctx, host.addr, 776, late)
				if err := viewer.Command("tp @s 4.5 -60 1.5 180 0"); err != nil {
					t.Fatal(err)
				}
				checkBoatHurtPair(t, ctx, viewer, boat, "05080108010a0901ffffffff0f0a03412000000b08010c0801ff")
			})
			a.expectAge(age)
			a.step(age, 1)
			check("release", "0801090a03411000000b08000c0800ff")
			a.step(age+1, 9)
			var decay []string
			for n := 8; n >= 0; n-- {
				var b protocol.Buffer
				b.Byte(8)
				b.Byte(1)
				b.VarInt(int32(n))
				b.Byte(10)
				b.Byte(3)
				b.Float(float32(n))
				b.Byte(255)
				decay = append(decay, fmt.Sprintf("%x", b.Bytes()))
			}
			check("decay", decay...)
			a.step(age+10, 2)
			check("settled")
			movingBorderReply(t, a.command("ride @s mount @e[tag=TeleportBoat,limit=1]"), "commands.ride.mount.success")
			check("remount", fmt.Sprint([]int32{a.client.EntityID}))
			sendChatWirePacket(t, w.client, server.IDPlayAttackSB, protocol.AppendVarInt(nil, boat))
			w.query(boat, read)
			frames(12)
			check("mounted hit", append([]string{"query", "08010a0901010a0341200000ff", "0801090a0341100000ff"}, decay...)...)
			a.expectAge(age + 12)
			sendChatWirePacket(t, w.client, server.IDPlayAttackSB, protocol.AppendVarInt(nil, boat))
			w.query(boat, read)
			a.step(age+12, 12)
			check("stepped mounted hit", append([]string{"query", "08010a0901ffffffff0f0a0341200000ff", "0801090a0341100000ff"}, decay...)...)
		})
	}
}

func checkBoatHurtPair(t *testing.T, ctx context.Context, c *conformance.PlayClient, boat int32, want string) {
	t.Helper()
	var spawned, paired, positioned bool
	var entries []string
	read := func(p conformance.Packet) bool {
		r := protocol.NewPacketReader(p.Data)
		switch p.ID {
		case server.IDPlaySyncPos:
			x, y, z, ok := parseSyncPos(p.Data)
			if x == 4.5 && y == -60 && z == 1.5 && ok {
				positioned = true
				if err := c.Move(x, y, z, 180, 0, true); err != nil {
					t.Fatal(err)
				}
			}
		case server.IDPlaySpawnEntity:
			id, a := r.VarInt()
			_, b := r.UUID()
			kind, d := r.VarInt()
			if a != nil || b != nil || d != nil {
				t.Fatal("malformed spawn")
			}
			if id == boat {
				if kind != mustEType(t, "oak_boat") || spawned {
					t.Fatal("unexpected boat spawn")
				}
				spawned = true
			}
		case server.IDPlayEntityMetadata:
			if !spawned || paired {
				break
			}
			id, err := r.VarInt()
			if err != nil {
				t.Fatal(err)
			}
			if id == boat {
				entries = append(entries, fmt.Sprintf("%x", p.Data[len(p.Data)-r.Remaining():]))
			}
		case server.LatestVersion().IDs.PlayBundleDelimiter:
			if spawned {
				paired = true
			}
		}
		return paired && positioned
	}
	for _, p := range c.InitialPackets() {
		if read(p) {
			break
		}
	}
	if !paired || !positioned {
		waitNoteUsePacket(t, ctx, c, "late boat pairing", read)
	}
	if !slices.Equal(entries, []string{want}) {
		t.Errorf("late pair got %v want %s", entries, want)
	}
}
