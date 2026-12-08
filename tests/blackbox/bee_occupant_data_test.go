package blackbox

import (
	"bytes"
	"fmt"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/server"
)

func TestBeeOccupantBlockDataParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor("HiveData")}, nil)
	defer targets.cleanup()

	const disguisedChat = 0x21
	for _, tcp := range []struct{ tag, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(tcp.tag, func(t *testing.T) {
			peer := openChatTestPeer(t, tcp.addr, "HiveData")
			cmd := `setblock 12 -60 12 minecraft:bee_nest[facing=east,honey_level=5]{bees:[{entity_data:{id:"minecraft:bee",Tags:["Cedar"],CustomName:"Cedar",Silent:1b,HasNectar:1b},ticks_in_hive:7,min_ticks_in_hive:9999},{entity_data:{id:"minecraft:bee",Tags:["Birch"],CustomName:{text:"Birch",color:"gold"},NoGravity:1b},ticks_in_hive:11,min_ticks_in_hive:9988}]}`
			capturePlayCommand(t, peer, "tick freeze")
			packets := capturePlayCommand(t, peer, cmd)
			accepted := false
			for _, packet := range packets {
				if packet.ID == server.IDPlaySystemChatCB && chatKey(packet.Data) == "commands.setblock.success" {
					accepted = true
				}
			}
			if !accepted {
				t.Fatal("setblock did not report success")
			}
			predicate := func(t *testing.T, condition string) {
				t.Helper()
				const marker = "HIVE_DATA_MATCH"
				var lines []string
				for _, packet := range capturePlayCommand(t, peer, "execute "+condition+" run say "+marker, disguisedChat) {
					lines = append(lines, fmt.Sprintf("%#x:%s", packet.ID, packet.Data))
				}
				if !structureSaidBB(lines, marker) {
					t.Fatalf("missing typed marker for %s", condition)
				}
			}
			for _, tc := range []struct{ label, condition, agePath, age string }{
				{"block_state", "if block 12 -60 12 minecraft:bee_nest[facing=east,honey_level=5]", "", ""},
				{"first_occupant", `if data block 12 -60 12 {bees:[{entity_data:{id:"minecraft:bee",Tags:["Cedar"],CustomName:"Cedar",Silent:1b,HasNectar:1b},ticks_in_hive:7,min_ticks_in_hive:9999}]}`, "bees[0].ticks_in_hive", "7"},
				{"second_occupant", `if data block 12 -60 12 {bees:[{entity_data:{id:"minecraft:bee",Tags:["Birch"],CustomName:{text:"Birch",color:"gold"},NoGravity:1b},ticks_in_hive:11,min_ticks_in_hive:9988}]}`, "bees[1].ticks_in_hive", "11"},
				{"no_third_occupant", "unless data block 12 -60 12 bees[2]", "", ""},
			} {
				t.Run(tc.label, func(t *testing.T) {
					predicate(t, tc.condition)
					if tc.agePath == "" {
						return
					}
					got := ""
					for _, packet := range capturePlayCommand(t, peer, "data get block 12 -60 12 "+tc.agePath) {
						if chatKey(packet.Data) != "commands.data.block.query" {
							continue
						}
						value, err := nbt.ReadUnnamed(bytes.NewReader(packet.Data))
						if err != nil {
							t.Fatal(err)
						}
						component, _ := value.(map[string]any)
						args, _ := component["with"].(nbt.List)
						if len(args.Items) == 4 {
							got = componentPlain(args.Items[3])
						}
					}
					if got != tc.age {
						t.Fatalf("%s = %q, want %q", tc.agePath, got, tc.age)
					}
				})
			}
		})
	}
}
