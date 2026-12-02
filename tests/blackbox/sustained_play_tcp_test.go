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
	playLoadClients = 4
	playLoadRounds  = 96
	playLoadPings   = 8
)

// TestSustainedPlayTCP measures a fixed amount of mixed traffic while all
// players hold their complete flat-world view windows. It uses loopback only.
func TestSustainedPlayTCP(t *testing.T) {
	var running *server.Server
	addr := requireMcGoOnlyCfg(t, func(s *server.Server) {
		running = s
		s.LevelType = server.LevelTypeFlat
		s.GameMode = server.GameModeAdventure
		s.ViewDistance, s.SimulationDistance = 2, 2
		s.KeepAliveEvery = 2 * time.Second
		for i := range playLoadClients {
			s.SetOpLevel(fmt.Sprintf("PlayLoad%d", i), 4)
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	shape := liveWindowShape(t, 776)
	var clients [playLoadClients]playLoadSession
	ids := make(map[int32]bool, playLoadClients)
	for i := range clients {
		name := fmt.Sprintf("PlayLoad%d", i)
		c, err := conformance.OpenPlay(ctx, conformance.Config{
			Endpoint: addr, Protocol: 776, Username: name, Timeout: 45 * time.Second,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		if c.EntityID <= 0 || ids[c.EntityID] {
			t.Fatalf("%s entity ID = %d", name, c.EntityID)
		}
		ids[c.EntityID] = true
		if _, err := readStationaryJoinWindow(ctx, c, shape, [2]int32{0, 0}, c.InitialPackets()); err != nil {
			t.Fatalf("%s warm view: %v", name, err)
		}
		// Each player changes a separate section inside every warmed view.
		// Dirt and stone at this depth share the same collision and opacity.
		cell := playLoadCell(i)
		clients[i] = playLoadSession{client: c, cell: cell}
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
	for range clients {
		r := <-results
		if r.err != nil {
			t.Errorf("client %d: %v", r.client, r.err)
			continue
		}
		if last.Before(r.finished) {
			last = r.finished
		}
		for i, latency := range r.latency {
			totals[i] = append(totals[i], latency...)
		}
		keepAlives += clients[r.client].keepAlives
		for _, seen := range clients[r.client].blockUpdates {
			blockDeliveries += seen
		}
	}
	worldTicks := running.TickCount() - firstTick
	if t.Failed() {
		return
	}
	if online := running.OnlineCount(); online != len(clients) {
		t.Fatalf("cohort ended with %d online, want %d", online, len(clients))
	}
	for _, c := range clients {
		pos := world.Pos{X: int(c.cell[0]), Y: int(c.cell[1]), Z: int(c.cell[2])}
		if got := running.World().GetBlock(pos); got != world.Dirt {
			t.Errorf("cell %v after load = %d, want dirt", pos, got)
		}
	}
	var operations int
	for i, kind := range [3]string{"ping", "rotation_query", "block_edit"} {
		latency := totals[i]
		want := playLoadClients * playLoadRounds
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
		t.Logf("sustained kind=%s operations=%d p50_ns=%d p95_ns=%d", kind, len(latency), p50.Nanoseconds(), p95.Nanoseconds())
	}
	elapsed := last.Sub(startAt)
	t.Logf("sustained clients=%d gomaxprocs=%d rounds=%d operations=%d elapsed_ns=%d ops_per_second=%.2f keepalives=%d world_ticks=%d block_deliveries=%d",
		len(clients), runtime.GOMAXPROCS(0), playLoadRounds, operations, elapsed.Nanoseconds(), float64(operations)/elapsed.Seconds(), keepAlives, worldTicks, blockDeliveries)
}

type playLoadSession struct {
	client       *conformance.PlayClient
	cell         [3]int32
	keepAlives   int
	blockUpdates [playLoadClients]int
}

func playLoadCell(client int) [3]int32 { return [3]int32{int32(client-2)*16 + 8, -63, 8} }

func playLoadBlock(round int) (string, int32) {
	if round%2 == 0 {
		return "minecraft:stone", int32(world.Stone)
	}
	return "minecraft:dirt", int32(world.Dirt)
}

func (s *playLoadSession) run(ctx context.Context, client int) ([3][]time.Duration, error) {
	var latency [3][]time.Duration
	for round := range playLoadRounds {
		// Distinct 64-bit tokens also verify in-session FIFO across the burst.
		pingBase := int64(0x5eedd00d00000000) | int64(client)<<20 | int64(round*playLoadPings)
		var sent [playLoadPings]time.Time
		for i := range sent {
			var b protocol.Buffer
			b.Long(pingBase + int64(i))
			sent[i] = time.Now()
			if err := s.client.SendPacket(server.IDPlayPingRequestSB, b.Bytes()); err != nil {
				return latency, fmt.Errorf("round %d ping write: %w", round, err)
			}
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

		name, _ := playLoadBlock(round)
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
	switch p.ID {
	case server.IDPlayKeepAliveCB:
		s.keepAlives++ // ReadPacket already echoed the validated Long.
	case server.IDPlayDisconnect:
		return p, fmt.Errorf("Play disconnect %x", p.Data)
	case server.IDPlayBlockUpdateCB:
		return p, s.checkBlockUpdate(p.Data)
	case server.IDPlayChunkData, server.IDPlaySetCenterChunk, server.IDPlayForgetChunk,
		server.IDPlayChunkBatchStart, server.IDPlayChunkBatchDone:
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
	for peer, seen := range s.blockUpdates {
		if [3]int32{x, y, z} != playLoadCell(peer) {
			continue
		}
		_, want := playLoadBlock(seen)
		if seen == playLoadRounds || state != want {
			return fmt.Errorf("Block Update at %v on delivery %d = %d, want next state %d", playLoadCell(peer), seen, state, want)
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
		if p.ID != server.IDPlayPongResponseCB {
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
	if err := s.client.SendPacket(server.IDPlayMoveRotSB, b.Bytes()); err != nil {
		return err
	}
	if err := s.client.Command("data get entity @s Rotation"); err != nil {
		return err
	}
	for {
		p, err := s.read(ctx)
		if err != nil {
			return err
		}
		if p.ID == server.IDPlayPongResponseCB {
			return fmt.Errorf("unsolicited Pong Response %x after rotation", p.Data)
		}
		if p.ID != server.IDPlaySystemChatCB {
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
	x, y, z := s.cell[0], s.cell[1], s.cell[2]
	before := s.blockUpdates[client]
	if err := s.client.Command(fmt.Sprintf("setblock %d %d %d %s", x, y, z, name)); err != nil {
		return err
	}
	var receivedSuccess bool
	for {
		p, err := s.read(ctx)
		if err != nil {
			return err
		}
		switch p.ID {
		case server.IDPlayPongResponseCB:
			return fmt.Errorf("unsolicited Pong Response %x after block edit", p.Data)
		case server.IDPlaySystemChatCB:
			key, args, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
			if ok && key == "commands.setblock.failed" {
				return fmt.Errorf("setblock rejected at %v", s.cell)
			}
			if ok && key == "commands.setblock.success" {
				if receivedSuccess || len(args) != 3 || args[0] != x || args[1] != y || args[2] != z {
					return fmt.Errorf("setblock receipt %v, want one success at %v", args, s.cell)
				}
				receivedSuccess = true
			}
		case server.IDPlayBlockUpdateCB:
			if s.blockUpdates[client] == before {
				continue
			}
			if !receivedSuccess {
				return fmt.Errorf("Block Update at %v preceded command success", s.cell)
			}
			return nil
		}
	}
}
