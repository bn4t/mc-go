package blackbox

import (
	"fmt"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestWolfBegParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor("WolfBegProbe")}, nil)
	defer targets.cleanup()
	const disguisedChat = 0x21
	type interestUpdate struct {
		entity int32
		frame  int
		active bool
	}
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, "WolfBegProbe")
			wolfType, _ := server.EntityTypeID("wolf")
			var tracked []int32
			var updates []interestUpdate
			var frame int

			command := func(text string) ([]string, int64, bool) {
				var lines []string
				var age int64
				var haveAge bool
				for _, packet := range capturePlayCommand(t, peer, text, disguisedChat, server.IDPlaySpawnEntity, server.IDPlayEntityMetadata) {
					switch packet.ID {
					case server.IDPlaySystemChatCB, disguisedChat:
						line := fmt.Sprintf("%#x:%s", packet.ID, packet.Data)
						lines = append(lines, line)
						key, args, valid := componentArgs(line)
						if valid && key == "commands.time.query.gametime" && len(args) == 1 {
							age, haveAge = args[0].(int64)
						}
					case server.IDPlaySpawnEntity:
						r := protocol.NewPacketReader(packet.Data)
						id, first := r.VarInt()
						_, second := r.UUID()
						kind, third := r.VarInt()
						if first == nil && second == nil && third == nil && kind == wolfType {
							tracked = append(tracked, id)
						}
					case server.IDPlayEntityMetadata:
						r := protocol.NewPacketReader(packet.Data)
						id, err := r.VarInt()
						if err != nil || len(tracked) == 0 || (id != tracked[0] && (len(tracked) < 2 || id != tracked[1])) {
							continue
						}
						body, err := r.Read(r.Remaining())
						if err != nil {
							t.Fatal(err)
						}
						entry, present := decodeMetaEntries(t, body)[20]
						if present {
							if entry.typ != 8 || len(entry.val) != 1 || entry.val[0] > 1 {
								t.Fatalf("bad wolf interest metadata %+v", entry)
							}
							updates = append(updates, interestUpdate{id, frame, entry.val[0] == 1})
						}
					}
				}
				return lines, age, haveAge
			}
			age := func() int64 {
				_, value, ok := command("time query gametime")
				if !ok {
					t.Fatal("no typed game-time reply")
				}
				return value
			}
			witness := func(condition string) {
				t.Helper()
				const marker = "WOLF_BEG_READY"
				lines, _, _ := command("execute " + condition + " run say " + marker)
				if !structureSaidBB(lines, marker) {
					t.Fatalf("missing command witness for %s", condition)
				}
			}

			command("tick freeze")
			command("fill 14 -62 14 16 -60 16 air")
			command("tp @s 12.5 -60.0 12.5 0 0")
			witness("if data entity @s {Pos:[12.5d,-60.0d,12.5d]}")
			command("item replace entity @s weapon.mainhand with minecraft:stick")
			command(`summon minecraft:wolf 15.5 -59.5 15.5 {Tags:["BegProbe"],variant:"minecraft:pale",sound_variant:"minecraft:big"}`)
			command(`summon minecraft:wolf 14.5 -59.5 14.5 {NoAI:1b,Tags:["BegNoAI"],variant:"minecraft:pale",sound_variant:"minecraft:big"}`)
			if len(tracked) != 2 || tracked[0] == tracked[1] {
				t.Fatalf("wanted one active and one NoAI wolf, tracked %v", tracked)
			}
			witness("if entity @e[type=minecraft:wolf,tag=BegProbe] if entity @e[type=minecraft:wolf,tag=BegNoAI,nbt={NoAI:1b}]")
			startAge := age()
			for i, phase := range []struct {
				item  string
				ticks int
			}{{"stick", 13}, {"bone", 14}, {"stick", 13}, {"bone", 14}, {"stick", 6}} {
				t.Run(fmt.Sprintf("%d_%s", i, phase.item), func(t *testing.T) {
					frame = 0
					updates = nil
					command("item replace entity @s weapon.mainhand with minecraft:" + phase.item)
					witness("if items entity @s weapon.mainhand minecraft:" + phase.item)
					current := age()
					decision := 1
					if (current-startAge+int64(tracked[0])+1)%2 != 0 {
						decision = 2
					}
					for frame = 1; frame <= phase.ticks; frame++ {
						command("tick step 1")
						deadline := time.Now().Add(4 * time.Second)
						for observed := age(); observed != current+1; observed = age() {
							if observed > current+1 || time.Now().After(deadline) {
								t.Fatalf("game time %d, want %d", observed, current+1)
							}
							time.Sleep(25 * time.Millisecond)
						}
						current++
						command("data get entity @e[type=minecraft:wolf,tag=BegProbe,limit=1] Pos")
					}
					if i == 0 {
						if len(updates) != 0 {
							t.Fatalf("unexpected interest with a stick: %+v", updates)
						}
						return
					}
					if len(updates) != 1 || updates[0].entity != tracked[0] ||
						updates[0].active != (phase.item == "bone") ||
						updates[0].frame < decision || updates[0].frame > decision+1 {
						t.Fatalf("wolf interest updates %+v, want one %t update for entity %d in frames %d–%d",
							updates, phase.item == "bone", tracked[0], decision, decision+1)
					}
					t.Logf("wolf interest=%t published on frame %d after selection was eligible on frame %d",
						updates[0].active, updates[0].frame, decision)
				})
			}
		})
	}
}
