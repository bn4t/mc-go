package blackbox

// TestAgeableMetaParity pins the AgeableMob metadata layer on the wire:
// DATA_BABY_ID rides index 16 as a boolean for the animal family (pig,
// cow, sheep, chicken, wolf), the attach pack carries it, and a /data
// merge that flips Age through the baby threshold dirty-sends just the
// baby entry — vanilla's SynchedEntityData.packDirty emits exactly the
// changed entries, so a Health merge on a sheared sheep emits health
// alone, not the whole non-default pack.
//
// Entity ids differ between runs, so raw packet bodies compare with
// the leading VarInt entity id stripped.

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestAgeableMetaParity(t *testing.T) {
	targets := requireBlackboxFiles(t, map[string]string{"command-spam-threshold-seconds": "0", "view-distance": "3"}, map[string]string{
		"ops.json": opsJSONFor("P"),
	}, func(s *server.Server) { s.ViewDistance = 3 })
	defer targets.cleanup()

	tag := fmt.Sprintf("am%d", time.Now().UnixNano()%1_000_000)
	sel := func(ty string) string {
		return fmt.Sprintf("@e[type=minecraft:%s,tag=%s,limit=1]", ty, tag)
	}
	cmds := []string{
		// Adult pig, flip to baby via Age, health merge while baby
		// (dirty pack carries health alone), flip back to adult.
		"summon minecraft:pig 9.5 -59 10.5 {NoAI:1b,Tags:[\"" + tag + "\"]}",
		"data merge entity " + sel("pig") + " {Age:-24000}",
		"data get entity " + sel("pig") + " IsBaby",
		"data merge entity " + sel("pig") + " {Health:3f}",
		"data get entity " + sel("pig") + " Health",
		"data merge entity " + sel("pig") + " {Age:0}",
		"data get entity " + sel("pig") + " IsBaby",
		// Baby cow at summon — the attach pack carries the flag.
		"summon minecraft:cow 11.5 -59 10.5 {NoAI:1b,Tags:[\"" + tag + "\"],Age:-24000}",
		"data get entity " + sel("cow") + " IsBaby",
		// Sheared sheep: a Health merge's dirty pack must NOT resend
		// the wool byte — only the health entry changed.
		"summon minecraft:sheep 13.5 -59 10.5 {NoAI:1b,Tags:[\"" + tag + "\"],Sheared:1b}",
		"data merge entity " + sel("sheep") + " {Health:3f}",
		"data merge entity " + sel("sheep") + " {Age:-24000}",
		// Chicken, frog and villager baby attach packs.
		"summon minecraft:chicken 15.5 -59 10.5 {NoAI:1b,Tags:[\"" + tag + "\"],Age:-24000}",
		"summon minecraft:frog 17.5 -59 10.5 {NoAI:1b,Tags:[\"" + tag + "\"],Age:-24000}",
		"summon minecraft:villager 19.5 -59 10.5 {NoAI:1b,Tags:[\"" + tag + "\"],Age:-24000}",
		"data merge entity " + sel("frog") + " {Age:0}",
		// A compound merge flipping both entries emits index-ascending.
		"data merge entity " + sel("pig") + " {Age:-24000,Health:2f}",
	}

	run := func(addr string) [][]string {
		c, pr, pw := joinPlayBlackbox(t, addr, "P")
		defer c.Close()
		_ = c.SetDeadline(time.Time{})
		_ = pw.WritePacket(server.IDPlayPlayerLoadedSB, nil)
		sink := newChatSink(pr, pw)
		sink.setCaptureLimit(1 << 20)
		// Leave the simulation running. The reply to /data can be sent
		// before the tracker's dirty update. Observe both through six more
		// simulation ticks, covering two tracking intervals. Preserve
		// packet order across the clock queries.
		capture := func(cmd string, ticks int64) []string {
			t.Helper()
			sendCommand(t, pw, cmd)
			var events []string
			start := int64(-1)
			deadline := time.Now().Add(15 * time.Second)
			waiting := false
			for time.Now().Before(deadline) {
				if !waiting {
					sendCommand(t, pw, "time query gametime")
					waiting = true
				}
				now := int64(-1)
				for _, line := range sink.take() {
					if key, args, ok := componentArgs(line); ok && key == "commands.time.query.gametime" {
						if len(args) != 1 {
							t.Fatalf("clock args %#v", args)
						}
						n, ok := args[0].(int64)
						if !ok || !waiting {
							t.Fatalf("unexpected clock reply %#v", args)
						}
						if start < 0 {
							start = n
						}
						now = n
						waiting = false
						continue
					}
					events = append(events, line)
				}
				if start >= 0 && now >= start+ticks {
					return events
				}
				time.Sleep(20 * time.Millisecond)
			}
			t.Fatalf("no tick boundary after %q: %s", cmd, sink.health())
			return nil
		}
		capture("gamerule minecraft:spawn_mobs false", 2)
		capture("kill @e[type=!minecraft:player]", 25)
		capture("kill @e[type=!minecraft:player]", 5)
		type mob struct {
			kind string
			x    float64
		}
		mobs := []mob{{"pig", 9.5}, {"cow", 11.5}, {"sheep", 13.5}, {"chicken", 15.5}, {"frog", 17.5}, {"villager", 19.5}}
		ids := map[int32]string{}
		var out [][]string
		for _, cmd := range cmds {
			var evs []string
			replies, spawns, updates := 0, 0, 0
			for _, line := range capture(cmd, 6) {
				if strings.HasPrefix(line, "0x1:") {
					r := protocol.NewPacketReader([]byte(line[4:]))
					eid, a := r.VarInt()
					_, b := r.UUID()
					typ, c := r.VarInt()
					x, d := r.Double()
					y, e := r.Double()
					z, f := r.Double()
					if a != nil || b != nil || c != nil || d != nil || e != nil || f != nil || eid <= 0 {
						t.Fatalf("bad spawn %x", line[4:])
					}
					for _, m := range mobs {
						want, ok := server.EntityTypeID(m.kind)
						if ok && typ == want && x == m.x && y == -59 && z == 10.5 {
							ids[eid] = m.kind
							spawns++
						}
					}
					continue
				}
				if strings.HasPrefix(line, "0x63:") || strings.HasPrefix(line, "0x83:") {
					r := protocol.NewPacketReader([]byte(line[5:]))
					eid, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					kind, ok := ids[eid]
					if !ok {
						continue
					}
					if line[:4] == "0x63" {
						updates++
					}
					evs = append(evs, "pkt "+kind+" "+line[:4]+" "+maskUUID(fmt.Sprintf("%q", stripVarInt(line[5:]))))
					continue
				}
				if tree, ok := componentTree(line, true); ok {
					replies++
					evs = append(evs, "chat "+maskUUID(tree))
				}
			}
			summon := strings.HasPrefix(cmd, "summon ")
			// A frog has no baby transition. Setting Age on it changes no
			// synchronized data, unlike the other merges in this sequence.
			changes := summon || strings.HasPrefix(cmd, "data merge ") && !strings.Contains(cmd, "minecraft:frog")
			wantSpawns := 0
			if summon {
				wantSpawns = 1
			}
			if replies != 1 || spawns != wantSpawns || (updates > 0) != changes {
				t.Fatalf("%s: %d replies, %d spawns, %d metadata packets: %v", cmd, replies, spawns, updates, evs)
			}
			out = append(out, evs)
		}
		return out
	}

	want := run(targets.vanilla)
	got := run(targets.mcgo)
	for i, cmd := range cmds {
		if !slices.Equal(want[i], got[i]) {
			t.Errorf("cmd %q:\n  vanilla %v\n  mc-go   %v", cmd, want[i], got[i])
		}
	}
}
