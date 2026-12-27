//go:build blackbox

package blackbox

import (
	"fmt"
	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"testing"
)

func TestStandOutlineParity(t *testing.T) {
	withContactClockBB(t, func(t *testing.T, c *combatClock) {
		c.command("scoreboard objectives add StandClock minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		c.waitForPlayerClock("StandClock")
		const sel = "@e[tag=StandGlow,limit=1]"
		var id int32
		var md []string
		c.observe = func(p conformance.Packet) {
			switch p.ID {
			case server.IDPlaySpawnEntity:
				sp, ok := dfDecodeSpawn(p.Data)
				if !ok {
					t.Fatal("spawn")
				}
				if sp.typ == mustEType(t, "armor_stand") {
					id = sp.eid
				}
			case server.IDPlayEntityMetadata:
				r := protocol.NewPacketReader(p.Data)
				n, err := r.VarInt()
				if err != nil {
					t.Fatal(err)
				}
				if n == id && id > 0 {
					b, _ := r.Read(r.Remaining())
					md = append(md, fmt.Sprintf("%x", b))
				}
			}
		}
		// The spawn snapshot can be sent again by the tracker. Subsequent
		// edits change only the shared-flags byte once per transition.
		checks := []struct{ invisible, glowing, flags string }{
			{"0b", "1b", "000040050801090341a00000ff"},
			{"1b", "1b", "000060ff"},
			{"0b", "1b", "000040ff"},
			{"1b", "1b", "000060ff"},
			{"1b", "arguments.nbtpath.nothing_found", "000020ff"},
			{"1b", "1b", "000060ff"},
			{"0b", "arguments.nbtpath.nothing_found", "000000ff"},
		}
		for i, cmd := range []string{
			"summon armor_stand 8.5 136 8.5 {Tags:[StandGlow],NoGravity:1b,Glowing:1b}",
			"data merge entity " + sel + " {Invisible:1b}",
			"data remove entity " + sel + " Invisible",
			"data merge entity " + sel + " {Invisible:1b}",
			"data remove entity " + sel + " Glowing",
			"data merge entity " + sel + " {Glowing:1b}",
			"data merge entity " + sel + " {Glowing:0b,Invisible:0b}",
		} {
			result := ""
			for _, p := range c.capture(cmd) {
				if p.ID == server.IDPlaySystemChatCB {
					k, _, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
					if ok {
						result = k
					}
				}
			}
			c.advance(1)
			c.waitPlayerFrames("StandClock", 3)
			read := func(key string) string {
				for _, p := range c.capture("data get entity " + sel + " " + key) {
					if p.ID == server.IDPlaySystemChatCB {
						k, args, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
						if ok && k == "commands.data.entity.query" && len(args) > 1 {
							return mobKBComponentTextBB(args[1])
						}
						if ok {
							return k
						}
					}
				}
				return "-"
			}
			visible, glow := read("Invisible"), read("Glowing")
			key := "commands.data.entity.modified"
			if i == 0 {
				key = "commands.summon.success"
			}
			want := checks[i]
			if result != key || visible != want.invisible || glow != want.glowing || len(md) == 0 || i > 0 && len(md) != 1 {
				t.Fatalf("%s: result %s invisible %s glowing %s metadata %v, want %s %+v", cmd, result, visible, glow, md, key, want)
			}
			for _, got := range md {
				if got != want.flags {
					t.Fatalf("%s: metadata %v, want %s", cmd, md, want.flags)
				}
			}
			md = nil
		}
	})
}
