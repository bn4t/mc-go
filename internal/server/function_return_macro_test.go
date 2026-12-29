package server

import (
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"mc-go/internal/nbt"
)

func TestReturnUnwindAndExecuteStore(t *testing.T) {
	s, d := randSim(t)
	source := &commandSourceFrame{
		actor:   neutralCommandActor,
		dim:     d,
		pos:     [3]float64{8.5, -58, 8.5},
		level:   4,
		display: literal("Server"),
		results: &commandExecutionResults{},
	}
	invoke := func(cmd string) reply {
		t.Helper()
		fields := splitCommandArgs(cmd)
		var known bool
		r := s.withCommandFrame(source, func() reply {
			out, ok := s.runCommandAt(neutralCommandActor, 4, fields[0], fields[1:])
			known = ok
			return out
		})
		if !known {
			t.Fatalf("unknown command %q", cmd)
		}
		if s.functionExecution != nil || s.activeCommandSource != nil {
			t.Fatalf("execution state leaked after %q", cmd)
		}
		return r
	}
	get := func(holder string) (int, bool) {
		r := invoke("scoreboard players get " + holder + " ret")
		if r.outcome == commandFailed || r.comp.commandFailure || !r.hasResult {
			return 0, false
		}
		return r.result, true
	}
	expectScore := func(holder string, want int) {
		t.Helper()
		got, ok := get(holder)
		if !ok || got != want {
			t.Errorf("score %s = (%d, %v), want (%d, true)", holder, got, ok, want)
		}
	}

	invoke("scoreboard objectives add ret dummy")
	s.functions = map[string][]string{
		"pin:ret42": {
			"scoreboard players add trace ret 1",
			"return 42",
			"scoreboard players add trace ret 100",
		},
		"pin:ret0": {
			"return 0",
			"scoreboard players add trace ret 100",
		},
		"pin:retfail": {
			"scoreboard players add trace ret 1",
			"return fail",
			"scoreboard players add trace ret 100",
		},
		"pin:noreturn": {
			"scoreboard players add trace ret 1",
		},
		"pin:nested_outer": {
			"scoreboard players set outer_before ret 1",
			"execute store result score inner_res ret run function pin:ret42",
			"execute store success score inner_ok ret run function pin:retfail",
			"scoreboard players set outer_after ret 1",
		},
		"pin:ret_run_cmd": {
			"scoreboard players set x ret 19",
			"return run scoreboard players get x ret",
			"scoreboard players set tail_ran ret 1",
		},
		"pin:ret_run_failcmd": {
			"return run scoreboard players get nonexistent ret",
			"scoreboard players set tail_ran ret 1",
		},
		"pin:ret_run_empty_exec": {
			"return run execute if score missing_cond ret matches 1 run say nope",
			"scoreboard players set tail_ran ret 1",
		},
		"pin:ret_run_fn": {
			"scoreboard players set outer_before ret 1",
			"return run function pin:ret42",
			"scoreboard players set tail_ran ret 1",
		},
		"pin:ret_run_fn_noreturn": {
			"scoreboard players set outer_before ret 1",
			"return run function pin:noreturn",
			"scoreboard players set tail_ran ret 1",
		},
		"pin:deep_mid": {
			"scoreboard players add deep ret 10",
			"return run function pin:ret42",
			"scoreboard players add deep ret 1000",
		},
		"pin:deep_outer": {
			"scoreboard players add deep ret 1",
			"return run function pin:deep_mid",
			"scoreboard players add deep ret 10000",
		},
		"pin:cond_ret": {
			"execute if score flag ret matches 1 run return 77",
			"scoreboard players set fell_through ret 1",
			"return 11",
		},
		"pin:tag_a": {"return 3"},
		"pin:tag_b": {"return 4"},
		"pin:store_storage": {
			"execute store result storage pin:out val int 1 run function pin:ret42",
			"execute store success storage pin:out ok byte 1 run function pin:retfail",
			"scoreboard players set after_storage ret 1",
		},
		"pin:nested_exec_run": {
			"execute store result score nested_direct ret run execute run function pin:ret42",
			"scoreboard players set after_nested_direct ret 1",
		},
	}
	s.functionTags = map[string][]string{
		"pin:sum":        {"pin:tag_a", "pin:tag_b"},
		"pin:fail_none":  {"pin:retfail", "pin:noreturn"},
		"pin:none_pair":  {"pin:noreturn", "pin:noreturn"},
		"pin:ret_first":  {"pin:tag_a", "pin:tag_b"},
		"pin:ret_second": {"pin:noreturn", "pin:tag_b"},
	}

	// 1. Direct return 42 unwinds & propagates to execute store + emits commands.function.result.
	invoke("scoreboard players set trace ret 0")
	r := invoke("execute store result score r42 ret store success score s42 ret run function pin:ret42")
	expectScore("trace", 1)
	expectScore("r42", 42)
	expectScore("s42", 1)
	if len(r.extra) != 1 || r.extra[0].translate != "commands.function.result" {
		t.Fatalf("expected commands.function.result feedback, got %#v", r.extra)
	}

	// 2. return 0 is success=1, result=0.
	invoke("scoreboard players set trace ret 0")
	invoke("execute store result score r0 ret store success score s0 ret run function pin:ret0")
	expectScore("trace", 0)
	expectScore("r0", 0)
	expectScore("s0", 1)

	// 3. return fail unwinds & sets result=0, success=0.
	invoke("scoreboard players set trace ret 0")
	invoke("scoreboard players set rfail ret 99")
	invoke("scoreboard players set sfail ret 99")
	rFail := invoke("execute store result score rfail ret store success score sfail ret run function pin:retfail")
	expectScore("trace", 1)
	expectScore("rfail", 0)
	expectScore("sfail", 0)
	if len(rFail.extra) != 1 || rFail.extra[0].translate != "commands.function.result" {
		t.Fatalf("expected commands.function.result on return fail, got %#v", rFail.extra)
	}

	// 4. Nested function: inner return unwinds only inner; outer continues and suppresses inner result chat.
	rOuter := invoke("function pin:nested_outer")
	expectScore("outer_before", 1)
	expectScore("inner_res", 42)
	expectScore("inner_ok", 0)
	expectScore("outer_after", 1)
	if len(rOuter.extra) != 0 {
		t.Fatalf("nested function should not leak commands.function.result to outer: %#v", rOuter.extra)
	}

	// 5. return run <cmd> (success, runtime failure, empty execute fallthrough).
	invoke("scoreboard players set tail_ran ret 0")
	invoke("execute store result score rrc ret store success score rrs ret run function pin:ret_run_cmd")
	expectScore("rrc", 19)
	expectScore("rrs", 1)
	expectScore("tail_ran", 0)

	invoke("scoreboard players set tail_ran ret 0")
	invoke("scoreboard players set rrf ret 99")
	invoke("scoreboard players set rrfs ret 99")
	invoke("execute store result score rrf ret store success score rrfs ret run function pin:ret_run_failcmd")
	expectScore("rrf", 0)
	expectScore("rrfs", 0)
	expectScore("tail_ran", 0)

	invoke("scoreboard players set tail_ran ret 0")
	invoke("scoreboard players set rre ret 99")
	invoke("scoreboard players set rres ret 99")
	invoke("execute store result score rre ret store success score rres ret run function pin:ret_run_empty_exec")
	expectScore("rre", 0)
	expectScore("rres", 0)
	expectScore("tail_ran", 0)

	// 6. return run function <fn> (with return & without return fallthrough).
	invoke("scoreboard players set tail_ran ret 0")
	invoke("scoreboard players set trace ret 0")
	invoke("execute store result score rrfn ret store success score rrfns ret run function pin:ret_run_fn")
	expectScore("rrfn", 42)
	expectScore("rrfns", 1)
	expectScore("trace", 1)
	expectScore("tail_ran", 0)

	invoke("scoreboard players set tail_ran ret 0")
	invoke("scoreboard players set trace ret 0")
	invoke("scoreboard players set rrfnn ret 99")
	invoke("scoreboard players set rrfnn_s ret 99")
	invoke("execute store result score rrfnn ret store success score rrfnn_s ret run function pin:ret_run_fn_noreturn")
	expectScore("rrfnn", 0)
	expectScore("rrfnn_s", 0)
	expectScore("trace", 1)
	expectScore("tail_ran", 0)

	// 7. 3-level return run function chain unwinds all frames.
	invoke("scoreboard players set deep ret 0")
	invoke("execute store result score deep_res ret run function pin:deep_outer")
	expectScore("deep", 11)
	expectScore("deep_res", 42)

	// 8. Conditional execute if ... run return.
	invoke("scoreboard players set flag ret 0")
	invoke("scoreboard players set fell_through ret 0")
	invoke("execute store result score c0 ret run function pin:cond_ret")
	expectScore("c0", 11)
	expectScore("fell_through", 1)

	invoke("scoreboard players set flag ret 1")
	invoke("scoreboard players set fell_through ret 0")
	invoke("execute store result score c1 ret run function pin:cond_ret")
	expectScore("c1", 77)
	expectScore("fell_through", 0)

	// 9. Multi-function tag accumulator & return run on tags.
	invoke("execute store result score tsum ret store success score tsum_s ret run function #pin:sum")
	expectScore("tsum", 7)
	expectScore("tsum_s", 1)

	invoke("scoreboard players set tfn ret 99")
	invoke("scoreboard players set tfn_s ret 99")
	invoke("execute store result score tfn ret store success score tfn_s ret run function #pin:fail_none")
	expectScore("tfn", 0)
	expectScore("tfn_s", 1)

	invoke("scoreboard players set tnone ret 99")
	invoke("execute store result score tnone ret run function #pin:none_pair")
	expectScore("tnone", 99)

	invoke("execute store result score tr1 ret run return run function #pin:ret_first")
	expectScore("tr1", 3)
	invoke("execute store result score tr2 ret run return run function #pin:ret_second")
	expectScore("tr2", 4)

	// 10. execute store storage (execmd.go path) and nested execute run inside function.
	invoke("function pin:store_storage")
	expectScore("after_storage", 1)
	st := s.storageRead("pin:out")
	if st["val"] != int32(42) || st["ok"] != int8(0) {
		t.Fatalf("storage store mismatch: %#v", st)
	}
	invoke("function pin:nested_exec_run")
	expectScore("nested_direct", 42)
	expectScore("after_nested_direct", 1)

	// 11. Top-level /return <int> and /return fail with execute store.
	invoke("execute store result score top_r ret store success score top_s ret run return 123")
	expectScore("top_r", 123)
	expectScore("top_s", 1)
	invoke("scoreboard players set top_fr ret 9")
	invoke("scoreboard players set top_fs ret 9")
	invoke("execute store result score top_fr ret store success score top_fs ret run return fail")
	expectScore("top_fr", 0)
	expectScore("top_fs", 0)
}

func TestFunctionMacroStringifyParity(t *testing.T) {
	cases := []struct {
		name string
		val  any
		want string
	}{
		{"byte", int8(-5), "-5"},
		{"short", int16(12), "12"},
		{"int", int32(42), "42"},
		{"long", int64(9000000000), "9000000000"},
		{"string", "hello world", "hello world"},
		{"d_zero", float64(0), "0"},
		{"d_negzero", math.Copysign(0, -1), "-0"},
		{"d_half", float64(0.5), ".5"},
		{"d_neghalf", float64(-0.5), "-.5"},
		{"d_one", float64(1.0), "1"},
		{"d_negone", float64(-1.0), "-1"},
		{"d_125", float64(1.25), "1.25"},
		{"f_01", float32(0.1), ".100000001490116"},
		{"f_15", float32(1.5), "1.5"},
		{"d_1e-7", float64(1e-7), ".0000001"},
		{"d_1e-15", float64(1e-15), ".000000000000001"},
		{"d_1e-16", float64(1e-16), "0"},
		{"d_1e20", float64(1e20), "100000000000000000000"},
		{"d_longfrac", float64(123456.7890123456789), "123456.78901234567"},
		{"d_nan", math.NaN(), "NaN"},
		{"d_inf", math.Inf(1), "∞"},
		{"d_neginf", math.Inf(-1), "-∞"},
		{"compound_sorted", map[string]any{
			"z":     int8(1),
			"a":     "hi",
			"true":  int32(2),
			"a:b":   int16(3),
			"1num":  int64(4),
			"_ok-1": float32(1.5),
		}, `{"1num":4L,_ok-1:1.5f,a:"hi","a:b":3s,"true":2,z:1b}`},
		{"list", nbt.List{Elem: 8, Items: []any{"a", `b"c`}}, `["a",'b"c']`},
		{"byte_array", []byte{1, 255}, `[B;1B,-1B]`},
		{"int_array", []int32{1, -2}, `[I;1,-2]`},
		{"long_array", []int64{3, -4}, `[L;3L,-4L]`},
	}
	for _, tc := range cases {
		if got := stringifyMacroTag(tc.val); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestFunctionMacroExecutionAndErrors(t *testing.T) {
	s, d := randSim(t)
	source := &commandSourceFrame{
		actor:   neutralCommandActor,
		dim:     d,
		pos:     [3]float64{8.5, -58, 8.5},
		level:   4,
		display: literal("Server"),
		results: &commandExecutionResults{},
	}
	invoke := func(cmd string) reply {
		t.Helper()
		fields := splitCommandArgs(cmd)
		var known bool
		r := s.withCommandFrame(source, func() reply {
			out, ok := s.runCommandAt(neutralCommandActor, 4, fields[0], fields[1:])
			known = ok
			return out
		})
		if !known {
			t.Fatalf("unknown command %q", cmd)
		}
		return r
	}
	get := func(holder string) int {
		t.Helper()
		r := invoke("scoreboard players get " + holder + " mac")
		if !r.hasResult {
			t.Fatalf("missing score %s: %#v", holder, r)
		}
		return r.result
	}

	invoke("scoreboard objectives add mac dummy")
	s.functions = map[string][]string{
		"mac:set_and_return": {
			"scoreboard players add calls mac 1",
			"$scoreboard players set $(holder) mac $(val)",
			"$return $(ret)",
		},
		"mac:dollar_and_empty": {
			"$scoreboard players set $$(holder) mac $()",
		},
		"mac:plain": {
			"scoreboard players add plain_runs mac 1",
			"return 9",
		},
		"mac:bad_sub": {
			"scoreboard players add bad_side_effect mac 1",
			"$$(cmd)",
		},
		"mac:store_compound": {
			"$data modify storage mac:dst out set value $(payload)",
		},
		"mac:countdown": {
			"scoreboard players add steps mac 1",
			"$scoreboard players set cur mac $(n)",
			"execute if score cur mac matches ..0 run return 100",
			"scoreboard players remove cur mac 1",
			"execute store result storage mac:rec n int 1 run scoreboard players get cur mac",
			"return run function mac:countdown with storage mac:rec",
		},
	}

	// 1. Inline SNBT compound.
	invoke(`execute store result score r1 mac run function mac:set_and_return {holder:"alpha",val:15b,ret:77L}`)
	if got := get("alpha"); got != 15 {
		t.Fatalf("alpha=%d want 15", got)
	}
	if got := get("r1"); got != 77 {
		t.Fatalf("r1=%d want 77", got)
	}

	// 2. Literal `$` + empty variable name `$()`.
	invoke(`function mac:dollar_and_empty {holder:"k","":88s}`)
	if got := get("$k"); got != 88 {
		t.Fatalf("$k=%d want 88", got)
	}

	// 3. `with storage <id>` and `with storage <id> <path>`.
	invoke(`data merge storage mac:args {nested:{holder:"beta",val:23,ret:5},scalar:12}`)
	invoke(`execute store result score r2 mac run function mac:set_and_return with storage mac:args nested`)
	if got := get("beta"); got != 23 {
		t.Fatalf("beta=%d want 23", got)
	}
	if got := get("r2"); got != 5 {
		t.Fatalf("r2=%d want 5", got)
	}

	// 4. `with entity <sel> <path>`.
	invoke(`summon minecraft:armor_stand 8 -58 8 {Tags:["mac_src"],CustomName:"gamma"}`)
	s.functions["mac:from_ent"] = []string{"$scoreboard players set $(CustomName) mac 31"}
	invoke(`function mac:from_ent with entity @e[tag=mac_src,limit=1]`)
	if got := get("gamma"); got != 31 {
		t.Fatalf("gamma=%d want 31", got)
	}

	// 5. Compound & list substitution into `data modify`.
	invoke(`function mac:store_compound {payload:{b:1b,a:[1,2]}}`)
	gotOut := s.storageRead("mac:dst")["out"]
	wantOut := map[string]any{"a": nbt.List{Elem: 3, Items: []any{int32(1), int32(2)}}, "b": int8(1)}
	if !reflect.DeepEqual(gotOut, wantOut) {
		t.Fatalf("compound sub got %#v want %#v", gotOut, wantOut)
	}

	// 6. Plain function accepts & ignores macro arguments.
	invoke(`execute store result score rplain mac run function mac:plain {unused:1}`)
	if got := get("rplain"); got != 9 {
		t.Fatalf("rplain=%d want 9", got)
	}

	// 7. Recursive macro function via `with storage` + `return run`.
	invoke("scoreboard players set steps mac 0")
	invoke(`execute store result score rrec mac run function mac:countdown {n:3}`)
	if got := get("steps"); got != 4 {
		t.Fatalf("steps=%d want 4", got)
	}
	if got := get("rrec"); got != 100 {
		t.Fatalf("rrec=%d want 100", got)
	}

	componentKey := func(c component) (string, []any) {
		if c.translate != "" {
			return c.translate, c.with
		}
		if len(c.extra) > 0 && c.extra[0].translate != "" {
			return c.extra[0].translate, c.extra[0].with
		}
		return "", nil
	}

	// 8. Missing arguments altogether -> instantiationFailure + failure outcome + no execution.
	invoke("scoreboard players set calls mac 0")
	invoke("scoreboard players set err_ok mac 9")
	rMissingAll := invoke("execute store success score err_ok mac run function mac:set_and_return")
	if got := get("calls"); got != 0 {
		t.Fatalf("missing args executed body: calls=%d", got)
	}
	if got := get("err_ok"); got != 0 {
		t.Fatalf("missing args store success=%d want 0", got)
	}
	if len(rMissingAll.extra) == 0 {
		t.Fatalf("expected instantiationFailure, got %#v", rMissingAll)
	}
	if k, _ := componentKey(rMissingAll.extra[0]); k != "commands.function.instantiationFailure" {
		t.Fatalf("expected instantiationFailure, got %q (%#v)", k, rMissingAll.extra[0])
	}

	// 9. Missing one argument -> missing_argument + no execution.
	invoke("scoreboard players set calls mac 0")
	rMissingOne := invoke(`function mac:set_and_return {holder:"x",val:1}`)
	if got := get("calls"); got != 0 {
		t.Fatalf("missing one arg executed body: calls=%d", got)
	}
	if len(rMissingOne.extra) == 0 {
		t.Fatalf("expected instantiationFailure, got %#v", rMissingOne)
	}
	if k, _ := componentKey(rMissingOne.extra[0]); k != "commands.function.instantiationFailure" {
		t.Fatalf("expected instantiationFailure, got %q", k)
	}

	// 10. Non-compound `with storage <id> <path>` -> argument_not_compound (no scheduled.single).
	rNotComp := invoke(`function mac:set_and_return with storage mac:args scalar`)
	if k, w := componentKey(rNotComp.comp); k != "commands.function.error.argument_not_compound" || len(w) != 1 || w[0] != "INT" {
		t.Fatalf("expected argument_not_compound INT, got %q %v", k, w)
	}

	// 11. Substituted command fails parse (leading `/` or permission > 2) -> instantiationFailure, earlier plain line does NOT run.
	invoke("scoreboard players set bad_side_effect mac 0")
	for _, badCmd := range []string{`/say nope`, `tick query`, `unknown_literal 123`, `scoreboard players set a mac notanint`} {
		rBad := invoke(`function mac:bad_sub {cmd:"` + badCmd + `"}`)
		var k string
		if len(rBad.extra) > 0 {
			k, _ = componentKey(rBad.extra[0])
		}
		if rBad.outcome != commandFailed || k != "commands.function.instantiationFailure" {
			t.Errorf("bad substituted cmd %q: got outcome=%v key=%q (%#v)", badCmd, rBad.outcome, k, rBad)
		}
	}
	if got := get("bad_side_effect"); got != 0 {
		t.Fatalf("parse-failed macro executed earlier plain line: %d", got)
	}
}

func TestFunctionLineContinuationAndMacroLoadValidation(t *testing.T) {
	s, _ := randSim(t)
	s.WorldDir = t.TempDir()
	write := func(rel, body string) {
		f := filepath.Join(s.WorldDir, "datapacks", "cont", rel)
		if err := os.MkdirAll(filepath.Dir(f), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write("pack.mcmeta", `{"pack":{"description":"cont","min_format":107,"max_format":107}}`)
	write("data/cont/function/valid.mcfunction",
		"  score\\  \r\n"+
			"  board players set \\\n"+
			"    a cont 10\n"+
			"# comment \\\n"+
			"scoreboard players set swallowed cont 1\n"+
			"say hello \\\n"+
			"# kept\n"+
			"$scoreboard players add \\\n"+
			"  $(holder) cont $(n)\n"+
			"\\\n"+
			"   \n")
	write("data/cont/function/bad_eof.mcfunction", "say hi \\\n")
	write("data/cont/function/bad_novar.mcfunction", "$say no variables here\n")
	write("data/cont/function/bad_unterm.mcfunction", "$say $(oops\n")
	write("data/cont/function/bad_varname.mcfunction", "$say $(bad-name)\n")
	write("data/cont/function/bad_cont_slash.mcfunction", "\\\n/say bad\n")

	s.loadFunctions()

	wantValid := []string{
		"scoreboard players set a cont 10",
		"say hello # kept",
		"$scoreboard players add $(holder) cont $(n)",
	}
	if got := s.functions["cont:valid"]; !reflect.DeepEqual(got, wantValid) {
		t.Fatalf("cont:valid = %#v, want %#v", got, wantValid)
	}
	for _, bad := range []string{"bad_eof", "bad_novar", "bad_unterm", "bad_varname", "bad_cont_slash"} {
		if _, ok := s.functions["cont:"+bad]; ok {
			t.Errorf("invalid function loaded: cont:%s", bad)
		}
	}
}
