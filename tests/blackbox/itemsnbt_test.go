package blackbox

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestItemSNBTParity pins the item-modifier grammar: every reply the
// real server gives for an `item modify` modifier that is not a working
// loot function, compared component for component. The cases come from
// twenty-two differential rounds against the live 26.2 server, each
// probing the error the parser raises first and the exact cursor it
// points at: which token a failure names, whether an overflow echoes
// stripped digits, where a bad zero or separator wants its fix. What is
// not here is the one thing the rounds showed mc-go cannot do yet: a
// modifier that parses but must then run, `{function:"minecraft:set_count",
// count:2}`, which the real server applies to the stack and mc-go only
// accepts. Everything else the rounds tried now matches, including the
// twenty-nine cases this suite shares with TestItemCommandParity's own
// script, which stay there and are not repeated.
//
// Each block resets the probed slot first, so blocks do not see each
// other: the only block that depends on the slot's contents is round 4's
// empty-slot window, kept verbatim with its restore.
func TestItemSNBTParity(t *testing.T) {
	const probe = "ItemSNBTParity"
	tg := requireBlackboxFiles(t, nil, map[string]string{
		"ops.json": opsJSONFor(probe),
	}, nil)
	defer tg.cleanup()
	defer func() {
		if t.Failed() {
			vanillaLogTail(t)
		}
	}()

	want := runItemSNBTScript(t, tg.vanilla, probe)
	got := runItemSNBTScript(t, tg.mcgo, probe)
	for i := range itemSNBTScript {
		if want[i] == got[i] {
			continue
		}
		t.Errorf("%q: mc-go and vanilla disagree\n  vanilla: %s\n  mc-go:   %s",
			itemSNBTScript[i], want[i], got[i])
	}
}

// itemSlot is the scripted player the SNBT cases replace slots on —
// the same name on both servers so the reply text matches.
const itemSlot = "@s"

// itemSNBTScript is every case, in order, run against both servers. It
// opens with the chest two replace cases write into.
var itemSNBTScript = []string{
	"setblock 2 -60 2 minecraft:chest",

	// Round 1: replace edges and the first modify probes.
	"item replace entity " + itemSlot + " hotbar.0 with minecraft:stone 30",
	"item replace block 7 -60 7 container.0 with minecraft:iron_pickaxe 4",
	"item replace block 2 -60 2 container.0 with minecraft:air 99",
	"item modify entity " + itemSlot + " hotbar.0 STONE",
	"item modify entity " + itemSlot + " hotbar.0 Foo",
	"item modify entity " + itemSlot + " hotbar.0 foo:BAR",
	"item modify entity " + itemSlot + " hotbar.0 foO:bar",
	"item modify entity " + itemSlot + " hotbar.0 :foo",
	"item modify entity " + itemSlot + " hotbar.0 minecraft:",
	"item modify entity " + itemSlot + " hotbar.0 {}",
	"item modify entity " + itemSlot + " hotbar.0 []",
	"item modify entity " + itemSlot + " hotbar.0 [{}]",
	"item modify entity " + itemSlot + " hotbar.0 [1,2]",
	"item modify entity " + itemSlot + " hotbar.0 {foo}",
	"item modify entity " + itemSlot + " hotbar.0 {foo:bar}",
	"item modify entity " + itemSlot + " hotbar.0 {function:minecraft:x}",
	"item modify entity " + itemSlot + " hotbar.0 [{function:minecraft:x}]",
	"item modify entity " + itemSlot + " hotbar.0 [] extra",
	"item modify entity " + itemSlot + " hotbar.0 {foo:}",
	"item modify entity " + itemSlot + " hotbar.0 [1,",
	"item modify entity " + itemSlot + " hotbar.0 {a:1",
	"item modify entity " + itemSlot + " hotbar.0 {a:1]",
	"item modify entity " + itemSlot + " hotbar.0 [B;1,2]",
	"item modify entity " + itemSlot + " hotbar.0 [1,2,3]",
	"item modify entity " + itemSlot + " hotbar.0 [{},1]",
	"item modify entity " + itemSlot + " hotbar.0 [1,{}]",
	"item modify entity " + itemSlot + " hotbar.0 [{function:2}]",
	"item modify entity " + itemSlot + ` hotbar.0 [{function:"minecraft:set_count"}]`,
	"item modify entity " + itemSlot + " hotbar.0 [1.5D]",
	"item modify entity " + itemSlot + " hotbar.0 [1F]",
	"item modify entity " + itemSlot + " hotbar.0 [1f]",
	"item modify entity " + itemSlot + " hotbar.0 [1B]",
	"item modify entity " + itemSlot + " hotbar.0 [1S]",
	"item modify entity " + itemSlot + " hotbar.0 [2.]",
	"item modify entity " + itemSlot + " hotbar.0 [.5]",
	"item modify entity " + itemSlot + " hotbar.0 [true]",
	"item modify entity " + itemSlot + " hotbar.0 [false]",
	"item modify entity " + itemSlot + " hotbar.0 {a:'sq'}",
	"item modify entity " + itemSlot + " hotbar.0 {a:+1}",
	"item modify entity " + itemSlot + " hotbar.0 [1d]",
	"item modify entity " + itemSlot + " hotbar.0 [007]",
	"item modify entity " + itemSlot + " hotbar.0 [1e3]",
	"item modify entity " + itemSlot + ` hotbar.0 {a:"x\ny"}`,
	"item modify entity " + itemSlot + ` hotbar.0 {a:"x\\y"}`,
	"item modify entity " + itemSlot + " hotbar.0 [[1]]",
	"item modify entity " + itemSlot + " hotbar.0 {a:{}}",
	"item modify entity " + itemSlot + " hotbar.0 {a:[]}",
	"item modify entity " + itemSlot + " hotbar.0 {z:1,a:2}",
	"item modify entity " + itemSlot + " hotbar.0 {A:1,a:2}",
	"item modify entity " + itemSlot + " hotbar.0 [I;1,2]",
	"item modify entity " + itemSlot + " hotbar.0 [L;1,2]",
	"item modify entity " + itemSlot + ` hotbar.0 {a:{function:"minecraft:x"}}`,
	"item modify entity " + itemSlot + ` hotbar.0 [{function:"minecraft:x"},1]`,
	"item modify entity " + itemSlot + " hotbar.0 {a:}",
	"item modify entity " + itemSlot + " hotbar.0 [,]",
	"item modify entity " + itemSlot + ` hotbar.0 {a:"b}`,
	"item modify entity " + itemSlot + " hotbar.0 [X]",
	"item modify entity " + itemSlot + " hotbar.0 {function:{}}",
	"item modify entity " + itemSlot + " hotbar.0 [B;1.5]",
	"item modify entity " + itemSlot + " hotbar.0 [b;1]",
	"item modify entity " + itemSlot + " hotbar.0 [B;x]",
	"item modify entity " + itemSlot + " hotbar.0 [1X]",
	"item modify entity " + itemSlot + " hotbar.0 {a:1,",
	"item modify entity " + itemSlot + " hotbar.0 []x",
	"item modify entity " + itemSlot + " hotbar.0 {}y",

	// Round 2: the 21 round-1 diffs as regression plus probes pinning the
	// guesses (string/END trailers, typed edges, fresh vs post-comma
	// starts, key/value starts, zero forms, compound trailing).
	"item replace entity " + itemSlot + " hotbar.0 with minecraft:stone 30",
	"item modify entity " + itemSlot + " hotbar.0 [X",
	"item modify entity " + itemSlot + " hotbar.0 {a:b",
	"item modify entity " + itemSlot + ` hotbar.0 {a:"b"`,
	"item modify entity " + itemSlot + ` hotbar.0 {a:"b"!}`,
	"item modify entity " + itemSlot + " hotbar.0 {a:{}!}",
	"item modify entity " + itemSlot + " hotbar.0 [B;1",
	"item modify entity " + itemSlot + " hotbar.0 [B;+",
	"item modify entity " + itemSlot + " hotbar.0 [%]",
	"item modify entity " + itemSlot + " hotbar.0 [1,,2]",
	"item modify entity " + itemSlot + " hotbar.0 {,}",
	"item modify entity " + itemSlot + " hotbar.0 {",
	"item modify entity " + itemSlot + " hotbar.0 {a:,}",
	"item modify entity " + itemSlot + " hotbar.0 {a::}",
	"item modify entity " + itemSlot + " hotbar.0 [0]",
	"item modify entity " + itemSlot + " hotbar.0 {a:007}",
	"item modify entity " + itemSlot + " hotbar.0 [-abc]",
	"item modify entity " + itemSlot + " hotbar.0 {a:1}x",
	"item modify entity " + itemSlot + " hotbar.0 [B;+1]",
	"item modify entity " + itemSlot + " hotbar.0 {a:b!}",
	"item modify entity " + itemSlot + " hotbar.0 {a:1,}",
	"item modify entity " + itemSlot + " hotbar.0 [B;1,",
	"item modify entity " + itemSlot + " hotbar.0 [[",
	"item modify entity " + itemSlot + " hotbar.0 {a:[",
	"item modify entity " + itemSlot + " hotbar.0 [1,]",
	"item modify entity " + itemSlot + " hotbar.0 [1e]",
	"item modify entity " + itemSlot + " hotbar.0 [B;1s]",
	"item modify entity " + itemSlot + " hotbar.0 [00.5]",
	"item modify entity " + itemSlot + " hotbar.0 [1e999]",

	// Round 3: full regression over rounds 1-2 plus probes for the open
	// guesses (empty-value cursor by key length, typed suffix matrix,
	// exponent edges, lone signs, keyword prefixes, quoted/list trailers,
	// trailing commas in typed arrays).
	"item replace entity " + itemSlot + " hotbar.0 with minecraft:stone 30",
	"item modify entity " + itemSlot + " hotbar.0 {b:}",
	"item modify entity " + itemSlot + " hotbar.0 {ab:}",
	"item modify entity " + itemSlot + " hotbar.0 {abc:}",
	"item modify entity " + itemSlot + " hotbar.0 {abcd:}",
	"item modify entity " + itemSlot + " hotbar.0 [B;1b]",
	"item modify entity " + itemSlot + " hotbar.0 [B;1B]",
	"item modify entity " + itemSlot + " hotbar.0 [I;1s]",
	"item modify entity " + itemSlot + " hotbar.0 [L;1l]",
	"item modify entity " + itemSlot + " hotbar.0 [I;1b]",
	"item modify entity " + itemSlot + " hotbar.0 [B;1f]",
	"item modify entity " + itemSlot + " hotbar.0 [B;1e3]",
	"item modify entity " + itemSlot + " hotbar.0 [1e+]",
	"item modify entity " + itemSlot + " hotbar.0 [1e+X]",
	"item modify entity " + itemSlot + " hotbar.0 [1eX]",
	"item modify entity " + itemSlot + " hotbar.0 [1e-2]",
	"item modify entity " + itemSlot + " hotbar.0 [1E]",
	"item modify entity " + itemSlot + " hotbar.0 [-]",
	"item modify entity " + itemSlot + " hotbar.0 [+]",
	"item modify entity " + itemSlot + " hotbar.0 [.abc]",
	"item modify entity " + itemSlot + " hotbar.0 [+abc]",
	"item modify entity " + itemSlot + " hotbar.0 [trueX]",
	"item modify entity " + itemSlot + ` hotbar.0 ["b"`,
	"item modify entity " + itemSlot + " hotbar.0 [{}",
	"item modify entity " + itemSlot + " hotbar.0 {a:[]!}",
	"item modify entity " + itemSlot + " hotbar.0 [007.5]",
	"item modify entity " + itemSlot + " hotbar.0 [01e2]",
	"item modify entity " + itemSlot + " hotbar.0 [B;1,]",
	"item modify entity " + itemSlot + " hotbar.0 [B;-1]",
	"item modify entity " + itemSlot + " hotbar.0 [I;1,2,3]",

	// Round 4: regression on the round-3 fixes plus probes for the refined
	// guesses (int-array matrix, sign-word commits, exponent commits) and
	// the {foo:}/{a:} cursor with the slot empty vs holding stone.
	"item replace entity " + itemSlot + " hotbar.0 with minecraft:stone 30",
	// The same probes with the slot holding air instead of
	// stone: the replies do not depend on the contents.
	"item replace entity " + itemSlot + " hotbar.0 with minecraft:air 1",
	"item modify entity " + itemSlot + " hotbar.0 {foo:}",
	"item modify entity " + itemSlot + " hotbar.0 {a:}",
	"item modify entity " + itemSlot + " hotbar.0 {abc:}",
	"item replace entity " + itemSlot + " hotbar.0 with minecraft:stone 30",
	"item modify entity " + itemSlot + " hotbar.0 [-abc,1]",
	"item modify entity " + itemSlot + " hotbar.0 [1e,1]",
	"item modify entity " + itemSlot + " hotbar.0 [I;1f]",
	"item modify entity " + itemSlot + " hotbar.0 [I;1L]",
	"item modify entity " + itemSlot + " hotbar.0 [I;1.5]",
	"item modify entity " + itemSlot + " hotbar.0 [I;1e3]",
	"item modify entity " + itemSlot + " hotbar.0 [I;1i]",
	"item modify entity " + itemSlot + " hotbar.0 [L;1s]",
	"item modify entity " + itemSlot + " hotbar.0 [L;1f]",
	"item modify entity " + itemSlot + " hotbar.0 [B;1d]",
	"item modify entity " + itemSlot + " hotbar.0 [-5abc]",
	"item modify entity " + itemSlot + " hotbar.0 [.]",
	"item modify entity " + itemSlot + " hotbar.0 [+.5]",
	"item modify entity " + itemSlot + " hotbar.0 [1E+]",
	"item modify entity " + itemSlot + " hotbar.0 {a:-abc}",
	"item modify entity " + itemSlot + " hotbar.0 [-abc!]",
	"item modify entity " + itemSlot + " hotbar.0 [1.2.3]",

	// Round 5: regression plus probes for the long/int coercion matrix,
	// suffixed/exponent number trailers, and doubles at the end.
	"item replace entity " + itemSlot + " hotbar.0 with minecraft:stone 30",
	"item modify entity " + itemSlot + " hotbar.0 [L;1b]",
	"item modify entity " + itemSlot + " hotbar.0 [L;1i]",
	"item modify entity " + itemSlot + " hotbar.0 [B;1i]",
	"item modify entity " + itemSlot + " hotbar.0 [I;1x]",
	"item modify entity " + itemSlot + " hotbar.0 [I;1d]",
	"item modify entity " + itemSlot + " hotbar.0 [I;1B]",
	"item modify entity " + itemSlot + " hotbar.0 [I;1S]",
	"item modify entity " + itemSlot + " hotbar.0 [B;1S]",
	"item modify entity " + itemSlot + " hotbar.0 [1bX]",
	"item modify entity " + itemSlot + " hotbar.0 [1dX]",
	"item modify entity " + itemSlot + " hotbar.0 [1e3X]",
	"item modify entity " + itemSlot + " hotbar.0 [1.5",
	"item modify entity " + itemSlot + " hotbar.0 [1e3",
	"item modify entity " + itemSlot + " hotbar.0 [1.5e3",
	"item modify entity " + itemSlot + " hotbar.0 [B;1bX]",
	"item modify entity " + itemSlot + " hotbar.0 [L;1.5]",
	"item modify entity " + itemSlot + " hotbar.0 {a:1.2.3}",
	"item modify entity " + itemSlot + " hotbar.0 [1sX]",
	"item modify entity " + itemSlot + " hotbar.0 [1fX]",
	"item modify entity " + itemSlot + " hotbar.0 [1LX]",

	// Round 6: regression plus probes for short-at-end, double-with-suffix
	// words, and typed suffix at the end.
	"item replace entity " + itemSlot + " hotbar.0 with minecraft:stone 30",
	"item modify entity " + itemSlot + " hotbar.0 [1s",
	"item modify entity " + itemSlot + " hotbar.0 [1b",
	"item modify entity " + itemSlot + " hotbar.0 [1SX]",
	"item modify entity " + itemSlot + " hotbar.0 {a:1s!}",
	"item modify entity " + itemSlot + " hotbar.0 [B;1b",
	"item modify entity " + itemSlot + " hotbar.0 [L;1B]",
	"item modify entity " + itemSlot + " hotbar.0 [L;1I]",
	"item modify entity " + itemSlot + " hotbar.0 [B;1I]",
	"item modify entity " + itemSlot + " hotbar.0 [1.5s]",
	"item modify entity " + itemSlot + " hotbar.0 [1e3s]",
	"item modify entity " + itemSlot + " hotbar.0 [1.5b]",
	"item modify entity " + itemSlot + " hotbar.0 [I;1sX]",
	"item modify entity " + itemSlot + " hotbar.0 {a:1e3!}",
	"item modify entity " + itemSlot + " hotbar.0 {a:1.5!}",
	"item modify entity " + itemSlot + " hotbar.0 [true!]",
	"item modify entity " + itemSlot + " hotbar.0 [1S",
	"item modify entity " + itemSlot + " hotbar.0 [1f",
	"item modify entity " + itemSlot + " hotbar.0 [1L",

	// Round 7: regression plus probes for exponent-with-suffix doubles,
	// long/int suffixed trailers, and double-with-long words.
	"item replace entity " + itemSlot + " hotbar.0 with minecraft:stone 30",
	"item modify entity " + itemSlot + " hotbar.0 [1e3f]",
	"item modify entity " + itemSlot + " hotbar.0 [1e3d]",
	"item modify entity " + itemSlot + " hotbar.0 [1.5f]",
	"item modify entity " + itemSlot + " hotbar.0 [L;1sX]",
	"item modify entity " + itemSlot + " hotbar.0 [L;1lX]",
	"item modify entity " + itemSlot + " hotbar.0 [I;1bX]",
	"item modify entity " + itemSlot + " hotbar.0 [I;1iX]",
	"item modify entity " + itemSlot + " hotbar.0 [1.5L]",
	"item modify entity " + itemSlot + " hotbar.0 [I;1s,2]",
	"item modify entity " + itemSlot + " hotbar.0 [B;1b,2b]",
	"item modify entity " + itemSlot + " hotbar.0 [1E3F]",
	"item modify entity " + itemSlot + " hotbar.0 [1.5E3D]",

	// Round 8: open guesses left in snbt.go - overflowing elements,
	// post-suffix junk, exponent-with-suffix, sign/dot non-numbers,
	// lowercase array markers, dotted-double re-entry, and trailers
	// after a nested compound or list.
	"item replace entity " + itemSlot + " hotbar.0 with minecraft:stone 30",
	"item modify entity " + itemSlot + " hotbar.0 [B;99999999999999999999999]",
	"item modify entity " + itemSlot + " hotbar.0 [I;99999999999999999999999]",
	"item modify entity " + itemSlot + " hotbar.0 [L;99999999999999999999999]",
	"item modify entity " + itemSlot + " hotbar.0 [99999999999999999999999]",
	"item modify entity " + itemSlot + " hotbar.0 [B;1bb]",
	"item modify entity " + itemSlot + " hotbar.0 [1ef]",
	"item modify entity " + itemSlot + " hotbar.0 [-.5]",
	"item modify entity " + itemSlot + " hotbar.0 [-.x]",
	"item modify entity " + itemSlot + " hotbar.0 [-.]",
	"item modify entity " + itemSlot + " hotbar.0 [+.]",
	"item modify entity " + itemSlot + " hotbar.0 [i;1]",
	"item modify entity " + itemSlot + " hotbar.0 [B;0x1]",
	"item modify entity " + itemSlot + " hotbar.0 [1..5]",
	"item modify entity " + itemSlot + " hotbar.0 [[1]X]",
	"item modify entity " + itemSlot + " hotbar.0 [{a:1}X]",

	// Round 9: int widths (32-bit boundaries, byte/short/long ranges),
	// overflow value echoes, hex scope beyond byte arrays, bare-e with a
	// sign before a suffix, dot re-entry edges, and Model-C sign/dot
	// edges from round 8.
	"item replace entity " + itemSlot + " hotbar.0 with minecraft:stone 30",
	"item modify entity " + itemSlot + " hotbar.0 [2147483647]",
	"item modify entity " + itemSlot + " hotbar.0 [2147483648]",
	"item modify entity " + itemSlot + " hotbar.0 [9999999999]",
	"item modify entity " + itemSlot + " hotbar.0 [-2147483649]",
	"item modify entity " + itemSlot + " hotbar.0 [09999999999999999999999]",
	"item modify entity " + itemSlot + " hotbar.0 [127b]",
	"item modify entity " + itemSlot + " hotbar.0 [128b]",
	"item modify entity " + itemSlot + " hotbar.0 [1000b]",
	"item modify entity " + itemSlot + " hotbar.0 [32767s]",
	"item modify entity " + itemSlot + " hotbar.0 [32768s]",
	"item modify entity " + itemSlot + " hotbar.0 [99999999999999999999999,1]",
	"item modify entity " + itemSlot + " hotbar.0 [B;+99999999999999999999999]",
	"item modify entity " + itemSlot + " hotbar.0 [B;127]",
	"item modify entity " + itemSlot + " hotbar.0 [B;128]",
	"item modify entity " + itemSlot + " hotbar.0 [B;255]",
	"item modify entity " + itemSlot + " hotbar.0 [B;256]",
	"item modify entity " + itemSlot + " hotbar.0 [B;-129]",
	"item modify entity " + itemSlot + " hotbar.0 [I;2147483647]",
	"item modify entity " + itemSlot + " hotbar.0 [I;2147483648]",
	"item modify entity " + itemSlot + " hotbar.0 [L;9223372036854775807]",
	"item modify entity " + itemSlot + " hotbar.0 [L;9223372036854775808]",
	"item modify entity " + itemSlot + " hotbar.0 [I;0x10]",
	"item modify entity " + itemSlot + " hotbar.0 [L;0x10]",
	"item modify entity " + itemSlot + " hotbar.0 [B;0xFF]",
	"item modify entity " + itemSlot + " hotbar.0 [B;0X1]",
	"item modify entity " + itemSlot + " hotbar.0 [B;-0x1]",
	"item modify entity " + itemSlot + " hotbar.0 [B;0x]",
	"item modify entity " + itemSlot + " hotbar.0 [B;0xFFFFFFFFFFFFFFFFFF]",
	"item modify entity " + itemSlot + " hotbar.0 [0x10]",
	"item modify entity " + itemSlot + " hotbar.0 [1e+f]",
	"item modify entity " + itemSlot + " hotbar.0 [1E-f]",
	"item modify entity " + itemSlot + " hotbar.0 [1.+5]",
	"item modify entity " + itemSlot + " hotbar.0 [1.e5]",
	"item modify entity " + itemSlot + " hotbar.0 [1e3.5]",
	"item modify entity " + itemSlot + " hotbar.0 [-5.x]",
	"item modify entity " + itemSlot + " hotbar.0 [..x]",
	"item modify entity " + itemSlot + " hotbar.0 [-..x]",
	"item modify entity " + itemSlot + " hotbar.0 [-.!]",

	// Round 10: int32 edges, the short b|B anomaly's shape, byte message
	// signs, I/L sign-strip confirms, hex widths and casts, hex/suffix
	// interaction, hex miscellany, empty-fraction suffix edges, and
	// Model-C digit edges.
	"item replace entity " + itemSlot + " hotbar.0 with minecraft:stone 30",
	"item modify entity " + itemSlot + " hotbar.0 [-2147483648]",
	"item modify entity " + itemSlot + " hotbar.0 [+2147483648]",
	"item modify entity " + itemSlot + " hotbar.0 [1s]",
	"item modify entity " + itemSlot + " hotbar.0 [127s]",
	"item modify entity " + itemSlot + " hotbar.0 [128s]",
	"item modify entity " + itemSlot + " hotbar.0 [200s]",
	"item modify entity " + itemSlot + " hotbar.0 [-128s]",
	"item modify entity " + itemSlot + " hotbar.0 [-129s]",
	"item modify entity " + itemSlot + " hotbar.0 [-129b]",
	"item modify entity " + itemSlot + " hotbar.0 [32768s,1]",
	"item modify entity " + itemSlot + " hotbar.0 [32768sX]",
	"item modify entity " + itemSlot + " hotbar.0 [32768S]",
	"item modify entity " + itemSlot + " hotbar.0 [9999999999s]",
	"item modify entity " + itemSlot + " hotbar.0 [99999999999999999999999s]",
	"item modify entity " + itemSlot + " hotbar.0 [99999999999999999999999L]",
	"item modify entity " + itemSlot + " hotbar.0 [-32768s]",
	"item modify entity " + itemSlot + " hotbar.0 [-32769s]",
	"item modify entity " + itemSlot + " hotbar.0 {a:32768s}",
	"item modify entity " + itemSlot + " hotbar.0 [1e999f]",
	"item modify entity " + itemSlot + " hotbar.0 [B;+129]",
	"item modify entity " + itemSlot + " hotbar.0 [B;-128]",
	"item modify entity " + itemSlot + " hotbar.0 [I;-2147483649]",
	"item modify entity " + itemSlot + " hotbar.0 [L;+9223372036854775808]",
	"item modify entity " + itemSlot + " hotbar.0 [L;-9223372036854775809]",
	"item modify entity " + itemSlot + " hotbar.0 [0xFFFFFFFF]",
	"item modify entity " + itemSlot + " hotbar.0 [0x100000000]",
	"item modify entity " + itemSlot + " hotbar.0 [0x7FFFFFFF]",
	"item modify entity " + itemSlot + " hotbar.0 [0x80000000]",
	"item modify entity " + itemSlot + " hotbar.0 [I;0xFFFFFFFF]",
	"item modify entity " + itemSlot + " hotbar.0 [I;0x100000000]",
	"item modify entity " + itemSlot + " hotbar.0 [L;0xFFFFFFFFFFFFFFFF]",
	"item modify entity " + itemSlot + " hotbar.0 [I;0xFFFFFFFFFFFFFFFFFF]",
	"item modify entity " + itemSlot + " hotbar.0 [I;-0x1]",
	"item modify entity " + itemSlot + " hotbar.0 [L;-0x1]",
	"item modify entity " + itemSlot + " hotbar.0 [0xb]",
	"item modify entity " + itemSlot + " hotbar.0 [0xB]",
	"item modify entity " + itemSlot + " hotbar.0 [0xf]",
	"item modify entity " + itemSlot + " hotbar.0 [0xF]",
	"item modify entity " + itemSlot + " hotbar.0 [0xd]",
	"item modify entity " + itemSlot + " hotbar.0 [0xs]",
	"item modify entity " + itemSlot + " hotbar.0 [0xL]",
	"item modify entity " + itemSlot + " hotbar.0 [0xe]",
	"item modify entity " + itemSlot + " hotbar.0 [0x1b]",
	"item modify entity " + itemSlot + " hotbar.0 [B;0xb]",
	"item modify entity " + itemSlot + " hotbar.0 [B;0x1b]",
	"item modify entity " + itemSlot + " hotbar.0 [0xFFb]",
	"item modify entity " + itemSlot + " hotbar.0 [0xFFFFs]",
	"item modify entity " + itemSlot + " hotbar.0 [-0x1]",
	"item modify entity " + itemSlot + " hotbar.0 [+0x1]",
	"item modify entity " + itemSlot + " hotbar.0 [0x]",
	"item modify entity " + itemSlot + " hotbar.0 [0xg]",
	"item modify entity " + itemSlot + " hotbar.0 [0x1x]",
	"item modify entity " + itemSlot + " hotbar.0 [0x1.5]",
	"item modify entity " + itemSlot + " hotbar.0 [0x1e2]",
	"item modify entity " + itemSlot + " hotbar.0 [0X10]",
	"item modify entity " + itemSlot + " hotbar.0 [00x1]",
	"item modify entity " + itemSlot + " hotbar.0 [B;0x1.5]",
	"item modify entity " + itemSlot + " hotbar.0 [B;+0x1]",
	"item modify entity " + itemSlot + " hotbar.0 [B;-0x]",
	"item modify entity " + itemSlot + " hotbar.0 [B;0x80]",
	"item modify entity " + itemSlot + " hotbar.0 [B;0x100]",
	"item modify entity " + itemSlot + " hotbar.0 [1.f]",
	"item modify entity " + itemSlot + " hotbar.0 [1.d]",
	"item modify entity " + itemSlot + " hotbar.0 [1.b]",
	"item modify entity " + itemSlot + " hotbar.0 [1.s]",
	"item modify entity " + itemSlot + " hotbar.0 [1.L]",
	"item modify entity " + itemSlot + " hotbar.0 [1.e]",
	"item modify entity " + itemSlot + " hotbar.0 [1.",
	"item modify entity " + itemSlot + " hotbar.0 [-..5]",
	"item modify entity " + itemSlot + " hotbar.0 [-.5x]",
	"item modify entity " + itemSlot + " hotbar.0 [..5]",
	"item modify entity " + itemSlot + " hotbar.0 [_]",

	// Round 11: short/int interplay in arrays, byte/long pre-parse
	// widths and signs, float edges, unterminated fraction suffixes,
	// Model-C letter edges, sign/empty hex forms, hex message shapes,
	// hex/suffix casts, and leading-zero/x diversion.
	"item replace entity " + itemSlot + " hotbar.0 with minecraft:stone 30",
	"item modify entity " + itemSlot + " hotbar.0 [I;32768s]",
	"item modify entity " + itemSlot + " hotbar.0 [I;9999999999s]",
	"item modify entity " + itemSlot + " hotbar.0 [L;9999999999s]",
	"item modify entity " + itemSlot + " hotbar.0 [9999999999b]",
	"item modify entity " + itemSlot + " hotbar.0 [99999999999999999999999b]",
	"item modify entity " + itemSlot + " hotbar.0 [-99999999999999999999999L]",
	"item modify entity " + itemSlot + " hotbar.0 [+99999999999999999999999L]",
	"item modify entity " + itemSlot + " hotbar.0 [1e999d]",
	"item modify entity " + itemSlot + " hotbar.0 [1e39f]",
	"item modify entity " + itemSlot + " hotbar.0 [1e-999]",
	"item modify entity " + itemSlot + " hotbar.0 [1.f",
	"item modify entity " + itemSlot + " hotbar.0 [1.d",
	"item modify entity " + itemSlot + " hotbar.0 [-a]",
	"item modify entity " + itemSlot + " hotbar.0 [.a]",
	"item modify entity " + itemSlot + " hotbar.0 [-._]",
	"item modify entity " + itemSlot + " hotbar.0 [-0x]",
	"item modify entity " + itemSlot + " hotbar.0 [+0x]",
	"item modify entity " + itemSlot + " hotbar.0 [I;0xfffffffff]",
	"item modify entity " + itemSlot + " hotbar.0 [L;0xFFFFFFFFFFFFFFFFFFF]",
	"item modify entity " + itemSlot + " hotbar.0 [B;0xffffffffffffffffff]",
	"item modify entity " + itemSlot + " hotbar.0 [I;0x]",
	"item modify entity " + itemSlot + " hotbar.0 [L;0x]",
	"item modify entity " + itemSlot + " hotbar.0 [B;0xg]",
	"item modify entity " + itemSlot + " hotbar.0 [L;-0x]",
	"item modify entity " + itemSlot + " hotbar.0 [L;+0x1]",
	"item modify entity " + itemSlot + " hotbar.0 [0xFFFFFFFFFFFFFFFFFFF]",
	"item modify entity " + itemSlot + " hotbar.0 [0x10b]",
	"item modify entity " + itemSlot + " hotbar.0 [0x10L]",
	"item modify entity " + itemSlot + " hotbar.0 [0x10s]",
	"item modify entity " + itemSlot + " hotbar.0 [0x10f]",
	"item modify entity " + itemSlot + " hotbar.0 [0x10d]",
	"item modify entity " + itemSlot + " hotbar.0 [0x1s]",
	"item modify entity " + itemSlot + " hotbar.0 [0x100b]",
	"item modify entity " + itemSlot + " hotbar.0 [0x1i]",
	"item modify entity " + itemSlot + " hotbar.0 [1i]",
	"item modify entity " + itemSlot + " hotbar.0 [B;0x,1]",
	"item modify entity " + itemSlot + " hotbar.0 [0xx1]",
	"item modify entity " + itemSlot + " hotbar.0 [0x,1]",
	"item modify entity " + itemSlot + " hotbar.0 [007x]",
	"item modify entity " + itemSlot + " hotbar.0 [01x]",
	"item modify entity " + itemSlot + " hotbar.0 [00a]",
	"item modify entity " + itemSlot + " hotbar.0 [0a]",

	// Round 12: leading-zero+letter diversion, plain i/I/L validity,
	// I/L-element suffix widths, B-element i/L, denormal doubles.
	"item replace entity " + itemSlot + " hotbar.0 with minecraft:stone 30",
	"item modify entity " + itemSlot + " hotbar.0 [01b]",
	"item modify entity " + itemSlot + " hotbar.0 [007f]",
	"item modify entity " + itemSlot + " hotbar.0 [01L]",
	"item modify entity " + itemSlot + " hotbar.0 [01e5]",
	"item modify entity " + itemSlot + " hotbar.0 [01e]",
	"item modify entity " + itemSlot + " hotbar.0 [2147483648i]",
	"item modify entity " + itemSlot + " hotbar.0 [1.5i]",
	"item modify entity " + itemSlot + " hotbar.0 [1l]",
	"item modify entity " + itemSlot + " hotbar.0 [1L]",
	"item modify entity " + itemSlot + " hotbar.0 [1I]",
	"item modify entity " + itemSlot + " hotbar.0 [L;128b]",
	"item modify entity " + itemSlot + " hotbar.0 [L;1000b]",
	"item modify entity " + itemSlot + " hotbar.0 [L;32768s]",
	"item modify entity " + itemSlot + " hotbar.0 [L;128s]",
	"item modify entity " + itemSlot + " hotbar.0 [L;2147483648i]",
	"item modify entity " + itemSlot + " hotbar.0 [L;100i]",
	"item modify entity " + itemSlot + " hotbar.0 [I;128b]",
	"item modify entity " + itemSlot + " hotbar.0 [I;1000b]",
	"item modify entity " + itemSlot + " hotbar.0 [I;127b]",
	"item modify entity " + itemSlot + " hotbar.0 [I;2147483648i]",
	"item modify entity " + itemSlot + " hotbar.0 [B;1L]",
	"item modify entity " + itemSlot + " hotbar.0 [1e-320]",

	// Round 13: bare plain-hex lengths, zero+d/s/i suffixes, signed
	// zero-words, zero elements in arrays, denormal edges, L-suffix
	// widths past int32, Java double/float echoes, uppercase hex heads.
	"item replace entity " + itemSlot + " hotbar.0 with minecraft:stone 30",
	"item modify entity " + itemSlot + " hotbar.0 [0x1]",
	"item modify entity " + itemSlot + " hotbar.0 [0x12]",
	"item modify entity " + itemSlot + " hotbar.0 [0x1F]",
	"item modify entity " + itemSlot + " hotbar.0 [0xFF]",
	"item modify entity " + itemSlot + " hotbar.0 [0x123]",
	"item modify entity " + itemSlot + " hotbar.0 [0X1]",
	"item modify entity " + itemSlot + " hotbar.0 [0XAB]",
	"item modify entity " + itemSlot + " hotbar.0 [007d]",
	"item modify entity " + itemSlot + " hotbar.0 [007s]",
	"item modify entity " + itemSlot + " hotbar.0 [007i]",
	"item modify entity " + itemSlot + " hotbar.0 [-01b]",
	"item modify entity " + itemSlot + " hotbar.0 [00b]",
	"item modify entity " + itemSlot + " hotbar.0 [B;007]",
	"item modify entity " + itemSlot + " hotbar.0 [I;007]",
	"item modify entity " + itemSlot + " hotbar.0 [L;007]",
	"item modify entity " + itemSlot + " hotbar.0 [B;01b]",
	"item modify entity " + itemSlot + " hotbar.0 [5e-324]",
	"item modify entity " + itemSlot + " hotbar.0 [2.5e-324]",
	"item modify entity " + itemSlot + " hotbar.0 [L;9999999999b]",
	"item modify entity " + itemSlot + " hotbar.0 [L;9999999999i]",
	"item modify entity " + itemSlot + " hotbar.0 [L;100000s]",
	"item modify entity " + itemSlot + " hotbar.0 [L;100000b]",
	"item modify entity " + itemSlot + " hotbar.0 [1e7]",
	"item modify entity " + itemSlot + " hotbar.0 [0.0001]",
	"item modify entity " + itemSlot + " hotbar.0 [0.1f]",
	"item modify entity " + itemSlot + " hotbar.0 [1e10f]",

	// Round 14: re-verify round-13 diffs after the d-suffix, bare-word
	// and array-zero fixes; array-zero edges; bare/quoted words in
	// lists; and a bulk double-echo sweep to fence the shortest-print
	// divergence (5e-324).
	"item replace entity " + itemSlot + " hotbar.0 with minecraft:stone 30",
	"item modify entity " + itemSlot + " hotbar.0 [B;00x1]",
	"item modify entity " + itemSlot + " hotbar.0 [B;01.5]",
	"item modify entity " + itemSlot + " hotbar.0 [B;01x]",
	"item modify entity " + itemSlot + " hotbar.0 [B;007,1]",
	"item modify entity " + itemSlot + " hotbar.0 [B;-007]",
	"item modify entity " + itemSlot + " hotbar.0 [B;0]",
	"item modify entity " + itemSlot + " hotbar.0 [B;-0]",
	"item modify entity " + itemSlot + " hotbar.0 [I;00]",
	"item modify entity " + itemSlot + " hotbar.0 [L;00]",
	"item modify entity " + itemSlot + " hotbar.0 [B;01s]",
	"item modify entity " + itemSlot + " hotbar.0 [007_]",
	"item modify entity " + itemSlot + " hotbar.0 [007+5]",
	"item modify entity " + itemSlot + " hotbar.0 [abc]",
	"item modify entity " + itemSlot + ` hotbar.0 ["abc"]`,
	"item modify entity " + itemSlot + " hotbar.0 [abc,1]",
	"item modify entity " + itemSlot + " hotbar.0 [1,abc]",
	"item modify entity " + itemSlot + " hotbar.0 [abc,def]",
	"item modify entity " + itemSlot + " hotbar.0 [[abc]]",
	"item modify entity " + itemSlot + " hotbar.0 [4.9e-324]",
	"item modify entity " + itemSlot + " hotbar.0 [9e-324]",
	"item modify entity " + itemSlot + " hotbar.0 [1e-323]",
	"item modify entity " + itemSlot + " hotbar.0 [1.5e-323]",
	"item modify entity " + itemSlot + " hotbar.0 [7e-324]",
	"item modify entity " + itemSlot + " hotbar.0 [1.5e-320]",
	"item modify entity " + itemSlot + " hotbar.0 [9.9e-320]",
	"item modify entity " + itemSlot + " hotbar.0 [1e-310]",
	"item modify entity " + itemSlot + " hotbar.0 [1.234567890123456e-310]",
	"item modify entity " + itemSlot + " hotbar.0 [1e-308]",
	"item modify entity " + itemSlot + " hotbar.0 [2.2250738585072014e-308]",
	"item modify entity " + itemSlot + " hotbar.0 [2.225073858507201e-308]",
	"item modify entity " + itemSlot + " hotbar.0 [2.3e-308]",
	"item modify entity " + itemSlot + " hotbar.0 [4.4e-324]",
	"item modify entity " + itemSlot + " hotbar.0 [2.47e-324]",
	"item modify entity " + itemSlot + " hotbar.0 [1e-325]",
	"item modify entity " + itemSlot + " hotbar.0 [0.0009999999999999999]",
	"item modify entity " + itemSlot + " hotbar.0 [0.0015]",
	"item modify entity " + itemSlot + " hotbar.0 [9999999.0]",
	"item modify entity " + itemSlot + " hotbar.0 [9999999.9]",
	"item modify entity " + itemSlot + " hotbar.0 [1.2345678e7]",
	"item modify entity " + itemSlot + " hotbar.0 [1e21]",
	"item modify entity " + itemSlot + " hotbar.0 [1e22]",
	"item modify entity " + itemSlot + " hotbar.0 [1e23]",
	"item modify entity " + itemSlot + " hotbar.0 [123456789012345680.0]",
	"item modify entity " + itemSlot + " hotbar.0 [9.007199254740992e15]",
	"item modify entity " + itemSlot + " hotbar.0 [1e16]",
	"item modify entity " + itemSlot + " hotbar.0 [0.1]",
	"item modify entity " + itemSlot + " hotbar.0 [0.2]",
	"item modify entity " + itemSlot + " hotbar.0 [0.3]",
	"item modify entity " + itemSlot + " hotbar.0 [1.1]",
	"item modify entity " + itemSlot + " hotbar.0 [2.2]",
	"item modify entity " + itemSlot + " hotbar.0 [3.141592653589793]",
	"item modify entity " + itemSlot + " hotbar.0 [2.718281828459045]",
	"item modify entity " + itemSlot + " hotbar.0 [0.30000000000000004]",
	"item modify entity " + itemSlot + " hotbar.0 [1.0000000000000002]",
	"item modify entity " + itemSlot + " hotbar.0 [5.551115123125783e-17]",
	"item modify entity " + itemSlot + " hotbar.0 [100.0]",
	"item modify entity " + itemSlot + " hotbar.0 [123456.789]",
	"item modify entity " + itemSlot + " hotbar.0 [0.8455123456789123]",
	"item modify entity " + itemSlot + " hotbar.0 [1.7976931348623157e308]",
	"item modify entity " + itemSlot + " hotbar.0 [123.456e-2]",
	"item modify entity " + itemSlot + " hotbar.0 [3.4028235e38f]",
	"item modify entity " + itemSlot + " hotbar.0 [1.4e-45f]",
	"item modify entity " + itemSlot + " hotbar.0 [1e-45f]",
	"item modify entity " + itemSlot + " hotbar.0 [9999999.0f]",
	"item modify entity " + itemSlot + " hotbar.0 [1.0000001f]",
	"item modify entity " + itemSlot + " hotbar.0 [0.0001f]",
	"item modify entity " + itemSlot + " hotbar.0 [1e7f]",
	"item modify entity " + itemSlot + " hotbar.0 [2.5f]",

	// Round 15: underscore mapping in numbers, word junks after plain
	// ints, digit-led words, signed words, quoted words, multi-element
	// word lists, nested word lists, and re-verifies for the word,
	// plus/minus-diversion and float-search fixes.
	"item replace entity " + itemSlot + " hotbar.0 with minecraft:stone 30",
	"item modify entity " + itemSlot + " hotbar.0 [0_]",
	"item modify entity " + itemSlot + " hotbar.0 [0_1]",
	"item modify entity " + itemSlot + " hotbar.0 [00_]",
	"item modify entity " + itemSlot + " hotbar.0 [1_]",
	"item modify entity " + itemSlot + " hotbar.0 [1_2]",
	"item modify entity " + itemSlot + " hotbar.0 [007__]",
	"item modify entity " + itemSlot + " hotbar.0 [0_x]",
	"item modify entity " + itemSlot + " hotbar.0 [1__2]",
	"item modify entity " + itemSlot + " hotbar.0 [1_2_3]",
	"item modify entity " + itemSlot + " hotbar.0 [1+2]",
	"item modify entity " + itemSlot + " hotbar.0 [1-2]",
	"item modify entity " + itemSlot + " hotbar.0 [01+2]",
	"item modify entity " + itemSlot + " hotbar.0 [0+1]",
	"item modify entity " + itemSlot + " hotbar.0 [12abc]",
	"item modify entity " + itemSlot + " hotbar.0 [1abc]",
	"item modify entity " + itemSlot + " hotbar.0 [007-5]",

	// Round 16: separator edges - trailing after clean digits, separators
	// in arrays, signs, suffixes, exponents, fractions and hex, and
	// leading separators.
	"item replace entity " + itemSlot + " hotbar.0 with minecraft:stone 30",
	"item modify entity " + itemSlot + " hotbar.0 [10_]",
	"item modify entity " + itemSlot + " hotbar.0 [0_0]",
	"item modify entity " + itemSlot + " hotbar.0 [B;1_2]",
	"item modify entity " + itemSlot + " hotbar.0 [L;1_2]",
	"item modify entity " + itemSlot + " hotbar.0 [B;0_1]",
	"item modify entity " + itemSlot + " hotbar.0 [-0_]",
	"item modify entity " + itemSlot + " hotbar.0 [1_f]",
	"item modify entity " + itemSlot + " hotbar.0 [0_f]",
	"item modify entity " + itemSlot + " hotbar.0 [_1]",
	"item modify entity " + itemSlot + " hotbar.0 [1_2.5]",
	"item modify entity " + itemSlot + " hotbar.0 [1.5_2]",
	"item modify entity " + itemSlot + " hotbar.0 [.5_2]",
	"item modify entity " + itemSlot + " hotbar.0 [.5_]",
	"item modify entity " + itemSlot + " hotbar.0 [.0_]",
	"item modify entity " + itemSlot + " hotbar.0 [1e1_0]",
	"item modify entity " + itemSlot + " hotbar.0 [1e_5]",
	"item modify entity " + itemSlot + " hotbar.0 [0x1_2]",
	"item modify entity " + itemSlot + " hotbar.0 [0x_1]",
	"item modify entity " + itemSlot + " hotbar.0 [1_2b]",
	"item modify entity " + itemSlot + " hotbar.0 [1_e5]",
	"item modify entity " + itemSlot + " hotbar.0 [1_.5]",
	"item modify entity " + itemSlot + " hotbar.0 [01_2]",

	// Round 17: separators in arrays (zero-led immediate x|X, trailing,
	// leading, overflow messages), hex trailing/empty separators, and
	// re-verifies for the frac/exp gating, hex separators and dot words.
	"item replace entity " + itemSlot + " hotbar.0 with minecraft:stone 30",
	"item modify entity " + itemSlot + " hotbar.0 [B;0_]",
	"item modify entity " + itemSlot + " hotbar.0 [B;1_]",
	"item modify entity " + itemSlot + " hotbar.0 [B;00_1]",
	"item modify entity " + itemSlot + " hotbar.0 [B;0_0]",
	"item modify entity " + itemSlot + " hotbar.0 [B;10_1]",
	"item modify entity " + itemSlot + " hotbar.0 [I;0_1]",
	"item modify entity " + itemSlot + " hotbar.0 [L;0_1]",
	"item modify entity " + itemSlot + " hotbar.0 [I;1_2]",
	"item modify entity " + itemSlot + " hotbar.0 [L;0_]",
	"item modify entity " + itemSlot + " hotbar.0 [0x1_]",
	"item modify entity " + itemSlot + " hotbar.0 [0x_]",
	"item modify entity " + itemSlot + " hotbar.0 [B;0x1_]",
	"item modify entity " + itemSlot + " hotbar.0 [B;0x1_2]",
	"item modify entity " + itemSlot + " hotbar.0 [B;0x_1]",
	"item modify entity " + itemSlot + " hotbar.0 [B;1_28]",
	"item modify entity " + itemSlot + " hotbar.0 [I;2_147_483_648]",
	"item modify entity " + itemSlot + " hotbar.0 [B;_1]",

	// Round 18: array trailing-sep order questions (void vs leading_zero),
	// hex underscore_not_allowed generalization, plain zero-sep pinning.
	"item replace entity " + itemSlot + " hotbar.0 with minecraft:stone 30",
	"item modify entity " + itemSlot + " hotbar.0 [B;00_]",
	"item modify entity " + itemSlot + " hotbar.0 [B;01_]",
	"item modify entity " + itemSlot + " hotbar.0 [I;1_]",
	"item modify entity " + itemSlot + " hotbar.0 [B;1_b]",
	"item modify entity " + itemSlot + " hotbar.0 [L;0x_1]",
	"item modify entity " + itemSlot + " hotbar.0 [B;0x12_]",
	"item modify entity " + itemSlot + " hotbar.0 [0x12_]",
	"item modify entity " + itemSlot + " hotbar.0 [00_1]",
	"item modify entity " + itemSlot + " hotbar.0 [0_1_2]",

	// Round 19: signed-zero hex recovery (the dec[0] regression), int-hex
	// values and failures, plus-strip in out-of-range, hex quote shape,
	// and signed/zero edge pins.
	"item replace entity " + itemSlot + " hotbar.0 with minecraft:stone 30",
	"item modify entity " + itemSlot + " hotbar.0 [I;+128b]",
	"item modify entity " + itemSlot + " hotbar.0 [L;+128b]",
	"item modify entity " + itemSlot + " hotbar.0 [I;0x10b]",
	"item modify entity " + itemSlot + " hotbar.0 [I;0x1_2]",
	"item modify entity " + itemSlot + " hotbar.0 [I;0x1_]",
	"item modify entity " + itemSlot + " hotbar.0 [I;0x_1]",
	"item modify entity " + itemSlot + " hotbar.0 [I;-0x]",
	"item modify entity " + itemSlot + " hotbar.0 [I;+0x]",
	"item modify entity " + itemSlot + " hotbar.0 [I;+0x1]",
	"item modify entity " + itemSlot + " hotbar.0 [B;+0_1]",
	"item modify entity " + itemSlot + " hotbar.0 [B;-0_1]",
	"item modify entity " + itemSlot + " hotbar.0 [B;00]",
	"item modify entity " + itemSlot + " hotbar.0 [B;-00]",

	// Round 20: long -0x peek fix, plus-strip in int/long out-of-range,
	// signed-hex restoration, and signed-hex separator/letter edges.
	"item replace entity " + itemSlot + " hotbar.0 with minecraft:stone 30",
	"item modify entity " + itemSlot + " hotbar.0 [L;-0x1_]",
	"item modify entity " + itemSlot + " hotbar.0 [L;-0x_1]",
	"item modify entity " + itemSlot + " hotbar.0 [B;-0x1_]",
	"item modify entity " + itemSlot + " hotbar.0 [L;-0xg]",
	"item modify entity " + itemSlot + " hotbar.0 [I;-0x1_]",
	"item modify entity " + itemSlot + " hotbar.0 [I;-0x_1]",
	"item modify entity " + itemSlot + " hotbar.0 [B;+0x_1]",

	// Round 21: byte-element int64-overflow shape (For-input vs
	// out-of-range), signs on it, and the int64 boundary controls.
	"item replace entity " + itemSlot + " hotbar.0 with minecraft:stone 30",
	"item modify entity " + itemSlot + " hotbar.0 [B;-99999999999999999999999]",
	"item modify entity " + itemSlot + " hotbar.0 [B;9223372036854775807]",
	"item modify entity " + itemSlot + " hotbar.0 [B;9223372036854775808]",
	"item modify entity " + itemSlot + " hotbar.0 [I;9223372036854775808b]",
	"item modify entity " + itemSlot + " hotbar.0 [B;2147483647]",
	"item modify entity " + itemSlot + " hotbar.0 [B;2147483648]",
	"item modify entity " + itemSlot + " hotbar.0 [B;-2147483649]",

	// Stragglers from the vanilla-only exploratory probes, confirmed
	// differentially before their file was deleted.
	"item replace entity " + itemSlot + " hotbar.0 with minecraft:stone 30",
	"item modify entity " + itemSlot + " hotbar.0 [1.5]",
	"item modify entity " + itemSlot + " hotbar.0 [2.0]",
	"item modify entity " + itemSlot + " hotbar.0 [1s]",
	"item modify entity " + itemSlot + " hotbar.0 [-2]",
	"item modify entity " + itemSlot + " hotbar.0 {a:2l}",
	"item modify entity " + itemSlot + " hotbar.0 {a:1.0}",
	"item modify entity " + itemSlot + " hotbar.0 [B;1;2]",
}

// runItemSNBTScript joins a server, runs the script, and returns one
// normalized reply per command.
func runItemSNBTScript(t *testing.T, addr, name string) []string {
	t.Helper()
	c, pr, pw := joinPlayBlackbox(t, addr, name)
	defer c.Close()
	_ = c.SetDeadline(time.Time{})
	sink := newChatSink(pr, pw)
	sendCommand(t, pw, "say SNBT_READY")
	waitForExactSayBB(t, sink, "SNBT_READY", 15*time.Second)

	// An error and its cursor arrive in separate system-chat packets.
	// Match an ordered reply before associating either with the next command.
	out := make([]string, len(itemSNBTScript))
	for i, cmd := range itemSNBTScript {
		marker := fmt.Sprintf("SNBT_REPLY_%d", i)
		sendCommand(t, pw, cmd)
		sendCommand(t, pw, "say "+marker)
		var replies []string
		for _, line := range waitForExactSayBB(t, sink, marker, 15*time.Second) {
			if tree, ok := componentTree(line, true); ok {
				replies = append(replies, tree)
			}
		}
		if len(replies) == 0 {
			t.Fatalf("%s: no command reply before %s", cmd, marker)
		}
		out[i] = strings.Join(replies, " ")
	}
	return out
}
