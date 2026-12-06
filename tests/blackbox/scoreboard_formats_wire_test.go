package blackbox

import (
	"bytes"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestScoreboardFormatsWireParity(t *testing.T) {
	const player, name = "ScoreWire", "wirefmt"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(player)}, func(s *server.Server) {
		s.SetOpLevel(player, 4)
	})
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, player)
			for _, cmd := range []string{
				`scoreboard objectives add wirefmt dummy "Wire"`,
				"scoreboard players set ScoreWire wirefmt -17",
				"scoreboard objectives setdisplay sidebar wirefmt",
			} {
				capturePlayCommand(t, peer, cmd)
			}
			assertBody := func(cmd string, id int32, want []byte) {
				t.Helper()
				var seen int
				for _, p := range capturePlayCommand(t, peer, cmd, id) {
					if p.ID != id {
						continue
					}
					seen++
					if !bytes.Equal(p.Data, want) {
						t.Fatalf("%q body %x, want %x", cmd, p.Data, want)
					}
				}
				if seen != 1 {
					t.Fatalf("%q emitted %d updates, want one", cmd, seen)
				}
			}
			var objective, score protocol.Buffer
			objective.String(name)
			objective.Byte(2)
			if err := nbt.WriteUnnamed(&objective, "Wire"); err != nil {
				t.Fatal(err)
			}
			objective.VarInt(0)
			score.String(player)
			score.String(name)
			score.VarInt(-17)
			baseScore := bytes.Clone(score.Bytes())
			score.Bool(true)
			if err := nbt.WriteUnnamed(&score, "Player score"); err != nil {
				t.Fatal(err)
			}
			assertBody(`scoreboard players display name @s wirefmt "Player score"`, server.IDPlayUpdateScore, append(bytes.Clone(score.Bytes()), 0))
			for _, format := range []struct {
				cmd  string
				kind byte
				data any
			}{{"blank", 0, nil}, {`fixed "pts"`, 2, "pts"}, {`styled {color:"red"}`, 1, map[string]any{"color": "red"}}, {"", 0, nil}} {
				var suffix protocol.Buffer
				suffix.Bool(format.cmd != "")
				tail := ""
				if format.cmd != "" {
					tail = " " + format.cmd
					suffix.VarInt(int32(format.kind))
					if format.data != nil {
						if err := nbt.WriteUnnamed(&suffix, format.data); err != nil {
							t.Fatal(err)
						}
					}
				}
				assertBody("scoreboard objectives modify wirefmt numberformat"+tail, server.IDPlayObjectiveCB,
					append(bytes.Clone(objective.Bytes()), suffix.Bytes()...))
				assertBody("scoreboard players display numberformat @s wirefmt"+tail, server.IDPlayUpdateScore,
					append(bytes.Clone(score.Bytes()), suffix.Bytes()...))
			}
			assertBody("scoreboard players display name @s wirefmt", server.IDPlayUpdateScore, append(baseScore, 0, 0))
		})
	}
}
