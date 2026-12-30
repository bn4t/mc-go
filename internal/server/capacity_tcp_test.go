package server

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"os"
	"runtime"
	"runtime/debug"
	"runtime/pprof"
	"runtime/trace"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

// These clients only dial the private, ephemeral listener opened by
// TestCapacityTCP. Logs include both client and server process costs.
type capacityClient struct {
	name        string
	group       int
	view        int
	batch       bool
	windowReady atomic.Bool
	movingView  *capacityMovingView
	x, z        int32
	conn        net.Conn
	reader      *protocol.Reader
	writer      *protocol.Writer
	writeMu     sync.Mutex
	// The reader owns readiness until the first Play position and home
	// chunk. Only the sender writes actions. Both can send control packets.
	ready                                         chan struct{}
	id                                            atomic.Int32
	tracking                                      atomic.Bool
	peers                                         map[int32]*capacityClient
	seen                                          atomic.Bool
	sent, moves, read, bytes, chunks, corrections atomic.Int64
	actionMu                                      sync.Mutex
	seq                                           int32
	action                                        time.Time
	acknowledged, observed                        bool
	sectionReplies                                int
	latency                                       []time.Duration
	lastReply                                     time.Time
	lastX, lastZ                                  float64 // sender-owned through senders.Wait
	skipped                                       int
	session                                       *Session // sampled after admission
}

func (c *capacityClient) send(id int32, b []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return c.writer.WritePacket(id, b)
}

// Enter Configuration using the same protocol as the production client.
// The server must actually select compression and deliver the registry.
func (c *capacityClient) login() error {
	if err := sendHandshake(c.writer, ProtocolVersion, "localhost", 25565, NextLogin); err != nil {
		return err
	}
	var b protocol.Buffer
	b.String(c.name)
	b.Raw(make([]byte, 16))
	if err := c.send(IDLoginStart, b.Bytes()); err != nil {
		return err
	}
	packet, err := c.reader.ReadPacket()
	if err != nil {
		return err
	}
	if packet.ID != IDLoginSetCompression {
		return fmt.Errorf("compression packet %#x", packet.ID)
	}
	threshold, err := protocol.NewPacketReader(packet.Data).VarInt()
	if err != nil {
		return err
	}
	c.reader.SetThreshold(threshold)
	c.writer.SetThreshold(threshold)
	packet, err = c.reader.ReadPacket()
	if err != nil {
		return err
	}
	if packet.ID != IDLoginSuccess {
		return fmt.Errorf("login packet %#x", packet.ID)
	}
	if err := c.send(IDLoginAcknowledged, nil); err != nil {
		return err
	}
	var info protocol.Buffer
	info.String("en_us")
	info.Byte(byte(c.view))
	info.VarInt(0)
	info.Bool(true)
	info.Byte(0x7f)
	info.VarInt(1)
	info.Bool(false)
	info.Bool(true)
	info.VarInt(0)
	if err := c.send(IDConfigClientInformation, info.Bytes()); err != nil {
		return err
	}
	var packs protocol.Buffer
	writeKnownPacks(&packs, []packEntry{{"minecraft", "core", "99.9-test"}})
	if err := c.send(IDConfigKnownPacks, packs.Bytes()); err != nil {
		return err
	}
	registry := false
	for {
		p, err := c.reader.ReadPacket()
		if err != nil {
			return err
		}
		if p.ID == IDConfigRegistryData && len(p.Data) > 0 {
			registry = true
		}
		if p.ID == IDConfigFinish {
			if !registry {
				return errors.New("configuration ended before registry data")
			}
			return c.send(IDConfigFinishAck, nil)
		}
	}
}

func (c *capacityClient) receive() error {
	ids := LatestVersion().IDs
	var synced, home, loaded bool
	var echo time.Time
	remaining := map[[2]int32]struct{}{}
	for dx := -c.view - 1; dx <= c.view+1; dx++ {
		for dz := -c.view - 1; dz <= c.view+1; dz++ {
			if chunkInWindow(c.view, dx, dz) {
				remaining[[2]int32{(c.x >> 4) + int32(dx), (c.z >> 4) + int32(dz)}] = struct{}{}
			}
		}
	}
	for {
		p, err := c.reader.ReadPacket()
		if err != nil {
			return err
		}
		count := c.tracking.Load()
		if count {
			c.read.Add(1)
			c.bytes.Add(int64(len(p.Data)))
		}
		switch p.ID {
		case IDPlayDisconnect:
			reason := p.Data[:min(len(p.Data), 130)]
			if !echo.IsZero() {
				return fmt.Errorf("disconnected %s after last keepalive echo write: %x", time.Since(echo), reason)
			}
			return fmt.Errorf("disconnected before any keepalive echo: %x", reason)
		case IDPlayKeepAliveCB:
			if err := c.send(IDPlayKeepAliveSB, p.Data); err != nil {
				return err
			}
			echo = time.Now()
		case IDPlayJoinGame:
			id, err := protocol.NewPacketReader(p.Data).Int()
			if err != nil {
				return err
			}
			c.id.Store(id)
		case IDPlaySyncPos:
			r := protocol.NewPacketReader(p.Data)
			id, a := r.VarInt()
			x, b := r.Double()
			y, d := r.Double()
			z, e := r.Double()
			if a != nil || b != nil || d != nil || e != nil {
				return errors.New("bad position")
			}
			if !synced && (x != float64(c.x)+.5 || y != -60 || z != float64(c.z)+.5) {
				return fmt.Errorf("join position %g %g %g, want %d.5 -60 %d.5", x, y, z, c.x, c.z)
			}
			if synced {
				c.corrections.Add(1)
			}
			var confirm protocol.Buffer
			confirm.VarInt(id)
			if err := c.send(IDPlayTeleportConfirmSB, confirm.Bytes()); err != nil {
				return err
			}
			synced = true
		case IDPlayChunkBatchDone:
			var ack protocol.Buffer
			ack.Float(12)
			if err := c.send(IDPlayChunkBatchRecvSB, ack.Bytes()); err != nil {
				return err
			}
		case IDPlaySetCenterChunk, IDPlayForgetChunk:
			if c.movingView != nil {
				if err := c.movingView.control(p); err != nil {
					return err
				}
			}
		case IDPlayChunkData:
			r := protocol.NewPacketReader(p.Data)
			x, ex := r.Int()
			z, ez := r.Int()
			if ex != nil || ez != nil {
				return errors.New("bad chunk coordinates")
			}
			c.chunks.Add(1)
			if c.movingView != nil {
				c.movingView.add(x, z)
			}
			if len(remaining) > 0 {
				delete(remaining, [2]int32{x, z})
				if len(remaining) == 0 {
					c.windowReady.Store(true)
				}
			}
			if x == c.x>>4 && z == c.z>>4 {
				home = true
			}
		case ids.PlayMoveEntityPos, ids.PlayMoveEntityPosRot, ids.PlayEntityTeleportCB:
			if count {
				id, _, err := protocol.ReadVarIntFromBytes(p.Data)
				if err != nil || id == c.id.Load() {
					return fmt.Errorf("invalid observed movement %d", id)
				}
				if err := c.observePeer(id); err != nil {
					return err
				}
			}
		case IDPlayBlockChangedAck, IDPlayBlockUpdateCB, ids.PlaySectionBlocksUpdate:
			if err := c.watchAction(p); err != nil {
				return err
			}
		}
		if !loaded && synced && home && c.id.Load() != 0 {
			if err := c.send(IDPlayPlayerLoadedSB, nil); err != nil {
				return err
			}
			loaded = true
			if err := c.conn.SetDeadline(time.Time{}); err != nil {
				return err
			}
			close(c.ready)
		}
	}
}

// Several changes in one section share a packet. Decode the signed
// section coordinates independently of the server's packing helper,
// then require the exact target cell within that section.
func (c *capacityClient) sectionState(r *protocol.PacketReader) (int32, bool, error) {
	section, err := r.Long()
	if err != nil {
		return 0, false, err
	}
	x, y, z := c.x+2, int32(-60), c.z
	if int32(section>>42) != x>>4 || int32(section<<44>>44) != y>>4 || int32(section<<22>>42) != z>>4 {
		return 0, false, nil
	}
	count, err := r.VarInt()
	if err != nil || count < 1 || count > 4096 {
		return 0, false, errors.New("invalid block count in target section")
	}
	target := int64((x&15)<<8 | (z&15)<<4 | y&15)
	var state int32
	found := false
	for range count {
		value, err := r.VarLong()
		if err != nil || value < 0 || value>>12 > math.MaxInt32 {
			return 0, false, errors.New("invalid block entry in target section")
		}
		if value&4095 == target {
			if found {
				return 0, false, errors.New("duplicate target in section update")
			}
			state, found = int32(value>>12), true
		}
	}
	if r.Remaining() != 0 {
		return 0, false, errors.New("trailing bytes in target section")
	}
	return state, found, nil
}

func (c *capacityClient) watchAction(p protocol.Packet) error {
	r := protocol.NewPacketReader(p.Data)
	var ack, block int32
	section := p.ID == LatestVersion().IDs.PlaySectionBlocksUpdate
	switch {
	case p.ID == IDPlayBlockUpdateCB:
		x, y, z, err := r.Position()
		if err != nil {
			return err
		}
		if x != c.x+2 || y != -60 || z != c.z {
			return nil
		}
		block, err = r.VarInt()
		if err != nil {
			return err
		}
	case section:
		state, found, err := c.sectionState(r)
		if err != nil || !found {
			return err
		}
		block = state
	case p.ID == IDPlayBlockChangedAck:
		var err error
		ack, err = r.VarInt()
		if err != nil {
			return err
		}
	default:
		return errors.New("unexpected prediction packet")
	}
	c.actionMu.Lock()
	defer c.actionMu.Unlock()
	if c.action.IsZero() {
		return nil
	}
	if p.ID == IDPlayBlockChangedAck {
		if ack != c.seq {
			return fmt.Errorf("sequence %d want %d", ack, c.seq)
		}
		c.acknowledged = true
	} else if c.seq%2 == 1 && block == StateStone || c.seq%2 == 0 && block == 0 {
		if section && !c.observed {
			c.sectionReplies++
		}
		c.observed = true
	}
	if c.acknowledged && c.observed {
		c.lastReply = time.Now()
		c.latency = append(c.latency, c.lastReply.Sub(c.action))
		c.action = time.Time{}
	}
	return nil
}

// A generic acknowledgement, a stale sequence or a neighboring player's
// block update cannot stand in for the two parts of one response.
func TestCapacityTCPActionReceipt(t *testing.T) {
	var c capacityClient
	c.x, c.z = -30, 20
	update := func(x, y, z, id int32) protocol.Packet {
		var b protocol.Buffer
		b.Position(x, y, z)
		b.VarInt(id)
		return protocol.Packet{ID: IDPlayBlockUpdateCB, Data: b.Bytes()}
	}
	ack := func(seq int32) protocol.Packet {
		var b protocol.Buffer
		b.VarInt(seq)
		return protocol.Packet{ID: IDPlayBlockChangedAck, Data: b.Bytes()}
	}
	stone, air := update(-28, -60, 20, StateStone), update(-28, -60, 20, 0)
	step := func(packet protocol.Packet, completed int) {
		t.Helper()
		if err := c.watchAction(packet); err != nil {
			t.Fatal(err)
		}
		if len(c.latency) != completed || c.action.IsZero() != (int(c.seq) == completed) {
			t.Fatalf("sequence %d matched %d receipts, want %d", c.seq, len(c.latency), completed)
		}
	}
	c.seq, c.action = 1, time.Now()
	step(air, 0)
	step(update(-27, -60, 20, StateStone), 0)
	step(update(-28, -61, 20, StateStone), 0)
	step(update(-28, -60, 19, StateStone), 0)
	if err := c.watchAction(ack(2)); err == nil {
		t.Fatal("accepted another sequence")
	}
	step(ack(1), 0)
	step(stone, 1)
	step(stone, 1)
	c.seq, c.action, c.acknowledged, c.observed = 2, time.Now(), false, false
	step(stone, 1)
	step(air, 1)
	if err := c.watchAction(ack(1)); err == nil {
		t.Fatal("accepted stale sequence")
	}
	step(ack(2), 2)
	step(ack(2), 2)
}

func TestCapacityTCPSectionReceipt(t *testing.T) {
	// The player targets (-28, -60, -33), local (4, 4, 15) inside (-2,-4,-3).
	c := capacityClient{x: -30, z: -33, seq: 1, action: time.Now()}
	packet := func(x, y, z int64, items ...int64) protocol.Packet {
		var b protocol.Buffer
		b.Long((x&0x3fffff)<<42 | (z&0x3fffff)<<20 | y&0xfffff)
		b.VarInt(int32(len(items)))
		for _, item := range items {
			b.VarLong(item)
		}
		return protocol.Packet{ID: LatestVersion().IDs.PlaySectionBlocksUpdate, Data: b.Bytes()}
	}
	const cell = 0x4f4
	const stone = int64(StateStone)<<12 | cell
	for _, p := range []protocol.Packet{
		packet(-1, -4, -3, stone), packet(-2, -3, -3, stone), packet(-2, -4, -4, stone),
		packet(-2, -4, -3, stone+1, stone+16, stone-256), packet(-2, -4, -3, cell),
	} {
		if err := c.watchAction(p); err != nil || c.observed {
			t.Fatalf("neighbor or wrong state completed change: %v", err)
		}
	}
	truncated := packet(-2, -4, -3, stone, 0x1234)
	truncated.Data = truncated.Data[:len(truncated.Data)-1]
	for _, p := range []protocol.Packet{truncated, packet(-2, -4, -3, stone, stone), packet(-2, -4, -3)} {
		if err := c.watchAction(p); err == nil || c.observed {
			t.Fatal("invalid section completed change")
		}
	}
	ack := func(seq byte) protocol.Packet { return protocol.Packet{ID: IDPlayBlockChangedAck, Data: []byte{seq}} }
	if err := c.watchAction(packet(-2, -4, -3, stone+1, stone, 0x113)); err != nil || !c.observed || c.action.IsZero() {
		t.Fatal("lost placement", err)
	}
	if err := c.watchAction(ack(1)); err != nil || !c.action.IsZero() {
		t.Fatal("placement sequence", err)
	}
	c.seq, c.action, c.acknowledged, c.observed = 2, time.Now(), false, false
	if err := c.watchAction(ack(2)); err != nil || c.action.IsZero() {
		t.Fatal("missing update accepted", err)
	}
	if err := c.watchAction(packet(-2, -4, -3, cell+1, cell)); err != nil || !c.action.IsZero() || len(c.latency) != 2 || c.sectionReplies != 2 {
		t.Fatal("lost break", err)
	}
}

func (c *capacityClient) blockPacket() (protocol.Packet, bool) {
	c.actionMu.Lock()
	if !c.action.IsZero() {
		c.skipped++
		c.actionMu.Unlock()
		return protocol.Packet{}, false
	}
	c.seq++
	seq := c.seq
	c.acknowledged, c.observed = false, false
	c.action = time.Now()
	c.actionMu.Unlock()
	var b protocol.Buffer
	if seq%2 == 1 {
		b.VarInt(0)
		b.Position(c.x+2, -61, c.z)
		b.VarInt(1)
		b.Float(.5)
		b.Float(1)
		b.Float(.5)
		b.Bool(false)
		b.Bool(false)
		b.VarInt(seq)
		return protocol.Packet{ID: IDPlayUseItemOnSB, Data: b.Bytes()}, true
	}
	b.VarInt(0)
	b.Position(c.x+2, -60, c.z)
	b.Byte(1)
	b.VarInt(seq)
	return protocol.Packet{ID: IDPlayPlayerActionSB, Data: b.Bytes()}, true
}

// Batch only a single client input turn. A movement, an optional
// prediction and the tick end remain distinct frames in that order.
// Control replies share the write lock and cannot split the group.
func (c *capacityClient) playInput(i, k int) error {
	var b protocol.Buffer
	c.lastX, c.lastZ = c.target(i, k)
	b.Double(c.lastX)
	b.Double(-60)
	b.Double(c.lastZ)
	b.Float(float32(k % 360))
	b.Float(0)
	b.Byte(1)

	move := protocol.Packet{ID: IDPlayMovePosRotSB, Data: b.Bytes()}
	if c.batch {
		var group [3]protocol.Packet
		turn := append(group[:0], move)
		if k%20 == i%20 {
			if action, ok := c.blockPacket(); ok {
				turn = append(turn, action)
			}
		}
		turn = append(turn, protocol.Packet{ID: IDPlayClientTickEndSB})
		c.writeMu.Lock()
		err := c.writer.WriteBatch(turn)
		c.writeMu.Unlock()
		if err != nil {
			return err
		}
		c.moved()
		return nil
	}
	if err := c.send(move.ID, move.Data); err != nil {
		return err
	}
	c.moved()
	if k%20 == i%20 {
		if action, ok := c.blockPacket(); ok {
			if err := c.send(action.ID, action.Data); err != nil {
				return err
			}
		}
	}
	return c.send(IDPlayClientTickEndSB, nil)
}

func (c *capacityClient) moved() {
	c.sent.Add(1)
	if c.movingView != nil {
		c.movingView.moved(c.lastX, c.lastZ)
	}
}

// Use the original motion path as a sequence number, with no new
// packets or server counters. Yaw repeats every 360 inputs. Both
// coordinates must agree before assigning a sample to that turn.
func (c *capacityClient) target(i, k int) (x, z float64) {
	phase := .125*float64(k) + float64(i)
	return float64(c.x) + .5 + .8*math.Sin(phase), float64(c.z) + .5 + .8*math.Cos(phase)
}

func (c *capacityClient) backlog(i int) (int, bool) {
	sent := int(c.sent.Load())
	x, y, z, yaw, _, _ := c.session.Pos()
	if y != -60 || !(yaw >= -180 && yaw < 180) || yaw != float32(int(yaw)) {
		return 0, false
	}
	if x == float64(c.x)+.5 && z == float64(c.z)+.5 && yaw == 0 {
		return sent, true
	}
	if yaw < 0 {
		yaw += 360
	}
	for k := sent - 1 - (sent-1+360-int(yaw))%360; k >= 0; k -= 360 {
		a, b := c.target(i, k)
		if a == x && b == z {
			return sent - 1 - k, true
		}
	}
	return 0, false
}

// A lower bound on queued inputs at window end. The server can keep
// processing while the last writes return and we sample the positions.
func (run *capacityTCPRun) reportBacklog(t *testing.T, ended time.Time) {
	var sent, queued, unknown int
	counts := make([]int, 0, len(run.clients))
	for i, c := range run.clients {
		sent += int(c.sent.Load())
		lag, ok := c.backlog(i)
		if !ok {
			unknown++
			continue
		}
		queued += lag
		counts = append(counts, lag)
	}
	delay := time.Since(ended)
	slices.Sort(counts)
	at := func(p int) int {
		if len(counts) == 0 {
			return -1
		}
		return counts[(p*len(counts)+99)/100-1]
	}
	t.Logf("inputSnapshot=%v sent=%d outstanding=%d inputsBehind=%d/%d/%d/%d unmatched=%d", delay, sent, queued, at(50), at(95), at(99), at(100), unknown)
}

func TestCapacityTCPBacklog(t *testing.T) {
	c := capacityClient{session: &Session{}, x: 1528, z: -1545}
	c.sent.Store(72000)
	check := func(x, y, z float64, yaw float32, want int, ok bool) {
		t.Helper()
		c.session.setPos(x, y, z, yaw, 0, true)
		if n, found := c.backlog(783); n != want || found != ok {
			t.Fatalf("got %d/%v, want %d/%v", n, found, want, ok)
		}
	}
	check(1528.5, -60, -1544.5, 0, 72000, true)
	for _, k := range []int{0, 1, 179, 180, 181, 359, 360, 719, 9433, 71999} {
		x, z := c.target(783, k)
		yaw, _ := javaPlayerRotation(float32(k%360), 0)
		check(x, -60, z, yaw, 71999-k, true)
		check(x, -60, z, yaw+.5, 0, false)
		check(x, -60, z, math.Float32frombits(0x7fc00000), 0, false)
		check(x, -60, math.Nextafter(z, 0), yaw, 0, false)
		check(x, -59, z, yaw, 0, false)
	}
	x, z := c.target(783, 72000)
	check(x, -60, z, 0, 0, false)
}

// Pace each client independently. A delayed client skips missed inputs
// rather than catching up with a burst. Only one block action may be
// outstanding per player. Both the authoritative block and the matching
// sequence number must return over the socket before another one.
func (c *capacityClient) play(ctx context.Context, i int) error {
	timer := time.NewTimer(time.Duration(i*7919%50000) * time.Microsecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return nil
	case <-timer.C:
	}
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for k := 0; ctx.Err() == nil; k++ {
		if err := c.playInput(i, k); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
	return nil
}

func capacityTCPSetting(t *testing.T, key string, def, lo, hi int) int {
	t.Helper()
	if raw, ok := os.LookupEnv(key); ok {
		n, e := strconv.Atoi(raw)
		if e != nil || n < lo || n > hi {
			t.Fatalf("%s must be %d..%d", key, lo, hi)
		}
		return n
	}
	return def
}

func capacityTCPPercentiles(d []time.Duration) string {
	if len(d) == 0 {
		return "none"
	}
	slices.Sort(d)
	at := func(p int) float64 { return float64(d[(len(d)*p+99)/100-1]) / 1e6 }
	return fmt.Sprintf("%.2f/%.2f/%.2f/%.2f", at(50), at(95), at(99), at(100))
}

// Take the actual duration ring frequently enough to catch every sample.
// The measured wall-clock rate additionally accounts for time spent
// waiting behind packet handlers and idle time between paced frames.
func capacityTCPTicks(s *Server, cursor *int64, w *capacityTCPWindow) error {
	s.clock.mu.Lock()
	defer s.clock.mu.Unlock()
	if s.clock.timesIdx-*cursor > int64(len(s.clock.times)) {
		return errors.New("missed tick samples")
	}
	for ; *cursor < s.clock.timesIdx; *cursor++ {
		i := *cursor % int64(len(s.clock.times))
		tick, players := time.Duration(s.clock.times[i]), s.clock.playerTimes[i]
		w.ticks = append(w.ticks, tick)
		w.players = append(w.players, players)
		w.frameTime = append(w.frameTime, tick+players)
		w.ownerWait = append(w.ownerWait, s.clock.ownerWaits[i])
	}
	return nil
}

func TestCapacityTCPFrameSamples(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	var w capacityTCPWindow
	var cursor int64
	for i := range 205 {
		d := time.Duration(i + 1)
		if i%4 == 0 {
			s.recordTick(d)
		} else {
			s.recordFrameTiming(d, 2*d, 3*d)
		}
		if i == 99 || i == 199 || i == 204 {
			if err := capacityTCPTicks(s, &cursor, &w); err != nil {
				t.Fatal(err)
			}
		}
	}
	if len(w.ticks) != 205 || len(w.frameTime) != 205 || len(w.players) != 205 || len(w.ownerWait) != 205 || s.clock.timesAgg != 15550 {
		t.Fatalf("sample count %d sum %d", len(w.ticks), s.clock.timesAgg)
	}
	for i, d := range w.ticks {
		p, wait := 2*d, 3*d
		if i%4 == 0 {
			p, wait = 0, 0
		}
		if d != time.Duration(i+1) || w.frameTime[i] != d+p || w.players[i] != p || w.ownerWait[i] != wait {
			t.Fatal("samples diverged", i)
		}
	}
	cursor = 104
	if capacityTCPTicks(s, &cursor, &w) == nil {
		t.Fatal("missed overwritten samples")
	}
}

type capacityTCPRun struct {
	s                      *Server
	clients                []*capacityClient
	ctx                    context.Context
	cancel                 context.CancelFunc
	failed                 chan error
	served                 chan error
	readers, senders       sync.WaitGroup
	ln                     net.Listener
	gap, distance, seconds int
}

func (run *capacityTCPRun) fail(err error) {
	if err == nil || run.ctx.Err() != nil {
		return
	}
	select {
	case run.failed <- err:
		run.cancel()
	default:
	}
}

// TestCapacityTCP uses one locally owned server and one shared Overworld.
// The load generator shares the CPU and memory allowance with the server.
// No external target is accepted.
func TestCapacityTCP(t *testing.T) {
	wpVerifyTouched = false
	defer func() { wpVerifyTouched = true }()
	if os.Getenv("MCGO_TCP_PLAYERS") == "" {
		t.Skip("set MCGO_TCP_PLAYERS to run local TCP capacity checks")
	}
	n := capacityTCPSetting(t, "MCGO_TCP_PLAYERS", 4, 2, 16384)
	distance := capacityTCPSetting(t, "MCGO_TCP_VIEW", 4, 2, 32)
	gap := capacityTCPSetting(t, "MCGO_TCP_SPACING", 16, 6, 16*distance-2)
	batch := capacityTCPSetting(t, "MCGO_TCP_BATCH", 0, 0, 1)
	t.Logf("clientBatch=%d", batch)
	seams := capacityTCPSetting(t, "MCGO_TCP_SEAMS", 0, 0, 1) != 0
	seconds := capacityTCPSetting(t, "MCGO_TCP_SECONDS", 10, 4, 3600)
	parallel := capacityTCPSetting(t, "MCGO_TCP_JOINERS", min(n, 8), 1, min(128, n))
	s := New("127.0.0.1:0")
	s.ViewDistance, s.SimulationDistance, s.MaxPlayers = distance, distance, n
	s.SimulationWorkers = capacityTCPSetting(t, "MCGO_SIMULATION_WORKERS", 0, 0, 4096)
	s.TrackingWriteInterval = time.Duration(capacityTCPSetting(t, "MCGO_TCP_TRACK_INTERVAL_US", 0, 0, 20000)) * time.Microsecond
	t.Logf("trackingWriteInterval=%v", s.TrackingWriteInterval)
	s.GameMode = GameModeCreative
	clients := make([]*capacityClient, n)
	size := capacityTCPSetting(t, "MCGO_TCP_GROUP_SIZE", 0, 0, n)
	grid, ok := newCapacityGrid(n, size, gap, distance)
	if !ok {
		t.Fatal("MCGO_TCP_GROUP_SIZE must be zero or divide the player count into groups of at least two")
	}
	t.Logf("groups=%d groupSize=%d pitch=%d", n/grid.size, grid.size, grid.pitch)
	s.savedPlayers = make(map[string]playerPersist, n)
	for i := range n {
		group, x, z := grid.home(i)
		c := &capacityClient{view: distance, name: fmt.Sprintf("Active%05d", i), x: x, z: z, group: group, ready: make(chan struct{})}
		c.batch = batch != 0
		if seams {
			c.x -= 8
			c.movingView = newCapacityMovingView(c.x, c.z, c.view)
		}
		clients[i] = c
		saved := playerPersist{UUID: offlineUUID(c.name), Health: 20, Food: 20, Saturation: 5, Dim: dimOverworld, X: float64(c.x) + .5, Y: -60, Z: float64(c.z) + .5,
			PositionSaved: true, GameMode: int32(GameModeCreative), GameModeSaved: true}
		saved.Inv[slotHotbarStart] = ItemStack{ID: world.ItemIDs["stone"], Count: 64}
		s.savedPlayers[c.name] = saved
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())

	run := &capacityTCPRun{s: s, clients: clients, ctx: ctx, cancel: cancel, failed: make(chan error, 1), served: make(chan error, 1), ln: ln, gap: gap, distance: distance, seconds: seconds}
	go func() { run.served <- s.Serve(capacityWriteListener{ln}) }()
	defer run.shutdown(t)
	run.join(t, parallel)
	run.measure(t)
}

func (run *capacityTCPRun) shutdown(t *testing.T) {
	run.cancel()
	shutdownStart := time.Now()
	run.s.Stop()
	for _, c := range run.clients {
		if c.conn != nil {
			_ = c.conn.Close()
		}
	}
	run.senders.Wait()
	run.readers.Wait()
	_ = run.ln.Close()
	t.Logf("shutdown after %s", time.Since(shutdownStart))
	select {
	case err := <-run.served:
		if err != nil && !errors.Is(err, net.ErrClosed) {
			t.Error(err)
		}
	case <-time.After(10 * time.Second):
		t.Error("listener failed to retire")
	}
	if n := run.s.pendingJava.Load(); n != 0 {
		t.Errorf("%d pending Java sockets after shutdown", n)
	}
	if left := run.s.OnlineCount(); left != 0 {
		t.Errorf("%d players after shutdown", left)
	}

}

func (run *capacityTCPRun) join(t *testing.T, parallel int) {
	n, s, clients := len(run.clients), run.s, run.clients
	ctx, ln, fail, failed := run.ctx, run.ln, run.fail, run.failed
	start := time.Now()
	var next atomic.Int32
	var joins sync.WaitGroup
	for range parallel {
		joins.Go(func() {
			for ctx.Err() == nil {
				i := int(next.Add(1) - 1)
				if i >= n {
					return
				}
				c := clients[i]
				conn, err := net.DialTimeout("tcp", ln.Addr().String(), 10*time.Second)
				if err != nil {
					fail(err)
					return
				}
				c.conn = conn
				c.reader = protocol.NewReader(conn)
				c.reader.EnableReadAhead()
				c.writer = protocol.NewWriter(conn)
				if err := conn.SetDeadline(time.Now().Add(90 * time.Second)); err != nil {
					fail(err)
					return
				}
				if err := c.login(); err != nil {
					fail(fmt.Errorf("login %s: %w", c.name, err))
					return
				}
				run.readers.Go(func() {
					if err := c.receive(); err != nil {
						fail(fmt.Errorf("read %s: %w", c.name, err))
					}
				})
				select {
				case <-c.ready:
				case <-ctx.Done():
					return
				}
			}
		})
	}
	joins.Wait()
	select {
	case err := <-failed:
		t.Fatalf("join after %s online=%d: %v", time.Since(start), s.OnlineCount(), err)
	default:
	}
	if s.OnlineCount() != n {
		t.Fatalf("admitted %d, want %d", s.OnlineCount(), n)
	}
	table := make(map[int32]*capacityClient, n)
	for _, c := range clients {
		table[c.id.Load()] = c
	}
	if len(table) != n || table[0] != nil {
		t.Fatal("invalid player identities")
	}
	t.Logf("connected %d in %s with %d joiners", n, time.Since(start), parallel)
	// All home chunks have arrived. Confirm that the server has opened
	// the terrain gate and that no player is awaiting a position echo.
	readyUntil := time.Now().Add(45 * time.Second)
	for {
		ready := 0
		s.simulationAction(func() {
			s.sessions.Range(func(_, v any) bool {
				q := v.(*Session)
				if q.gameplayTickReady() && q.spawned.Load() && q.loaded.Load() && !teleportPending(q) {
					ready++
				}
				return true
			})
		})
		if ready == n {
			for _, c := range clients {
				if !c.windowReady.Load() {
					ready--
				}
			}
			if ready == n {
				break
			}
		}
		if time.Now().After(readyUntil) {
			t.Fatalf("ready %d of %d", ready, n)
		}
		select {
		case err := <-failed:
			t.Fatal(err)
		case <-time.After(50 * time.Millisecond):
		}
	}

	t.Logf("complete views after %s", time.Since(start))

	for _, c := range clients {
		c.session = s.sessionByEntityID(c.id.Load())
		if c.session == nil || c.session.getName() != c.name {
			t.Fatalf("wrong player body for %s", c.name)
		}
		c.peers = table
	}
}

type capacityProcessSample struct {
	user, system time.Duration
	highWater    uint64 // bytes, cumulative since process startup
	valid        bool
}

func (last capacityProcessSample) usage(first capacityProcessSample, elapsed time.Duration) string {
	if !last.valid || !first.valid || elapsed <= 0 || last.user < first.user || last.system < first.system {
		return "processCPU=unavailable"
	}
	user, sys := last.user-first.user, last.system-first.system
	return fmt.Sprintf("processCPU=%.3f userSeconds=%.3f systemSeconds=%.3f peakRSSMB=%.2f",
		float64(user+sys)/float64(elapsed), user.Seconds(), sys.Seconds(), float64(last.highWater)/1e6)
}

func TestCapacityProcessUsage(t *testing.T) {
	initial := capacityProcessSample{user: 3 * time.Second, system: 2 * time.Second, highWater: 5_000_000, valid: true}
	last := capacityProcessSample{user: 6 * time.Second, system: 4 * time.Second, highWater: 7_500_000, valid: true}
	if got := last.usage(initial, 2*time.Second); got != "processCPU=2.500 userSeconds=3.000 systemSeconds=2.000 peakRSSMB=7.50" {
		t.Fatal(got)
	}
	for _, bad := range []capacityProcessSample{{}, {user: 2 * time.Second, system: 5 * time.Second, valid: true}, {user: 5 * time.Second, system: time.Second, valid: true}} {
		if bad.usage(initial, time.Second) != "processCPU=unavailable" {
			t.Fatal("accepted invalid sample", bad)
		}
	}
	if last.usage(initial, 0) != "processCPU=unavailable" {
		t.Fatal("accepted empty interval")
	}
}

type capacityTCPWindow struct {
	first, last                   runtime.MemStats
	ticks                         []time.Duration
	players, frameTime, ownerWait []time.Duration
	started, ended                time.Time
	frames                        int64
	peakPackets                   int
	peakBytes                     int64
}

// Sample active charges under each session's lock. Queue peaks are
// lower bounds. They include packets currently being written.
func (run *capacityTCPRun) sample(w *capacityTCPWindow) {
	for _, c := range run.clients {
		q := c.session
		q.outMu.Lock()
		w.peakPackets = max(w.peakPackets, q.outPackets)
		w.peakBytes = max(w.peakBytes, q.outBytes)
		q.outMu.Unlock()
	}
}

func (run *capacityTCPRun) measure(t *testing.T) {
	n, s, clients := len(run.clients), run.s, run.clients
	ctx, seconds, failed, fail := run.ctx, run.seconds, run.failed, run.fail
	var w capacityTCPWindow
	if file := os.Getenv("MCGO_TCP_CPU"); file != "" {
		f, err := os.OpenFile(file, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := pprof.StartCPUProfile(f); err != nil {
			t.Fatal(err)
		}
		defer pprof.StopCPUProfile()
	}
	// A trace grows quickly, so it covers one second after the load settles.
	if file := os.Getenv("MCGO_TCP_TRACE"); file != "" {
		f, err := os.OpenFile(file, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
		if err != nil {
			t.Fatal(err)
		}
		traced := time.AfterFunc(2*time.Second, func() {
			if err := trace.Start(f); err != nil {
				fail(err)
				return
			}
			time.Sleep(time.Second)
			trace.Stop()
			_ = f.Close()
		})
		defer traced.Stop()
	}

	runtime.ReadMemStats(&w.first)
	s.clock.mu.Lock()
	cursor := s.clock.timesIdx
	s.clock.mu.Unlock()
	base := s.TickCount()
	beforeWrites := run.writes(t)
	usage := capacityProcessUsage(t)
	w.started = time.Now()
	playing, stop := context.WithCancel(ctx)
	defer stop()
	for i, c := range clients {
		c.tracking.Store(true)
		run.senders.Go(func() {
			if err := c.play(playing, i); err != nil {
				fail(fmt.Errorf("play %s: %w", c.name, err))
			}
		})
	}
	end := time.NewTimer(time.Duration(seconds) * time.Second)
	defer end.Stop()
	probe := time.NewTicker(250 * time.Millisecond)
	defer probe.Stop()
run:
	for {
		select {
		case err := <-failed:
			t.Error(err)
			break run
		case <-end.C:
			break run
		case <-probe.C:
			run.sample(&w)
			if err := capacityTCPTicks(s, &cursor, &w); err != nil {
				t.Error(err)
				break run
			}
			if s.OnlineCount() != n {
				t.Errorf("population fell to %d / %d", s.OnlineCount(), n)
				break run
			}
		}
	}
	stop()

	w.ended = time.Now()
	process := capacityProcessUsage(t)
	afterWrites := run.writes(t)
	t.Log(afterWrites.report(beforeWrites))
	w.frames = s.TickCount() - base
	t.Log(process.usage(usage, w.ended.Sub(w.started)))
	if err := capacityTCPTicks(s, &cursor, &w); err != nil {
		t.Error(err)
	}
	runtime.ReadMemStats(&w.last)
	// Bound writes stuck behind a stalled reader at the end of the window.
	for _, c := range clients {
		if err := c.conn.SetWriteDeadline(w.ended.Add(15 * time.Second)); err != nil {
			t.Error(err)
			_ = c.conn.Close()
		}
	}
	run.senders.Wait()
	for _, c := range clients {
		c.tracking.Store(false)
	}
	run.reportBacklog(t, w.ended)
	run.verify(t, &w)
}

// Completion includes processing the last position sent by every
// reader, even if no more block changes were requested at the end.
func (run *capacityTCPRun) drain(t *testing.T) (pending, behind int) {
	deadline := time.Now().Add(10 * time.Second)
	for {
		pending, behind = 0, 0
		for _, c := range run.clients {
			c.actionMu.Lock()
			if !c.action.IsZero() {
				pending++
			}
			c.actionMu.Unlock()
			x, y, z, _, _, _ := c.session.Pos()
			if c.sent.Load() == 0 || x != c.lastX || y != -60 || z != c.lastZ {
				behind++
			}
		}
		if pending+behind == 0 && run.viewsDrained() || time.Now().After(deadline) || t.Failed() {
			return
		}
		select {
		case err := <-run.failed:
			t.Error(err)
			return
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func (run *capacityTCPRun) verify(t *testing.T, w *capacityTCPWindow) {
	n, s, clients := len(run.clients), run.s, run.clients
	distance, gap, failed := run.distance, run.gap, run.failed
	first, last, ticks, done := w.first, w.last, w.ticks, w.frames
	elapsed := w.ended.Sub(w.started)
	pending, behind := run.drain(t)
	drained := time.Since(w.ended)
	run.verifyMovingViews(t)
	late, skipped, sectionReplies, mismatched := 0, 0, 0, 0
	// Check the resulting world state even for a missing reply. An
	// acknowledgement alone cannot prove the requested change happened.
	actual := make([]world.Block, n)
	s.simulationAction(func() {
		w := s.dims[dimOverworld].w
		for i, c := range clients {
			actual[i] = w.GetBlock(world.Pos{X: int(c.x) + 2, Y: -60, Z: int(c.z)})
		}
	})
	var sent, moves, read, bytes, chunks, corrections int64
	var latency, firstPair, later []time.Duration
	incomplete, missing, silent := 0, 0, 0
	for i, c := range clients {
		skipped += c.skipped
		sent += c.sent.Load()
		moves += c.moves.Load()
		read += c.read.Load()
		bytes += c.bytes.Load()
		chunks += c.chunks.Load()
		corrections += c.corrections.Load()
		if c.moves.Load() == 0 {
			silent++
		}
		if !c.seen.Load() {
			missing++
		}
		c.actionMu.Lock()
		sectionReplies += c.sectionReplies
		want := world.Air
		if c.seq%2 == 1 {
			want = world.Stone
		}
		if actual[i] != want {
			mismatched++
			if mismatched <= 3 {
				t.Logf("%s block seq=%d got=%d want=%d", c.name, c.seq, actual[i], want)
			}
		}
		if len(c.latency) < 2 || !c.action.IsZero() {
			incomplete++
			if incomplete <= 3 {
				t.Logf("%s incomplete seq=%d completed=%d ack=%t update=%t block=%d", c.name, c.seq, len(c.latency), c.acknowledged, c.observed, actual[i])
			}
		}
		if c.lastReply.After(w.ended) {
			late++
		}
		latency = append(latency, c.latency...)
		firstPair = append(firstPair, c.latency[:min(len(c.latency), 2)]...)
		if len(c.latency) > 2 {
			later = append(later, c.latency[2:]...)
		}
		c.actionMu.Unlock()
	}
	select {
	case err := <-failed:
		t.Error(err)
	default:
	}

	t.Logf("drain=%v pending=%d behind=%d completedInWindow=%d late=%d skipped=%d peakPackets=%d peakBytes=%d goMemoryMB=%.2f", drained, pending, behind, len(latency)-late, late, skipped, w.peakPackets, w.peakBytes, float64(last.Sys-last.HeapReleased)/1e6)
	t.Logf("sectionReplies=%d mismatched=%d", sectionReplies, mismatched)
	t.Logf("frameMS=%s playersMS=%s ownerWaitMS=%s", capacityTCPPercentiles(w.frameTime), capacityTCPPercentiles(w.players), capacityTCPPercentiles(w.ownerWait))
	t.Logf("first two actions/client ms=%s later ms=%s", capacityTCPPercentiles(firstPair), capacityTCPPercentiles(later))
	t.Logf("TCP players=%d online=%d cores=%d workers=%d limit=%d view=%d gap=%d seconds=%.2f ticks=%d tps=%.2f tickMS=%s samples=%d "+
		"actions=%d actionMS=%s incomplete=%d sendHz=%.2f moves=%d missing=%d silent=%d corrections=%d chunks=%d packets=%d payloadMB=%.2f heapMB=%.2f allocatedMB=%.2f gc=%d",
		n, s.OnlineCount(), runtime.GOMAXPROCS(0), s.SimulationWorkers, debug.SetMemoryLimit(-1), distance, gap, elapsed.Seconds(), done, float64(done)/elapsed.Seconds(), capacityTCPPercentiles(ticks), len(ticks),
		len(latency), capacityTCPPercentiles(latency), incomplete, float64(sent)/elapsed.Seconds()/float64(n), moves, missing, silent, corrections, chunks, read, float64(bytes)/1e6, float64(last.HeapAlloc)/1e6, float64(last.TotalAlloc-first.TotalAlloc)/1e6, last.NumGC-first.NumGC)
	if done == 0 || len(ticks) == 0 || s.OnlineCount() != n || pending+behind+incomplete+missing+silent+mismatched != 0 || corrections != 0 {
		t.Fatal("incomplete gameplay")
	}
}
