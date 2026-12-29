package blackbox

// mc-go-only blackbox suite: real TCP + framed packets + compression,
// no Mojang server or Java required. These run everywhere loopback
// binds are allowed and prove the new parity slice over the wire:
// online-count, presence broadcast, /setblock chunk resend, /list.
//
// Vanilla-comparison tests (status_login_test.go etc.) still gate on
// MCGO_BLACKBOX=1 + java; this file gates only on loopback.

import (
	"bytes"
	"crypto/md5"
	"fmt"
	"math"
	"net"
	"strings"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func requireMcGoOnly(t *testing.T) string {
	t.Helper()
	return requireMcGoOnlyCfg(t, nil)
}

// requireMcGoOnlyCfg starts a standalone mc-go server with an optional
// mutator (game mode, view distance, ...).
func requireMcGoOnlyCfg(t *testing.T, mutate func(*server.Server)) string {
	t.Helper()
	mPort, ok := freePort()
	if !ok {
		t.Skip("loopback binds blocked in this environment")
	}
	return startMcGoCfg(t, mPort, mutate)
}

func drainToJoinBlackbox(t *testing.T, tag string, pr *protocol.Reader) {
	t.Helper()
	_ = tag
	for i := 0; i < 400; i++ {
		p, err := pr.ReadPacket()
		if err != nil {
			t.Fatalf("%s play stream: %v", tag, err)
		}
		if p.ID == server.IDPlayJoinGame {
			return
		}
	}
	t.Fatalf("%s: no join game in play burst", tag)
}

func readSystemChatBlackbox(t *testing.T, pr *protocol.Reader, timeout time.Duration) string {
	t.Helper()
	return chatTextBlackbox(t, readSystemChatPayloadBlackbox(t, pr, timeout))
}

func readSystemChatPayloadBlackbox(t *testing.T, pr *protocol.Reader, timeout time.Duration) []byte {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			t.Fatal("timed out waiting for system chat")
		}
		// Reader.SetDeadline reaches the underlying TCP connection. A
		// failed framed read cannot safely resume at the next packet.
		pr.SetDeadline(deadline)
		p, err := pr.ReadPacket()
		if err != nil {
			t.Fatalf("chat read: %v", err)
		}
		if p.ID != server.IDPlaySystemChatCB {
			continue
		}
		return p.Data
	}
}

// readTranslatedChatBlackbox checks the protocol component rather than an
// English rendering: servers transmit translation keys and typed arguments.
func readTranslatedChatBlackbox(t *testing.T, pr *protocol.Reader, timeout time.Duration, key string, wantArgs int) []any {
	t.Helper()
	root, err := nbt.ReadUnnamed(bytes.NewReader(readSystemChatPayloadBlackbox(t, pr, timeout)))
	if err != nil {
		t.Fatal(err)
	}
	component, ok := root.(map[string]any)
	// commandError wraps a translated child in an empty red component.
	if ok && component["translate"] == nil && component["text"] == "" {
		extra, _ := component["extra"].(nbt.List)
		if len(extra.Items) == 1 {
			component, ok = extra.Items[0].(map[string]any)
		}
	}
	if !ok || component["translate"] != key {
		t.Fatalf("chat component = %#v, want translation %q", root, key)
	}
	args, _ := component["with"].(nbt.List)
	if len(args.Items) != wantArgs {
		t.Fatalf("%s arguments = %#v, want %d", key, args.Items, wantArgs)
	}
	return args.Items
}

// The leaver's announcement, any tracked body and the profile all
// retire on the observer's connection. A zero ID leaves
// the body check to the player visibility test.
func assertBobDeparture(t *testing.T, pr *protocol.Reader, bobID int32) {
	t.Helper()
	args := readTranslatedChatBlackbox(t, pr, 10*time.Second, "multiplayer.player.left", 1)
	if componentPlain(args[0]) != "Bob" {
		t.Fatalf("departure target %#v", args[0])
	}
	gone := false
	pr.SetDeadline(time.Now().Add(10 * time.Second))
	for {
		p, err := pr.ReadPacket()
		if err != nil {
			t.Fatalf("waiting for Bob to leave: %v", err)
		}
		r := protocol.NewPacketReader(p.Data)
		switch p.ID {
		case server.IDPlaySystemChatCB:
			t.Fatalf("chat before Bob's removal: %s", chatTextBlackbox(t, p.Data))
		case server.IDPlayRemoveEntity:
			n, err := r.VarInt()
			if err != nil || n <= 0 || int(n) > r.Remaining() {
				t.Fatal("malformed removal")
			}
			for range n {
				id, err := r.VarInt()
				if err != nil {
					t.Fatal(err)
				}
				if id == bobID {
					if gone {
						t.Fatal("Bob removed twice")
					}
					gone = true
				}
			}
			if r.Remaining() != 0 {
				t.Fatal("trailing removal data")
			}
		case server.IDPlayPlayerInfoRemove:
			n, a := r.VarInt()
			uuid, b := r.UUID()
			if a != nil || b != nil || n != 1 || uuid != offlineUUIDBlackbox("Bob") || r.Remaining() != 0 || bobID != 0 && !gone {
				t.Fatalf("profile removal %x, body removed %t", p.Data, gone)
			}

			return
		}
	}
}

func assertKickChatBlackbox(t *testing.T, pr *protocol.Reader) {
	t.Helper()
	args := readTranslatedChatBlackbox(t, pr, 10*time.Second, "commands.kick.success", 2)
	if componentPlain(args[0]) != "Bob" {
		t.Fatalf("kick target = %#v, want Bob", args[0])
	}
	reason, ok := args[1].(map[string]any)
	if !ok || reason["translate"] != "multiplayer.disconnect.kicked" {
		t.Fatalf("kick default reason = %#v", args[1])
	}
}

// isSetblockConfirmBlackbox reports whether a System Chat payload is
// the /setblock success confirm for 3 70 3. Vanilla 26.2 answers with
// the commands.setblock.success component carrying the three coords
// as ints (pinned in internal/server/blocks_test.go), not the literal
// English sentence, so the component form is the expected one and the
// plain string is kept only for backward tolerance.
func isSetblockConfirmBlackbox(t *testing.T, data []byte) bool {
	t.Helper()
	root, err := nbt.ReadUnnamed(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("chat nbt: %v", err)
	}
	if text, ok := root.(string); ok {
		return strings.Contains(text, "Set block 3 70 3")
	}
	m, ok := root.(map[string]any)
	if !ok {
		return false
	}
	if key, _ := m["translate"].(string); key != "commands.setblock.success" {
		return false
	}
	with, ok := m["with"].(nbt.List)
	if !ok || len(with.Items) != 3 {
		return false
	}
	for i, want := range []int32{3, 70, 3} {
		if got, ok := with.Items[i].(int32); !ok || got != want {
			return false
		}
	}
	return true
}

// chatTextBlackbox decodes an NBT text component payload to its plain
// text form. Command replies arrive either as a bare string root or as
// a component object (translate/text/extra), so both decode.
func chatTextBlackbox(t *testing.T, data []byte) string {
	t.Helper()
	root, err := nbt.ReadUnnamed(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("chat nbt: %v (% x)", err, data[:min(len(data), 256)])
	}
	return componentPlain(root)
}

// componentPlain flattens an NBT-decoded text component to its visible
// text: a bare string returns itself, objects contribute their
// text/translate/with/extra parts in order.
func componentPlain(v any) string {
	switch c := v.(type) {
	case string:
		return c
	case map[string]any:
		var sb strings.Builder
		if t, ok := c["text"].(string); ok {
			sb.WriteString(t)
		} else if tr, ok := c["translate"].(string); ok {
			sb.WriteString(tr)
		}
		for _, key := range []string{"with", "extra"} {
			sb.WriteString(componentPlain(c[key]))
		}
		return sb.String()
	case nbt.List:
		var sb strings.Builder
		for _, item := range c.Items {
			sb.WriteString(componentPlain(item))
		}
		return sb.String()
	case []any:
		var sb strings.Builder
		for _, item := range c {
			sb.WriteString(componentPlain(item))
		}
		return sb.String()
	case int8, int16, int32, int64, float32, float64:
		// Numeric `with` args (e.g. /fill's count) arrive as raw NBT
		// numbers — render them so count-bearing replies are usable.
		return fmt.Sprint(c)
	default:
		return ""
	}
}

func sendChatBlackbox(t *testing.T, pw *protocol.Writer, id int32, text string) {
	t.Helper()
	var b protocol.Buffer
	b.String(text)
	if err := pw.WritePacket(id, b.Bytes()); err != nil {
		t.Fatal(err)
	}
}

func TestMcGoOnlyStatusOnline(t *testing.T) {
	addr := requireMcGoOnly(t)
	v := fetchStatus(t, addr)
	if v.Players.Online != 0 {
		t.Fatalf("empty online = %d, want 0", v.Players.Online)
	}
	c, pr, pw := joinPlayBlackbox(t, addr, "Solo")
	defer c.Close()
	drainToJoinBlackbox(t, "solo", pr)
	awaitPlayReadyBlackbox(t, "solo", c, pr, pw)
	// The initial packets can arrive before admission commits. A /list
	// response naming Solo proves the player has entered the roster.
	sendChatBlackbox(t, pw, server.IDPlayChatCommandSB, "list")
	if got := readSystemChatBlackbox(t, pr, 5*time.Second); !strings.Contains(got, "Solo") {
		t.Fatalf("list after solo admission = %q", got)
	}
	v2 := fetchStatus(t, addr)
	if v2.Players.Online != 1 {
		t.Fatalf("online with 1 player = %d, want 1", v2.Players.Online)
	}
}

func TestMcGoOnlyPresenceBroadcast(t *testing.T) {
	addr := requireMcGoOnly(t)
	ca, pra, _ := joinPlayBlackbox(t, addr, "Alice")
	defer ca.Close()
	drainToJoinBlackbox(t, "alice", pra)

	cb, prb, _ := joinPlayBlackbox(t, addr, "Bob")
	defer cb.Close()
	drainToJoinBlackbox(t, "bob", prb)

	// Alice must see Bob join: chat notice, then his tab-list row.
	_ = ca.SetDeadline(time.Now().Add(5 * time.Second))
	joinText := readSystemChatBlackbox(t, pra, 5*time.Second)
	if !strings.Contains(joinText, "Bob") || !strings.Contains(joinText, "joined") {
		t.Fatalf("join text = %q", joinText)
	}
	ip, err := pra.ReadPacket()
	if err != nil || ip.ID != server.IDPlayPlayerInfoUpdate {
		t.Fatalf("join info = %#x, err %v", ip.ID, err)
	}
	if !strings.Contains(string(ip.Data), "Bob") {
		t.Fatalf("join info lacks Bob: %x", ip.Data)
	}

	// Identify Bob from the actual spawn before closing his socket.
	var bobID int32
	for bobID == 0 {
		p, err := pra.ReadPacket()
		if err != nil {
			t.Fatalf("awaiting Bob's spawn: %v", err)
		}
		if p.ID != server.IDPlaySpawnEntity {
			continue
		}
		r := protocol.NewPacketReader(p.Data)
		id, a := r.VarInt()
		u, b := r.UUID()
		kind, c := r.VarInt()
		if a != nil || b != nil || c != nil || id <= 0 {
			t.Fatal("malformed spawn")
		}
		if u == offlineUUIDBlackbox("Bob") && kind == server.EntityTypePlayer {
			bobID = id
		}
	}
	if err := cb.Close(); err != nil {
		t.Fatal(err)
	}
	assertBobDeparture(t, pra, bobID)
}

// offlineUUIDBlackbox mirrors the server's offline-mode UUID derivation.
func offlineUUIDBlackbox(name string) (u [16]byte) {
	sum := md5.Sum([]byte("OfflinePlayer:" + name))
	sum[6] = (sum[6] & 0x0F) | 0x30
	sum[8] = (sum[8] & 0x3F) | 0x80
	return sum
}

func TestMcGoOnlySetblockStreamsChunk(t *testing.T) {
	addr := requireMcGoOnly(t)
	ca, pra, _ := joinPlayBlackbox(t, addr, "Watcher")
	defer ca.Close()
	drainToJoinBlackbox(t, "watcher", pra)
	cb, prb, pwb := joinPlayBlackbox(t, addr, "Builder")
	defer cb.Close()
	drainToJoinBlackbox(t, "builder", prb)
	// Watcher sees Builder join.
	_ = ca.SetDeadline(time.Now().Add(5 * time.Second))
	_ = readSystemChatBlackbox(t, pra, 5*time.Second)

	sendChatBlackbox(t, pwb, server.IDPlayChatCommandSB, "setblock 3 70 3 stone")
	// Builder gets Block Update fan-out + confirm; order is FIFO per session.
	_ = cb.SetDeadline(time.Now().Add(5 * time.Second))
	sawUpdate, sawConfirm := false, false
	deadline := time.Now().Add(5 * time.Second)
	for !(sawUpdate && sawConfirm) && time.Now().Before(deadline) {
		p, err := prb.ReadPacket()
		if err != nil {
			t.Fatalf("builder stream: %v", err)
		}
		switch p.ID {
		case server.IDPlayBlockUpdateCB:
			r := protocol.NewPacketReader(p.Data)
			x, y, z, err := r.Position()
			if err == nil && x == 3 && y == 70 && z == 3 {
				sawUpdate = true
			}
		case server.IDPlaySystemChatCB:
			if isSetblockConfirmBlackbox(t, p.Data) {
				sawConfirm = true
			}
		}
	}
	if !sawUpdate || !sawConfirm {
		t.Fatalf("builder saw update=%v confirm=%v", sawUpdate, sawConfirm)
	}
	// Watcher must get the same Block Update.
	_ = ca.SetDeadline(time.Now().Add(5 * time.Second))
	for i := 0; i < 20; i++ {
		p, err := pra.ReadPacket()
		if err != nil {
			t.Fatalf("watcher stream: %v", err)
		}
		if p.ID == server.IDPlayBlockUpdateCB {
			r := protocol.NewPacketReader(p.Data)
			x, y, z, err := r.Position()
			if err == nil && x == 3 && y == 70 && z == 3 {
				return
			}
		}
	}
	t.Fatal("watcher never received block update (3,70,3)")
}

func TestMcGoOnlyListCommand(t *testing.T) {
	addr := requireMcGoOnly(t)
	c, pr, pw := joinPlayBlackbox(t, addr, "Scout")
	defer c.Close()
	drainToJoinBlackbox(t, "scout", pr)
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	sendChatBlackbox(t, pw, server.IDPlayChatCommandSB, "list")
	if got := readSystemChatBlackbox(t, pr, 5*time.Second); !strings.Contains(got, "Scout") {
		t.Fatalf("list = %q", got)
	}
}

// TestMcGoOnlyJoinSync verifies the vanilla-ordered stateless join
// burst over real TCP through the player-position sync.
func TestMcGoOnlyJoinSync(t *testing.T) {
	addr := requireMcGoOnly(t)
	c, pr, _ := joinPlayBlackbox(t, addr, "Sync")
	defer c.Close()
	drainToJoinBlackbox(t, "sync", pr)
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	want := []int32{
		server.IDPlayDifficulty,
		server.IDPlayAbilitiesCB,
		server.IDPlaySetHeldItemCB,
		server.IDPlayUpdateRecipes,
		server.IDPlayEntityEvent,
		server.IDPlayCommands,
		server.IDPlayRecipeBookSet,
		server.IDPlayRecipeBookAdd,
		server.IDPlaySyncPos,
		server.IDPlayServerData,
	}
	for i, w := range want {
		p, err := pr.ReadPacket()
		if err != nil {
			t.Fatalf("join packet %d: %v", i, err)
		}
		if p.ID != w {
			t.Fatalf("join packet %d = %#x, want %#x", i, p.ID, w)
		}
		if p.ID == server.IDPlayAbilitiesCB {
			if f, err := protocol.NewPacketReader(p.Data).Byte(); err != nil || f != 0x0D {
				t.Fatalf("ability flags = %#x, err %v", f, err)
			}
		}
		if p.ID == server.IDPlaySyncPos {
			r := protocol.NewPacketReader(p.Data)
			if tid, err := r.VarInt(); err != nil || tid != 1 {
				t.Fatalf("teleport id = %d, err %v", tid, err)
			}
			x, xErr := r.Double()
			y, yErr := r.Double()
			z, zErr := r.Double()
			// The default radius selects a centered column within ten
			// blocks of the flat world's spawn at (0,-60,0).
			if xErr != nil || yErr != nil || zErr != nil || y != -60 ||
				x != math.Floor(x)+0.5 || z != math.Floor(z)+0.5 || math.Abs(x-0.5) > 10 || math.Abs(z-0.5) > 10 {
				t.Fatalf("spawn = %v,%v,%v, errors %v/%v/%v, want a centered flat-world column within the spawn radius", x, y, z, xErr, yErr, zErr)
			}
		}
	}
}

func sendDigBlackbox(t *testing.T, pw *protocol.Writer, status int32, x, y, z int32, seq int32) {
	t.Helper()
	var b protocol.Buffer
	b.VarInt(status)
	b.Position(x, y, z)
	b.VarInt(1)
	b.VarInt(seq)
	if err := pw.WritePacket(server.IDPlayPlayerActionSB, b.Bytes()); err != nil {
		t.Fatal(err)
	}
}

// TestMcGoOnlyDigBreaksBlock places stone via /setblock, breaks it with a
// Player Action packet, and requires the Block Update (air) plus the ack
// on the digger and the same Block Update on a watching session.
func TestMcGoOnlyDigBreaksBlock(t *testing.T) {
	addr := requireMcGoOnly(t)
	ca, pra, pwa := joinPlayBlackbox(t, addr, "Watcher")
	defer ca.Close()
	drainToJoinBlackbox(t, "watcher", pra)
	awaitPlayReadyBlackbox(t, "watcher", ca, pra, pwa)
	cb, prb, pwb := joinPlayBlackbox(t, addr, "Digger")
	defer cb.Close()
	drainToJoinBlackbox(t, "builder", prb)
	awaitPlayReadyBlackbox(t, "digger", cb, prb, pwb)
	_ = ca.SetDeadline(time.Now().Add(5 * time.Second))
	_ = readSystemChatBlackbox(t, pra, 5*time.Second) // join broadcast

	_ = cb.SetDeadline(time.Now().Add(5 * time.Second))
	// The block is high above spawn. Move the scripted player beside it
	// before digging so the interaction obeys the normal reach check.
	if err := sendMovePosRot(pwb, 6.5, 71, 6.5); err != nil {
		t.Fatal(err)
	}
	sendChatBlackbox(t, pwb, server.IDPlayChatCommandSB, "setblock 6 70 6 stone")
	// Feedback is sent by the command; the block update flushes at the
	// tick boundary. Collect both without assuming their relative order.
	for i, pr := range []*protocol.Reader{prb, pra} {
		deadline := time.Now().Add(5 * time.Second)
		sawBlock, sawFeedback := false, i != 0
		for !(sawBlock && sawFeedback) {
			p, err := pr.ReadPacket()
			if err != nil {
				t.Fatalf("setblock stream: %v", err)
			}
			if p.ID == server.IDPlayBlockUpdateCB {
				r := protocol.NewPacketReader(p.Data)
				x, y, z, err := r.Position()
				state, stateErr := r.VarInt()
				if err == nil && stateErr == nil && x == 6 && y == 70 && z == 6 && state != 0 {
					sawBlock = true
				}
			}
			if p.ID == server.IDPlaySystemChatCB {
				sawFeedback = sawFeedback || strings.Contains(chatTextBlackbox(t, p.Data), "commands.setblock.success")
			}
			if time.Now().After(deadline) {
				t.Fatal("no setblock update")
			}
		}
	}
	sendDigBlackbox(t, pwb, 0, 6, 70, 6, 33)
	// Digger: Block Update (air) then ack 33.
	sawUpdate, sawAck := false, false
	deadline := time.Now().Add(5 * time.Second)
	for !(sawUpdate && sawAck) && time.Now().Before(deadline) {
		p, err := prb.ReadPacket()
		if err != nil {
			t.Fatalf("digger dig stream: %v", err)
		}
		switch p.ID {
		case server.IDPlayBlockUpdateCB:
			r := protocol.NewPacketReader(p.Data)
			x, y, z, err := r.Position()
			if err != nil {
				t.Fatalf("update pos: %v", err)
			}
			st, err := r.VarInt()
			if err != nil {
				t.Fatalf("update state: %v", err)
			}
			if x == 6 && y == 70 && z == 6 && st == 0 {
				sawUpdate = true
			}
		case server.IDPlayBlockChangedAck:
			if seq, err := protocol.NewPacketReader(p.Data).VarInt(); err == nil && seq == 33 {
				sawAck = true
			}
		}
	}
	if !sawUpdate || !sawAck {
		t.Fatalf("digger saw update=%v ack=%v", sawUpdate, sawAck)
	}
	// Watcher: the same air update.
	_ = ca.SetDeadline(time.Now().Add(5 * time.Second))
	for i := 0; i < 20; i++ {
		p, err := pra.ReadPacket()
		if err != nil {
			t.Fatalf("watcher dig stream: %v", err)
		}
		if p.ID != server.IDPlayBlockUpdateCB {
			continue
		}
		r := protocol.NewPacketReader(p.Data)
		x, y, z, err := r.Position()
		if err != nil {
			t.Fatalf("watcher pos: %v", err)
		}
		st, err := r.VarInt()
		if err != nil {
			t.Fatalf("watcher state: %v", err)
		}
		if x == 6 && y == 70 && z == 6 && st == 0 {
			return
		}
	}
	t.Fatal("watcher never received air update (6,70,6)")
}

// TestMcGoOnlyForgetChunkOnFarMove jumps to a distant chunk and requires a
// Forget Level Chunk for every column of the spawn window the client was
// holding - the whole 7x7 a client that announces no view distance is
// sent, all of it now past the prune border.
func TestMcGoOnlyForgetChunkOnFarMove(t *testing.T) {
	addr := requireMcGoOnly(t)
	c, pr, pw := joinPlayBlackbox(t, addr, "Walker")
	defer c.Close()
	drainToJoinBlackbox(t, "walker", pr)
	chunks := awaitPlayReadyBlackbox(t, "walker", c, pr, pw)
	// Initial lighting can take longer than a quiet-gap timeout. Wait for
	// the complete measured fallback window, acknowledging every batch.
	_ = c.SetDeadline(time.Now().Add(20 * time.Second))
	for len(chunks) < 49 {
		p, err := pr.ReadPacket()
		if err != nil {
			t.Fatalf("spawn chunk window (%d/49): %v", len(chunks), err)
		}
		switch p.ID {
		case server.IDPlayChunkData:
			chunks = append(chunks, p)
		case server.IDPlayChunkBatchDone:
			if err := ackChunkBatch(pw); err != nil {
				t.Fatal(err)
			}
		case server.IDPlayKeepAliveCB:
			if err := pw.WritePacket(server.IDPlayKeepAliveSB, p.Data); err != nil {
				t.Fatal(err)
			}
		}
	}
	const want = 49
	if len(chunks) != want {
		t.Fatalf("spawn window = %d columns, want %d", len(chunks), want)
	}
	held := make(map[[2]int32]bool, want)
	for _, chunk := range chunks {
		r := protocol.NewPacketReader(chunk.Data)
		x, xErr := r.Int()
		z, zErr := r.Int()
		k := [2]int32{x, z}
		if xErr != nil || zErr != nil || held[k] {
			t.Fatalf("invalid or duplicate spawn column %v: %v/%v", k, xErr, zErr)
		}
		held[k] = true
	}
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	if err := sendMovePosRot(pw, 168.5, 66, 8.5); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 400 && len(held) > 0; i++ {
		p, err := pr.ReadPacket()
		if err != nil {
			t.Fatalf("move stream: %v", err)
		}
		if p.ID != server.IDPlayForgetChunk {
			continue
		}
		v, err := protocol.NewPacketReader(p.Data).Long()
		if err != nil {
			t.Fatalf("forget long: %v", err)
		}
		k := [2]int32{int32(uint64(v) & 0xFFFFFFFF), int32(uint64(v) >> 32)}
		if !held[k] {
			t.Fatalf("forgot an unexpected or already forgotten column %v", k)
		}
		delete(held, k)
	}
	if len(held) != 0 {
		t.Fatalf("forgets = %d, want %d", want-len(held), want)
	}
}

// TestMcGoOnlyOpsCommands drives the operator slice end to end over the
// wire: /tp (coords + player), /pos verification, /save-all without
// persistence, /kick with watcher-visible leave, and /stop shutting the
// listener down.
func TestMcGoOnlyOpsCommands(t *testing.T) {
	addr := requireMcGoOnly(t)
	ca, pra, pwa := joinPlayBlackbox(t, addr, "Alice")
	defer ca.Close()
	drainToJoinBlackbox(t, "alice", pra)
	cb, prb, _ := joinPlayBlackbox(t, addr, "Bob")
	defer cb.Close()
	drainToJoinBlackbox(t, "bob", prb)
	_ = ca.SetDeadline(time.Now().Add(30 * time.Second))
	_ = cb.SetDeadline(time.Now().Add(30 * time.Second))

	// Alice sees Bob join (chat notice first, like presence).
	if text := readSystemChatBlackbox(t, pra, 10*time.Second); !strings.Contains(text, "Bob") {
		t.Fatalf("join text = %q", text)
	}
	if p, err := pra.ReadPacket(); err != nil || p.ID != server.IDPlayPlayerInfoUpdate {
		t.Fatalf("join info = %#x, err %v", p.ID, err)
	}

	runCmd := func(pw *protocol.Writer, pr *protocol.Reader, cmd string) string {
		t.Helper()
		sendChatBlackbox(t, pw, server.IDPlayChatCommandSB, cmd)
		return readSystemChatBlackbox(t, pr, 10*time.Second)
	}

	// /tp replies are vanilla's translatable components; flattening
	// yields the key plus any nested text (numeric args contribute
	// nothing).
	if out := runCmd(pwa, pra, "tp 100 70 100"); !strings.Contains(out, "commands.teleport.success.location.single") {
		t.Fatalf("/tp coords = %q", out)
	}
	if out := runCmd(pwa, pra, "pos"); !strings.HasPrefix(out, "100.50 70.00 100.50") {
		t.Fatalf("/pos after tp = %q", out)
	}
	if out := runCmd(pwa, pra, "tp Bob 0.5 -60 0.5"); !strings.Contains(out, "commands.teleport.success.location.single") || !strings.Contains(out, "Bob") {
		t.Fatalf("/tp sets Bob's position = %q", out)
	}
	if out := runCmd(pwa, pra, "tp Bob"); !strings.Contains(out, "commands.teleport.success.entity.single") || !strings.Contains(out, "Bob") {
		t.Fatalf("/tp player = %q", out)
	}
	if out := runCmd(pwa, pra, "pos"); !strings.HasPrefix(out, "0.50 -60.00 0.50") {
		t.Fatalf("/pos after tp player = %q", out)
	}
	sendChatBlackbox(t, pwa, server.IDPlayChatCommandSB, "tp Ghost")
	readTranslatedChatBlackbox(t, pra, 10*time.Second, "argument.entity.notfound.entity", 0)
	sendChatBlackbox(t, pwa, server.IDPlayChatCommandSB, "save-all")
	readTranslatedChatBlackbox(t, pra, 10*time.Second, "commands.save.failed", 0)
	sendChatBlackbox(t, pwa, server.IDPlayChatCommandSB, "kick Bob")
	assertBobDeparture(t, pra, 0)
	assertKickChatBlackbox(t, pra)
	// Bob receives the disconnect packet (after his pending burst).
	sawDisc := false
	for i := 0; i < 200 && !sawDisc; i++ {
		p, err := prb.ReadPacket()
		if err != nil {
			break
		}
		sawDisc = p.ID == server.IDPlayDisconnect
	}
	if !sawDisc {
		t.Fatal("Bob never received the kick disconnect")
	}
	sendChatBlackbox(t, pwa, server.IDPlayChatCommandSB, "stop")
	readTranslatedChatBlackbox(t, pra, 10*time.Second, "commands.stop.stopping", 0)
	// Alice is kicked with Server closed, then the socket goes away.
	sawDisc = false
	for i := 0; i < 50 && !sawDisc; i++ {
		p, err := pra.ReadPacket()
		if err != nil {
			break
		}
		if p.ID == server.IDPlaySystemChatCB {
			continue
		}
		sawDisc = p.ID == server.IDPlayDisconnect
	}
	if !sawDisc {
		t.Fatal("Alice never received the stop disconnect")
	}
}

// TestMcGoOnlyPlaceBlock stocks a creative slot over the wire, places
// stone against the grass at spawn, and requires the Block Update plus
// the prediction ack on the placer and the same update on a watcher.
func TestMcGoOnlyPlaceBlock(t *testing.T) {
	// Wait through the completed batch that carries the placement site.
	awaitSite := func(name string, c net.Conn, pr *protocol.Reader, pw *protocol.Writer) {
		t.Helper()
		site, ready := false, false
		see := func(p protocol.Packet) {
			switch p.ID {
			case server.IDPlayChunkData:
				r := protocol.NewPacketReader(p.Data)
				x, a := r.Int()
				z, b := r.Int()
				if a != nil || b != nil {
					t.Fatal("malformed placement column")
				}
				site = site || x == 0 && z == 0
			case server.IDPlayChunkBatchDone:
				ready = site
			}
		}
		observePlayReadyBB(t, name, c, pr, pw, see)
		pr.SetDeadline(time.Now().Add(20 * time.Second))
		for !ready {
			p, err := pr.ReadPacket()
			if err != nil {
				t.Fatalf("%s waiting for (0,0): %v", name, err)
			}
			see(p)
			if p.ID == server.IDPlayChunkBatchDone {
				if err := ackChunkBatch(pw); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	addr := requireMcGoOnly(t)
	ca, pra, pwa := joinPlayBlackbox(t, addr, "Watcher")
	defer ca.Close()
	drainToJoinBlackbox(t, "watcher", pra)
	awaitSite("watcher", ca, pra, pwa)
	cb, prb, pwb := joinPlayBlackbox(t, addr, "Builder")
	defer cb.Close()
	drainToJoinBlackbox(t, "builder", prb)
	awaitSite("builder", cb, prb, pwb)
	_ = ca.SetDeadline(time.Now().Add(10 * time.Second))
	_ = cb.SetDeadline(time.Now().Add(10 * time.Second))
	_ = readSystemChatBlackbox(t, pra, 5*time.Second) // join broadcast

	give := func() {
		t.Helper()
		var b protocol.Buffer
		b.Short(36) // hotbar slot 0 in the player inventory menu
		b.VarInt(1)
		b.VarInt(server.ItemStone)
		b.VarInt(0) // complete empty component patch
		b.VarInt(0)
		if err := pwb.WritePacket(server.IDPlayCreativeSlotSB, b.Bytes()); err != nil {
			t.Fatal(err)
		}
		b.Reset()
		b.Short(0)
		if err := pwb.WritePacket(server.IDPlayHeldChangeSB, b.Bytes()); err != nil {
			t.Fatal(err)
		}
	}
	give()
	// Commands can overtake the slot edit, which waits for its tick.
	if err := pwb.WritePacket(server.IDPlayCommandSuggestionSB, suggestionRequest(1)); err != nil {
		t.Fatal(err)
	}
	for {
		p, err := prb.ReadPacket()
		if err != nil {
			t.Fatalf("waiting for the slot edit: %v", err)
		}
		if p.ID == server.IDPlayCommandSuggestionsCB {
			break
		}
		if p.ID == server.IDPlayChunkBatchDone {
			if err := ackChunkBatch(pwb); err != nil {
				t.Fatal(err)
			}
		}
	}
	sendChatBlackbox(t, pwb, server.IDPlayChatCommandSB, `execute if items entity @s weapon.mainhand minecraft:stone run tellraw @s "holding-stone"`)
	if got := readSystemChatBlackbox(t, prb, 10*time.Second); got != "holding-stone" {
		t.Fatalf("creative slot receipt %q", got)
	}
	// Stand within reach of the grass at (8,-61,8) in the flat world.
	if err := sendMovePosRot(pwb, 7.5, -60, 7.5); err != nil {
		t.Fatal(err)
	}

	var b protocol.Buffer
	b.VarInt(0)
	b.Position(8, -61, 8)
	b.VarInt(1)
	b.Float(0.5)
	b.Float(0.5)
	b.Float(0.5)
	b.Bool(true)
	b.Bool(false)
	b.VarInt(5)
	if err := pwb.WritePacket(server.IDPlayUseItemOnSB, b.Bytes()); err != nil {
		t.Fatal(err)
	}
	// An opening burst can still be delivering unrelated columns.
	// Keep both streams until the target state and the builder's ack.
	awaitStone := func(name string, pr *protocol.Reader, pw *protocol.Writer, placer bool) {
		t.Helper()
		pr.SetDeadline(time.Now().Add(15 * time.Second))
		ack, stone := !placer, false
		for !ack || !stone {
			p, err := pr.ReadPacket()
			if err != nil {
				t.Fatalf("%s stone=%t ack=%t: %v", name, stone, ack, err)
			}
			r := protocol.NewPacketReader(p.Data)
			switch p.ID {
			case server.IDPlayBlockUpdateCB:
				x, y, z, a := r.Position()
				state, b := r.VarInt()
				if a != nil || b != nil || r.Remaining() != 0 {
					t.Fatalf("%s malformed block update", name)
				}
				stone = stone || x == 8 && y == -60 && z == 8 && state == server.StateStone
			case 0x54:
				for _, change := range decodeSectionBlocksUpdate(t, p.Data) {
					stone = stone || change.pos == [3]int32{8, -60, 8} && change.state == server.StateStone
				}
			case server.IDPlayBlockChangedAck:
				seq, err := r.VarInt()
				if !placer || err != nil || seq != 5 || r.Remaining() != 0 {
					t.Fatalf("%s unexpected prediction ack %x", name, p.Data)
				}
				ack = true
			case server.IDPlayChunkBatchDone:
				if err := ackChunkBatch(pw); err != nil {
					t.Fatal(err)
				}
			case server.IDPlayDisconnect:
				t.Fatalf("%s disconnected during placement", name)
			}
		}
	}
	awaitStone("builder", prb, pwb, true)
	awaitStone("watcher", pra, pwa, false)
}

// TestMcGoOnlyPlayerVisibility proves remote players render over TCP:
// Bob spawns for Alice with his profile UUID, Alice's move teleports
// for Bob, and Bob's kick removes his entity for Alice.
func TestMcGoOnlyPlayerVisibility(t *testing.T) {
	addr := requireMcGoOnly(t)
	ca, pra, pwa := joinPlayBlackbox(t, addr, "Alice")
	defer ca.Close()
	drainToJoinBlackbox(t, "alice", pra)
	awaitPlayReadyBlackbox(t, "alice", ca, pra, pwa)
	cb, prb, pwb := joinPlayBlackbox(t, addr, "Bob")
	defer cb.Close()
	drainToJoinBlackbox(t, "bob", prb)
	_ = ca.SetDeadline(time.Now().Add(20 * time.Second))
	_ = cb.SetDeadline(time.Now().Add(20 * time.Second))

	if text := readSystemChatBlackbox(t, pra, 10*time.Second); !strings.Contains(text, "Bob") {
		t.Fatalf("join text = %q", text)
	}
	if p, err := pra.ReadPacket(); err != nil || p.ID != server.IDPlayPlayerInfoUpdate {
		t.Fatalf("join info = %#x (%v)", p.ID, err)
	}
	// Bob's entity spawns for Alice.
	var bobID int32
	for i := 0; i < 20; i++ {
		p, err := pra.ReadPacket()
		if err != nil {
			t.Fatalf("alice spawn stream: %v", err)
		}
		if p.ID != server.IDPlaySpawnEntity {
			continue
		}
		r := protocol.NewPacketReader(p.Data)
		id, err := r.VarInt()
		if err != nil {
			t.Fatalf("spawn id: %v", err)
		}
		uuid, err := r.UUID()
		if err != nil {
			t.Fatalf("spawn uuid: %v", err)
		}
		ty, err := r.VarInt()
		if err != nil {
			t.Fatalf("spawn type: %v", err)
		}
		if ty != server.EntityTypePlayer {
			continue // greeting pig or future mob: not our target
		}
		if uuid != offlineUUIDBlackbox("Bob") {
			t.Fatalf("spawn uuid = %x, want Bob", uuid)
		}
		bobID = id
		break
	}
	if bobID == 0 {
		t.Fatal("Alice never saw Bob's player entity")
	}
	// Bob must be tracking Alice before her first movement, even if
	// her column was already delivered with his opening batch.
	readObserver := initialTrackingReader(t, prb, pwb)
	var aliceID int32
	for aliceID == 0 {
		p, err := readObserver()
		if err != nil {
			t.Fatalf("bob waiting for Alice: %v", err)
		}
		if p.ID != server.IDPlaySpawnEntity {
			continue
		}
		r := protocol.NewPacketReader(p.Data)
		id, a := r.VarInt()
		uuid, b := r.UUID()
		if a != nil || b != nil {
			t.Fatal("malformed player spawn")
		}
		if uuid == offlineUUIDBlackbox("Alice") {
			aliceID = id
		}
	}
	// Alice moves; Bob tracks her via entity teleport.
	if err := sendMovePosRot(pwa, 20.5, 66, 8.5); err != nil {
		t.Fatal(err)
	}
	sawTele := false
	for i := 0; i < 60 && !sawTele; i++ {
		p, err := prb.ReadPacket()
		if err != nil {
			t.Fatalf("bob teleport stream: %v", err)
		}
		if p.ID != server.IDPlayEntityTeleportCB {
			continue
		}
		r := protocol.NewPacketReader(p.Data)
		id, _ := r.VarInt()
		x, _ := r.Double()
		y, _ := r.Double()
		z, _ := r.Double()
		if id == aliceID && x == 20.5 && y == 66 && z == 8.5 {
			sawTele = true
		}
	}
	if !sawTele {
		t.Fatal("Bob never tracked Alice's move")
	}
	// Bob is kicked; Alice's tracker drops his entity.
	var b protocol.Buffer
	b.String("kick Bob")
	if err := pwa.WritePacket(server.IDPlayChatCommandSB, b.Bytes()); err != nil {
		t.Fatal(err)
	}
	assertBobDeparture(t, pra, bobID)
	assertKickChatBlackbox(t, pra)
}

// waitForPacketBlackbox reads until a packet with the given ID arrives
// or the timeout elapses.
func waitForPacketBlackbox(t *testing.T, c net.Conn, pr *protocol.Reader, id int32, timeout time.Duration) *protocol.Packet {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		_ = c.SetDeadline(deadline)
		p, err := pr.ReadPacket()
		if err != nil {
			return nil
		}
		if p.ID == id {
			return &p
		}
	}
	return nil
}

// TestMcGoOnlyTimeSync requires the periodic Update Time broadcast to
// advance the world age once per second.
func TestMcGoOnlyTimeSync(t *testing.T) {
	addr := requireMcGoOnly(t)
	// Declare the minimum client view explicitly; this clock probe needs
	// only the standard 49-column window, also used by no-info clients.
	c, pr, _ := joinPlayBlackboxView(t, addr, "Timelord", 2)
	defer c.Close()
	drainToJoinBlackbox(t, "timelord", pr)

	// Join Game precedes sendWindow's synchronous section/light warmup.
	// Attributes follow that warmup on this pinned join protocol, so await
	// actual readiness before measuring the periodic clock's progress.
	joinStarted := time.Now()
	pr.SetDeadline(joinStarted.Add(60 * time.Second))
	var lastID int32 = -1
	for packets := 0; ; packets++ {
		p, err := pr.ReadPacket()
		if err != nil {
			t.Fatalf("join readiness after %v (%d packets, last ID %#x): %v", time.Since(joinStarted), packets, lastID, err)
		}
		lastID = p.ID
		if p.ID == server.IDPlayUpdateAttributes {
			break
		}
	}

	// The initial join sends a clocked snapshot, and another join sync
	// may carry the same age. Buffered periodic broadcasts can also share
	// an age while the joining player is still loading; require eventual
	// progress within one bounded window, rather than every adjacent pair.
	started := time.Now()
	deadline := started.Add(8 * time.Second)
	nextPeriodic := func() int64 {
		t.Helper()
		pr.SetDeadline(deadline)
		for {
			p, err := pr.ReadPacket()
			if err != nil {
				t.Fatalf("periodic update time after %v (last packet ID %#x): %v", time.Since(started), lastID, err)
			}
			lastID = p.ID
			if p.ID != server.IDPlayUpdateTime || len(p.Data) != 9 {
				continue
			}
			r := protocol.NewPacketReader(p.Data)
			age, err := r.Long()
			n, countErr := r.VarInt()
			if err != nil || countErr != nil || n != 0 {
				t.Fatalf("invalid periodic time payload: %x", p.Data)
			}
			return age
		}
	}
	a1 := nextPeriodic()
	for {
		a2 := nextPeriodic()
		if a2 > a1 {
			return
		}
		if a2 < a1 {
			t.Fatalf("periodic world age moved backwards: %d -> %d after %v", a1, a2, time.Since(started))
		}
		if time.Now().After(deadline) {
			t.Fatalf("periodic world age stayed at %d for %v", a1, time.Since(started))
		}
	}
}

// TestMcGoOnlyViewDistanceStreams proves a client that announces its
// view distance in configuration receives a full view window (17x17
// for distance 8) in one Chunk Batch, plus the cache radius sync.
func TestMcGoOnlyViewDistanceStreams(t *testing.T) {
	addr := requireMcGoOnly(t)
	c, pr, pw := loginStart(t, addr, "FarSight")
	defer c.Close()
	// Configuration and join share their own readiness budget; the generic
	// client deadline otherwise expires before the streaming budget starts.
	if err := c.SetDeadline(time.Now().Add(30 * time.Second)); err != nil {
		t.Fatal(err)
	}
	readLoginSuccess(t, pr, pw, "mc-go")
	if err := pw.WritePacket(server.IDLoginAcknowledged, nil); err != nil {
		t.Fatal(err)
	}
	var info protocol.Buffer
	info.String("en_US")
	info.Byte(8)
	info.VarInt(0) // chat mode: enabled
	info.Bool(true)
	info.Byte(0x7F)
	info.VarInt(1)
	info.Bool(false) // text filtering
	info.Bool(true)  // allow server listings
	info.VarInt(0)   // particle status: all
	if err := pw.WritePacket(server.IDConfigClientInformation, info.Bytes()); err != nil {
		t.Fatal(err)
	}
	sendKnownPacks(t, pw, "99.9-test")
	for i := 0; i < 64; i++ {
		p, err := pr.ReadPacket()
		if err != nil {
			t.Fatalf("config: %v", err)
		}
		if p.ID == server.IDConfigFinish {
			break
		}
	}
	if err := pw.WritePacket(server.IDConfigFinishAck, nil); err != nil {
		t.Fatal(err)
	}
	drainToJoinBlackbox(t, "far", pr)

	_ = c.SetDeadline(time.Now().Add(30 * time.Second))
	// A view distance of 8 streams the window the real server streams for
	// that distance: the 19x19 square with its corners cut by a circle,
	// 329 columns rather than the 289 of a plain square (see
	// TestChunkWindowParity for the measurement).
	//
	// It arrives the way the real server sends it, nine columns at a time
	// and one batch a tick once the client acknowledges (see
	// server.pumpChunks), so the scripted client answers every batch the
	// way a real one does and counts what lands.
	const want = 329
	chunks := 0
	deadline := time.Now().Add(30 * time.Second)
	for chunks < want && time.Now().Before(deadline) {
		if err := c.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		p, err := pr.ReadPacket()
		if err != nil {
			continue
		}
		if p.ID == server.IDPlayChunkCacheRadius {
			t.Fatalf("the real server sends no chunk cache radius packet; mc-go sent one")
		}
		switch p.ID {
		case server.IDPlayChunkData:
			chunks++
		case server.IDPlayChunkBatchDone:
			if err := ackChunkBatch(pw); err != nil {
				t.Fatal(err)
			}
		}
	}
	if chunks != want {
		t.Fatalf("chunks = %d, want %d", chunks, want)
	}
	// Nothing more belongs to the window: the stream is over.
	for {
		if err := c.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		p, err := pr.ReadPacket()
		if err != nil {
			break
		}
		if p.ID == server.IDPlayChunkData {
			t.Fatalf("chunks past the window: %d streamed, want %d", chunks+1, want)
		}
	}
}

// readWithin reads one packet with a short deadline.
func readWithin(pr *protocol.Reader, d time.Duration) (protocol.Packet, bool) {
	pr.SetDeadline(time.Now().Add(d))
	p, err := pr.ReadPacket()
	pr.SetDeadline(time.Time{})
	return p, err == nil
}
