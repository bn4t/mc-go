//go:build blackbox

package blackbox

import (
	"fmt"
	"reflect"
	"sort"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type menuDropProbe struct {
	spawned map[int32]bool
	stacks  map[int32]string
}

func newMenuDropProbe() *menuDropProbe { return &menuDropProbe{map[int32]bool{}, map[int32]string{}} }
func (p *menuDropProbe) fold(ps []usePkt) {
	itemType, _ := server.EntityTypeID("item")
	for _, pkt := range ps {
		r := protocol.NewPacketReader(pkt.data)
		switch pkt.id {
		case server.IDPlaySpawnEntity:
			id, _ := r.VarInt()
			_, _ = r.UUID()
			typ, _ := r.VarInt()
			if typ == itemType {
				p.spawned[id] = true
			}
		case server.IDPlayEntityMetadata:
			id, _ := r.VarInt()
			if p.spawned[id] {
				index, _ := r.Byte()
				typ, _ := r.Byte()
				if index == 8 && typ == 7 {
					it, e := readSlotBB(r)
					if e == nil {
						p.stacks[id] = stackKey(it)
					}
				}
			}
		}
	}
}
func (p *menuDropProbe) snapshot() string {
	var out []string
	for id := range p.spawned {
		out = append(out, p.stacks[id])
	}
	sort.Strings(out)
	return fmt.Sprint(out)
}

func TestMenuRemovalLifecycleParity(t *testing.T) {
	names := []string{"MenuDV", "MenuDM", "ObserverDV", "ObserverDM", "MenuKV", "MenuKM", "ObserverKV", "ObserverKM", "MenuIV", "MenuIM", "ObserverIV", "ObserverIM", "MenuPV", "MenuPM", "ObserverPV", "ObserverPM"}
	// Keep the inventory-grid probe in the initial spawn chunks. This
	// isolates player-removal drops from chunk unload/reload tracking.
	for _, i := range []int{12, 13} {
		for c := 'a'; c <= 'p'; c++ {
			candidate := names[i] + string(c)
			hash := 0
			for _, b := range []byte(candidate) {
				hash = (31*hash + int(b)) & 15
			}
			if hash == 0 {
				names[i] = candidate
				break
			}
		}
	}
	tg := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(names...)}, nil)
	defer tg.cleanup()
	for n, action := range []string{"death-respawn", "disconnect", "death-keep", "death-inventory"} {
		t.Run(action, func(t *testing.T) {
			run := func(addr, name, watchName string) []string {
				// Keep the remote station loaded through the observer's
				// initial chunk batches, even when all players are frozen.
				d := newClickDriverAt(t, addr, name, "minecraft:grindstone", 15, [][2]string{{"hotbar.0", "minecraft:iron_ingot[enchantments={sharpness:1}] 8"}, {"hotbar.1", "minecraft:gold_ingot[enchantments={sharpness:1}] 3"}, {"hotbar.2", "minecraft:stone 5"}, {"hotbar.3", "minecraft:diamond 2"}}, nil, true)
				if action == "death-inventory" {
					d.close()
					d.click("player-resync", 9, 0, 6, true, true)
					d.click("lift-grid", 36, 0, 0, true, false)
					d.click("player-grid", 1, 0, 0, true, false)
					d.click("player-cursor", 38, 0, 0, true, false)
				} else {
					d.click("input0", 0, 0, 2, false, false)
					d.click("input1", 1, 1, 2, false, false)
					d.click("cursor", 32, 0, 0, false, false)
				}
				off := 0
				for _, c := range []byte(name) {
					off = (off*31 + int(c)) & 15
				}
				watchY := -60
				if action == "death-inventory" {
					watchY = -57
				}

				station := int32(6 + 32*off)
				target := [3]float64{float64(station) + .5, float64(watchY), 2.5}
				observer := connectMenuObserver(t, addr, watchName, server.IDPlayChunkData)
				var delivered, pending, landed bool
				// Keep tracking receipts that arrive while commands are in flight.
				// The actor can pair at login or after the observer teleports.
				paired := int32(-1)
				fold := func(packets []usePkt) {
					for _, pkt := range packets {
						r := protocol.NewPacketReader(pkt.data)
						switch pkt.id {
						case server.IDPlaySyncPos:
							_, pos, known, ok := resolveSinkTeleport(pkt.data, [3]float64{}, [3]bool{})
							if !ok {
								t.Fatalf("invalid observer teleport %x", pkt.data)
							}
							landed = known == [3]bool{true, true, true} && pos == target
						case server.IDPlayChunkData:
							cx, a := r.Int()
							cz, b := r.Int()
							if a != nil || b != nil {
								t.Fatal("truncated observer column")
							}
							if cx == station>>4 && cz == 0 {
								pending = true
							}
						case server.IDPlayChunkBatchDone:
							if pending {
								delivered, pending = true, false
							}
						case server.IDPlayForgetChunk:
							pos, e := r.Long()
							if e != nil || r.Remaining() != 0 {
								t.Fatalf("invalid column removal %x", pkt.data)
							}
							if int32(pos) == station>>4 && int32(pos>>32) == 0 {
								delivered, pending = false, false
							}
						case server.IDPlaySpawnEntity:
							id, e := r.VarInt()
							uuid, f := r.UUID()
							if e != nil || f != nil {
								t.Fatalf("bad pair %x", pkt.data)
							}
							if uuid == server.OfflineUUID(name) {
								paired = id
							}
						case server.IDPlayRemoveEntity:
							for _, id := range menuRemovedIDs(t, pkt) {
								if id == paired {
									paired = -1
								}
							}
						}
					}
				}
				seq := 0
				command := func(cmd string) {
					t.Helper()
					seq++
					marker := fmt.Sprintf("MENU-CMD-%s-%d-END", watchName, seq)
					if cmd != "" {
						sendCommand(t, observer.pw, cmd)
					}
					sendCommand(t, observer.pw, "say "+marker)
					fold(collectToolUseMarkerBB(t, observer.sink, marker))
				}
				command("")
				if err := observer.pw.WritePacket(server.IDPlayPlayerLoadedSB, nil); err != nil {
					t.Fatal(err)
				}
				if action == "death-inventory" {
					command("gamemode spectator @s")
				}
				command("tick freeze")
				command(fmt.Sprintf("gamerule keep_inventory %v", action == "death-keep"))
				command("gamemode survival " + name)
				landed = false
				command(fmt.Sprintf("tp @s %d %d 2 0 0", station, watchY))
				// A teleport confirmation alone does not report movement.
				// Let the reader acknowledge the destination batch before
				// the same-position move that starts stationary tracking.
				until := time.Now().Add(20 * time.Second)
				for (!landed || !delivered) && time.Now().Before(until) {
					time.Sleep(10 * time.Millisecond)
					fold(observer.sink.take())
				}
				if !landed || !delivered {
					t.Fatalf("%s at %v teleport=%t column=%t", watchName, target, landed, delivered)
				}
				command("")
				var move protocol.Buffer
				for _, v := range target {
					move.Double(v)
				}
				move.Bool(watchY == -60)
				if err := observer.pw.WritePacket(server.IDPlayMovePosSB, move.Bytes()); err != nil {
					t.Fatal(err)
				}
				command("")
				deadline := time.Now().Add(20 * time.Second)
				for paired < 0 && time.Now().Before(deadline) {
					time.Sleep(10 * time.Millisecond)
					fold(observer.sink.take())
				}
				if paired < 0 {
					t.Fatalf("%s never paired %s", watchName, name)
				}
				t.Logf("%s paired %s as %d", watchName, name, paired)
				drops := newMenuDropProbe()
				var out []string
				if action != "disconnect" {
					sendCommand(t, observer.pw, "kill "+name)
					waitMenuRetirement(t, d, observer, drops, paired)
					t.Logf("%s death entities=%v", name, drops.stacks)
					out = append(out, fmt.Sprintf("death drops=%s closed=%v cursor=%s", drops.snapshot(), d.sawClose, d.snap.carried))
					var req protocol.Buffer
					req.VarInt(0)
					_ = d.pw.WritePacket(server.IDPlayClientStatusSB, req.Bytes())
					settleUse(t, d.sink, func(ps []usePkt) { d.foldPkts(ps) }, "actor-respawn")
					settleUse(t, observer.sink, drops.fold, "menu-respawn")
					t.Logf("%s respawn entities=%v", name, drops.stacks)
					out = append(out, "respawn drops="+drops.snapshot())
					d.win = -1
					d.click("respawn-inventory", 9, 0, 6, true, true)
					out = append(out, fmt.Sprintf("inventory=%v cursor=%s", d.snap.p0, d.snap.carried))
				} else {
					sendCommand(t, observer.pw, "kick "+name)
					settleUse(t, observer.sink, drops.fold, "menu-disconnect")
					out = append(out, "disconnect drops="+drops.snapshot())
				}
				command("gamerule keep_inventory false")
				command("tick unfreeze")
				return out
			}
			v, g := run(tg.vanilla, names[n*4], names[n*4+2]), run(tg.mcgo, names[n*4+1], names[n*4+3])
			t.Logf("vanilla=%v mcgo=%v", v, g)
			if !reflect.DeepEqual(v, g) {
				t.Error("menu removal lifecycle differs")
			}
		})
	}
}

// The lifecycle test needs the initial pairing packets too.
func connectMenuObserver(t *testing.T, addr, name string, captureLarge ...int32) *clickDriver {
	t.Helper()
	conn, pr, pw := joinPlayBlackbox(t, addr, name)
	t.Cleanup(func() { conn.Close() })
	_ = conn.SetDeadline(time.Time{})
	d := &clickDriver{t: t, name: name, pw: pw, sink: newUseClient(pr, pw, true, captureLarge...), snap: clickSnap{carried: "-", menu: map[int32]string{}, p0: map[int32]string{}}}
	sendClientInformation(t, pw)
	return d
}
func newMenuLifecycleObserver(t *testing.T, addr, name string) *clickDriver {
	t.Helper()
	d := connectMenuObserver(t, addr, name)
	pw := d.pw
	if !digSentinel(t, pw, d.sink, "MENU-OBSERVER-READY", 30*time.Second) {
		t.Fatal("observer ready")
	}
	_ = pw.WritePacket(server.IDPlayPlayerLoadedSB, nil)
	return d
}

func menuRemovedIDs(t *testing.T, p usePkt) []int32 {
	t.Helper()
	r := protocol.NewPacketReader(p.data)
	count, e := r.VarInt()
	if e != nil || count < 0 || int(count) > r.Remaining() {
		t.Fatalf("invalid removals %x", p.data)
	}
	ids := make([]int32, count)
	for i := range ids {
		id, err := r.VarInt()
		if err != nil {
			t.Fatalf("invalid body in %x", p.data)
		}
		ids[i] = id
	}
	if r.Remaining() != 0 {
		t.Fatalf("trailing removals %x", p.data)
	}
	return ids
}

// Wait through the end of the death animation, even with world time
// frozen. A quiet container may still be open when the player is killed.
func waitMenuRetirement(t *testing.T, player, witness *clickDriver, drops *menuDropProbe, paired int32) {
	t.Helper()
	id := int32(-1)
	deadline := time.Now().Add(20 * time.Second)
	for id < 0 && time.Now().Before(deadline) {
		ps := player.sink.take()
		player.foldPkts(ps)
		for _, p := range ps {
			if p.id == server.IDPlayCombatDeath {
				var err error
				id, err = protocol.NewPacketReader(p.data).VarInt()
				if err != nil || id < 0 {
					t.Fatalf("invalid death packet %x", p.data)
				}
			}
		}
		if id < 0 {
			time.Sleep(10 * time.Millisecond)
		}
	}
	if id != paired {
		t.Fatalf("Combat Death id %d, paired %d", id, paired)
	}
	event, removed := false, false
	for !removed && time.Now().Before(deadline) {
		events := witness.sink.take()
		drops.fold(events)
		for _, p := range events {
			r := protocol.NewPacketReader(p.data)
			switch p.id {
			case server.IDPlayEntityEvent:
				body, e1 := r.Int()
				code, e2 := r.Byte()
				if e1 != nil || e2 != nil || r.Remaining() != 0 {
					t.Fatalf("invalid entity event %x", p.data)
				}
				if body == id && code == 60 {
					event = true
				}
			case server.IDPlayRemoveEntity:
				for _, body := range menuRemovedIDs(t, p) {
					if body == id {
						if !event {
							t.Fatalf("player %d removed before event 60", id)
						}
						removed = true
					}
				}
			}
		}
		if !removed {
			time.Sleep(10 * time.Millisecond)
		}
	}
	if !removed {
		t.Fatalf("missing retirement of player %d (event 60=%v, drops=%s)", id, event, drops.snapshot())
	}
	// Collect both connections through a command following removal. The
	// marker must not consume the item spawns or their first metadata.
	marker := "MENU-RETIRED-" + player.name
	sendCommand(t, witness.pw, "say "+marker)
	drops.fold(collectToolUseMarkerBB(t, witness.sink, marker))
	player.foldPkts(collectToolUseMarkerBB(t, player.sink, marker))
}
