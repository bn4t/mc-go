package blackbox

import (
	"bytes"
	"fmt"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestFurnaceOutputAwardsParity(t *testing.T) {
	names := []string{"FOPV", "FOPM", "FOSV", "FOSM", "FOAV", "FOAM", "FOHV", "FOHM", "FOOV", "FOOM"}
	tg := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": opsJSONFor(names...)}, nil)
	defer tg.cleanup()
	for n, mode := range []int32{0, 1, 6, 2, 40} {
		t.Run(fmt.Sprint(mode), func(t *testing.T) {
			run := func(addr, name string) string {
				d := newClickDriverAt(t, addr, name, "minecraft:furnace", 14, [][2]string{{"hotbar.0", "minecraft:diamond 1"}}, nil, true)
				// A quiet interval after a swap can precede the answer on a
				// busy server. Keep every packet through a numbered reply sent
				// after the command or click, including on a frozen tick.
				d.clickQuery = 1
				command := func(cmd string) {
					sendCommand(t, d.pw, cmd)
					d.awaitClickQuery(cmd, func(packets []usePkt) {
						d.foldPkts(packets)
						for _, p := range packets {
							if p.id == server.IDPlaySystemChatCB {
								t.Logf("%s command %s: %s", name, cmd, chatTextBlackbox(t, p.data))
							}
						}
					})
				}
				command("tick freeze")
				x := d.stationX
				command(fmt.Sprintf("item replace block %d -61 0 container.0 with minecraft:diamond_ore 2", x))
				command(fmt.Sprintf("item replace block %d -61 0 container.1 with minecraft:coal 1", x))
				command("recipe take @s minecraft:diamond_from_smelting_diamond_ore")
				sendCommand(t, d.pw, "tick sprint 410")
				report := false
				deadline := time.Now().Add(30 * time.Second)
				for time.Now().Before(deadline) && !report {
					time.Sleep(50 * time.Millisecond)
					packets := d.sink.take()
					d.foldPkts(packets)
					for _, p := range packets {
						if bytes.Contains(p.data, []byte("commands.tick.sprint.report")) {
							report = true
						}
					}
				}
				if !report {
					t.Fatal("missing furnace sprint completion")
				}
				d.click("resync-cooked", 3, 0, 0, false, true)
				t.Logf("%s cooked slots=%v state=%d", name, d.snap.menu, d.state)
				if d.snap.menu[2] != "926#2" || d.snap.menu[30] != "926#1" {
					t.Fatalf("%s starting stock %v", name, d.snap.menu)
				}
				if mode == 6 {
					d.click("seed", 30, 0, 0, false, false)
				}
				var b protocol.Buffer
				b.VarInt(d.win)
				b.VarInt(d.state)
				slot := int16(2)
				button := byte(1)
				if mode == 1 {
					button = 0
				}
				if mode == 2 {
					button = 1
				}
				if mode == 40 {
					button = 40
				}
				if mode == 6 {
					slot = 3
					button = 0
				}
				b.Short(slot)
				b.Byte(button)
				wireMode := mode
				if mode == 2 || mode == 40 {
					wireMode = 2
				}
				b.VarInt(wireMode)
				b.VarInt(0)
				b.VarInt(0)
				if err := d.pw.WritePacket(server.IDPlayClickContainerSB, b.Bytes()); err != nil {
					t.Fatal(err)
				}
				var award []byte
				total := int32(-1)
				totalXP := func(body []byte) int32 {
					t.Helper()
					r := protocol.NewPacketReader(body)
					_, a := r.Float()
					_, b := r.VarInt()
					value, c := r.VarInt()
					if a != nil || b != nil || c != nil || r.Remaining() != 0 {
						t.Fatalf("%s experience packet %x", name, body)
					}
					return value
				}
				d.awaitClickQuery("take-output", func(packets []usePkt) {
					d.foldPkts(packets)
					for _, p := range packets {
						if p.id == server.IDPlaySetExperience {
							total = totalXP(p.data)
						}
						if p.id == server.IDPlayRecipeBookAdd {
							award = append(award, p.data...)
						}
					}
				})
				if got := fmt.Sprintf("%x", award); got != "01ba03020a01046901059e0701000004ea02c8013f8000002406010102690300" {
					t.Errorf("%s smelting recipe grant %s", name, got)
				}
				wantOutput := "-"
				if mode == 0 {
					wantOutput = "926#1"
				}
				if d.snap.menu[2] != wantOutput {
					t.Errorf("%s output %s want %s", name, d.snap.menu[2], wantOutput)
				}
				// Orbs spawn at the player's feet. Resume ticks to collect the complete
				// two-smelt ledger even when the first right-click takes only one item.
				sendCommand(t, d.pw, "tick unfreeze")
				deadline = time.Now().Add(4 * time.Second)
				for time.Now().Before(deadline) && total < 2 {
					time.Sleep(50 * time.Millisecond)
					for _, p := range d.sink.take() {
						if p.id == server.IDPlaySetExperience {
							total = totalXP(p.data)
						}
					}
				}
				if total != 2 {
					t.Errorf("output take XP=%d want 2", total)
				}
				command("tick freeze")
				var request protocol.Buffer
				request.VarInt(1)
				if err := d.pw.WritePacket(server.IDPlayClientStatusSB, request.Bytes()); err != nil {
					t.Fatal(err)
				}
				crafted := int32(0)
				sawStats := false
				d.awaitClickQuery("furnace-stat", func(packets []usePkt) {
					for _, p := range packets {
						if p.id == 0x03 {
							if sawStats {
								t.Fatalf("%s duplicate statistics", name)
							}
							sawStats = true
							r := protocol.NewPacketReader(p.data)
							n, err := r.VarInt()
							if err != nil || n < 0 || n > int32(r.Remaining()/3) {
								t.Fatalf("%s statistics count %x", name, p.data)
							}
							for j := int32(0); j < n; j++ {
								cat, a := r.VarInt()
								id, b := r.VarInt()
								value, c := r.VarInt()
								if a != nil || b != nil || c != nil {
									t.Fatalf("%s statistic %d of %d", name, j, n)
								}
								if cat == 1 && id == 926 {
									crafted = value
								}
							}
							if r.Remaining() != 0 {
								t.Fatalf("%s trailing statistics bytes %x", name, p.data)
							}
						}
					}
				})
				if !sawStats {
					t.Fatalf("%s did not receive statistics", name)
				}
				expected := int32(2)
				if mode == 0 {
					expected = 1
				}
				if mode == 2 || mode == 40 {
					expected = 0
				}
				if crafted != expected {
					t.Errorf("%s crafted stat=%d want %d", name, crafted, expected)
				}
				sendCommand(t, d.pw, "tick unfreeze")
				if !digSentinel(t, d.pw, d.sink, "FURNACE-RUNNING", 10*time.Second) {
					t.Fatal("unfreeze barrier")
				}
				return fmt.Sprintf("recipe=%x xp=%d crafted=%d menu=%v cursor=%s", award, total, crafted, d.snap.menu, d.snap.carried)
			}
			want := run(tg.vanilla, names[n*2])
			got := run(tg.mcgo, names[n*2+1])
			t.Logf("vanilla %s; mcgo %s", want, got)
			if want != got {
				t.Error("furnace output awards differ")
			}
		})
	}
}
