package blackbox

// TestAdvRejoinParity kills a zombie, disconnects, rejoins, and diffs
// the update_advancements sync each server sends on the second join.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// advCollect drains keepalive/syncpos/update_advancements/system_chat
// for d into f.
func advCollect(t *testing.T, c net.Conn, pr *protocol.Reader, pw *protocol.Writer, d time.Duration, f *advFlush) {
	t.Helper()
	end := time.Now().Add(d)
	for time.Now().Before(end) {
		_ = c.SetReadDeadline(time.Now().Add(time.Until(end)))
		p, err := pr.ReadPacket()
		if err != nil {
			return
		}
		if f.pktIDs == nil {
			f.pktIDs = map[int32]int{}
		}
		f.pktIDs[p.ID]++
		switch p.ID {
		case server.IDPlayKeepAliveCB:
			var kb protocol.Buffer
			kb.Raw(p.Data)
			_ = pw.WritePacket(server.IDPlayKeepAliveSB, kb.Bytes())
		case server.IDPlaySyncPos:
			r := protocol.NewPacketReader(p.Data)
			if id, err := r.VarInt(); err == nil {
				var b protocol.Buffer
				b.VarInt(id)
				_ = pw.WritePacket(server.IDPlayTeleportConfirmSB, b.Bytes())
				// A real client echoes its position back; otherwise vanilla
				// keeps awaitingTeleport set and silently drops block actions.
				if x, err := r.Double(); err == nil {
					var mb protocol.Buffer
					mb.Double(x)
					if y, err := r.Double(); err == nil {
						mb.Double(y)
					}
					if z, err := r.Double(); err == nil {
						mb.Double(z)
					}
					mb.Byte(0)
					_ = pw.WritePacket(server.IDPlayMovePosSB, mb.Bytes())
				}
			}
		case server.IDPlayChunkBatchDone:
			_ = ackChunkBatch(pw)
		case server.IDPlayUpdateAdvance:
			f.updTimes = append(f.updTimes, fmt.Sprintf("%d@%d", len(p.Data), time.Now().UnixMilli()%100000))
			decodeUpdateAdv(t, p.Data, f)
		case server.IDPlaySystemChatCB:
			f.chats = append(f.chats, chatKey(p.Data))
			f.chatRaw = append(f.chatRaw, p.Data)
		case server.IDPlayEntityEvent:
			r := protocol.NewPacketReader(p.Data)
			if _, err := r.Int(); err == nil {
				if st, err := r.Byte(); err == nil && st == 35 {
					f.ev35++
				}
			}
		case server.IDPlayUpdateMobEffect:
			r := protocol.NewPacketReader(p.Data)
			if _, err := r.VarInt(); err == nil { // entity id
				if eff, err := r.VarInt(); err == nil {
					amp, e1 := r.VarInt()
					dur, e2 := r.VarInt()
					fl, e3 := r.Byte()
					if e1 == nil && e2 == nil && e3 == nil {
						if f.mobFx == nil {
							f.mobFx = map[int32]string{}
						}
						if _, seen := f.mobFx[eff]; !seen {
							f.mobFx[eff] = fmt.Sprintf("%d,%d,%d", amp, dur, fl)
						}
					}
				}
			}
		case server.IDPlayRemoveMobEffect:
			f.fxRemoved = append(f.fxRemoved, true)
		case server.IDPlaySpawnEntity:
			if f.spawnTypes != nil {
				r := protocol.NewPacketReader(p.Data)
				id, e1 := r.VarInt()
				_, e2 := r.Read(16)
				typ, e3 := r.VarInt()
				if e1 == nil && e2 == nil && e3 == nil {
					f.spawnTypes[typ] = append(f.spawnTypes[typ], id)
				}
			}
		}
	}
}

const (
	advRejoinPlayer = "AdvRej"
	advRejoinFrames = "AdvRejoinFrames"
	advRejoinMob    = "minecraft:adventure/kill_a_mob"
)

type advRejoinTrace struct {
	t          *testing.T
	player     *conformance.PlayClient
	flush      advFlush
	zombieID   int32
	zombieUUID [16]byte
	frame      int32
	hits       int
	pose       bool
	dead       bool
}

func newAdvRejoinTrace(t *testing.T, player *conformance.PlayClient) *advRejoinTrace {
	t.Helper()
	trace := &advRejoinTrace{
		t: t, player: player,
		flush: advFlush{defs: map[string][]byte{}, prog: map[string]map[string]bool{}, removed: map[string]bool{}},
	}
	for _, packet := range player.InitialPackets() {
		trace.observe(packet)
	}
	return trace
}

func (a *advRejoinTrace) observe(packet conformance.Packet) {
	a.t.Helper()
	r := protocol.NewPacketReader(packet.Data)
	switch packet.ID {
	case server.IDPlayUpdateAdvance:
		decodeUpdateAdv(a.t, packet.Data, &a.flush)
	case server.IDPlaySystemChatCB:
		if !compactSaveLiteralToken(packet, "adv-rejoin-sync") {
			a.flush.chats = append(a.flush.chats, chatKey(packet.Data))
		}
	case server.IDPlayUpdateScore:
		holder, hErr := r.String()
		objective, oErr := r.String()
		value, vErr := r.VarInt()
		if err := errors.Join(hErr, oErr, vErr); err != nil {
			a.t.Fatalf("Play Time score: %v", err)
		}
		if holder == advRejoinPlayer && objective == advRejoinFrames {
			a.frame = value
		}
	case server.IDPlaySyncPos:
		x, y, z, ok := parseSyncPos(packet.Data)
		a.pose = ok && x == 4.5 && y == -60 && z == 2.5
	case server.IDPlaySpawnEntity:
		id, idErr := r.VarInt()
		uuid, uuidErr := r.UUID()
		kind, kindErr := r.VarInt()
		x, xErr := r.Double()
		y, yErr := r.Double()
		z, zErr := r.Double()
		if uuid != a.zombieUUID || a.zombieUUID == [16]byte{} {
			return
		}
		if err := errors.Join(idErr, uuidErr, kindErr, xErr, yErr, zErr); err != nil {
			a.t.Fatalf("Zombie spawn: %v", err)
		}
		zombieType, _ := server.EntityTypeID("zombie")
		if id <= 0 || kind != zombieType || x != 6.5 || y != -60 || z != 2.5 {
			a.t.Fatalf("Zombie spawn ID=%d type=%d pose=(%v,%v,%v)", id, kind, x, y, z)
		}
		a.zombieID = id
	case server.IDPlayDamageEvent:
		id, idErr := r.VarInt()
		_, typeErr := r.VarInt()
		cause, causeErr := r.VarInt()
		direct, directErr := r.VarInt()
		if err := errors.Join(idErr, typeErr, causeErr, directErr); err != nil {
			a.t.Fatalf("Damage Event: %v", err)
		}
		if a.zombieID != 0 && id == a.zombieID && direct == a.player.EntityID+1 && cause == direct {
			a.hits++
		}
	case server.IDPlayEntityEvent:
		id, idErr := r.Int()
		status, sErr := r.Byte()
		if err := errors.Join(idErr, sErr); err != nil {
			a.t.Fatalf("Entity Event: %v", err)
		}
		if a.zombieID != 0 && id == a.zombieID && status == 3 {
			a.dead = true
		}
	}
}

func (a *advRejoinTrace) wait(ctx context.Context, label string, ready func() bool) {
	a.t.Helper()
	if ready() {
		return
	}
	deadline, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	_, err := a.player.WaitPacket(deadline, func(packet conformance.Packet) bool {
		a.observe(packet)
		return ready()
	})
	if err != nil {
		a.t.Fatalf("%s: %v (pose=%t frame=%d Zombie=%d hits=%d dead=%t progress=%v)",
			label, err, a.pose, a.frame, a.zombieID, a.hits, a.dead, a.flush.prog[advRejoinMob])
	}
}

func (a *advRejoinTrace) command(ctx context.Context, command, want string) {
	a.t.Helper()
	if err := a.player.Command(command); err != nil {
		a.t.Fatalf("%s: %v", command, err)
	}
	deadline, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var seen bool
	chatStart := len(a.flush.chats)
	err := compactSaveFence(deadline, a.player, "adv-rejoin-sync", func(packet conformance.Packet) {
		a.observe(packet)
		if packet.ID == server.IDPlaySystemChatCB {
			seen = seen || chatKey(packet.Data) == want || compactSaveLiteralToken(packet, want)
		}
	})
	if err != nil || !seen {
		a.t.Fatalf("%s: want %s, got %v, fence error %v", command, want, a.flush.chats[chatStart:], err)
	}
}

func TestAdvRejoinParity(t *testing.T) {
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{
		"ops.json": opsJSONFor(advRejoinPlayer),
	}, func(s *server.Server) {
		s.GameMode = server.GameModeCreative
		s.ViewDistance = 2
		s.SimulationDistance = 2
	})
	defer targets.cleanup()

	run := func(endpoint, addr string) *advFlush {
		t.Helper()
		t.Logf("%s: Zombie kill and same-UUID rejoin", endpoint)
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Second)
		defer cancel()

		player := compactSaveOpen(t, ctx, addr, 776, advRejoinPlayer)
		first := newAdvRejoinTrace(t, player)
		first.command(ctx, "scoreboard objectives add "+advRejoinFrames+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		first.command(ctx, "scoreboard objectives setdisplay sidebar "+advRejoinFrames, "commands.scoreboard.objectives.display.set")
		first.wait(ctx, "first admitted player tick", func() bool { return first.frame > 0 })
		first.command(ctx, "time set 13000", "commands.time.set.absolute")
		first.command(ctx, "gamemode survival @s", "commands.gamemode.success.self")

		first.pose = false
		first.command(ctx, "tp @s 4.5 -60 2.5 -90 0", "commands.teleport.success.location.single")
		first.wait(ctx, "teleport to attack position", func() bool { return first.pose })
		if err := player.Move(4.5, -60, 2.5, -90, 0, true); err != nil {
			t.Fatal(err)
		}
		first.command(ctx, "item replace entity @s weapon.mainhand with minecraft:stone_sword", "commands.item.entity.set.success.single")
		first.command(ctx, `execute if entity @s[x=4.5,y=-60,z=2.5,distance=..0.001,gamemode=survival] if loaded 6 -60 2 if items entity @s weapon.mainhand minecraft:stone_sword run tellraw @s "adv-rejoin-ready"`, "adv-rejoin-ready")

		// Anchor the same full-health Zombie for ordinary melee hits.
		first.zombieUUID = [16]byte{14: 0xfa, 15: 0x02}
		first.command(ctx, `summon minecraft:zombie 6.5 -60 2.5 {UUID:[I;0,0,0,64002],NoAI:1b,NoGravity:1b,attributes:[{id:"minecraft:knockback_resistance",base:1.0d}]}`, "commands.summon.success")
		first.wait(ctx, "track the summoned Zombie", func() bool { return first.zombieID > 0 })
		if first.flush.prog[advRejoinMob]["minecraft:zombie"] {
			t.Fatalf("%s: Zombie criterion already complete before melee", endpoint)
		}
		t.Logf("%s: tracking Zombie %d at frame %d", endpoint, first.zombieID, first.frame)
		var attack protocol.Buffer
		attack.VarInt(first.zombieID)
		for i := 0; i < 8 && !first.dead; i++ {
			// Admit full melee cooldown and hurt immunity before the next hit.
			target := first.frame + 21
			first.wait(ctx, "sword cooldown", func() bool { return first.frame >= target })
			if first.dead {
				break
			}
			hits := first.hits
			if err := player.SendPacket(server.IDPlayAttackSB, attack.Bytes()); err != nil {
				t.Fatal(err)
			}
			first.wait(ctx, "player-sourced Zombie damage", func() bool { return first.hits > hits })
			afterHit := first.frame + 3
			first.wait(ctx, "post-hit player ticks", func() bool { return first.frame >= afterHit })
		}
		if !first.dead {
			t.Fatalf("%s: Zombie %d never sent a death event after %d hits", endpoint, first.zombieID, first.hits)
		}
		first.wait(ctx, "Monster Hunter awarded by the kill", func() bool {
			return first.flush.prog[advRejoinMob]["minecraft:zombie"]
		})
		t.Logf("%s: Zombie death after %d player hits and Monster Hunter awarded", endpoint, first.hits)

		watcher := compactSaveOpen(t, ctx, addr, 776, "AdvRejWatch")
		if err := player.Close(); err != nil {
			t.Fatal(err)
		}
		retireCtx, cancelRetire := context.WithTimeout(ctx, 20*time.Second)
		_, err := watcher.WaitPacket(retireCtx, func(packet conformance.Packet) bool {
			if packet.ID != server.IDPlayPlayerInfoRemove {
				return false
			}
			r := protocol.NewPacketReader(packet.Data)
			count, err := r.VarInt()
			if err != nil || count < 1 || int64(count)*16 != int64(r.Remaining()) {
				t.Fatalf("invalid Player Info Remove: count %d, size %d, error %v", count, r.Remaining(), err)
			}
			for range count {
				uuid, _ := r.UUID()
				if uuid == server.OfflineUUID(advRejoinPlayer) {
					return true
				}
			}
			return false
		})
		cancelRetire()
		if err != nil {
			t.Fatalf("%s: watch actor retirement: %v", endpoint, err)
		}

		returning := compactSaveOpen(t, ctx, addr, 776, advRejoinPlayer)
		rejoin := newAdvRejoinTrace(t, returning)
		rejoin.wait(ctx, "returning player ticks", func() bool { return rejoin.frame > 0 })
		afterJoin := rejoin.frame + 3
		rejoin.wait(ctx, "settled rejoin sync", func() bool { return rejoin.frame >= afterJoin })
		fenceCtx, cancelFence := context.WithTimeout(ctx, 20*time.Second)
		defer cancelFence()
		if err := compactSaveFence(fenceCtx, returning, "adv-rejoin-sync", rejoin.observe); err != nil {
			t.Fatalf("%s: returning owner fence: %v", endpoint, err)
		}
		if !rejoin.flush.prog[advRejoinMob]["minecraft:zombie"] {
			t.Fatalf("%s: returning Monster Hunter progress missing: %v", endpoint, rejoin.flush.prog[advRejoinMob])
		}
		return &rejoin.flush
	}

	want := run("vanilla", targets.vanilla)
	got := run("mc-go", targets.mcgo)
	if diffs := diffAdvFlush(want, got); len(diffs) > 0 {
		t.Fatalf("rejoin sync: %d diffs\n%s", len(diffs), joinLines(diffs))
	}
}
