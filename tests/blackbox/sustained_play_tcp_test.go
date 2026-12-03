//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

const (
	playLoadRounds = 96
	playLoadPings  = 8
)

// TestSustainedPlayTCP measures a fixed amount of mixed traffic while all
// players hold their complete flat-world view windows. It uses loopback only.
func TestSustainedPlayTCP(t *testing.T) {
	t.Run("776=4", func(t *testing.T) {
		runSustainedPlayTCP(t, []int32{776, 776, 776, 776}, "minecraft:stone", map[int32]int32{776: 1})
	})
	t.Run("mixed=8", func(t *testing.T) {
		// Waxed copper stays unchanged under random ticks and has distinct
		// wire IDs in the official 26.1 and 26.2 block reports.
		runSustainedPlayTCP(t, []int32{775, 776, 775, 776, 775, 776, 775, 776},
			"minecraft:waxed_copper_block", map[int32]int32{775: 25671, 776: 27786})
	})
}

type playLoadProfile struct {
	ids        server.ProtoIDs
	window     conformance.ChunkShape
	editStates [2]int32
}

func runSustainedPlayTCP(t *testing.T, protocols []int32, editBlock string, editStates map[int32]int32) {
	t.Helper()
	profiles := make(map[int32]*playLoadProfile, len(editStates))
	for _, v := range server.SupportedVersions() {
		if edited, ok := editStates[v.Protocol]; ok {
			profiles[v.Protocol] = &playLoadProfile{
				ids: v.IDs, window: liveWindowShape(t, v.Protocol),
				editStates: [2]int32{edited, 10}, // 10 is dirt in both reports.
			}
		}
	}
	clients := make([]playLoadSession, len(protocols))
	cells := make([][3]int32, len(clients))
	profileCounts := make(map[int32]int, len(profiles))
	for i, number := range protocols {
		if profiles[number] == nil {
			t.Fatalf("missing admitted protocol %d", number)
		}
		profileCounts[number]++
		// The four-client control uses the original cells. The mixed case
		// adds a second row, so each writer has a separate chunk section.
		cells[i] = [3]int32{int32(i%4-2)*16 + 8, -63, int32(i/4)*16 + 8}
	}
	var running *server.Server
	addr := requireMcGoOnlyCfg(t, func(s *server.Server) {
		running = s
		s.LevelType = server.LevelTypeFlat
		s.GameMode = server.GameModeAdventure
		s.ViewDistance, s.SimulationDistance = 2, 2
		s.KeepAliveEvery = 2 * time.Second
		for i := range clients {
			s.SetOpLevel(fmt.Sprintf("PlayLoad%d", i), 4)
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	ids := make(map[int32]bool, len(clients))
	for i := range clients {
		number := protocols[i]
		profile := profiles[number]
		name := fmt.Sprintf("PlayLoad%d", i)
		c, err := conformance.OpenPlay(ctx, conformance.Config{
			Endpoint: addr, Protocol: number, Username: name, Timeout: 45 * time.Second,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		if c.EntityID <= 0 || ids[c.EntityID] {
			t.Fatalf("%s entity ID = %d", name, c.EntityID)
		}
		ids[c.EntityID] = true
		window, err := readStationaryJoinWindow(ctx, c, profile.window, [2]int32{0, 0}, c.InitialPackets())
		if err != nil {
			t.Fatalf("%s warm view: %v", name, err)
		}
		for _, cell := range cells {
			if _, ok := window[[2]int32{cell[0] >> 4, cell[2] >> 4}]; !ok {
				t.Fatalf("%s warm view does not contain action cell %v", name, cell)
			}
		}
		cell := cells[i]
		clients[i] = playLoadSession{
			client: c, profile: profile, cells: cells, editBlock: editBlock,
			blockUpdates: make([]int, len(clients)),
		}
		if got := running.World().GetBlock(world.Pos{X: int(cell[0]), Y: int(cell[1]), Z: int(cell[2])}); got != world.Dirt {
			t.Fatalf("cell %v before load = %d, want dirt", cell, got)
		}
	}

	type result struct {
		client   int
		finished time.Time
		latency  [3][]time.Duration
		err      error
	}
	start := make(chan struct{})
	results := make(chan result, len(clients))
	var parked sync.WaitGroup
	parked.Add(len(clients))
	for i := range clients {
		go func() {
			parked.Done()
			<-start
			latency, err := clients[i].run(ctx, i)
			results <- result{i, time.Now(), latency, err}
		}()
	}
	parked.Wait()
	firstTick := running.TickCount()
	startAt := time.Now()
	close(start)

	var last time.Time
	var totals [3][]time.Duration
	var keepAlives int
	var blockDeliveries int
	fanout := make(map[[2]int32]int)
	for range clients {
		r := <-results
		if r.err != nil {
			t.Errorf("client %d: %v", r.client, r.err)
			cancel()
			continue
		}
		if last.Before(r.finished) {
			last = r.finished
		}
		for i, latency := range r.latency {
			totals[i] = append(totals[i], latency...)
		}
		keepAlives += clients[r.client].keepAlives
		for actor, seen := range clients[r.client].blockUpdates {
			blockDeliveries += seen
			fanout[[2]int32{protocols[actor], protocols[r.client]}] += seen
		}
	}
	worldTicks := running.TickCount() - firstTick
	if t.Failed() {
		return
	}
	if online := running.OnlineCount(); online != len(clients) {
		t.Fatalf("cohort ended with %d online, want %d", online, len(clients))
	}
	if want := len(clients) * len(clients) * playLoadRounds; blockDeliveries != want {
		t.Fatalf("cohort verified %d block deliveries, want %d", blockDeliveries, want)
	}
	for _, from := range []int32{775, 776} {
		for _, to := range []int32{775, 776} {
			want := profileCounts[from] * profileCounts[to] * playLoadRounds
			if want == 0 {
				continue
			}
			got := fanout[[2]int32{from, to}]
			if got != want {
				t.Fatalf("protocol %d to %d delivered %d block updates, want %d", from, to, got, want)
			}
			t.Logf("sustained fanout from=%d to=%d block_deliveries=%d", from, to, got)
		}
	}
	for i, cell := range cells {
		// Drain through a fresh ordered reply outside the measured window.
		// A duplicate final update already queued for this viewer still fails.
		token := int64(0x5eedd00d7ffff000) + int64(i)
		c := &clients[i]
		if _, err := c.sendPing(token); err != nil {
			t.Fatalf("client %d final ping: %v", i, err)
		}
		if err := c.pong(ctx, token); err != nil {
			t.Fatalf("client %d final receipt: %v", i, err)
		}
		pos := world.Pos{X: int(cell[0]), Y: int(cell[1]), Z: int(cell[2])}
		if got := running.World().GetBlock(pos); got != world.Dirt {
			t.Errorf("cell %v after load = %d, want dirt", pos, got)
		}
	}
	var operations int
	for i, kind := range [3]string{"ping", "rotation_query", "block_edit"} {
		latency := totals[i]
		want := len(clients) * playLoadRounds
		if i == 0 {
			want *= playLoadPings
		}
		if len(latency) != want {
			t.Fatalf("%s operations = %d, want %d", kind, len(latency), want)
		}
		operations += len(latency)
		slices.Sort(latency)
		p50 := latency[(50*len(latency)+99)/100-1]
		p95 := latency[(95*len(latency)+99)/100-1]
		p99 := latency[(99*len(latency)+99)/100-1]
		t.Logf("sustained kind=%s operations=%d p50_ns=%d p95_ns=%d p99_ns=%d max_ns=%d",
			kind, len(latency), p50.Nanoseconds(), p95.Nanoseconds(), p99.Nanoseconds(), latency[len(latency)-1].Nanoseconds())
	}
	elapsed := last.Sub(startAt)
	t.Logf("sustained clients=%d gomaxprocs=%d rounds=%d operations=%d elapsed_ns=%d ops_per_second=%.2f keepalives=%d world_ticks=%d block_deliveries=%d",
		len(clients), runtime.GOMAXPROCS(0), playLoadRounds, operations, elapsed.Nanoseconds(), float64(operations)/elapsed.Seconds(), keepAlives, worldTicks, blockDeliveries)
}

type playLoadSession struct {
	client       *conformance.PlayClient
	profile      *playLoadProfile
	cells        [][3]int32
	editBlock    string
	keepAlives   int
	blockUpdates []int
}

func (s *playLoadSession) sendPing(token int64) (time.Time, error) {
	var b protocol.Buffer
	b.Long(token)
	// Both measured Play packet reports use 0x26 for Ping Request.
	sent := time.Now()
	return sent, s.client.SendPacket(server.IDPlayPingRequestSB, b.Bytes())
}

func (s *playLoadSession) command(command string) error {
	var b protocol.Buffer
	b.String(command)
	return s.client.SendPacket(s.profile.ids.PlayChatCommandSB, b.Bytes())
}

func (s *playLoadSession) run(ctx context.Context, client int) ([3][]time.Duration, error) {
	var latency [3][]time.Duration
	for round := range playLoadRounds {
		// Distinct 64-bit tokens also verify in-session FIFO across the burst.
		pingBase := int64(0x5eedd00d00000000) | int64(client)<<20 | int64(round*playLoadPings)
		var sent [playLoadPings]time.Time
		for i := range sent {
			when, err := s.sendPing(pingBase + int64(i))
			if err != nil {
				return latency, fmt.Errorf("round %d ping write: %w", round, err)
			}
			sent[i] = when
		}
		for i := range sent {
			if err := s.pong(ctx, pingBase+int64(i)); err != nil {
				return latency, fmt.Errorf("round %d ping %d: %w", round, i, err)
			}
			latency[0] = append(latency[0], time.Since(sent[i]))
		}

		yaw := float32(-120+client*20) + float32(round)/4
		pitch := float32(-35+client*3) + float32(round)/16
		start := time.Now()
		if err := s.rotateAndQuery(ctx, yaw, pitch); err != nil {
			return latency, fmt.Errorf("round %d movement: %w", round, err)
		}
		latency[1] = append(latency[1], time.Since(start))

		name := s.editBlock
		if round%2 != 0 {
			name = "minecraft:dirt"
		}
		start = time.Now()
		if err := s.editAndRead(ctx, client, name); err != nil {
			return latency, fmt.Errorf("round %d block: %w", round, err)
		}
		latency[2] = append(latency[2], time.Since(start))
	}
	// The measured cohort ends after each client has also decoded the other
	// clients' edits. Slow readers therefore cannot pass on their own acks.
	for peer := range s.blockUpdates {
		for s.blockUpdates[peer] < playLoadRounds {
			if _, err := s.read(ctx); err != nil {
				return latency, fmt.Errorf("block fanout from client %d: %w", peer, err)
			}
		}
	}
	return latency, nil
}

func (s *playLoadSession) read(ctx context.Context) (conformance.Packet, error) {
	p, err := s.client.ReadPacket(ctx)
	if err != nil {
		return p, err
	}
	ids := &s.profile.ids
	switch p.ID {
	case ids.PlayKeepAliveCB:
		s.keepAlives++ // ReadPacket already echoed the validated Long.
	case ids.PlayDisconnect:
		return p, fmt.Errorf("Play disconnect %x", p.Data)
	case ids.PlayBlockUpdateCB:
		return p, s.checkBlockUpdate(p.Data)
	case ids.PlayChunkData, ids.PlaySetCenterChunk, ids.PlayForgetChunk,
		ids.PlayChunkBatchStart, ids.PlayChunkBatchDone:
		return p, fmt.Errorf("chunk-window transition %#x after warmup", p.ID)
	}
	return p, nil
}

func (s *playLoadSession) checkBlockUpdate(body []byte) error {
	r := protocol.NewPacketReader(body)
	x, y, z, posErr := r.Position()
	state, stateErr := r.VarInt()
	if posErr != nil || stateErr != nil || r.Remaining() != 0 {
		return fmt.Errorf("malformed Block Update %x", body)
	}
	for peer, cell := range s.cells {
		if [3]int32{x, y, z} != cell {
			continue
		}
		seen := s.blockUpdates[peer]
		want := s.profile.editStates[seen%2]
		if seen == playLoadRounds || state != want {
			return fmt.Errorf("protocol %d Block Update at %v on delivery %d = %d, want next state %d", s.client.Protocol(), cell, seen, state, want)
		}
		s.blockUpdates[peer]++
		break
	}
	return nil
}

func (s *playLoadSession) pong(ctx context.Context, want int64) error {
	for {
		p, err := s.read(ctx)
		if err != nil {
			return err
		}
		if p.ID != s.profile.ids.PlayPongResponseCB {
			continue
		}
		r := protocol.NewPacketReader(p.Data)
		got, err := r.Long()
		if err != nil || r.Remaining() != 0 || got != want {
			return fmt.Errorf("Pong Response = %x (%d, %v), want Long %d", p.Data, got, err, want)
		}
		return nil
	}
}

func (s *playLoadSession) rotateAndQuery(ctx context.Context, yaw, pitch float32) error {
	var b protocol.Buffer
	b.Float(yaw)
	b.Float(pitch)
	b.Byte(1)
	if err := s.client.SendPacket(s.profile.ids.PlayMoveRotSB, b.Bytes()); err != nil {
		return err
	}
	if err := s.command("data get entity @s Rotation"); err != nil {
		return err
	}
	for {
		p, err := s.read(ctx)
		if err != nil {
			return err
		}
		if p.ID == s.profile.ids.PlayPongResponseCB {
			return fmt.Errorf("unsolicited Pong Response %x after rotation", p.Data)
		}
		if p.ID != s.profile.ids.PlaySystemChatCB {
			continue
		}
		key, args, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
		if !ok || key != "commands.data.entity.query" {
			continue
		}
		if len(args) != 2 || componentPlain(args[0]) != s.client.Username() ||
			playerRotationPairBB(playerRotationTextBB(args[1])) != [2]float32{yaw, pitch} {
			return fmt.Errorf("Rotation receipt %v, want %s [%g, %g]", args, s.client.Username(), yaw, pitch)
		}
		return nil
	}
}

func (s *playLoadSession) editAndRead(ctx context.Context, client int, name string) error {
	cell := s.cells[client]
	x, y, z := cell[0], cell[1], cell[2]
	before := s.blockUpdates[client]
	if err := s.command(fmt.Sprintf("setblock %d %d %d %s", x, y, z, name)); err != nil {
		return err
	}
	var receivedSuccess bool
	for {
		p, err := s.read(ctx)
		if err != nil {
			return err
		}
		switch p.ID {
		case s.profile.ids.PlayPongResponseCB:
			return fmt.Errorf("unsolicited Pong Response %x after block edit", p.Data)
		case s.profile.ids.PlaySystemChatCB:
			key, args, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
			if ok && key == "commands.setblock.failed" {
				return fmt.Errorf("setblock rejected at %v", cell)
			}
			if ok && key == "commands.setblock.success" {
				if receivedSuccess || len(args) != 3 || args[0] != x || args[1] != y || args[2] != z {
					return fmt.Errorf("setblock receipt %v, want one success at %v", args, cell)
				}
				receivedSuccess = true
			}
		case s.profile.ids.PlayBlockUpdateCB:
			if s.blockUpdates[client] == before {
				continue
			}
			if !receivedSuccess {
				return fmt.Errorf("Block Update at %v preceded command success", cell)
			}
			return nil
		}
	}
}
