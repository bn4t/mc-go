package blackbox

// Pair each metadata and attribute frame with the runtime entity ID.
// Initial spawn and dirty metadata replay both precede the first speed
// update. A command edit packs only the affected field.

import (
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestEquineMetaParity(t *testing.T) {
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "3", "command-spam-threshold-seconds": "0", "gamemode": "creative"}, map[string]string{
		"ops.json": opsJSONFor("P"),
	}, func(s *server.Server) {
		s.ViewDistance = 3
		s.GameMode = server.GameModeCreative
	})
	defer targets.cleanup()
	tag := "eq1"
	sel := func(ty string) string {
		return fmt.Sprintf("@e[type=minecraft:%s,tag=%s,limit=1]", ty, tag)
	}
	cmds := []string{
		// Tamed horse with a packed TypeAndMarking — attach carries
		// index 18 TAME bit and index 19 variant. A nonzero saved
		// death timer prevents spontaneous healing in the later health check.
		"summon minecraft:horse 9.5 -59 10.5 {NoAI:1b,DeathTime:1s,Tags:[\"" + tag + "\"],Tame:1b,Variant:259}",
		// Llama family: strength and variant ints at 20 and 21.
		"summon minecraft:llama 11.5 -59 10.5 {NoAI:1b,Tags:[\"" + tag + "\"],Strength:3,Variant:2}",
		// Camel tamed via NBT — the flags byte alone (Tame opens its
		// inventory screen on sneak-interact too).
		"summon minecraft:camel 13.5 -59 10.5 {NoAI:1b,Tags:[\"" + tag + "\"],Tame:1b}",
		// Age-locked baby donkey — baby at 16 + age_locked at 17.
		"summon minecraft:donkey 15.5 -59 10.5 {NoAI:1b,Tags:[\"" + tag + "\"],Age:-24000,AgeLocked:1b}",
		// A data merge that only moves llama strength emits just the
		// index 20 entry.
		"data merge entity " + sel("llama") + " {Strength:5}",
		// Health merge on the tamed horse: dirty pack carries health
		// alone, not the flags replay.
		"data merge entity " + sel("horse") + " {Health:5f}",
	}

	run := func(addr string) [][]string {
		kinds := []string{"horse", "llama", "camel", "donkey", "llama", "horse"}
		ids := map[string]int32{}
		var evs []string
		idx := -1
		lane := joinObservedThrowLane(t, addr, "P", func(pkt protocol.Packet) {
			if idx < 0 {
				return
			}
			kind := kinds[idx]
			switch pkt.ID {
			case server.IDPlaySpawnEntity:
				r := protocol.NewPacketReader(pkt.Data)
				id, _ := r.VarInt()
				_, _ = r.Read(16)
				typ, _ := r.VarInt()
				if typ == mustEType(t, kind) {
					if idx >= 4 || ids[kind] != 0 {
						t.Fatalf("duplicate %s pairing", kind)
					}
					ids[kind] = id
				}
			case server.IDPlayEntityMetadata, server.IDPlayUpdateAttributes:
				r := protocol.NewPacketReader(pkt.Data)
				id, err := r.VarInt()
				if err != nil {
					t.Fatal(err)
				}
				if id != ids[kind] {
					return
				}
				body, err := r.Read(r.Remaining())
				if err != nil {
					t.Fatal(err)
				}
				evs = append(evs, fmt.Sprintf("pkt %#x %x", pkt.ID, body))
			case server.IDPlaySystemChatCB:
				if tree, ok := componentTree(fmt.Sprintf("%#x:%s", pkt.ID, pkt.Data), true); ok {
					evs = append(evs, "chat "+maskUUID(tree))
				}
			}
		})
		sendCommand(t, lane.pw, "tp @s 8.5 -60 8.5 0 0")
		lane.after(8)
		if lane.pos != [3]float64{8.5, -60, 8.5} || !lane.loaded[[2]int32{0, 0}] {
			t.Fatalf("equine column not ready at %v", lane.pos)
		}
		var out [][]string
		for i, cmd := range cmds {
			idx = i
			evs = nil
			sendCommand(t, lane.pw, cmd)
			lane.after(6)
			if ids[kinds[i]] == 0 || len(evs) < 2 {
				t.Fatalf("%s missing actor or updates %v", cmd, evs)
			}
			expected := [][2]string{
				{"pkt 0x63 0903425400000f000112000213018302ff", "pkt 0x83 011a3fccccccc000000000"},
				{"pkt 0x63 0903425400000f0001140103150102ff", "pkt 0x83 011a3fc666666000000000"},
				{"pkt 0x63 0903420000000f0001120002ff", "pkt 0x83 011a3fb70a3d8000000000"},
				{"pkt 0x63 0903425400000f0001100801110801ff", "pkt 0x83 011a3fc666666000000000"},
				{"pkt 0x63 140105ff", "pkt 0x83 011a3fc666666000000000"},
				{"pkt 0x63 090340a00000ff", "pkt 0x83 011a3fccccccc000000000"},
			}[i]
			receipt := 0
			key := "commands.data.entity.modified"
			if i < 4 {
				receipt = 1
				key = "commands.summon.success"
			}
			if len(evs) != receipt+3 || !strings.Contains(evs[receipt], key) || evs[receipt+1] != expected[0] || evs[receipt+2] != expected[1] || i < 4 && evs[0] != expected[0] {
				t.Fatalf("step %d %s events %v", i, kinds[i], evs)
			}
			out = append(out, evs)
		}
		return out
	}

	want := run(targets.vanilla)
	got := run(targets.mcgo)
	for i, cmd := range cmds {
		if fmt.Sprintf("%v", want[i]) != fmt.Sprintf("%v", got[i]) {
			t.Errorf("cmd %q:\n  vanilla %v\n  mc-go   %v", cmd, want[i], got[i])
		}
	}
}

// camelEID polls for the camel-family add_entity on conn B,
// answering keepalives/chunk acks/teleport confirms on both sockets.
func camelEID(t *testing.T, v *vehPair, window time.Duration, mob string) int32 {
	t.Helper()
	found := int32(0)
	poll := func(c net.Conn, pr *protocol.Reader, pw *protocol.Writer, observe bool) {
		defer c.SetReadDeadline(time.Time{})
		_ = c.SetReadDeadline(time.Now().Add(30 * time.Millisecond))
		for {
			p, err := pr.ReadPacket()
			if err != nil {
				return
			}
			switch int32(p.ID) {
			case server.IDPlayKeepAliveCB:
				_ = pw.WritePacket(server.IDPlayKeepAliveSB, p.Data)
			case server.IDPlayChunkBatchDone:
				_ = ackChunkBatch(pw)
			case server.IDPlaySyncPos:
				if id, err := protocol.NewPacketReader(p.Data).VarInt(); err == nil {
					var b protocol.Buffer
					b.VarInt(id)
					_ = pw.WritePacket(server.IDPlayTeleportConfirmSB, b.Bytes())
				}
			default:
				if !observe {
					continue
				}
				if int32(p.ID) == 1 {
					r := protocol.NewPacketReader(p.Data)
					eid, _ := r.VarInt()
					r.UUID()
					ty, _ := r.VarInt()
					if n, _ := server.EntityTypeName(ty); n == mob {
						found = eid
					}
				}
			}
		}
	}
	end := time.Now().Add(window)
	for time.Now().Before(end) && found == 0 {
		poll(v.ca, v.pra, v.pwa, false)
		poll(v.cb, v.prb, v.pwb, true)
	}
	if found == 0 {
		t.Fatalf("no %s spawn seen within %s", mob, window)
	}
	return found
}

// sendPlayerCommand writes the player_command packet (0x2A):
// VarInt entity id (unused server-side — the ridden vehicle is the
// actor), VarInt action, VarInt data.
func sendPlayerCommand(pw *protocol.Writer, action, data int32) {
	var b protocol.Buffer
	b.VarInt(0)
	b.VarInt(action)
	b.VarInt(data)
	_ = pw.WritePacket(server.IDPlayPlayerCommandSB, b.Bytes())
}

// TestCamelDashParity pins the server-side slice of Camel's dash:
// START_RIDING_JUMP (player_command action 3, data>0) on a saddled
// camel runs handleStartJump — a CAMEL_DASH positional sound (wire
// id 262), an entity_action game event, and DATA_DASH (idx19) true.
// The data write rearms dashCooldown=55 (onSyncedDataUpdated), which
// decays to 0 firing CAMEL_DASH_READY (wire 263); the flag clears
// only once the cooldown is below 50 AND the camel's server-side
// onGround is true — a ridden camel's onGround mirrors the driver's
// move_vehicle packets, so a mounted camel that never receives one
// keeps DASH on (measured: a NoAI camel never runs move(), so its
// onGround is false the whole ride).
func TestCamelDashParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil, map[string]string{
		"ops.json": opsJSONFor("BOATA"),
	}, nil)
	defer targets.cleanup()

	dashLane := func(tag, addr, mob string, dashSnd, readySnd int32) {
		v := joinVehPair(t, addr)
		drainChunkWindow(t, tag, v.ca, v.pra, v.pwa, 400*time.Millisecond)
		drainChunkWindow(t, tag, v.cb, v.prb, v.pwb, 400*time.Millisecond)
		// The sound listener is conn B — park it within the
		// 16-block hear radius of the camel before the lane arms.
		sendCommand(t, v.pwa, "tp BOATB 5.5 -60 8.5")
		sendCommand(t, v.pwa, "tp @s 6.5 -60 8.5 0 0")
		var mv protocol.Buffer
		mv.Double(6.5)
		mv.Double(-60)
		mv.Double(8.5)
		mv.Byte(0x01)
		_ = v.pwa.WritePacket(server.IDPlayMovePosSB, mv.Bytes())
		time.Sleep(300 * time.Millisecond)
		sendCommand(t, v.pwa, `summon minecraft:`+mob+` 8.5 -60 8.5 {NoAI:1b,equipment:{saddle:{id:"minecraft:saddle",count:1}}}`)

		eid := camelEID(t, v, 3*time.Second, mob)
		sendInteractEntity(v.pwa, eid)
		if o := vehWatch(t, v, true, eid, 6*time.Second); o.passengers != 1 {
			t.Fatalf("%s: interact mounted %d passengers, want 1", tag, o.passengers)
		}

		// START_RIDING_JUMP data>0: the camel arms the dash —
		// CAMEL_DASH sound plus idx19 true. The flag stays on for
		// the whole ride: the mounted NoAI camel's onGround is
		// frozen false server-side, and the cooldown's <50 gate
		// never gets a ground to pair with.
		sendPlayerCommand(v.pwa, 3, 90)
		o := vehWatch(t, v, true, eid, 6*time.Second)
		sawOn, sawOff := false, false
		for _, d := range o.dashHist {
			parts := strings.Split(d, ":")
			if len(parts) == 2 && parts[0] == fmt.Sprintf("%d", eid) {
				if parts[1] == "1" {
					sawOn = true
				}
				if parts[1] == "0" {
					sawOff = true
				}
			}
		}
		if !sawOn {
			t.Fatalf("%s: dash flag history %v, want eid:1", tag, o.dashHist)
		}
		if sawOff {
			t.Fatalf("%s: dash flag cleared mid-ride %v, want persistent (vanilla keeps it on)", tag, o.dashHist)
		}
		// CAMEL_DASH fires at the arm; the rearmed 55-tick
		// cooldown decays inside the window and fires
		// CAMEL_DASH_READY at 0.
		sawDash, sawReady := false, false
		for _, id := range o.soundIds {
			if id == dashSnd {
				sawDash = true
			}
			if id == readySnd {
				sawReady = true
			}
		}
		if !sawDash || !sawReady {
			t.Fatalf("%s: sounds %v, want %d (dash) + %d (dash_ready)", tag, o.soundIds, dashSnd, readySnd)
		}

		// The driver's move_vehicle reports onGround=true:
		// setOnGroundWithMovement grounds the server-side camel,
		// and the next tick clears DASH — idx19 false.
		sendMoveVehicle(v.pwa, 8.5, -60, 8.5)
		o = vehWatch(t, v, true, eid, 2*time.Second)
		sawOff = false
		for _, d := range o.dashHist {
			parts := strings.Split(d, ":")
			if len(parts) == 2 && parts[0] == fmt.Sprintf("%d", eid) && parts[1] == "0" {
				sawOff = true
			}
		}
		if !sawOff {
			t.Fatalf("%s: move_vehicle ground did not clear DASH, hist %v", tag, o.dashHist)
		}

		// data=0: the handler's else-arm reaches the empty
		// handleStopJump — no flag, no sound.
		sendPlayerCommand(v.pwa, 3, 0)
		if o := vehWatch(t, v, true, eid, 1200*time.Millisecond); len(o.dashHist) != 0 {
			t.Fatalf("%s: data=0 emitted dash flags %v, want none", tag, o.dashHist)
		}
	}

	for _, tc := range []struct{ tag, addr string }{
		{"vanilla", targets.vanilla},
		{"mc-go", targets.mcgo},
	} {
		t.Run(tc.tag+"_camel", func(t *testing.T) {
			dashLane(tc.tag, tc.addr, "camel", 262, 263)
		})
		t.Run(tc.tag+"_camel_husk", func(t *testing.T) {
			// wire ids are registry+1 (Holder encoding): 251=
			// entity.camel_husk.dash, 252=dash_ready.
			dashLane(tc.tag, tc.addr, "camel_husk", 251, 252)
		})
	}
}
