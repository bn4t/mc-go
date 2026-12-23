//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// Capture the entire join stream, including the initial batch. The viewer
// sends no movement until both the target column and player frames arrive.
func TestJoinTrackingWireParity(t *testing.T) {
	const actor = "JoinAnchor"
	names := []string{"WatchStatus", "WatchRotation", "WatchPosition", "WatchTeleport", "WatchCross", "WatchRunning"}
	hosts := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": opsJSONFor(append(names, actor)...)}, nil)
	defer hosts.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", hosts.vanilla}, {"mc-go", hosts.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			a := joinBoatViewer(t, ctx, host.addr, actor, .5)
			a.command("setworldspawn 4 -60 1")
			a.command("gamerule minecraft:respawn_radius 0")
			a.command("scoreboard objectives add watching minecraft.custom:minecraft.play_time")
			a.command("scoreboard objectives setdisplay sidebar watching")
			movingBorderReply(t, a.command("tick freeze"), "commands.tick.status.frozen")
			boat := summonTeleportBoat(t, ctx, a.client, [3]float64{1.5, -60, .5})
			a.step(a.age(), 2)
			age := a.age()
			for _, name := range names {
				if name == "WatchRotation" {
					equipTrackingAnchor(t, ctx, a)
				}
				if name == "WatchRunning" {
					movingBorderReply(t, a.command("tick unfreeze"), "commands.tick.status.running")
				}
				t.Run(name, func(t *testing.T) {
					c := compactSaveOpen(t, ctx, host.addr, 776, name)
					checkViewerTracking(t, ctx, a, c, boat, c.EntityID, c.InitialPackets(), name)
					if name != "WatchRunning" {
						a.expectAge(age)
					} else if a.age() <= age {
						t.Fatalf("world still at %d", age)
					}
				})
			}
		})
	}
}

func checkViewerTracking(t *testing.T, ctx context.Context, a *entityReachProbe, c *conformance.PlayClient, boat, viewerID int32, initial []conformance.Packet, action string) {
	t.Helper()
	name := c.Username()
	w := &entityReachProbe{movingBorderDriver: &movingBorderDriver{t: t, ctx: ctx, client: c}}
	var frame int32
	var column, resident, positioned bool
	var seen []string
	var bundle, playerBundle bool
	var fresh int32
	pair := []string{"boat", "player"}
	if action != "WatchStatus" {
		var b protocol.Buffer
		b.Byte(128)
		b.VarInt(3)
		b.VarInt(world.ItemIDs["stone"])
		b.VarInt(0)
		b.VarInt(0)
		b.Byte(1)
		b.VarInt(2)
		b.VarInt(world.ItemIDs["apple"])
		b.VarInt(0)
		b.VarInt(0)
		pair = []string{"boat", fmt.Sprintf("equip %x", b.Bytes()), "player"}
	}
	read := func(p conformance.Packet) {
		r := protocol.NewPacketReader(p.Data)
		switch p.ID {
		case server.IDPlayChunkData:
			x, ex := r.Int()
			z, ez := r.Int()
			if ex != nil || ez != nil {
				t.Fatal("bad chunk")
			}
			column = column || x == 0 && z == 0
		case server.IDPlayChunkBatchDone:
			if column {
				resident = true
				column = false
			}
		case server.IDPlayForgetChunk:
			k, err := r.Long()
			if err != nil || k == 0 {
				t.Fatal("lost target column")
			}
		case server.IDPlaySyncPos:
			x, y, z, ok := parseSyncPos(p.Data)
			t.Log("sync", x, y, z, ok)
			positioned = ok && x == 4.5 && y == -60 && z == 1.5
		case server.IDPlayUpdateScore:
			who, ex := r.String()
			obj, ey := r.String()
			n, ez := r.VarInt()
			if ex != nil || ey != nil || ez != nil {
				t.Fatal("bad score")
			}
			if who == name && obj == "watching" {
				if frame > 0 && n != frame+1 {
					t.Fatalf("frame %d after %d", n, frame)
				}
				frame = n
			}
		case server.LatestVersion().IDs.PlayBundleDelimiter:
			bundle = !bundle
			playerBundle = false
		case server.IDPlaySetEquipment:
			id, err := r.VarInt()
			if err != nil {
				t.Fatal(err)
			}
			if id == a.client.EntityID {
				if !playerBundle {
					t.Errorf("loose equipment %x", p.Data)
				}
				seen = append(seen, fmt.Sprintf("equip %x", p.Data[len(p.Data)-r.Remaining():]))
			}
		case server.IDPlaySpawnEntity:
			id, e := r.VarInt()
			if e != nil {
				t.Fatal(e)
			}
			if !bundle {
				t.Errorf("loose spawn %d", id)
			}
			if id == fresh {
				seen = append(seen, "fresh")
			}
			if id == boat {
				seen = append(seen, "boat")
			}
			if id == a.client.EntityID {
				playerBundle = true
				seen = append(seen, "player")
			}
		}
	}
	for _, p := range initial {
		read(p)
	}
	check := func(label string, want ...string) {
		t.Helper()
		w.query(viewerID, read)
		end := frame + 6
		waitNoteUsePacket(t, ctx, c, label, func(p conformance.Packet) bool { read(p); return frame >= end && resident })
		slices.Sort(seen)
		t.Logf("%s at %d saw %v", label, frame, seen)
		if !slices.Equal(seen, want) {
			t.Errorf("%s got %v want %v", label, seen, want)
		}
		seen = nil
	}
	check("admitted")
	if !positioned {
		t.Fatal("missing spawn position")
	}
	sendChatWirePacket(t, c, server.IDPlayClientTickEndSB, nil)
	check("end")
	next := 4.75
	switch action {
	case "WatchStatus":
		fresh = summonTeleportBoat(t, ctx, a.client, [3]float64{8.5, -60, .5})
		check("new spawn", "fresh")
		sendChatWirePacket(t, c, server.IDPlayMoveStatusSB, []byte{1})
	case "WatchRotation", "WatchRunning":
		var b protocol.Buffer
		b.Float(35)
		b.Float(15)
		b.Byte(1)
		sendChatWirePacket(t, c, server.IDPlayMoveRotSB, b.Bytes())
	case "Return":
		sendChatWirePacket(t, c, server.IDPlayMoveStatusSB, []byte{1})
	case "WatchPosition":
		if err := c.Move(4.625, -60, 1.5, 0, 0, true); err != nil {
			t.Fatal(err)
		}
	case "WatchTeleport", "WatchCross":
		x := 4.625
		if action == "WatchCross" {
			x = -1.5
			next = -1.25
		}
		if err := c.Command(fmt.Sprintf("tp @s %g -60 1.5 0 0", x)); err != nil {
			t.Fatal(err)
		}
		waitNoteUsePacket(t, ctx, c, "teleport", func(p conformance.Packet) bool {
			read(p)
			if p.ID != server.IDPlaySyncPos {
				return false
			}
			px, py, pz, ok := parseSyncPos(p.Data)
			return ok && px == x && py == -60 && pz == 1.5
		})
	}
	if action == "WatchTeleport" {
		check("teleport only")
		if err := c.Move(4.625, -60, 1.5, 0, 0, true); err != nil {
			t.Fatal(err)
		}
	}
	check("first action", pair...)
	if err := c.Move(next, -60, 1.5, 0, 0, true); err != nil {
		t.Fatal(err)
	}
	check("repeat")
}

func equipTrackingAnchor(t *testing.T, ctx context.Context, a *entityReachProbe) {
	t.Helper()
	a.command("item replace entity @s weapon.mainhand with minecraft:stone 3")
	a.command("item replace entity @s weapon.offhand with minecraft:apple 2")
	if got := queryNoteUseHands(t, ctx, a.client, 81); got != [2]noteUseStack{{"minecraft:stone", 3}, {"minecraft:apple", 2}} {
		t.Fatal(got)
	}
}

// Retain the saved position and existing entities across a real disconnect
// and a second Play login on an established connection.
func TestReturningViewerTrackingWireParity(t *testing.T) {
	t.Setenv("JAVA_TOOL_OPTIONS", os.Getenv("JAVA_TOOL_OPTIONS")+" -DMC_DEBUG_ENABLED=true -DMC_DEBUG_DEV_COMMANDS=true")
	const actor, viewer = "ReturnAnchor", "ReturnViewer"
	var goServer *server.Server
	hosts := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": opsJSONFor(actor, viewer)}, func(s *server.Server) { goServer = s })
	defer hosts.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", hosts.vanilla}, {"mc-go", hosts.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			a := joinBoatViewer(t, ctx, host.addr, actor, .5)
			a.command("setworldspawn 10 -60 6")
			a.command("gamerule minecraft:respawn_radius 0")
			a.command("scoreboard objectives add watching minecraft.custom:minecraft.play_time")
			a.command("scoreboard objectives setdisplay sidebar watching")
			movingBorderReply(t, a.command("tick freeze"), "commands.tick.status.frozen")
			age := a.age()
			equipTrackingAnchor(t, ctx, a)
			boat := summonTeleportBoat(t, ctx, a.client, [3]float64{1.5, -60, .5})
			pos := [3]float64{4.5, -60, 1.5}
			before := compactSaveOpen(t, ctx, host.addr, 776, viewer)
			placeNoteUsePlayer(t, ctx, before, pos)
			if err := before.Close(); err != nil {
				t.Fatal(err)
			}
			var removal protocol.Buffer
			removal.VarInt(1)
			removal.UUID(server.OfflineUUID(viewer))
			waitNoteUsePacket(t, ctx, a.client, "viewer left", func(p conformance.Packet) bool {
				return p.ID == server.IDPlayPlayerInfoRemove && bytes.Equal(p.Data, removal.Bytes())
			})
			c := compactSaveOpen(t, ctx, host.addr, 776, viewer)
			if c.EntityID == before.EntityID {
				t.Fatal("unchanged entity after reconnect")
			}
			t.Log("saved position")
			checkViewerTracking(t, ctx, a, c, boat, c.EntityID, c.InitialPackets(), "Return")
			a.expectAge(age)

			placeNoteUsePlayer(t, ctx, c, pos)
			native := host.name == "vanilla"
			if native {
				if err := a.client.Command("debugconfig config " + viewer); err != nil {
					t.Fatal(err)
				}
			} else if !goServer.ReconfigurePlayer(viewer) {
				t.Fatal("start configuration")
			}
			start := waitReconfigurationPacket(t, ctx, c, server.IDPlayStartConfiguration)
			if len(start.Data) != 0 {
				t.Fatal("invalid start configuration")
			}
			id := resumeReconfiguredPlay(t, ctx, a.client, c, native)
			var initial []conformance.Packet
			waitNoteUsePacket(t, ctx, c, "return chunk batch", func(p conformance.Packet) bool {
				initial = append(initial, p)
				return p.ID == server.IDPlayChunkBatchDone
			})
			sendChatWirePacket(t, c, server.IDPlayPlayerLoadedSB, nil)
			t.Log("reconfigured")
			checkViewerTracking(t, ctx, a, c, boat, id, initial, "Return")
			a.expectAge(age)
		})
	}
}
