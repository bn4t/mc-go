package blackbox

import (
	"fmt"
	"strings"
	"testing"
	"time"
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
			d.click("select pickaxe", 30, 0, 0, false, false)
			d.click("insert pickaxe", 0, 0, 0, false, false)
			if d.snap.menu[0] == "-" || d.snap.menu[2] != "-" || d.cost != 0 {
				t.Fatalf("initial input=%q result=%q cost=%d", d.snap.menu[0], d.snap.menu[2], d.cost)
			}
			d.rename("default hover name", "Iron Pickaxe")
			if d.snap.menu[2] != "-" || d.cost != 0 {
				t.Fatalf("default hover name changed result=%q cost=%d", d.snap.menu[2], d.cost)
			}
			d.rename("custom name", "Field Pickaxe")
			if !strings.Contains(d.snap.menu[2], "Field Pickaxe") || d.cost != 1 {
				t.Fatalf("custom name result=%q cost=%d", d.snap.menu[2], d.cost)
			}
			d.rename("back to default", "Iron Pickaxe")
			if d.snap.menu[2] != "-" || d.cost != 0 || d.sawClose {
				t.Fatalf("reverting the preview left result=%q cost=%d closed=%v", d.snap.menu[2], d.cost, d.sawClose)
			}
		})
	}
}
