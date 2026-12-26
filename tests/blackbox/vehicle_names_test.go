//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestVehicleNamePairParity(t *testing.T) {
	const owner, late = "Names", "Reader"
	hosts := requireBlackboxFiles(t, map[string]string{"gamemode": "creative", "view-distance": "2", "simulation-distance": "2", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor(owner, late)}, func(s *server.Server) {
		s.GameMode = server.GameModeCreative
		s.ViewDistance, s.SimulationDistance = 2, 2
		s.OpsRequired = true
		s.SetOpLevel(owner, 4)
		s.SetOpLevel(late, 4)
	})
	defer hosts.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", hosts.vanilla}, {"mc-go", hosts.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			c := compactSaveOpen(t, ctx, host.addr, 776, owner)
			defer c.Close()
			d := &combatClock{t: t, peer: c}
			d.freezeAt(2, 2.5, -60, 8.5, map[[2]int32]bool{{0, 0}: true})
			d.command("gamerule minecraft:respawn_radius 0", "commands.gamerule.set")
			d.command("setworldspawn -4 -60 -4", "commands.setworldspawn.success")
			d.command("scoreboard objectives add visible minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
			d.waitForPlayerClock("visible")
			rows := []struct{ kind, fields, first, late string }{
				{"oak_boat", "CustomName:\"Blue\",CustomNameVisible:1b,NoGravity:1b,Silent:1b", "020601080004426c7565030801040801050801ff", "020601080004426c7565050801ff"},
				{"chest_minecart", "DisplayState:{Name:gravel},DisplayOffset:-20,CustomNameVisible:1b,NoGravity:1b,CustomName:\"Cart\"", "020601080004436172740308010508010b0f7c0c01ecffffff0fff", "020601080004436172740308010508010b0f7c0c01ecffffff0fff"},
				{"command_block_minecart", "DisplayState:{Name:gold_block},CustomName:{text:\"Action\",bold:1b,color:red},CustomNameVisible:1b,Command:\"say ok\"", "0206010a080005636f6c6f720003726564080004746578740006416374696f6e010004626f6c6401000308010b0fa2120d0406736179206f6bff", "0206010a080005636f6c6f720003726564080004746578740006416374696f6e010004626f6c6401000308010b0fa2120d0406736179206f6bff"},
				{"bamboo_chest_raft", "CustomNameVisible:1b", "030801ff", "030801ff"},
				{"minecart", "CustomName:\"Remove\",DisplayState:{Name:air}", "02060108000652656d6f76650b0f00ff", "0b0f00ff"},
			}
			// A first viewer sees both pairing and the initial changes.
			// A late viewer receives the current fields once in each bundle.
			type receipt struct {
				id     int32
				fields []string
				closed bool
			}
			receive := func(observed []receipt) func(conformance.Packet) {
				at := -1
				return func(p conformance.Packet) {
					r := protocol.NewPacketReader(p.Data)
					switch p.ID {
					case server.IDPlaySpawnEntity:
						id, a := r.VarInt()
						uid, b := r.UUID()
						kind, k := r.VarInt()
						if a != nil || b != nil || k != nil {
							t.Fatal("spawn header")
						}
						for i, row := range rows {
							if kind != mustEType(t, row.kind) {
								continue
							}
							if observed[i].id != 0 || id <= 0 || at != -1 || uid[15] != byte(i+1) {
								t.Fatalf("add %d id %d uid %x open %d", i, id, uid, at)
							}
							at = i
							observed[i].id = id
						}
					case server.IDPlayEntityMetadata:
						id, err := r.VarInt()
						if err != nil {
							t.Fatal(err)
						}
						for i := range rows {
							if id == 0 || id != observed[i].id {
								continue
							}
							if len(observed[i].fields) == 0 && at != i {
								t.Fatalf("first %s metadata outside pairing", rows[i].kind)
							}
							body, _ := r.Read(r.Remaining())
							observed[i].fields = append(observed[i].fields, fmt.Sprintf("%x", body))
						}
					case server.LatestVersion().IDs.PlayBundleDelimiter:
						if at >= 0 {
							observed[at].closed = true
							at = -1
						}
					}
				}
			}
			early := make([]receipt, len(rows))
			d.extra = []int32{server.LatestVersion().IDs.PlayBundleDelimiter}
			d.observe = receive(early)
			for i, row := range rows {
				d.command(fmt.Sprintf("summon %s %d -59 8 {Tags:[Cart%d],UUID:[I;47,88,17,%d],%s}", row.kind, 5+i*2, i, i+1, row.fields), "commands.summon.success")
				d.waitPlayerFrames("visible", 3)
			}
			d.command("data remove entity @e[tag=Cart4,limit=1] CustomName", "commands.data.entity.modified")
			d.command("data merge entity @e[tag=Cart0,limit=1] {CustomNameVisible:0b,Silent:0b}", "commands.data.entity.modified")
			d.waitPlayerFrames("visible", 4)
			q := compactSaveOpen(t, ctx, host.addr, 776, late)
			defer q.Close()
			later := make([]receipt, len(rows))
			observe := receive(later)
			var positioned, resident, pending bool
			see := func(p conformance.Packet) {
				observe(p)
				switch p.ID {
				case server.IDPlaySyncPos:
					x, y, z, ok := parseSyncPos(p.Data)
					if ok && x == 4.5 && y == -60 && z == 9.5 {
						positioned = true
						if err := q.Move(x, y, z, 180, 0, true); err != nil {
							t.Fatal(err)
						}
					}
				case server.IDPlayChunkData:
					r := protocol.NewPacketReader(p.Data)
					x, a := r.Int()
					z, b := r.Int()
					if a != nil || b != nil {
						t.Fatal("bad chunk header")
					}
					if x == 0 && z == 0 {
						pending = true
					}
				case server.IDPlayChunkBatchDone:
					if pending {
						resident, pending = true, false
					}
				case server.IDPlayForgetChunk:
					r := protocol.NewPacketReader(p.Data)
					pos, err := r.Long()
					if err != nil {
						t.Fatal(err)
					}
					if pos == 0 {
						pending, resident = false, false
					}
				}
			}
			defer func() {
				if t.Failed() {
					t.Logf("position %v column %v pending %v receipts %v", positioned, resident, pending, later)
				}
			}()
			// Cross the section boundary while keeping all initial bundles.
			if err := q.Command("tp @s 4.5 -60 9.5 180 0"); err != nil {
				t.Fatal(err)
			}
			for _, p := range q.InitialPackets() {
				see(p)
			}
			paired := func() bool {
				if !positioned || !resident {
					return false
				}
				for _, entry := range later {
					if !entry.closed {
						return false
					}
				}
				return true
			}
			if !paired() {
				waitNoteUsePacket(t, ctx, q, "five named vehicles", func(p conformance.Packet) bool { see(p); return paired() })
			}
			noteUseFence(t, ctx, q, "vehicles-seen", see)
			d.waitPlayerFrames("visible", 3)
			for i, row := range rows {
				want := []string{row.first, row.first}
				switch row.kind {
				case "minecart":
					want = append(want, "020600ff")
				case "oak_boat":
					want = append(want, "030800040800ff")
				}
				a, b := early[i], later[i]
				if a.id <= 0 || a.id != b.id || !a.closed || !b.closed || !slices.Equal(a.fields, want) || !slices.Equal(b.fields, []string{row.late}) {
					t.Fatalf("%s first viewer %v want %v, late viewer %v want %s", row.kind, a, want, b, row.late)
				}
			}
		})
	}
}

// A vehicle can rename and change visibility on the same frame as
// its silent flag, gravity and display. Pin the whole ordered list.
func TestVehicleNamesParity(t *testing.T) {
	var vanilla [][]any
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		const clock = "visible"
		d.command("scoreboard objectives add "+clock+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		d.waitForPlayerClock(clock)
		check := cartReplyCheck(t, d, &vanilla)
		for i, kind := range []string{"minecart", "chest_minecart", "hopper_minecart", "tnt_minecart", "furnace_minecart", "spawner_minecart", "command_block_minecart", "oak_boat"} {
			tag := fmt.Sprintf("C%d", i)
			sel := "@e[tag=" + tag + ",limit=1]"
			var id int32
			var fields []string
			d.observe = func(p conformance.Packet) {
				r := protocol.NewPacketReader(p.Data)
				switch p.ID {
				case server.IDPlaySpawnEntity:
					n, a := r.VarInt()
					_, b := r.UUID()
					typ, c := r.VarInt()
					if a != nil || b != nil || c != nil {
						t.Fatal("spawn header")
					}
					if typ == mustEType(t, kind) {
						if id != 0 || n <= 0 {
							t.Fatalf("extra %s id %d", tag, n)
						}
						id = n
					}
				case server.IDPlayEntityMetadata:
					n, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					if n != id || id == 0 {
						return
					}
					body, _ := r.Read(r.Remaining())
					fields = append(fields, fmt.Sprintf("%x", body))
				}
			}
			check(fmt.Sprintf("summon %s 5 -60 8 {Tags:[%s],UUID:[I;22,201,12,%d],Silent:1b,NoGravity:1b}", kind, tag, i), "commands.summon.success")
			d.waitPlayerFrames(clock, 3)
			if id <= 0 || !slices.Equal(fields, []string{"040801050801ff", "040801050801ff"}) {
				t.Fatalf("%s pairing %d metadata %v", kind, id, fields)
			}
			for j, tc := range []struct{ edit, cart, boat string }{
				{`{Silent:0b,NoGravity:0b}`, "040800050800ff", "040800050800ff"},
				{`{Silent:1b}`, "040801ff", "040801ff"},
				{`{NoGravity:1b}`, "050801ff", "050801ff"},
				{`{CustomName:"Cart",CustomNameVisible:1b,DisplayState:{Name:gravel},DisplayOffset:7,Silent:0b,NoGravity:0b}`, "020601080004436172740308010408000508000b0f7c0c0107ff", "02060108000443617274030801040800050800ff"},
				{`{Silent:1b,CustomName:"Frost",DisplayState:{Name:oak_stairs},NoGravity:1b}`, "02060108000546726f73740408010508010b0fce1eff", "02060108000546726f7374040801050801ff"},
				{`{CustomNameVisible:0b,DisplayOffset:11}`, "0308000c010bff", "030800ff"},
				{`{DisplayOffset:11}`, "", ""},
				{`{NoGravity:0b,Silent:0b,DisplayState:{Name:air},DisplayOffset:6}`, "0408000508000b0f000c0106ff", "040800050800ff"},
			} {
				fields = nil
				key := "commands.data.entity.modified"
				if j == 6 && kind != "oak_boat" {
					key = "commands.data.merge.failed"
				}
				check("data merge entity "+sel+" "+tc.edit, key)
				d.waitPlayerFrames(clock, 3)
				check("data get entity "+sel, "commands.data.entity.query")
				body := tc.cart
				if kind == "oak_boat" {
					body = tc.boat
				}
				var want []string
				if body != "" {
					want = []string{body}
				}
				if !slices.Equal(fields, want) {
					t.Fatalf("%s %s metadata %q want %q", kind, tc.edit, fields, want)
				}
			}
			d.observe = nil
		}
	})
}

// The encoded name and the command's textual NBT preserve the
// content and style order inside the nested components.
func TestVehicleNameStylesParity(t *testing.T) {
	var vanilla [][]any
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		const clock = "style"
		d.command("scoreboard objectives add "+clock+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		d.waitForPlayerClock(clock)
		check := cartReplyCheck(t, d, &vanilla)
		for i, tc := range []struct{ name, body string }{
			{`{text:"Action",bold:1b,color:red}`, "0206010a080005636f6c6f720003726564080004746578740006416374696f6e010004626f6c640100030801050801ff"},
			{`{text:"Tag",italic:1b,bold:0b,strikethrough:1b,obfuscated:0b,underlined:1b,extra:[{text:"two",bold:1b}]}`, "0206010a09000565787472610a0000000108000474657874000374776f010004626f6c64010001000a756e6465726c696e656401080004746578740003546167010004626f6c640001000d737472696b657468726f756768010100066974616c69630101000a6f6266757363617465640000030801050801ff"},
			{`{extra:["one","TWO"],underlined:0b,color:blue,text:"A",strikethrough:0b,bold:1b,italic:0b,obfuscated:1b}`, "0206010a080005636f6c6f720004626c75650900056578747261080000000200036f6e65000354574f01000a756e6465726c696e65640008000474657874000141010004626f6c640101000d737472696b657468726f756768000100066974616c69630001000a6f6266757363617465640100030801050801ff"},
			{`{translate:"block.minecraft.stone",bold:1b,strikethrough:1b,extra:["!"],underlined:1b}`, "0206010a0900056578747261080000000100012101000a756e6465726c696e656401010004626f6c640101000d737472696b657468726f756768010800097472616e736c6174650015626c6f636b2e6d696e6563726166742e73746f6e6500030801050801ff"},
			{`{text:"Plain"}`, "020601080005506c61696e030801050801ff"},
			{`"Unstyled"`, "020601080008556e7374796c6564030801050801ff"},
			{`""`, "020601080000030801050801ff"},
			{`{text:"𐐀",italic:1b,font:"minecraft:default",underlined:1b,insertion:"seat",color:"dark_aqua"}`, "0206010a080005636f6c6f7200096461726b5f6171756101000a756e6465726c696e656401080009696e73657274696f6e000473656174080004746578740006eda081edb0800100066974616c696301080004666f6e7400116d696e6563726166743a64656661756c7400030801050801ff"},
		} {
			tag := fmt.Sprintf("N%d", i)
			var id int32
			var frames []string
			d.observe = func(p conformance.Packet) {
				switch p.ID {
				case server.IDPlaySpawnEntity:
					sp, ok := dfDecodeSpawn(p.Data)
					if !ok {
						t.Fatal("malformed spawn")
					}
					if sp.typ == mustEType(t, "oak_boat") {
						if id != 0 || sp.eid <= 0 {
							t.Fatal("unexpected boat", sp.eid)
						}
						id = sp.eid
					}
				case server.IDPlayEntityMetadata:
					r := protocol.NewPacketReader(p.Data)
					n, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					if n == id && n > 0 {
						frames = append(frames, fmt.Sprintf("%x", p.Data[len(p.Data)-r.Remaining():]))
					}
				}
			}
			check(fmt.Sprintf("summon oak_boat 5 -60 8 {CustomName:%s,Tags:[%s],CustomNameVisible:1b,NoGravity:1b,UUID:[I;92,12,51,%d]}", tc.name, tag, i), "commands.summon.success")
			d.waitPlayerFrames(clock, 3)
			check("data get entity @e[tag="+tag+",limit=1] CustomName", "commands.data.entity.query")
			if !slices.Equal(frames, []string{tc.body, tc.body}) {
				t.Fatalf("name %s got %v want %s twice", tc.name, frames, tc.body)
			}
			d.observe = nil
		}
	})
}
