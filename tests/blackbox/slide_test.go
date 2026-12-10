package blackbox

import (
	"context"
	"fmt"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
)

// Observe the actual progression packet while the player slides along
// the honey face on a qualifying world tick.
func TestSlideDownBlockParity(t *testing.T) {
	const advancement = "minecraft:adventure/honey_block_slide"
	const criterion = "honey_block_slide"
	targets := requireBlackboxFiles(t, nil, map[string]string{
		"ops.json": opsJSONFor("Slider"),
	}, nil)
	defer targets.cleanup()

	run := func(addr string) *advFlush {
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		actor := compactSaveOpen(t, ctx, addr, 776, "Slider")
		defer actor.Close()
		f := &advFlush{defs: map[string][]byte{}, prog: map[string]map[string]bool{}, removed: map[string]bool{}}
		observe := func(p conformance.Packet) {
			if p.ID == server.IDPlayUpdateAdvance {
				decodeUpdateAdv(t, p.Data, f)
			}
		}
		for _, p := range actor.InitialPackets() {
			observe(p)
		}
		receipt := func(command, key string) []any {
			t.Helper()
			if err := actor.Command(command); err != nil {
				t.Fatal(err)
			}
			var args []any
			if _, err := actor.WaitPacket(ctx, func(p conformance.Packet) bool {
				observe(p)
				if p.ID != server.IDPlaySystemChatCB {
					return false
				}
				if compactSaveLiteralToken(p, key) {
					return true
				}
				translation, values, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
				if ok && translation == key {
					args = values
					return true
				}
				return false
			}); err != nil {
				t.Fatalf("%q receipt %q: %v", command, key, err)
			}
			return args
		}
		age := func() int64 {
			t.Helper()
			args := receipt("time query gametime", "commands.time.query.gametime")
			if len(args) == 1 {
				if n, ok := args[0].(int64); ok {
					return n
				}
			}
			t.Fatalf("game time receipt %v", args)
			return 0
		}
		receipt("tick freeze", "commands.tick.status.frozen")
		phase := age()
		if delta := (20 - phase%20) % 20; delta != 0 {
			receipt(fmt.Sprintf("tick step %d", delta), "commands.tick.step.success")
			phase += delta
			for age() < phase {
				time.Sleep(10 * time.Millisecond)
			}
		}
		if got := age(); got != phase {
			t.Fatalf("game time %d, want slide phase %d", got, phase)
		}
		receipt("tp @s 5.24 -58.5 -10.5", "commands.teleport.success.location.single")
		receipt(`execute positioned 5.24 -58.5 -10.5 if entity @s[distance=..0.000001] run tellraw @s "slide-position-ready"`, "slide-position-ready")
		receipt("fill 4 -64 -11 4 -58 -10 minecraft:honey_block", "commands.fill.success")
		if !f.prog[advancement][criterion] {
			if _, err := actor.WaitPacket(ctx, func(p conformance.Packet) bool {
				observe(p)
				return f.prog[advancement][criterion]
			}); err != nil {
				t.Fatalf("no %s advancement packet on world tick %d: %v", criterion, phase, err)
			}
		}
		if got := age(); got != phase {
			t.Fatalf("slide advanced world time to %d from %d", got, phase)
		}
		return f
	}
	want := run(targets.vanilla)
	got := run(targets.mcgo)
	if diffs := diffAdvFlush(want, got); len(diffs) > 0 {
		t.Fatalf("slide_down_block parity: %d diffs\n%s", len(diffs), joinLines(diffs))
	}
}
