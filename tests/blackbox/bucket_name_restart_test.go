//go:build blackbox

package blackbox

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// TestStructuredBucketChestRestartParity copies a completed live save, then
// loads the copy and releases the actual named stacks from its chest.
func TestStructuredBucketChestRestartParity(t *testing.T) {
	if os.Getenv(targetProp) != "" {
		t.Skip("restart test requires control over each server's world")
	}
	jar := blackboxJar(t)
	const player = "BucketCold"
	start := func(t *testing.T, kind, dir string) (string, func()) {
		t.Helper()
		port, ok := freePort()
		if !ok {
			t.Skip("loopback unavailable")
		}
		if kind == "vanilla" {
			addr, say, wait := vanillaConsole(t, jar, port, map[string]string{"view-distance": "2", "simulation-distance": "2", "gamemode": "creative"}, map[string]string{"ops.json": opsJSONFor(player)}, dir)
			var once sync.Once
			return addr, func() {
				once.Do(func() {
					say("stop")
					if code := wait(); code != 0 {
						t.Errorf("vanilla stop exited %d", code)
					}
				})
			}
		}
		var core *server.Server
		addr := startMcGoCfg(t, port, func(s *server.Server) {
			core = s
			s.WorldDir = filepath.Join(dir, "world")
			s.ServerDir = dir
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.GameMode = server.GameModeCreative
			s.SetOpLevel(player, 4)
			if err := s.LoadWorld(); err != nil {
				t.Fatal(err)
			}
		})
		var once sync.Once
		return addr, func() { once.Do(core.Stop) }
	}
	data := map[string]any{"Health": float32(2), "NoAI": int8(1), "NoGravity": int8(1), "Silent": int8(1)}
	fish := []struct {
		species    string
		item       string
		name       any
		size       string
		caughtName string
	}{
		{species: "cod", item: `minecraft:cod_bucket[custom_name={text:"Cold",color:"blue",extra:[{text:"Fin",bold:1b}]},bucket_entity_data={Health:2.0f,NoAI:1b,NoGravity:1b,Silent:1b}]`, name: map[string]any{"text": "Cold", "color": "blue", "extra": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"text": "Fin", "bold": int8(1)}}}}},
		{species: "salmon", item: `minecraft:salmon_bucket[custom_name={selector:"@a",separator:{text:" / "},color:"gold"},minecraft:salmon/size="large",bucket_entity_data={Health:2.0f,NoAI:1b,NoGravity:1b,Silent:1b}]`, name: map[string]any{"selector": "@a", "separator": " / ", "color": "gold"}, size: "large"},
		{species: "cod", name: "", caughtName: `{text:""}`},
		{species: "cod", caughtName: `{text:"ColdHex",color:"#12abef",extra:[{text:"Fin",color:"#f"}]}`, name: map[string]any{"text": "ColdHex", "color": "#12ABEF", "extra": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"text": "Fin", "color": "#00000F"}}}}},
		{species: "cod", caughtName: `{text:"ColdFlags",bold:2s,italic:-0.5d,extra:[{text:"Fin",underlined:0L}]}`, name: map[string]any{"text": "ColdFlags", "bold": int8(1), "italic": int8(1), "extra": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"text": "Fin", "underlined": int8(0)}}}}},
		{species: "cod", caughtName: `{text:"ColdPartial",color:"notacolor",extra:[{text:"Fin",color:"notacolor"}]}`, name: map[string]any{"text": "ColdPartial", "extra": nbt.List{Elem: nbt.TagString, Items: []any{"Fin"}}}},
		{species: "cod", caughtName: `{text:"ColdFont",font:"bad space",extra:[{text:"Fin",font:"UPPER:bad"}]}`, name: map[string]any{"text": "ColdFont", "extra": nbt.List{Elem: nbt.TagString, Items: []any{"Fin"}}}},
		{species: "cod", caughtName: `{text:"ColdFlag",bold:"true",extra:[{text:"Fin",italic:"false"}]}`, name: map[string]any{"text": "ColdFlag", "extra": nbt.List{Elem: nbt.TagString, Items: []any{"Fin"}}}},
		{species: "cod", caughtName: `{text:"ColdShadow",shadow_color:[1.0f,0.5f,"x",0.0f,1.0f],extra:[{text:"Fin",shadow_color:"red"}]}`, name: map[string]any{"text": "ColdShadow", "shadow_color": int32(-33024), "extra": nbt.List{Elem: nbt.TagString, Items: []any{"Fin"}}}},
	}
	checkChest := func(t *testing.T, root map[string]any, stage string) {
		t.Helper()
		items, ok := root["Items"].(nbt.List)
		if !ok || items.Elem != nbt.TagCompound || len(items.Items) != len(fish) {
			t.Fatalf("%s: chest items=%#v", stage, root["Items"])
		}
		seen := make([]bool, len(fish))
		for _, raw := range items.Items {
			item, ok := raw.(map[string]any)
			if !ok {
				t.Fatalf("%s: chest item=%#v", stage, raw)
			}
			slot, ok := item["Slot"].(int8)
			if !ok || slot < 0 || int(slot) >= len(fish) || seen[slot] {
				t.Fatalf("%s: invalid or duplicate slot in %#v", stage, item)
			}
			seen[slot] = true
			want := fish[slot]
			components, ok := item["components"].(map[string]any)
			if !ok || item["id"] != "minecraft:"+want.species+"_bucket" || item["count"] != int32(1) ||
				!reflect.DeepEqual(components["minecraft:custom_name"], want.name) || !reflect.DeepEqual(components["minecraft:bucket_entity_data"], data) {
				t.Fatalf("%s: slot %d item=%#v", stage, slot, item)
			}
			if size, present := components["minecraft:salmon/size"]; present != (want.size != "") || (present && size != want.size) {
				t.Fatalf("%s: slot %d salmon size=%#v present=%t", stage, slot, size, present)
			}
		}
	}
	for _, kind := range []string{"vanilla", "mc-go"} {
		t.Run(kind, func(t *testing.T) {
			source, snapshot := t.TempDir(), t.TempDir()
			for boot := 0; boot < 2; boot++ {
				func() {
					dir := source
					if boot == 1 {
						dir = snapshot
					}
					addr, stop := start(t, kind, dir)
					defer stop()
					conn, pr, pw := joinPlayBlackbox(t, addr, player)
					defer conn.Close()
					opening := awaitPlayReadyBlackbox(t, kind, conn, pr, pw)
					sink := newChatSinkTP(pr, pw)
					sink.setCaptureLimit(1 << 20)
					arenaChunk := false
					noteChunk := func(data []byte) {
						r := protocol.NewPacketReader(data)
						x, ex := r.Int()
						z, ez := r.Int()
						if ex != nil || ez != nil {
							t.Fatal("truncated chunk receipt")
						}
						arenaChunk = arenaChunk || (x == 0 && z == 0)
					}
					for _, packet := range opening {
						if packet.ID == server.IDPlayChunkData {
							noteChunk(packet.Data)
						}
					}
					serial := 0
					command := func(cmd string) []string {
						serial++
						marker := fmt.Sprintf("BUCKET_COLD_%d_%d", boot, serial)
						sendCommand(t, pw, cmd)
						sendCommand(t, pw, "say "+marker)
						return waitForExactSayBB(t, sink, marker, 30*time.Second)
					}
					readiness := command("tick freeze")
					readiness = append(readiness, command("tp @s 7.5 -60 8.5 90 0")...)
					readiness = append(readiness, command("forceload add 0 0")...)
					readiness = append(readiness, command("execute if loaded 8 -60 8 run say COLD_LOADED")...)
					if !structureSaidBB(readiness, "COLD_LOADED") {
						t.Fatal("chest chunk was not loaded")
					}
					deadline := time.Now().Add(15 * time.Second)
					for time.Now().Before(deadline) {
						for _, line := range readiness {
							prefix := fmt.Sprintf("%#x:", server.IDPlayChunkData)
							if strings.HasPrefix(line, prefix) {
								noteChunk([]byte(strings.TrimPrefix(line, prefix)))
							}
						}
						if arenaChunk {
							break
						}
						readiness = command("say COLD_CHUNK_WAIT")
					}
					if !arenaChunk {
						t.Fatal("client did not receive the chest and release chunk")
					}
					if x, y, z, ok := dataGetPos(t, sink, pw, "@s"); !ok || x != 7.5 || y != -60 || z != 8.5 {
						t.Fatalf("actor position=(%g,%g,%g) valid=%t", x, y, z, ok)
					}
					if err := sendMovePosRotPitch(pw, 7.5, -60, 8.5, 90, 0); err != nil {
						t.Fatal(err)
					}
					if boot == 0 {
						command("setblock 8 -60 8 minecraft:chest")
						for i, row := range fish {
							if row.caughtName == "" {
								command(fmt.Sprintf("item replace block 8 -60 8 container.%d with %s", i, row.item))
								continue
							}
							command("gamemode survival")
							command("clear @s")
							command("item replace entity @s weapon.mainhand with minecraft:water_bucket")
							command("setblock 6 -60 8 minecraft:water")
							capture := command(fmt.Sprintf("summon minecraft:%s 6.5 -60 8.5 {Health:2.0f,NoAI:1b,NoGravity:1b,Silent:1b,CustomName:%s}", row.species, row.caughtName))
							capture = append(capture, command("tick step 1")...)
							entityType, _ := server.EntityTypeID(row.species)
							var id int32 = -1
							var sourceName any
							var namePresent bool
							deadline := time.Now().Add(10 * time.Second)
							for time.Now().Before(deadline) {
								id = bucketNameSpawnAt(capture, entityType, 6.5, -60, 8.5)
								if id >= 0 {
									var err error
									sourceName, namePresent, err = bucketNameMetadata(capture, id)
									if err != nil {
										t.Fatal(err)
									}
									if namePresent {
										break
									}
								}
								capture = append(capture, sink.take()...)
								time.Sleep(20 * time.Millisecond)
							}
							if id < 0 || !namePresent || !reflect.DeepEqual(sourceName, row.name) {
								t.Fatalf("caught source id=%d name=%#v present=%t", id, sourceName, namePresent)
							}
							tag := bucketNameEntityTag(t, pw, sink, id, 4400)
							if name, present := tag["CustomName"]; !present || !reflect.DeepEqual(name, row.name) || tag["Health"] != float32(2) || tag["NoAI"] != int8(1) || tag["NoGravity"] != int8(1) || tag["Silent"] != int8(1) {
								t.Fatalf("caught source entity=%#v", tag)
							}
							var interact protocol.Buffer
							interact.VarInt(id)
							interact.VarInt(0)
							interact.Raw([]byte{0xf9, 0xff, 0x5f, 0xff, 0x2b, 0x81})
							interact.Bool(false)
							if err := pw.WritePacket(server.IDPlayInteractSB, interact.Bytes()); err != nil {
								t.Fatal(err)
							}
							bucketID, _ := world.ItemID(row.species + "_bucket")
							var caught, removed, removedPacket bool
							deadline = time.Now().Add(10 * time.Second)
							for time.Now().Before(deadline) && (!caught || !removed || !removedPacket) {
								lines := command("execute unless entity @e[type=minecraft:cod] run say COLD_CAUGHT_REMOVED")
								removed = removed || structureSaidBB(lines, "COLD_CAUGHT_REMOVED")
								for _, line := range lines {
									prefix := fmt.Sprintf("%#x:", server.IDPlayRemoveEntity)
									if strings.HasPrefix(line, prefix) {
										r := protocol.NewPacketReader([]byte(strings.TrimPrefix(line, prefix)))
										count, err := r.VarInt()
										if err != nil {
											t.Fatal(err)
										}
										for range count {
											removedID, err := r.VarInt()
											if err != nil {
												t.Fatal(err)
											}
											removedPacket = removedPacket || removedID == id
										}
									}
									slot, ok, err := bucketNamePacket(line, 36, bucketID)
									if err != nil {
										t.Fatal(err)
									}
									if ok {
										if !slot.hasName || !reflect.DeepEqual(slot.name, row.name) || !reflect.DeepEqual(slot.data, data) {
											t.Fatalf("caught bucket slot=%+v", slot)
										}
										caught = true
									}
								}
							}
							if !caught || !removed || !removedPacket {
								t.Fatalf("caught bucket receipt=%t source removed=%t removal packet=%t", caught, removed, removedPacket)
							}
							command(fmt.Sprintf("item replace block 8 -60 8 container.%d from entity @s weapon.mainhand", i))
						}
					}
					var query protocol.Buffer
					query.VarInt(int32(4200 + boot))
					query.Position(8, -60, 8)
					if err := pw.WritePacket(server.IDPlayBlockEntityTagQuerySB, query.Bytes()); err != nil {
						t.Fatal(err)
					}
					checkChest(t, bucketNameReadTag(t, sink, int32(4200+boot)), "live chest")
					if boot == 0 {
						var saveKeys []string
						for _, line := range command("save-all flush") {
							if key, _, ok := componentArgs(line); ok && (key == "commands.save.saving" || key == "commands.save.success" || key == "commands.save.failed") {
								saveKeys = append(saveKeys, key)
							}
						}
						if !reflect.DeepEqual(saveKeys, []string{"commands.save.saving", "commands.save.success"}) {
							t.Fatalf("completed save feedback=%v", saveKeys)
						}
						copyTree(t, filepath.Join(source, "world"), filepath.Join(snapshot, "world"))
						chest := chunkBlockEntitiesByPos(t, filepath.Join(snapshot, "world"))[[3]int{8, -60, 8}]
						checkChest(t, chest, "completed save")
						return
					}
					command("gamemode survival")
					for i, row := range fish {
						command("kill @e[type=minecraft:cod]")
						command("kill @e[type=minecraft:salmon]")
						command("clear @s")
						command("setblock 7 -60 8 minecraft:air")
						lines := command(fmt.Sprintf("item replace entity @s weapon.mainhand from block 8 -60 8 container.%d", i))
						itemID, _ := world.ItemID(row.species + "_bucket")
						found := false
						for _, line := range lines {
							slot, ok, err := bucketNamePacket(line, 36, itemID)
							if err != nil {
								t.Fatal(err)
							}
							if ok {
								found = true
								if !slot.hasName || !reflect.DeepEqual(slot.name, row.name) || !reflect.DeepEqual(slot.data, data) || slot.hasSalmonSize != (row.size != "") || (slot.hasSalmonSize && slot.salmonSize != 2) {
									t.Fatalf("restored %s slot=%+v", row.species, slot)
								}
							}
						}
						if !found {
							t.Fatalf("restored %s slot receipt absent", row.species)
						}
						sendUseItemAim(t, pw, 0, int32(8000+i), 0, 90)
						entityType, _ := server.EntityTypeID(row.species)
						var capture []string
						var id int32 = -1
						var name any
						matched, water, empty, stepped, meta := false, false, false, false, false
						deadline := time.Now().Add(15 * time.Second)
						for time.Now().Before(deadline) {
							capture = append(capture, command(fmt.Sprintf("execute if entity @e[type=minecraft:%s,nbt={Health:2.0f,NoAI:1b,NoGravity:1b,Silent:1b}] run say COLD_FISH", row.species))...)
							matched = matched || structureSaidBB(capture, "COLD_FISH")
							capture = append(capture, command("execute if block 7 -60 8 minecraft:water run say COLD_WATER")...)
							water = water || structureSaidBB(capture, "COLD_WATER")
							capture = append(capture, command("execute if items entity @s weapon.mainhand minecraft:bucket run say COLD_EMPTY")...)
							empty = empty || structureSaidBB(capture, "COLD_EMPTY")
							if matched && water && empty && !stepped {
								capture = append(capture, command("tick step 1")...)
								stepped = true
							}
							id = bucketNameSpawnAt(capture, entityType, 7.5, -60, 8.5)
							if id >= 0 {
								var err error
								name, meta, err = bucketNameMetadata(capture, id)
								if err != nil {
									t.Fatal(err)
								}
							}
							if matched && water && empty && stepped && id >= 0 && meta {
								break
							}
							time.Sleep(20 * time.Millisecond)
						}
						if !matched || !water || !empty || id < 0 || !meta || !reflect.DeepEqual(name, row.name) {
							t.Fatalf("%s release fish=%t water=%t empty=%t id=%d name=%#v present=%t", row.species, matched, water, empty, id, name, meta)
						}
						tag := bucketNameEntityTag(t, pw, sink, id, int32(4300+i))
						if !reflect.DeepEqual(tag["CustomName"], row.name) || tag["Health"] != float32(2) || tag["NoAI"] != int8(1) || tag["NoGravity"] != int8(1) || tag["Silent"] != int8(1) || (row.size != "" && tag["type"] != row.size) {
							t.Fatalf("restored %s entity=%#v", row.species, tag)
						}
					}
				}()
			}
		})
	}
}
