package blackbox

import (
	"bytes"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// pumpSleepClient keeps a connection protocol-live so clicks actually
// go through on vanilla: any join/teleport SyncPos must be confirmed or
// every use_item_on is rejected as "build too high".
func pumpSleepClient(c net.Conn, pr *protocol.Reader, pw *protocol.Writer, d time.Duration, collect func(*protocol.Packet)) {
	defer c.SetReadDeadline(time.Time{})
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		_ = c.SetReadDeadline(time.Now().Add(80 * time.Millisecond))
		for {
			p, err := pr.ReadPacket()
			if err != nil {
				break
			}
			_ = serviceSleepPacket(p, pw)
			if collect != nil {
				collect(&p)
			}
		}
	}
}

// Read complete packets across terrain batches. A short socket timeout can
// interrupt a large chunk halfway through its frame and lose the next use.
func readSleepReceipt(t *testing.T, c net.Conn, pr *protocol.Reader, pw *protocol.Writer, id int32) []protocol.Packet {
	t.Helper()
	if err := c.SetReadDeadline(time.Now().Add(15 * time.Second)); err != nil {
		t.Fatal(err)
	}
	defer c.SetReadDeadline(time.Time{})
	var out []protocol.Packet
	for {
		p, err := pr.ReadPacket()
		if err != nil {
			t.Fatalf("sleep receipt %#x after %d packets: %v", id, len(out), err)
		}
		if err := serviceSleepPacket(p, pw); err != nil {
			t.Fatal(err)
		}
		if p.ID == server.IDPlayDisconnect {
			t.Fatalf("sleep receipt %#x disconnected: %x", id, p.Data)
		}
		if p.ID == id || p.ID == server.IDPlayEntityAnimation || p.ID == server.IDPlaySystemChatCB {
			out = append(out, p)
		}
		if p.ID == id {
			return out
		}
	}
}

func serviceSleepPacket(p protocol.Packet, pw *protocol.Writer) error {
	switch p.ID {
	case server.IDPlayKeepAliveCB:
		return pw.WritePacket(server.IDPlayKeepAliveSB, p.Data)
	case server.IDPlayChunkBatchDone:
		return ackChunkBatch(pw)
	case server.IDPlaySyncPos:
		id, err := protocol.NewPacketReader(p.Data).VarInt()
		if err != nil {
			return err
		}
		var b protocol.Buffer
		b.VarInt(id)
		return pw.WritePacket(server.IDPlayTeleportConfirmSB, b.Bytes())
	}
	return nil
}

func joinSleepClient(t *testing.T, addr, name string) (net.Conn, *protocol.Reader, *protocol.Writer) {
	t.Helper()
	c, pr, pw := joinPlayQuiet(t, addr, name)
	t.Cleanup(func() { _ = c.Close() })
	_ = c.SetDeadline(time.Now().Add(30 * time.Second))
	defer c.SetDeadline(time.Time{})
	sendClientInformation(t, pw)
	var ownID int32
	for {
		p, err := pr.ReadPacket()
		if err != nil {
			t.Fatalf("%s waiting for player attributes: %v", name, err)
		}
		if err := serviceSleepPacket(p, pw); err != nil {
			t.Fatal(err)
		}
		switch p.ID {
		case server.IDPlayJoinGame:
			ownID, err = protocol.NewPacketReader(p.Data).Int()
			if err != nil {
				t.Fatal(err)
			}
		case server.IDPlayUpdateAttributes:
			id, err := protocol.NewPacketReader(p.Data).VarInt()
			if err != nil {
				t.Fatal(err)
			}
			if ownID != 0 && ownID == id {
				if err := pw.WritePacket(server.IDPlayPlayerLoadedSB, nil); err != nil {
					t.Fatal(err)
				}
				return c, pr, pw
			}
		}
	}
}

// sinkPkt is one parsed line off a chatSink: the packet id plus its
// raw body.
type sinkPkt struct {
	id   int32
	data []byte
}

// takePkts drains a chatSink for d and parses the stored lines back
// into packet id + raw data. The sink owns the connection's read loop
// and already answers keepalives, chunk batches, and (with
// newChatSinkTP) SyncPos teleports, so routed reads stay race-free.
func takePkts(sink *chatSink, d time.Duration) []sinkPkt {
	var out []sinkPkt
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		for _, line := range sink.take() {
			i := strings.IndexByte(line, ':')
			if i <= 0 {
				continue
			}
			id, err := strconv.ParseInt(line[:i], 0, 64)
			if err != nil {
				continue
			}
			out = append(out, sinkPkt{id: int32(id), data: []byte(line[i+1:])})
		}
		time.Sleep(20 * time.Millisecond)
	}
	return out
}

var sleepPosRe = regexp.MustCompile(`-?\d+(?:\.\d+)?`)

func near(a, b float64) bool { return a-b < 0.01 && b-a < 0.01 }

// TestSleepBedParity pins the whole vanilla wire surface of sleeping in
// a bed, measured on the real 26.2 server:
//
//   - the arm-swing EntityAnimation is broadcast twice to trackers and
//     the sleeper;
//   - set_entity_data carries idx 6 pose=SLEEPING(2) and idx 14
//     sleeping_pos as the OPTIONAL_BLOCK_POS of the bed's HEAD half;
//   - the head's occupied state is carried by a block update;
//   - "block.minecraft.set_spawn" is system chat overlay=false while
//     "sleep.skipping_night" is an action bar (overlay=true);
//   - sleeping_pos lands in the player's NBT ([I;x,y,z]) with a live
//     SleepTimer while asleep;
//   - an occupied click shows "bed.occupied", a daytime click shows
//     "bed.no_sleep" — both action bars;
//   - the skip needs every player in the dimension asleep; on the
//     100-tick morning the pose and sleeping_pos clear and occupied
//     flips back.
func TestSleepBedParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil,
		map[string]string{"ops.json": opsJSONFor("SlA")}, nil)
	defer targets.cleanup()

	for _, s := range []struct{ label, addr string }{
		{"vanilla", targets.vanilla}, {"mcgo", targets.mcgo},
	} {
		cA, prA, pwA := joinSleepClient(t, s.addr, "SlA")
		defer cA.Close()
		sinkA := newChatSinkTP(prA, pwA)
		cB, prB, pwB := joinSleepClient(t, s.addr, "SlB")
		defer cB.Close()
		if err := pwB.WritePacket(server.IDPlayClientStatusSB, []byte{1}); err != nil {
			t.Fatal(err)
		}
		readSleepReceipt(t, cB, prB, pwB, server.LatestVersion().IDs.PlayAwardStats)

		posOf := func(name string) (x, y, z float64) {
			l := dataGetLine(t, sinkA, pwA, "@e[type=minecraft:player,name="+name+",limit=1]", "Pos")
			nums := sleepPosRe.FindAllString(l, -1)
			if len(nums) < 3 {
				t.Fatalf("%s: no %s Pos in %q", s.label, name, l)
			}
			fmt.Sscanf(nums[len(nums)-3], "%f", &x)
			fmt.Sscanf(nums[len(nums)-2], "%f", &y)
			fmt.Sscanf(nums[len(nums)-1], "%f", &z)
			return
		}

		// Put both beds in one loaded flat-world column. Deriving the bed
		// from a random spawn gave the two servers different click geometry.
		const fx, fy, fz = 10, -60, 10
		const hx, hy, hz = fx, fy, fz + 1
		const gx, gy, gz = 8, fy, fz
		sendCommand(t, pwA, "tp SlB 9.5 -60 10.5 0 0")
		readSleepReceipt(t, cB, prB, pwB, server.IDPlaySyncPos)
		if err := pwB.WritePacket(server.IDPlayClientStatusSB, []byte{1}); err != nil {
			t.Fatal(err)
		}
		readSleepReceipt(t, cB, prB, pwB, server.LatestVersion().IDs.PlayAwardStats)
		sendCommand(t, pwA, "tp SlA 7.5 -60 10.5 0 0")
		for _, p := range []struct {
			name string
			x    float64
		}{{"SlA", 7.5}, {"SlB", 9.5}} {
			x, y, z := posOf(p.name)
			if !near(x, p.x) || !near(y, -60) || !near(z, 10.5) {
				t.Fatalf("%s %s setup position (%f,%f,%f)", s.label, p.name, x, y, z)
			}
		}
		for _, x := range []int{fx, gx} {
			sendCommand(t, pwA, fmt.Sprintf("setblock %d %d %d minecraft:red_bed[part=foot,facing=south]", x, fy, fz))
			sendCommand(t, pwA, fmt.Sprintf("setblock %d %d %d minecraft:red_bed[part=head,facing=south]", x, fy, hz))
		}
		sendCommand(t, pwA, "gamerule spawn_mobs false")
		sendCommand(t, pwA, "time set 13000")
		sendCommand(t, pwA, "execute if block 10 -60 10 red_bed[part=foot,facing=south,occupied=false] if block 10 -60 11 red_bed[part=head,facing=south,occupied=false] run say BedOneReady")
		sendCommand(t, pwA, "execute if block 8 -60 10 red_bed[part=foot,facing=south,occupied=false] if block 8 -60 11 red_bed[part=head,facing=south,occupied=false] run say BedTwoReady")
		sendCommand(t, pwA, "say BedSetupEnd")
		var one, two, done bool
		deadline := time.Now().Add(12 * time.Second)
		for !done && time.Now().Before(deadline) {
			lines := sinkA.take()
			one = one || sawMarker(lines, "BedOneReady")
			two = two || sawMarker(lines, "BedTwoReady")
			done = sawMarker(lines, "BedSetupEnd")
			if !done {
				time.Sleep(10 * time.Millisecond)
			}
		}
		if !one || !two || !done {
			t.Fatalf("%s bed setup received first=%t second=%t end=%t", s.label, one, two, done)
		}

		// Sky brightness is refreshed by a level tick after a time change.
		// Wait for the level as well as the command and teleport receipts.
		waitForSky := func() {
			t.Helper()
			start := sustainedClock(t, pwA, sinkA)
			until := time.Now().Add(12 * time.Second)
			for sustainedClock(t, pwA, sinkA) < start+2 {
				if time.Now().After(until) {
					t.Fatalf("%s level did not advance after changing time", s.label)
				}
				time.Sleep(20 * time.Millisecond)
			}
		}
		waitForSky()

		// --- phase 1: B sleeps alone; A stays awake so the skip never
		// runs and B stays in bed for the whole window ---
		sendUseItemOn(t, pwB, int32(fx), int32(fy), int32(fz), 1, 1)
		bPkts := readSleepReceipt(t, cB, prB, pwB, server.IDPlayBlockChangedAck)
		if ack := bPkts[len(bPkts)-1].Data; !bytes.Equal(ack, []byte{1}) {
			t.Fatalf("%s: bed use sequence %x, want 01", s.label, ack)
		}
		// NBT queries while B sleeps (no 100-tick deadline — A is awake).
		sendCommand(t, pwA, "data get entity @e[type=minecraft:player,name=SlB,limit=1] sleeping_pos")
		sendCommand(t, pwA, "data get entity @e[type=minecraft:player,name=SlB,limit=1] SleepTimer")
		aPkts := takePkts(sinkA, 2200*time.Millisecond)

		swings := 0
		var meta63 []byte
		var dataResps [][]byte
		for _, p := range aPkts {
			switch p.id {
			case server.IDPlayEntityAnimation:
				swings++
			case server.IDPlayEntityMetadata:
				meta63 = append(meta63, p.data...)
			case server.IDPlaySystemChatCB:
				if bytes.Contains(p.data, []byte("data.entity.query")) {
					dataResps = append(dataResps, p.data)
				}
			}
		}
		if swings != 2 {
			t.Fatalf("%s: swing EntityAnimation count %d, want 2", s.label, swings)
		}
		if !bytes.Contains(meta63, []byte{0x06, 0x14, 0x02}) {
			t.Fatalf("%s: no pose=SLEEPING in meta %x", s.label, meta63)
		}
		headPacked := protocol.EncodePosition(int32(hx), int32(hy), int32(hz))
		var hp [8]byte
		for i := 0; i < 8; i++ {
			hp[i] = byte(headPacked >> (56 - 8*i))
		}
		if !bytes.Contains(meta63, append([]byte{0x0e, 0x0b, 0x01}, hp[:]...)) {
			t.Fatalf("%s: no sleeping_pos head meta %x want %x", s.label, meta63, hp)
		}
		// The head half's occupied flip lands as a block update at the
		// head pos — either a lone 0x08 or inside a 0x54 section
		// update, whichever the server's batching emits.
		headLong := int64(protocol.EncodePosition(int32(hx), int32(hy), int32(hz)))
		headLocal := (hx&15)<<8 | ((fz+1)&15)<<4 | (hy & 15)
		headHit := false
		for _, p := range aPkts {
			if p.id == server.IDPlayBlockUpdateCB || p.id == 0x08 {
				r := protocol.NewPacketReader(p.data)
				if v, err := r.Long(); err == nil && v == headLong {
					headHit = true
				}
			}
			if p.id == 0x54 && len(p.data) >= 9 {
				r := protocol.NewPacketReader(p.data[8:])
				if n, err := r.VarInt(); err == nil {
					for i := int32(0); i < n; i++ {
						if vl, err := r.VarLong(); err == nil && int(vl&0xfff) == headLocal {
							headHit = true
						}
					}
				}
			}
		}
		if !headHit {
			ids := map[int32]int{}
			for _, p := range aPkts {
				ids[p.id]++
			}
			t.Fatalf("%s: no block update at the bed's head pos for the occupied flip; ids %v headLong %x headLocal %x", s.label, ids, headLong, headLocal)
		}
		if len(dataResps) < 2 {
			t.Fatalf("%s: sleeping NBT queries answered %d, want 2", s.label, len(dataResps))
		}
		if !bytes.Contains(dataResps[0], []byte("-60")) {
			t.Fatalf("%s: sleeping_pos response lacks the bed's y coord: %x", s.label, dataResps[0])
		}
		if !bytes.Contains(dataResps[1], []byte{0x08, 0x00, 0x04, 't', 'e', 'x', 't', 0x00, 0x01, 's'}) {
			t.Fatalf("%s: SleepTimer response lacks the 's' short suffix: %x", s.label, dataResps[1])
		}
		// B's own stream: its swing plus "Respawn point set" system chat
		// (overlay=false — only the sleeper receives it).
		bSwings := 0
		setSpawnOverlay := -1
		for _, p := range bPkts {
			if p.ID == server.IDPlayEntityAnimation {
				bSwings++
			}
			if p.ID == server.IDPlaySystemChatCB && bytes.Contains(p.Data, []byte("block.minecraft.set_spawn")) {
				setSpawnOverlay = int(p.Data[len(p.Data)-1])
			}
		}
		if bSwings != 2 {
			t.Fatalf("%s: sleeper's own swing count %d, want 2", s.label, bSwings)
		}
		if setSpawnOverlay != 0 {
			t.Fatalf("%s: set_spawn overlay %d, want 0 (system chat)", s.label, setSpawnOverlay)
		}
		// setPosToBed snaps the sleeper's entity position to the head
		// half's center +0.6875 — the server's Pos NBT shows it.
		if px, py, pz := posOf("SlB"); !near(px, float64(hx)+0.5) || !near(py, float64(hy)+0.6875) || !near(pz, float64(hz)+0.5) {
			t.Fatalf("%s: sleeper Pos (%.3f,%.3f,%.3f), want on-bed (%.3f,%.3f,%.3f)", s.label, px, py, pz, float64(hx)+0.5, float64(hy)+0.6875, float64(hz)+0.5)
		}

		// --- occupied leg: A clicks the same bed while B sleeps ---
		_ = takePkts(sinkA, 80*time.Millisecond)
		sendUseItemOn(t, pwA, int32(fx), int32(fy), int32(fz), 1, 2)
		occ := false
		for _, p := range takePkts(sinkA, 1200*time.Millisecond) {
			if p.id == server.IDPlaySystemChatCB && bytes.Contains(p.data, []byte("bed.occupied")) {
				occ = true
			}
		}
		if !occ {
			t.Fatalf("%s: no bed.occupied for a click on a slept-in bed", s.label)
		}

		// --- phase 2: A sleeps in bed 2 — now everyone is in bed and the
		// 100-tick skip runs to morning ---
		_ = takePkts(sinkA, 150*time.Millisecond)
		sendUseItemOn(t, pwA, int32(gx), int32(gy), int32(gz), 1, 3)
		aPkts2 := takePkts(sinkA, 7000*time.Millisecond)
		skipOverlay := -1
		var wakePose bool
		wakeSec := 0
		for _, p := range aPkts2 {
			if p.id == server.IDPlaySystemChatCB && bytes.Contains(p.data, []byte("sleep.skipping_night")) {
				skipOverlay = int(p.data[len(p.data)-1])
			}
			if p.id == server.IDPlayEntityMetadata &&
				bytes.Contains(p.data, []byte{0x06, 0x14, 0x00, 0x0e, 0x0b, 0x00}) {
				wakePose = true
			}
			if p.id == 0x54 || p.id == 0x08 {
				wakeSec++
			}
		}
		if skipOverlay != 1 {
			t.Fatalf("%s: sleep.skipping_night overlay %d, want 1 (action bar)", s.label, skipOverlay)
		}
		if !wakePose {
			t.Fatalf("%s: no standing-pose meta on morning wake", s.label)
		}
		if wakeSec == 0 {
			t.Fatalf("%s: no occupied=false section update on wake", s.label)
		}
		// findStandUpPosition walks the offsets from the sleeper's
		// facing side: yaw 0 keeps the west side, so the first free
		// cell is one block west of the head — on flat ground both
		// players stand at (head.x-1).5 beside their bed.
		if px, py, pz := posOf("SlB"); !near(px, float64(hx)-0.5) || !near(py, float64(hy)) || !near(pz, float64(hz)+0.5) {
			t.Fatalf("%s: B wake Pos (%.3f,%.3f,%.3f), want stand-up (%.3f,%.3f,%.3f)", s.label, px, py, pz, float64(hx)-0.5, float64(hy), float64(hz)+0.5)
		}
		if px, py, pz := posOf("SlA"); !near(px, float64(gx)-0.5) || !near(py, float64(gy)) || !near(pz, float64(gz)+1.5) {
			t.Fatalf("%s: A wake Pos (%.3f,%.3f,%.3f), want stand-up (%.3f,%.3f,%.3f)", s.label, px, py, pz, float64(gx)-0.5, float64(gy), float64(gz)+1.5)
		}

		// --- day leg: A clicks outside the sleep window ---
		sendCommand(t, pwA, "time set 1000")
		waitForSky()
		sendUseItemOn(t, pwA, int32(gx), int32(gy), int32(gz), 1, 4)
		aPkts3 := takePkts(sinkA, 1200*time.Millisecond)
		noSleep := false
		for _, p := range aPkts3 {
			if p.id == server.IDPlaySystemChatCB && bytes.Contains(p.data, []byte("bed.no_sleep")) {
				noSleep = true
			}
		}
		if !noSleep {
			t.Fatalf("%s: no bed.no_sleep on a daytime click", s.label)
		}
	}
}
