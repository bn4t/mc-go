package blackbox

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"mc-go/internal/world"
)

func TestAnvilDefaultHoverNameWireParity(t *testing.T) {
	const name = "AnvilHoverWire"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "3", "simulation-distance": "3"},
		map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			c, pr, pw := joinPlayQuietView(t, target.addr, name, 3)
			defer c.Close()
			awaitPlayReadyBlackbox(t, target.name, c, pr, pw)
			d := &clickDriver{t: t, name: target.name, sink: newUseClient(pr, pw, true), pw: pw,
				snap: clickSnap{carried: "-", menu: map[int32]string{}, p0: map[int32]string{}}}
			for i, command := range []string{
				"tp @s 6 -60 2 0 0",
				"setblock 8 -61 0 minecraft:anvil",
				"item replace entity @s hotbar.0 with minecraft:iron_pickaxe",
			} {
				sendCommand(t, pw, command)
				if !digSentinel(t, pw, d.sink, fmt.Sprintf("HOVER_READY%d", i), 10*time.Second) {
					t.Fatalf("no setup receipt for %q", command)
				}
			}
			d.reopen(8, -61, 0, 1, "open anvil")
			if got := judgeUse(d.opened); !got.open || got.menu != 8 {
				t.Fatalf("anvil failed to open: %+v", got)
			}
			pick := fmt.Sprintf("%d#1", world.ItemIDs["iron_pickaxe"])
			d.awaitSnapshot("opening pickaxe", func(snap clickSnap) bool { return d.state == 1 && snap.menu[30] == pick && snap.carried == "-" })
			d.click("select pickaxe", 30, 0, 0, false, false, 30)
			d.awaitSnapshot("select pickaxe", func(snap clickSnap) bool { return d.state == 2 && snap.menu[30] == "-" && snap.carried == pick })
			d.click("insert pickaxe", 0, 0, 0, false, false, 0)
			d.awaitSnapshot("insert pickaxe", func(snap clickSnap) bool { return d.state == 3 && snap.menu[0] == pick && snap.carried == "-" })
			if d.snap.menu[0] == "-" || d.snap.menu[2] != "-" || d.cost != 0 {
				t.Fatalf("initial input=%q result=%q cost=%d", d.snap.menu[0], d.snap.menu[2], d.cost)
			}
			d.rename("default hover name", "Iron Pickaxe")
			if !digSentinel(t, pw, d.sink, "HOVER_DEFAULT", 10*time.Second) {
				t.Fatal("no receipt after default name")
			}
			d.fold()
			if d.state != 3 {
				t.Fatalf("default name consumed revision %d", d.state)
			}
			if d.snap.menu[2] != "-" || d.cost != 0 {
				t.Fatalf("default hover name changed result=%q cost=%d", d.snap.menu[2], d.cost)
			}
			d.rename("custom name", "Field Pickaxe")
			d.awaitSnapshot("custom name", func(snap clickSnap) bool {
				return d.state == 4 && strings.Contains(snap.menu[2], "Field Pickaxe") && d.cost == 1
			})
			if !strings.Contains(d.snap.menu[2], "Field Pickaxe") || d.cost != 1 {
				t.Fatalf("custom name result=%q cost=%d", d.snap.menu[2], d.cost)
			}
			d.rename("back to default", "Iron Pickaxe")
			d.awaitSnapshot("back to default", func(snap clickSnap) bool { return d.state == 5 && snap.menu[2] == "-" && d.cost == 0 })
			if d.snap.menu[2] != "-" || d.cost != 0 || d.sawClose {
				t.Fatalf("reverting the preview left result=%q cost=%d closed=%v", d.snap.menu[2], d.cost, d.sawClose)
			}
		})
	}
}
