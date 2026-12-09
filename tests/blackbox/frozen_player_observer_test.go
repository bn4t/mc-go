//go:build blackbox

package blackbox

import (
	"context"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestFrozenPlayerObserverPairingParity(t *testing.T) {
	const actorName = "FreezeActor"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(actorName)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			actor := compactSaveOpen(t, ctx, target.addr, 776, actorName)
			defer actor.Close()
			d := movingBorderDriver{t: t, ctx: ctx, client: actor}
			d.command("difficulty peaceful")
			for _, cmd := range []string{
				"gamerule minecraft:spawn_mobs false",
				"gamerule minecraft:freeze_damage false",
				"gamerule minecraft:respawn_radius 0",
			} {
				movingBorderReply(t, d.command(cmd), "commands.gamerule.set")
			}
			d.command("setworldspawn 2 -60 0")
			movingBorderReply(t, d.command("forceload add 0 0"), "commands.forceload.added.single")
			if err := actor.Command("tp @s 0.5 -60 0.5"); err != nil {
				t.Fatal(err)
			}
			waitFractionalPlayerPosition(t, actor, [3]float64{0.5, -60, 0.5})

			checkPairing := func(name string, actorX float64, want []int32) {
				t.Helper()
				watcher := compactSaveOpen(t, ctx, target.addr, 776, name)
				defer watcher.Close()
				for _, c := range []struct {
					peer *conformance.PlayClient
					x    float64
				}{{watcher, 2.625}, {actor, actorX}} {
					if err := c.peer.Move(c.x, -60, 0.5, 0, 0, true); err != nil {
						t.Fatal(err)
					}
					if err := c.peer.SendPacket(server.IDPlayClientTickEndSB, nil); err != nil {
						t.Fatal(err)
					}
				}
				got := readFrozenPlayerPairing(t, ctx, watcher, actor.EntityID)
				if !slices.Equal(got, want) {
					t.Fatalf("%s pairing frozen values %v, want %v", name, got, want)
				}
			}
			checkPairing("WarmWatch", 0.625, nil)
			movingBorderReply(t, d.command("fill 0 -60 0 0 -57 0 minecraft:powder_snow"), "commands.fill.success")
			freezeCtx, stop := context.WithTimeout(ctx, 25*time.Second)
			defer stop()
			_, err := actor.WaitPacket(freezeCtx, func(packet conformance.Packet) bool {
				count, present := frozenPlayerMetadata(t, actor.EntityID, packet)
				return present && count == 140
			})
			if err != nil {
				t.Fatalf("actor never reached 140 frozen ticks: %v", err)
			}
			checkPairing("FreezeWatch", 0.75, []int32{140})
		})
	}
}

func readFrozenPlayerPairing(t *testing.T, ctx context.Context, watcher *conformance.PlayClient, actorID int32) []int32 {
	t.Helper()
	var inBundle, actorSpawn, actorMetadata bool
	var counts []int32
	observe := func(p conformance.Packet) bool {
		switch p.ID {
		case 0: // bundle_delimiter
			inBundle = !inBundle
			return actorSpawn && !inBundle
		case server.IDPlaySpawnEntity:
			id, err := protocol.NewPacketReader(p.Data).VarInt()
			if err != nil {
				t.Fatal(err)
			}
			if id == actorID {
				if !inBundle {
					t.Fatal("actor spawned outside its pairing bundle")
				}
				actorSpawn = true
			}
		case server.IDPlayEntityMetadata:
			if !actorSpawn {
				return false
			}
			id, err := protocol.NewPacketReader(p.Data).VarInt()
			if err != nil {
				t.Fatal(err)
			}
			if id == actorID {
				actorMetadata = true
				if count, present := frozenPlayerMetadata(t, actorID, p); present {
					counts = append(counts, count)
				}
			}
		}
		return false
	}
	complete := false
	for _, packet := range watcher.InitialPackets() {
		if observe(packet) {
			complete = true
			break
		}
	}
	if !complete {
		readCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		if _, err := watcher.WaitPacket(readCtx, observe); err != nil {
			t.Fatalf("observer did not see the actor's pairing bundle: %v", err)
		}
	}
	if !actorMetadata {
		t.Fatal("actor pairing bundle contained no metadata")
	}
	return counts
}
