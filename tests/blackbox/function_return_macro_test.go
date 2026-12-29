//go:build blackbox

package blackbox

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mc-go/internal/server"
)

func writeDatapackFiles(t *testing.T, packName string, bodies map[string]string, opsName string) (string, map[string]string) {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{"ops.json": opsJSONFor(opsName)}
	for relPath, body := range bodies {
		rel := "datapacks/" + packName + "/" + relPath
		files["world/"+rel] = body
		local := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(local), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(local, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	return dir, files
}

func unwrapWithArg(v any) any {
	if m, ok := v.(map[string]any); ok && len(m) == 1 {
		if inner, ok := m[""]; ok {
			return inner
		}
	}
	return v
}

func hasChatComponent(lines []string, wantKey string, match func(args []any) bool) bool {
	prefix := fmt.Sprintf("%#x:", server.IDPlaySystemChatCB)
	for _, line := range lines {
		if !strings.HasPrefix(line, prefix) {
			continue
		}
		key, args, ok := componentArgs(line)
		if !ok || key != wantKey {
			continue
		}
		unwrapped := make([]any, len(args))
		for i, a := range args {
			unwrapped[i] = unwrapWithArg(a)
		}
		if match == nil || match(unwrapped) {
			return true
		}
	}
	return false
}

func TestFunctionReturnValueParity(t *testing.T) {
	const name = "FuncReturn"
	bodies := map[string]string{
		"pack.mcmeta": `{"pack":{"description":"function return parity","min_format":107,"max_format":107}}`,
		"data/retpin/function/ret42.mcfunction": strings.Join([]string{
			"scoreboard players add trace ret 1",
			"return 42",
			"scoreboard players add trace ret 100",
		}, "\n") + "\n",
		"data/retpin/function/ret0.mcfunction": strings.Join([]string{
			"return 0",
			"scoreboard players add trace ret 100",
		}, "\n") + "\n",
		"data/retpin/function/retfail.mcfunction": strings.Join([]string{
			"scoreboard players add trace ret 1",
			"return fail",
			"scoreboard players add trace ret 100",
		}, "\n") + "\n",
		"data/retpin/function/noreturn.mcfunction": "scoreboard players add trace ret 1\n",
		"data/retpin/function/nested_outer.mcfunction": strings.Join([]string{
			"scoreboard players set outer_before ret 1",
			"execute store result score inner_res ret run function retpin:ret42",
			"execute store success score inner_ok ret run function retpin:retfail",
			"scoreboard players set outer_after ret 1",
		}, "\n") + "\n",
		"data/retpin/function/ret_run_cmd.mcfunction": strings.Join([]string{
			"scoreboard players set x ret 19",
			"return run scoreboard players get x ret",
			"scoreboard players set tail_ran ret 1",
		}, "\n") + "\n",
		"data/retpin/function/ret_run_failcmd.mcfunction": strings.Join([]string{
			"return run scoreboard players get nonexistent ret",
			"scoreboard players set tail_ran ret 1",
		}, "\n") + "\n",
		"data/retpin/function/ret_run_empty_exec.mcfunction": strings.Join([]string{
			"return run execute if score missing_cond ret matches 1 run say nope",
			"scoreboard players set tail_ran ret 1",
		}, "\n") + "\n",
		"data/retpin/function/ret_run_fn.mcfunction": strings.Join([]string{
			"scoreboard players set outer_before ret 1",
			"return run function retpin:ret42",
			"scoreboard players set tail_ran ret 1",
		}, "\n") + "\n",
		"data/retpin/function/ret_run_fn_noreturn.mcfunction": strings.Join([]string{
			"scoreboard players set outer_before ret 1",
			"return run function retpin:noreturn",
			"scoreboard players set tail_ran ret 1",
		}, "\n") + "\n",
		"data/retpin/function/deep_mid.mcfunction": strings.Join([]string{
			"scoreboard players add deep ret 10",
			"return run function retpin:ret42",
			"scoreboard players add deep ret 1000",
		}, "\n") + "\n",
		"data/retpin/function/deep_outer.mcfunction": strings.Join([]string{
			"scoreboard players add deep ret 1",
			"return run function retpin:deep_mid",
			"scoreboard players add deep ret 10000",
		}, "\n") + "\n",
		"data/retpin/function/cond_ret.mcfunction": strings.Join([]string{
			"execute if score flag ret matches 1 run return 77",
			"scoreboard players set fell_through ret 1",
			"return 11",
		}, "\n") + "\n",
		"data/retpin/function/tag_a.mcfunction": "return 3\n",
		"data/retpin/function/tag_b.mcfunction": "return 4\n",
		"data/retpin/function/store_storage.mcfunction": strings.Join([]string{
			"execute store result storage retpin:out val int 1 run function retpin:ret42",
			"execute store success storage retpin:out ok byte 1 run function retpin:retfail",
			"scoreboard players set after_storage ret 1",
		}, "\n") + "\n",
		"data/retpin/tags/function/sum.json":        `{"values":["retpin:tag_a","retpin:tag_b"]}`,
		"data/retpin/tags/function/fail_none.json":  `{"values":["retpin:retfail","retpin:noreturn"]}`,
		"data/retpin/tags/function/none_pair.json":  `{"values":["retpin:noreturn","retpin:noreturn"]}`,
		"data/retpin/tags/function/ret_second.json": `{"values":["retpin:noreturn","retpin:tag_b"]}`,
	}
	dir, files := writeDatapackFiles(t, "retpin", bodies, name)
	tg := requireBlackboxFiles(t, nil, files, func(s *server.Server) { s.WorldDir = dir })
	defer tg.cleanup()

	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			c, pr, pw := joinPlayBlackbox(t, target.addr, name)
			defer c.Close()
			drainToJoinBlackbox(t, target.name, pr)
			awaitPlayReadyBlackbox(t, target.name, c, pr, pw)
			sink := newChatSinkResolvedTP(pr, pw)
			serial := 0
			command := func(cmd string) []string {
				sendCommand(t, pw, cmd)
				serial++
				marker := fmt.Sprintf("RET_END_%d", serial)
				sendCommand(t, pw, "say "+marker)
				return waitForExactSayBB(t, sink, marker, 20*time.Second)
			}
			expect := func(condition, label string) {
				t.Helper()
				marker := "RET_OK_" + label
				if !structureSaidBB(command("execute "+condition+" run say "+marker), marker) {
					t.Errorf("%s: %s", label, condition)
				}
			}

			command("tick freeze")
			command("scoreboard objectives add ret dummy")

			// 1. Direct return 42 + feedback.
			command("scoreboard players set trace ret 0")
			lines := command("execute store result score r42 ret store success score s42 ret run function retpin:ret42")
			expect("if score trace ret matches 1", "ret42_unwound")
			expect("if score r42 ret matches 42", "ret42_result")
			expect("if score s42 ret matches 1", "ret42_success")
			if !hasChatComponent(lines, "commands.function.result", func(args []any) bool {
				return len(args) == 2 && args[0] == "retpin:ret42" && fmt.Sprint(args[1]) == "42"
			}) {
				t.Errorf("ret42 missing commands.function.result")
			}

			// 2. return 0 -> result 0, success 1.
			command("scoreboard players set trace ret 0")
			command("execute store result score r0 ret store success score s0 ret run function retpin:ret0")
			expect("if score trace ret matches 0", "ret0_unwound")
			expect("if score r0 ret matches 0", "ret0_result")
			expect("if score s0 ret matches 1", "ret0_success")

			// 3. return fail -> result 0, success 0, commands.function.result(..., 0).
			command("scoreboard players set trace ret 0")
			command("scoreboard players set rfail ret 99")
			command("scoreboard players set sfail ret 99")
			linesFail := command("execute store result score rfail ret store success score sfail ret run function retpin:retfail")
			expect("if score trace ret matches 1", "retfail_unwound")
			expect("if score rfail ret matches 0", "retfail_result")
			expect("if score sfail ret matches 0", "retfail_success")
			if !hasChatComponent(linesFail, "commands.function.result", func(args []any) bool {
				return len(args) == 2 && args[0] == "retpin:retfail" && fmt.Sprint(args[1]) == "0"
			}) {
				t.Errorf("retfail missing commands.function.result 0")
			}

			// 4. Nested function: inner return does not unwind outer, inner result chat suppressed.
			linesOuter := command("function retpin:nested_outer")
			expect("if score outer_before ret matches 1", "nested_before")
			expect("if score inner_res ret matches 42", "nested_inner_res")
			expect("if score inner_ok ret matches 0", "nested_inner_ok")
			expect("if score outer_after ret matches 1", "nested_after")
			if hasChatComponent(linesOuter, "commands.function.result", nil) {
				t.Errorf("nested function unexpectedly emitted commands.function.result")
			}

			// 5. return run <cmd>: success, failure, empty execute fallthrough.
			command("scoreboard players set tail_ran ret 0")
			command("execute store result score rrc ret store success score rrs ret run function retpin:ret_run_cmd")
			expect("if score rrc ret matches 19", "ret_run_cmd_result")
			expect("if score rrs ret matches 1", "ret_run_cmd_success")
			expect("if score tail_ran ret matches 0", "ret_run_cmd_unwound")

			command("scoreboard players set tail_ran ret 0")
			command("scoreboard players set rrf ret 99")
			command("scoreboard players set rrfs ret 99")
			command("execute store result score rrf ret store success score rrfs ret run function retpin:ret_run_failcmd")
			expect("if score rrf ret matches 0", "ret_run_failcmd_result")
			expect("if score rrfs ret matches 0", "ret_run_failcmd_success")
			expect("if score tail_ran ret matches 0", "ret_run_failcmd_unwound")

			command("scoreboard players set tail_ran ret 0")
			command("scoreboard players set rre ret 99")
			command("scoreboard players set rres ret 99")
			command("execute store result score rre ret store success score rres ret run function retpin:ret_run_empty_exec")
			expect("if score rre ret matches 0", "ret_run_empty_result")
			expect("if score rres ret matches 0", "ret_run_empty_success")
			expect("if score tail_ran ret matches 0", "ret_run_empty_unwound")

			// 6. return run function (with return & fallthrough without return) + 3-level chain.
			command("scoreboard players set tail_ran ret 0")
			command("scoreboard players set trace ret 0")
			command("execute store result score rrfn ret store success score rrfns ret run function retpin:ret_run_fn")
			expect("if score rrfn ret matches 42", "ret_run_fn_result")
			expect("if score rrfns ret matches 1", "ret_run_fn_success")
			expect("if score trace ret matches 1", "ret_run_fn_child_unwound")
			expect("if score tail_ran ret matches 0", "ret_run_fn_parent_unwound")

			command("scoreboard players set tail_ran ret 0")
			command("scoreboard players set trace ret 0")
			command("scoreboard players set rrfnn ret 99")
			command("scoreboard players set rrfnn_s ret 99")
			command("execute store result score rrfnn ret store success score rrfnn_s ret run function retpin:ret_run_fn_noreturn")
			expect("if score rrfnn ret matches 0", "ret_run_fn_noreturn_result")
			expect("if score rrfnn_s ret matches 0", "ret_run_fn_noreturn_success")
			expect("if score trace ret matches 1", "ret_run_fn_noreturn_ran")
			expect("if score tail_ran ret matches 0", "ret_run_fn_noreturn_unwound")

			command("scoreboard players set deep ret 0")
			command("execute store result score deep_res ret run function retpin:deep_outer")
			expect("if score deep ret matches 11", "deep_unwound")
			expect("if score deep_res ret matches 42", "deep_result")

			// 7. Conditional return.
			command("scoreboard players set flag ret 0")
			command("scoreboard players set fell_through ret 0")
			command("execute store result score c0 ret run function retpin:cond_ret")
			expect("if score c0 ret matches 11", "cond_false_result")
			expect("if score fell_through ret matches 1", "cond_false_continued")

			command("scoreboard players set flag ret 1")
			command("scoreboard players set fell_through ret 0")
			command("execute store result score c1 ret run function retpin:cond_ret")
			expect("if score c1 ret matches 77", "cond_true_result")
			expect("if score fell_through ret matches 0", "cond_true_unwound")

			// 8. Multi-function tags (accumulator sum + fail_none + none_pair + return run tag).
			command("execute store result score tsum ret store success score tsum_s ret run function #retpin:sum")
			expect("if score tsum ret matches 7", "tag_sum")
			expect("if score tsum_s ret matches 1", "tag_sum_success")

			command("scoreboard players set tfn ret 99")
			command("scoreboard players set tfn_s ret 99")
			command("execute store result score tfn ret store success score tfn_s ret run function #retpin:fail_none")
			expect("if score tfn ret matches 0", "tag_fail_none_result")
			expect("if score tfn_s ret matches 1", "tag_fail_none_success")

			command("scoreboard players set tnone ret 99")
			command("execute store result score tnone ret run function #retpin:none_pair")
			expect("if score tnone ret matches 99", "tag_none_untouched")

			command("execute store result score trs ret run return run function #retpin:ret_second")
			expect("if score trs ret matches 4", "ret_run_tag_second")

			// 9. execute store storage inside function + top-level return.
			command("function retpin:store_storage")
			expect("if score after_storage ret matches 1", "store_storage_after")
			expect("if data storage retpin:out {val:42,ok:0b}", "store_storage_values")

			command("execute store result score top_r ret store success score top_s ret run return 123")
			expect("if score top_r ret matches 123", "top_return_result")
			expect("if score top_s ret matches 1", "top_return_success")
			command("scoreboard players set top_fr ret 9")
			command("scoreboard players set top_fs ret 9")
			command("execute store result score top_fr ret store success score top_fs ret run return fail")
			expect("if score top_fr ret matches 0", "top_return_fail_result")
			expect("if score top_fs ret matches 0", "top_return_fail_success")
		})
	}
}

func TestFunctionMacroSubstitutionParity(t *testing.T) {
	const name = "FuncMacro"
	bodies := map[string]string{
		"pack.mcmeta": `{"pack":{"description":"function macro parity","min_format":107,"max_format":107}}`,
		"data/macpin/function/set_ret.mcfunction": strings.Join([]string{
			"scoreboard players add calls mac 1",
			"$scoreboard players set $(holder) mac $(val)",
			"$return $(ret)",
		}, "\n") + "\n",
		"data/macpin/function/dollar_short.mcfunction": "$scoreboard players set $$(holder) mac $(val)\n",
		"data/macpin/function/say_fmt.mcfunction":      "$say FMT:$(a)|$(b)|$(c)|$(d)|$(e)\n",
		"data/macpin/function/store_nbt.mcfunction":    "$data modify storage macpin:dst out set value $(payload)\n",
		"data/macpin/function/from_ent.mcfunction":     "$scoreboard players set $(CustomName) mac 31\n",
		"data/macpin/function/from_block.mcfunction":   "$scoreboard players set $(CustomName) mac 44\n",
		"data/macpin/function/plain.mcfunction":        "scoreboard players add plain_runs mac 1\nreturn 9\n",
		"data/macpin/function/bad_sub.mcfunction": strings.Join([]string{
			"scoreboard players add bad_ran mac 1",
			"$$(cmd)",
		}, "\n") + "\n",
		"data/macpin/function/countdown.mcfunction": strings.Join([]string{
			"scoreboard players add steps mac 1",
			"$scoreboard players set cur mac $(n)",
			"execute if score cur mac matches ..0 run return 100",
			"scoreboard players remove cur mac 1",
			"execute store result storage macpin:rec n int 1 run scoreboard players get cur mac",
			"return run function macpin:countdown with storage macpin:rec",
		}, "\n") + "\n",
	}
	dir, files := writeDatapackFiles(t, "macpin", bodies, name)
	tg := requireBlackboxFiles(t, nil, files, func(s *server.Server) { s.WorldDir = dir })
	defer tg.cleanup()

	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			c, pr, pw := joinPlayBlackbox(t, target.addr, name)
			defer c.Close()
			drainToJoinBlackbox(t, target.name, pr)
			awaitPlayReadyBlackbox(t, target.name, c, pr, pw)
			sink := newChatSinkResolvedTP(pr, pw)
			serial := 0
			command := func(cmd string) []string {
				sendCommand(t, pw, cmd)
				serial++
				marker := fmt.Sprintf("MAC_END_%d", serial)
				sendCommand(t, pw, "say "+marker)
				return waitForExactSayBB(t, sink, marker, 20*time.Second)
			}
			expect := func(condition, label string) {
				t.Helper()
				marker := "MAC_OK_" + label
				if !structureSaidBB(command("execute "+condition+" run say "+marker), marker) {
					t.Errorf("%s: %s", label, condition)
				}
			}

			command("tick freeze")
			command("scoreboard objectives add mac dummy")

			// 1. Inline SNBT compound (byte, long, string).
			command(`execute store result score r1 mac run function macpin:set_ret {holder:"alpha",val:15b,ret:77L}`)
			expect("if score alpha mac matches 15", "inline_val")
			expect("if score r1 mac matches 77", "inline_ret")

			// 2. Literal $ and ShortTag (no 's' suffix).
			command(`function macpin:dollar_short {holder:"k",val:88s}`)
			expect("if score $k mac matches 88", "dollar_and_short_tag")

			// 3. DecimalFormat("#") float/double & raw string formatting parity.
			fmtLines := command(`function macpin:say_fmt {a:0.5d,b:-0.5d,c:1.0d,d:1.25f,e:"hi there"}`)
			if !structureSaidBB(fmtLines, "FMT:.5|-.5|1|1.25|hi there") {
				t.Errorf("float/string formatting mismatch")
			}

			// 4. Compound/list substitution.
			command(`function macpin:store_nbt {payload:{b:1b,a:[1,2]}}`)
			expect("if data storage macpin:dst {out:{a:[1,2],b:1b}}", "compound_list_sub")

			// 5. with storage <id> [path].
			command(`data merge storage macpin:args {nested:{holder:"beta",val:23,ret:5},scalar:12}`)
			command(`execute store result score r2 mac run function macpin:set_ret with storage macpin:args nested`)
			expect("if score beta mac matches 23", "with_storage_val")
			expect("if score r2 mac matches 5", "with_storage_ret")

			// 6. with entity <sel>.
			command(`summon minecraft:armor_stand 8 -58 8 {Tags:["mac_src"],CustomName:"gamma",NoGravity:1b,Marker:1b}`)
			command(`function macpin:from_ent with entity @e[tag=mac_src,limit=1]`)
			expect("if score gamma mac matches 31", "with_entity")

			// 7. with block <x> <y> <z>.
			command(`setblock 8 -59 8 minecraft:chest{CustomName:"delta"} replace`)
			command(`function macpin:from_block with block 8 -59 8`)
			expect("if score delta mac matches 44", "with_block")

			// 8. Plain function ignores arguments.
			command(`execute store result score rplain mac run function macpin:plain {unused:1}`)
			expect("if score rplain mac matches 9", "plain_ignores_args")

			// 9. Recursive macro with storage + return run.
			command("scoreboard players set steps mac 0")
			command(`execute store result score rrec mac run function macpin:countdown {n:3}`)
			expect("if score steps mac matches 4", "recursive_macro_steps")
			expect("if score rrec mac matches 100", "recursive_macro_ret")

			// 10. Error parity: missing args, missing key, non-compound path, bad substituted command.
			command("scoreboard players set calls mac 0")
			command("scoreboard players set err_ok mac 9")
			missAll := command(`execute store success score err_ok mac run function macpin:set_ret`)
			expect("if score calls mac matches 0", "missing_all_no_exec")
			expect("if score err_ok mac matches 0", "missing_all_store_fail")
			if !hasChatComponent(missAll, "commands.function.instantiationFailure", nil) {
				t.Errorf("missing args did not emit commands.function.instantiationFailure")
			}

			missOne := command(`function macpin:set_ret {holder:"x",val:1}`)
			expect("if score calls mac matches 0", "missing_one_no_exec")
			if !hasChatComponent(missOne, "commands.function.instantiationFailure", nil) {
				t.Errorf("missing key did not emit commands.function.instantiationFailure")
			}

			command("scoreboard players set err_ok mac 9")
			notComp := command(`execute store success score err_ok mac run function macpin:set_ret with storage macpin:args scalar`)
			expect("if score err_ok mac matches 0", "not_compound_store_fail")
			if !hasChatComponent(notComp, "commands.function.error.argument_not_compound", func(args []any) bool {
				return len(args) == 1 && args[0] == "INT"
			}) {
				t.Errorf("non-compound path did not emit argument_not_compound INT")
			}

			command("scoreboard players set bad_ran mac 0")
			for _, badCmd := range []string{`/say nope`, `tick query`, `unknown_literal 123`} {
				badLines := command(`function macpin:bad_sub {cmd:"` + badCmd + `"}`)
				if !hasChatComponent(badLines, "commands.function.instantiationFailure", nil) {
					t.Errorf("bad substituted command %q did not emit instantiationFailure", badCmd)
				}
			}
			expect("if score bad_ran mac matches 0", "bad_sub_no_side_effect")
		})
	}
}

func TestFunctionLineContinuationParity(t *testing.T) {
	const name = "FuncCont"
	bodies := map[string]string{
		"pack.mcmeta": `{"pack":{"description":"function line continuation parity","min_format":107,"max_format":107}}`,
		"data/contpin/function/valid.mcfunction": "  score\\  \r\n" +
			"  board players set \\\n" +
			"    joined cont 10\n" +
			"# comment \\\n" +
			"scoreboard players set swallowed cont 1\n" +
			"say hello \\\n" +
			"# kept\n" +
			"$scoreboard players add \\\n" +
			"  $(holder) cont $(n)\n" +
			"\\\n" +
			"   \n",
		"data/contpin/function/bad_eof.mcfunction":        "say hi \\\n",
		"data/contpin/function/bad_novar.mcfunction":      "$say no variables\n",
		"data/contpin/function/bad_unterm.mcfunction":     "$say $(oops\n",
		"data/contpin/function/bad_varname.mcfunction":    "$say $(bad-name)\n",
		"data/contpin/function/bad_cont_slash.mcfunction": "\\\n/say nope\n",
	}
	dir, files := writeDatapackFiles(t, "contpin", bodies, name)
	tg := requireBlackboxFiles(t, nil, files, func(s *server.Server) { s.WorldDir = dir })
	defer tg.cleanup()

	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			c, pr, pw := joinPlayBlackbox(t, target.addr, name)
			defer c.Close()
			drainToJoinBlackbox(t, target.name, pr)
			awaitPlayReadyBlackbox(t, target.name, c, pr, pw)
			sink := newChatSinkResolvedTP(pr, pw)
			serial := 0
			command := func(cmd string) []string {
				sendCommand(t, pw, cmd)
				serial++
				marker := fmt.Sprintf("CONT_END_%d", serial)
				sendCommand(t, pw, "say "+marker)
				return waitForExactSayBB(t, sink, marker, 20*time.Second)
			}
			expect := func(condition, label string) {
				t.Helper()
				marker := "CONT_OK_" + label
				if !structureSaidBB(command("execute "+condition+" run say "+marker), marker) {
					t.Errorf("%s: %s", label, condition)
				}
			}

			command("tick freeze")
			command("scoreboard objectives add cont dummy")
			command("scoreboard players set swallowed cont 0")
			lines := command(`function contpin:valid {holder:"joined",n:5}`)
			expect("if score joined cont matches 15", "continuation_and_macro_sum")
			expect("if score swallowed cont matches 0", "comment_continuation_swallowed")
			if !structureSaidBB(lines, "hello # kept") {
				t.Errorf("command continuation onto # line did not emit 'hello # kept'")
			}

			for _, bad := range []string{"bad_eof", "bad_novar", "bad_unterm", "bad_varname", "bad_cont_slash"} {
				badLines := command("function contpin:" + bad)
				if !hasChatComponent(badLines, "arguments.function.unknown", func(args []any) bool {
					return len(args) == 1 && args[0] == "contpin:"+bad
				}) {
					t.Errorf("invalid function contpin:%s did not fail to load (expected arguments.function.unknown)", bad)
				}
			}
		})
	}
}
