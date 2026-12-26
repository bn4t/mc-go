//go:build blackbox

package blackbox

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestWitherBossBarParity(t *testing.T) {
	const actor = "DarkBar"
	tg := requireBlackboxFiles(t, map[string]string{"gamemode": "creative", "command-spam-threshold-seconds": "0", "view-distance": "3", "simulation-distance": "3"}, map[string]string{"ops.json": opsJSONFor(actor)}, func(s *server.Server) {
		s.GameMode = server.GameModeCreative
		s.ViewDistance, s.SimulationDistance = 3, 3
		s.OpsRequired = true
		s.SetOpLevel(actor, 4)
	})
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 300*time.Second)
			defer cancel()
			q := compactSaveOpen(t, ctx, host.addr, 776, actor)
			d := &combatClock{t: t, peer: q, receiptTimeout: 45 * time.Second}
			d.freezeAt(3, 2.5, -60, 8.5, map[[2]int32]bool{{0, 0}: true})
			d.command("difficulty normal", "")
			d.command("scoreboard objectives add bossTime minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
			d.waitForPlayerClock("bossTime")
			d.waitForEntityTicks([2]int32{0, 0})
			const target = "@e[type=wither,tag=bb,limit=1]"
			const observer = "SkyWatcher"
			d.command("gamerule minecraft:respawn_radius 0", "commands.gamerule.set")
			d.command("setworldspawn 8 -60 8", "commands.setworldspawn.success")
			p := compactSaveOpen(t, ctx, host.addr, 776, observer)
			d.waitPlayerFrames("bossTime", 5)
			d.command("tp "+observer+" 56.5 -60 8.5", "commands.teleport.success.location.single")
			d.waitPlayerFrames("bossTime", 5)
			capturePlayCommand(t, p, "help", 0x09)
			var packets []conformance.Packet
			d.extra = []int32{0x09, 0x00}
			d.observe = func(f conformance.Packet) { packets = append(packets, f) }
			var bar trackedWither
			step := func(cmd, key string, ticks int64, owner, other string) {
				t.Helper()
				packets = nil
				if cmd != "" {
					d.command(cmd, key)
				}
				if ticks > 0 {
					d.advance(ticks)
				}
				read := func() []conformance.Packet {
					return capturePlayCommandWithin(t, p, "help", 45*time.Second, 0x09, 0x00, server.IDPlayRespawn, server.IDPlaySpawnEntity, server.IDPlayRemoveEntity, server.IDPlayChunkData, server.IDPlayChunkBatchDone, server.IDPlaySyncPos)
				}
				peer := read()
				if strings.HasPrefix(cmd, "execute in ") {
					// The observer needs the destination column before the server
					// can pair its entities. Continue capturing both perspectives
					// across the teleport and the corresponding chunk batch.
					var respawn, synced, column, complete bool
					observe := func(batch []conformance.Packet) {
						for _, packet := range batch {
							switch packet.ID {
							case server.IDPlayRespawn:
								respawn = true
							case server.IDPlaySyncPos:
								synced = respawn
							case server.IDPlayChunkData:
								r := protocol.NewPacketReader(packet.Data)
								x, errX := r.Int()
								z, errZ := r.Int()
								if errX != nil || errZ != nil {
									t.Fatal("short destination chunk")
								}
								if respawn && x == 0 && z == 0 {
									column = true
								}
							case server.IDPlayChunkBatchDone:
								if column {
									complete = true
								}
							}
						}
					}
					observe(peer)
					deadline := time.Now().Add(45 * time.Second)
					for !synced || !complete {
						if time.Now().After(deadline) {
							t.Fatalf("%s respawn %t sync %t column %t batch %t", cmd, respawn, synced, column, complete)
						}
						next := read()
						observe(next)
						peer = append(peer, next...)
					}
					t.Logf("%s destination column and completed batch, %d frames", cmd, len(peer))
					sendChatWirePacket(t, p, server.IDPlayPlayerLoadedSB, nil)
				}
				if cmd == "tp "+observer+" 9 -60 8" || strings.HasPrefix(cmd, "execute in minecraft:overworld ") {
					if err := p.Move(9, -60, 8, 0, 0, true); err != nil {
						t.Fatal(err)
					}
				}
				d.waitPlayerFrames("bossTime", 4)
				peer = append(peer, read()...)
				for i, set := range [][]conformance.Packet{packets, peer} {
					want := []string{owner, other}[i]
					if got := bar.trace(t, set); got != want {
						t.Fatalf("%q +%d viewer %d got %q, want %q", cmd, ticks, i, got, want)
					}
				}
			}

			const modify = "commands.data.entity.modified"
			const tp = "commands.teleport.success.location.single"
			const summon = "commands.summon.success"
			const moveIn = "tp " + observer + " 9 -60 8"
			const moveOut = "tp " + observer + " 56.5 -60 8.5"
			const edit = "data merge entity " + target + " "
			bar.progress = 1
			step(`summon wither 8 -55 9 {Tags:["bb"],NoAI:1b,Silent:1b,Health:123f}`, summon, 0, "spawn bundle add summon", "")
			step("", "", 1, "", "")
			bar.name = "Shade"
			step(edit+`{CustomName:"Shade"}`, modify, 0, "title edit", "")
			step(moveIn, tp, 0, "", "spawn bundle add")
			step(edit+"{Health:77f}", modify, 2, "edit", "")
			bar.name = ""
			step("data remove entity "+target+" CustomName", modify, 0, "title edit", "title")
			bar.name = "Shade"
			bar.progress = float32(77) / 300
			step(edit+`{CustomName:"Shade",NoAI:0b,NoGravity:1b}`, modify, 1, "title edit health", "title health")
			step("", "", 1, "", "")
			step("damage "+target+" 4 minecraft:generic", "commands.damage.success", 0, "", "")
			bar.progress = float32(73) / 300
			step("", "", 1, "health", "health")
			step(moveOut, tp, 0, "", "drop remove")
			step(moveIn, tp, 0, "", "spawn bundle add")
			step(edit+"{NoAI:1b}", modify, 0, "edit", "")
			step("execute in minecraft:the_nether run tp "+observer+" 9 118 8", tp, 0, "", "respawn drop remove")
			step("execute in minecraft:overworld run tp "+observer+" 9 -60 8", tp, 0, "", "respawn spawn bundle add")
			step("kill "+target, "commands.kill.success.single", 1, "", "")
			step("", "", 22, "drop remove", "drop remove")
			first := bar
			bar = trackedWither{progress: 1, name: "Shadow"}
			step(`summon wither 8 -55 9 {Tags:["bb"],Silent:1b,NoGravity:1b,CustomName:"Shadow",Health:150f}`, summon, 0, "spawn bundle add summon", "spawn bundle add")
			if bar.id == first.id || bar.uuid == first.uuid || bar.barID == first.barID {
				t.Fatal("reused entity or boss identity")
			}
			bar.progress = .5
			step("", "", 1, "health", "health")
			step("", "", 1, "", "")
		})
	}
}

type trackedWither struct {
	id          int32
	uuid, barID [16]byte
	name        string
	progress    float32
}

func (w *trackedWither) title() map[string]any {
	hover := map[string]any{"action": "show_entity", "id": "minecraft:wither", "uuid": coldMotionUUIDNBT(w.uuid)}
	title := map[string]any{"insertion": server.DashUUID(w.uuid), "hover_event": hover}
	if w.name != "" {
		title["text"] = w.name
		hover["name"] = w.name
	} else {
		title["translate"] = "entity.minecraft.wither"
		hover["name"] = map[string]any{"translate": "entity.minecraft.wither"}
	}
	return title
}

// Keep the order of the closing pairing delimiter, the bar, the selected
// command feedback and the eventual removal. Item drops have their own
// pairing bundles, so record only the one carrying this wither.
func (w *trackedWither) trace(t *testing.T, packets []conformance.Packet) string {
	t.Helper()
	var events []string
	closing := false
	for _, p := range packets {
		r := protocol.NewPacketReader(p.Data)
		switch p.ID {
		case server.IDPlayRespawn:
			events = append(events, "respawn")
		case 0:
			if closing {
				events = append(events, "bundle")
				closing = false
			}
		case server.IDPlaySpawnEntity:
			id, e1 := r.VarInt()
			uuid, e2 := r.UUID()
			typ, e3 := r.VarInt()
			if e1 != nil || e2 != nil || e3 != nil {
				t.Fatal("short entity spawn")
			}
			if name, _ := server.EntityTypeName(typ); name != "wither" {
				continue
			}
			if id <= 0 || uuid == ([16]byte{}) || w.id != 0 && (w.id != id || w.uuid != uuid) {
				t.Fatalf("unexpected wither %d/%x, had %d/%x", id, uuid, w.id, w.uuid)
			}
			w.id = id
			w.uuid = uuid
			events = append(events, "spawn")
			closing = true
		case server.IDPlaySystemChatCB:
			switch chatKey(p.Data) {
			case "commands.summon.success":
				events = append(events, "summon")
			case "commands.data.entity.modified":
				events = append(events, "edit")
			}
		case server.IDPlayRemoveEntity:
			n, err := r.VarInt()
			if err != nil || n <= 0 || int(n) > r.Remaining() {
				t.Fatal("bad removal")
			}
			for range n {
				id, err := r.VarInt()
				if err != nil {
					t.Fatal(err)
				}
				if id == w.id {
					events = append(events, "remove")
				}
			}
			if r.Remaining() != 0 {
				t.Fatal("trailing removal data")
			}
		case 0x09:
			id, e1 := r.UUID()
			op, e2 := r.VarInt()
			if e1 != nil || e2 != nil || id == w.uuid || id == ([16]byte{}) || op != 0 && id != w.barID || w.barID != ([16]byte{}) && id != w.barID {
				t.Fatalf("bar id %x op %d, want %x for %x", id, op, w.barID, w.uuid)
			}
			switch op {
			case 0:
				w.barID = assertBossbarAdd(t, []conformance.Packet{p}, w.title(), w.progress, 5, 0, 1)
				events = append(events, "add")
				continue
			case 1:
				events = append(events, "drop")
			case 2:
				progress, err := r.Float()
				if err != nil || progress != w.progress {
					t.Fatalf("progress %g (%v), want %g", progress, err, w.progress)
				}
				events = append(events, "health")
			case 3:
				title, err := r.UnnamedTag()
				if err != nil || !reflect.DeepEqual(title, w.title()) {
					t.Fatalf("title %#v (%v), want %#v", title, err, w.title())
				}
				events = append(events, "title")
			default:
				t.Fatalf("unexpected bar op %d", op)
			}
			if r.Remaining() != 0 {
				t.Fatal("trailing boss event data")
			}
		}
	}
	return strings.Join(events, " ")
}
