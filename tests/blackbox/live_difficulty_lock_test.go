//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
)

const rawDifficultyActor = "DifficultyIO"

func TestLiveDifficultyLockParity(t *testing.T) {
	jar := blackboxJar(t)
	port := func(t *testing.T) int {
		t.Helper()
		p, ok := freePort()
		if !ok {
			t.Skip("loopback unavailable")
		}
		return p
	}
	t.Run("official", func(t *testing.T) {
		dir := t.TempDir()
		t.Cleanup(func() {
			if t.Failed() {
				t.Logf("official server log tail:\n%s", vanillaLogTailText(dir))
			}
		})
		addr, say, wait := vanillaConsole(t, jar, port(t), map[string]string{"difficulty": "hard"}, map[string]string{"ops.json": opsJSONFor(rawDifficultyActor)}, dir)
		t.Cleanup(func() {
			say("stop")
			if code := wait(); code != 0 {
				t.Errorf("official shutdown exit %d", code)
			}
		})
		checkRawLiveDifficulty(t, addr)
	})
	t.Run("mc-go", func(t *testing.T) {
		apply := blackboxProperties(t, "difficulty=hard\ngamemode=creative\n")
		addr := startMcGoCfg(t, port(t), func(s *server.Server) {
			apply(s)
			s.OpsRequired = true
			s.SetOpLevel(rawDifficultyActor, 4)
		})
		checkRawLiveDifficulty(t, addr)
	})
}

func checkRawLiveDifficulty(t *testing.T, addr string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	actor := compactSaveOpen(t, ctx, addr, 776, rawDifficultyActor)
	checkRawDifficultyJoin(t, actor, server.DifficultyHard)

	// Start with the known positive single-actor fixture. Each following
	// request waits for the actual, exact owner receipt.
	sendAndWaitRawDifficulty(t, ctx, actor, "single-actor lock", server.IDPlayLockDifficultySB, 1, [2]byte{server.DifficultyHard, 1})
	sendAndWaitRawDifficulty(t, ctx, actor, "single-actor unlock", server.IDPlayLockDifficultySB, 0, [2]byte{server.DifficultyHard, 0})
	sendAndWaitRawDifficulty(t, ctx, actor, "single-actor unlocked Normal", server.IDPlayChangeDifficultySB, server.DifficultyNormal, [2]byte{server.DifficultyNormal, 0})

	watcher := compactSaveOpen(t, ctx, addr, 776, "DifficultyWire")
	checkRawDifficultyJoin(t, watcher, server.DifficultyNormal)
	sendAndWaitRawDifficulty(t, ctx, actor, "two-actor lock", server.IDPlayLockDifficultySB, 1, [2]byte{server.DifficultyNormal, 1})
	checkRawDifficultyPhase(t, ctx, actor, watcher, "RAW_DIFFICULTY_LOCKED", [][2]byte{{server.DifficultyNormal, 1}}, "")

	mixedSend(t, actor, server.IDPlayChangeDifficultySB, []byte{server.DifficultyEasy})
	checkRawDifficultyPhase(t, ctx, actor, watcher, "RAW_DIFFICULTY_CHANGE_WHILE_LOCKED", nil, "normal")
	sendAndWaitRawDifficulty(t, ctx, actor, "two-actor unlock", server.IDPlayLockDifficultySB, 0, [2]byte{server.DifficultyNormal, 0})
	checkRawDifficultyPhase(t, ctx, actor, watcher, "RAW_DIFFICULTY_UNLOCKED", [][2]byte{{server.DifficultyNormal, 0}}, "")
	sendAndWaitRawDifficulty(t, ctx, actor, "two-actor unlocked Peaceful", server.IDPlayChangeDifficultySB, server.DifficultyPeaceful, [2]byte{server.DifficultyPeaceful, 0})
	checkRawDifficultyPhase(t, ctx, actor, watcher, "RAW_DIFFICULTY_CHANGE_WHILE_UNLOCKED", [][2]byte{{server.DifficultyPeaceful, 0}}, "peaceful")
}

func checkRawDifficultyJoin(t *testing.T, client *conformance.PlayClient, difficulty byte) {
	t.Helper()
	count := 0
	for _, p := range client.InitialPackets() {
		if p.ID == server.IDPlayDifficulty {
			count++
			if want := []byte{difficulty, 0}; !bytes.Equal(p.Data, want) {
				t.Fatalf("%s Join Difficulty=%x, want %x", client.Username(), p.Data, want)
			}
		}
	}
	if count != 1 {
		t.Fatalf("%s got %d Join Difficulty packets, want one", client.Username(), count)
	}
}

func sendAndWaitRawDifficulty(t *testing.T, ctx context.Context, actor *conformance.PlayClient, phase string, id int32, payload byte, want [2]byte) {
	t.Helper()
	mixedSend(t, actor, id, []byte{payload})
	waitCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	p, err := actor.WaitPacket(waitCtx, func(p conformance.Packet) bool { return p.ID == server.IDPlayDifficulty })
	if err != nil || !bytes.Equal(p.Data, want[:]) {
		t.Fatalf("%s sent %x:%02x, direct Difficulty=%x err=%v, want %x", phase, id, payload, p.Data, err, want)
	}
	t.Logf("%s sent %x:%02x; direct Difficulty %x", phase, id, payload, p.Data)
}

func checkRawDifficultyPhase(t *testing.T, ctx context.Context, actor, watcher *conformance.PlayClient, marker string, watcherUpdates [][2]byte, wantDifficulty string) {
	t.Helper()
	if wantDifficulty != "" {
		if err := actor.Command("difficulty"); err != nil {
			t.Fatal(err)
		}
	}
	if err := actor.Command("say " + marker); err != nil {
		t.Fatal(err)
	}
	var replies []string
	for _, client := range []*conformance.PlayClient{actor, watcher} {
		var updates [][2]byte
		waitCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		_, err := client.WaitPacket(waitCtx, func(p conformance.Packet) bool {
			switch p.ID {
			case server.LatestVersion().IDs.PlayDisguisedChat:
				return structureSaidBB([]string{"0x21:" + string(p.Data)}, marker)
			case server.IDPlayDifficulty:
				if len(p.Data) != 2 || p.Data[0] > server.DifficultyHard || p.Data[1] > 1 {
					t.Fatalf("%s %s malformed Difficulty %x", marker, client.Username(), p.Data)
				}
				updates = append(updates, [2]byte(p.Data))
			case server.IDPlaySystemChatCB:
				if client != actor || wantDifficulty == "" {
					break
				}
				component, err := compactSaveComponent(p)
				if err != nil {
					t.Fatal(err)
				}
				if component["translate"] == "commands.difficulty.query" {
					args := nbtArgs(component)
					if len(args) != 1 {
						t.Fatalf("%s difficulty query args %#v", marker, args)
					}
					inner, _ := args[0].(map[string]any)
					key, _ := inner["translate"].(string)
					replies = append(replies, key)
				}
			}
			return false
		})
		cancel()
		if err != nil {
			t.Fatalf("%s %s marker: %v", marker, client.Username(), err)
		}
		var want [][2]byte
		if client == watcher {
			want = watcherUpdates
		}
		if !slices.Equal(updates, want) {
			t.Errorf("%s %s Difficulty through marker = %x, want %x", marker, client.Username(), updates, want)
		}
		t.Logf("%s %s through exact marker: Difficulty %x", marker, client.Username(), updates)
	}
	if wantDifficulty != "" {
		want := []string{"options.difficulty." + wantDifficulty}
		if !slices.Equal(replies, want) {
			t.Errorf("%s authoritative difficulty replies = %v, want %v", marker, replies, want)
		}
	}
}
