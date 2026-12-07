//go:build blackbox

package blackbox

import (
	"maps"
	"path/filepath"
	"reflect"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type teamComponentUpdate struct {
	method                  byte
	display, prefix, suffix any
}

func TestTeamComponentCommandParity(t *testing.T) {
	const actor = "TeamText"
	goWorld := filepath.Join(t.TempDir(), "world")
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(actor)}, func(s *server.Server) {
		s.WorldDir = goWorld
		s.SetOpLevel(actor, 4)
	})
	defer targets.cleanup()

	initial := map[string]any{"text": "Writers Guild", "color": "gold", "bold": int8(1)}
	display := map[string]any{
		"text": "Round", "italic": int8(1),
		"extra": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"text": " trip", "color": "aqua"}}},
	}
	prefix := map[string]any{"text": "[W] ", "bold": int8(1)}
	suffix := map[string]any{"text": " !!", "color": "red", "italic": int8(0)}
	steps := []struct {
		command, receipt string
		args             []any
		updates          []teamComponentUpdate
	}{
		{`team add Writers {text:"Writers Guild",color:"gold",bold:true}`, "commands.team.add.success", teamTextDisplayReply(initial),
			[]teamComponentUpdate{{0, "Writers", "", ""}, {2, initial, "", ""}}},
		{`team modify Writers displayName [{text:"Round",italic:true},{text:" trip",color:"aqua"}]`, "commands.team.option.name.success", teamTextDisplayReply(display),
			[]teamComponentUpdate{{2, display, "", ""}}},
		{`team modify Writers displayName {italic:true,text:"Round",extra:[{color:"aqua",text:" trip"}]}`, "commands.team.option.name.unchanged", nil, nil},
		{`team modify Writers prefix {text:"[W] ",bold:true}`, "commands.team.option.prefix.success", []any{prefix},
			[]teamComponentUpdate{{2, display, prefix, ""}}},
		{`team modify Writers suffix {text:" !!",color:"red",italic:false}`, "commands.team.option.suffix.success", []any{suffix},
			[]teamComponentUpdate{{2, display, prefix, suffix}}},
		{`team modify Writers prefix {text:"unused"} trailing`, "command.unknown.argument", nil, nil},
		{`team modify Writers suffix {text:"incomplete"`, "argument.literal.incorrect", []any{","}, nil},
	}
	wantSave := map[string]any{"Teams": nbt.List{Elem: nbt.TagCompound, Items: []any{
		map[string]any{"Name": "Writers", "DisplayName": display, "MemberNamePrefix": prefix, "MemberNameSuffix": suffix},
	}}}

	for _, target := range []struct{ name, addr, world string }{
		{"vanilla", targets.vanilla, filepath.Join(vanillaDirForDebug, "world")},
		{"mc-go", targets.mcgo, goWorld},
	} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, actor)
			for _, step := range steps {
				packets := capturePlayCommand(t, peer, step.command, 0x6d)
				var updates []teamComponentUpdate
				for _, p := range packets {
					if p.ID == 0x6d {
						updates = append(updates, decodeTeamTextUpdate(t, p.Data))
					}
				}
				if !reflect.DeepEqual(updates, step.updates) {
					t.Errorf("%s: updates = %#v, want %#v", step.command, updates, step.updates)
				}
				if args := movingBorderReply(t, packets, step.receipt); !reflect.DeepEqual(args, step.args) {
					t.Errorf("%s: reply args = %#v, want %#v", step.command, args, step.args)
				}
			}
			movingBorderReply(t, capturePlayCommand(t, peer, "save-all flush"), "commands.save.success")
			if got := readScoreboardSave(t, target.world); !reflect.DeepEqual(got, wantSave) {
				t.Errorf("team save = %#v, want %#v", got, wantSave)
			}
		})
	}
}

func teamTextDisplayReply(display map[string]any) []any {
	decorated := maps.Clone(display)
	decorated["insertion"] = "Writers"
	decorated["hover_event"] = map[string]any{"action": "show_text", "value": "Writers"}
	return []any{map[string]any{
		"translate": "chat.square_brackets",
		"with":      nbt.List{Elem: nbt.TagCompound, Items: []any{decorated}},
	}}
}

func decodeTeamTextUpdate(t *testing.T, data []byte) teamComponentUpdate {
	t.Helper()
	r := protocol.NewPacketReader(data)
	name, nameErr := r.String()
	method, methodErr := r.Byte()
	display, displayErr := r.UnnamedTag()
	prefix, prefixErr := r.UnnamedTag()
	suffix, suffixErr := r.UnnamedTag()
	vis, visErr := r.VarInt()
	collision, collisionErr := r.VarInt()
	color, colorErr := r.Bool()
	flags, flagsErr := r.Byte()
	if name != "Writers" || vis != 0 || collision != 0 || color || flags != 3 ||
		nameErr != nil || methodErr != nil || displayErr != nil || prefixErr != nil ||
		suffixErr != nil || visErr != nil || collisionErr != nil || colorErr != nil || flagsErr != nil {
		t.Fatalf("invalid team update: %x", data)
	}
	if method == 0 {
		if members, err := r.VarInt(); err != nil || members != 0 {
			t.Fatalf("team creation members = %d/%v, want zero", members, err)
		}
	}
	if r.Remaining() != 0 {
		t.Fatalf("team update has %d trailing bytes", r.Remaining())
	}
	return teamComponentUpdate{method, display, prefix, suffix}
}
