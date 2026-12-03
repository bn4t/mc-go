package blackbox

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// TestPrecipitationParity drives the snowy chunk and adjacent plains
// control for the same measured game ticks after rain settles.
func TestPrecipitationParity(t *testing.T) {
	targets := requireBlackboxFiles(t,
		map[string]string{"view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor("P")},
		func(s *server.Server) { s.ViewDistance, s.SimulationDistance = 2, 2 })
	defer targets.cleanup()

	setup := []struct {
		text, receipt string
		allowNoChange bool
	}{
		{text: "fill 96 -62 112 127 -62 127 minecraft:stone", receipt: "commands.fill.success"},
		{text: "fill 96 -61 112 103 -61 127 minecraft:water", receipt: "commands.fill.success"},
		{text: "fill 104 -61 112 111 -61 127 minecraft:air", receipt: "commands.fill.success", allowNoChange: true},
		{text: "fill 112 -61 112 115 -61 115 minecraft:water", receipt: "commands.fill.success"},
		{text: "fill 104 -60 112 111 -56 127 minecraft:air", receipt: "commands.fill.success", allowNoChange: true},
		{text: "setblock 106 -61 124 minecraft:cauldron", receipt: "commands.setblock.success"},
		{text: "setblock 120 -61 118 minecraft:cauldron", receipt: "commands.setblock.success"},
	}
	legs := []struct{ name, probe string }{
		{"water froze", "if block 99 -61 120 minecraft:ice"},
		{"water froze 2", "if block 100 -61 121 minecraft:ice"},
		{"snow landed", "if block 106 -61 120 minecraft:snow"},
		{"snow landed 2", "if block 109 -61 125 minecraft:snow"},
		{"snow piled 8", "if block 106 -61 120 minecraft:snow[layers=8]"},
		{"snow cauldron", "if block 106 -61 124 minecraft:powder_snow_cauldron"},
		{"rain cauldron", "if block 120 -61 118 minecraft:water_cauldron"},
		{"control water stays", "if block 113 -61 113 minecraft:water"},
		{"control no snow", "unless block 118 -61 118 minecraft:snow"},
		{"biome override", "if biome 106 -61 120 minecraft:snowy_plains"},
		{"biome control", "if biome 118 -61 118 minecraft:plains"},
	}

	for _, endpoint := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 7*time.Minute)
			defer cancel()
			client := compactSaveOpen(t, ctx, endpoint.addr, 776, "P")
			defer client.Close()
			d := precipitationFixture{t: t, ctx: ctx, client: client}
			d.rule("random_tick_speed", "0")
			d.command("tp @s 103.5 -60 119.5", "commands.teleport.success.location.single")
			if !d.synced {
				d.wait("exact arena Sync Position", func(conformance.Packet) bool { return d.synced })
			}
			// The Play client has confirmed the Sync. Report that same
			// pose while the world can still stream the destination.
			if err := client.Move(103.5, -60, 119.5, 0, 0, true); err != nil {
				t.Fatal(err)
			}
			if !d.ready() {
				d.wait("both arena chunks and their batch completion", func(conformance.Packet) bool {
					return d.ready()
				})
			}
			d.requireArena()
			d.command("tick freeze", "commands.tick.status.frozen")
			d.command("weather rain 4000t", "commands.weather.set.rain")
			// Rain intensity rises on world ticks. Warm it before placing
			// water so its scheduled flow cannot age the frozen setup.
			d.step(120)
			if !(d.rain > .9) {
				t.Fatalf("rain intensity after warmup = %g, want a sustained rain receipt", d.rain)
			}
			d.requireArena()
			for _, cmd := range setup {
				if cmd.allowNoChange {
					d.command(cmd.text, cmd.receipt, "commands.fill.failed")
				} else {
					d.command(cmd.text, cmd.receipt)
				}
			}
			d.fillBiome("fillbiome 96 -64 112 111 -55 127 minecraft:snowy_plains")
			d.fillBiome("fillbiome 112 -64 112 127 -55 127 minecraft:plains")
			for _, fixture := range []string{
				"if block 99 -61 120 minecraft:water[level=0]",
				"if block 100 -61 121 minecraft:water[level=0]",
				"if block 113 -61 113 minecraft:water[level=0]",
				"if block 106 -62 120 minecraft:stone if block 106 -61 120 minecraft:air",
				"if block 109 -62 125 minecraft:stone if block 109 -61 125 minecraft:air",
				"if block 106 -61 124 minecraft:cauldron if block 106 -60 124 minecraft:air",
				"if block 120 -61 118 minecraft:cauldron if block 120 -60 118 minecraft:air",
			} {
				d.requireCondition(fixture)
			}
			for _, probe := range []struct {
				pos  [3]int
				want string
			}{
				{[3]int{99, -61, 120}, "snowy_plains"},
				{[3]int{100, -61, 121}, "snowy_plains"},
				{[3]int{106, -61, 120}, "snowy_plains"},
				{[3]int{109, -61, 125}, "snowy_plains"},
				{[3]int{106, -61, 124}, "snowy_plains"},
				{[3]int{113, -61, 113}, ""},
				{[3]int{118, -61, 118}, "plains"},
				{[3]int{120, -61, 118}, "plains"},
			} {
				d.checkBiome(probe.pos, probe.want)
			}
			d.rule("max_snow_accumulation_height", "8")
			d.rule("random_tick_speed", "4096")
			// In 768 ticks, each column gets an expected 256 precipitation
			// samples. The 5% rain cauldron roll needs the longest window.
			terminalAge := d.step(768)
			d.requireArena()
			if !(d.rain > .9) {
				t.Fatalf("rain intensity after saturation = %g, want a sustained rain receipt", d.rain)
			}
			for _, leg := range legs {
				if !d.condition(leg.probe) {
					t.Errorf("leg %q missed after equal game ticks (%s)", leg.name, leg.probe)
				} else {
					t.Logf("%s hit", leg.name)
				}
			}
			if age := d.gameTime(); age != terminalAge {
				t.Fatalf("clock moved during frozen probes from %d to %d", terminalAge, age)
			}
		})
	}
}

type precipitationFixture struct {
	t             *testing.T
	ctx           context.Context
	client        *conformance.PlayClient
	synced        bool
	snowy, plains bool
	batchDone     bool
	center        [2]int32
	rain          float32
}

func (d *precipitationFixture) ready() bool { return d.synced && d.snowy && d.plains && d.batchDone }

func (d *precipitationFixture) wait(label string, match func(conformance.Packet) bool) {
	d.t.Helper()
	ctx, cancel := context.WithTimeout(d.ctx, 45*time.Second)
	defer cancel()
	_, err := d.client.WaitPacket(ctx, func(p conformance.Packet) bool {
		switch p.ID {
		case server.IDPlaySyncPos:
			x, y, z, ok := parseSyncPos(p.Data)
			d.synced = ok && x == 103.5 && y == -60 && z == 119.5
		case server.IDPlaySetCenterChunk:
			r := protocol.NewPacketReader(p.Data)
			x, xErr := r.VarInt()
			z, zErr := r.VarInt()
			if xErr != nil || zErr != nil || r.Remaining() != 0 {
				d.t.Fatalf("malformed chunk cache center: %x", p.Data)
			}
			d.center = [2]int32{x, z}
		case server.IDPlayChunkData:
			r := protocol.NewPacketReader(p.Data)
			x, xErr := r.Int()
			z, zErr := r.Int()
			if xErr != nil || zErr != nil {
				d.t.Fatalf("malformed target chunk coordinates: %v / %v", xErr, zErr)
			}
			d.snowy = d.snowy || (x == 6 && z == 7)
			d.plains = d.plains || (x == 7 && z == 7)
		case server.IDPlayChunkBatchDone:
			if d.snowy && d.plains {
				r := protocol.NewPacketReader(p.Data)
				count, err := r.VarInt()
				if err != nil || count <= 0 || r.Remaining() != 0 {
					d.t.Fatalf("malformed arena chunk batch completion: %x", p.Data)
				}
				d.batchDone = true
			}
		case server.IDPlayGameEvent:
			if len(p.Data) > 0 && p.Data[0] == 7 {
				r := protocol.NewPacketReader(p.Data[1:])
				level, err := r.Float()
				if err != nil || r.Remaining() != 0 || !(level >= 0 && level <= 1) {
					d.t.Fatalf("malformed rain level packet %x: %v", p.Data, err)
				}
				d.rain = level
			}
		}
		return match(p)
	})
	if err != nil {
		d.t.Fatalf("waiting for %s: %v (arena sync=%t center=%v chunks=[%t %t] batch=%t rain=%g)",
			label, err, d.synced, d.center, d.snowy, d.plains, d.batchDone, d.rain)
	}
}

func (d *precipitationFixture) command(text string, keys ...string) (string, []any) {
	d.t.Helper()
	if err := d.client.Command(text); err != nil {
		d.t.Fatal(err)
	}
	var key string
	var args []any
	d.wait(text, func(p conformance.Packet) bool {
		if p.ID != server.IDPlaySystemChatCB {
			return false
		}
		got, values, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
		if !ok || !slices.Contains(keys, got) {
			return false
		}
		key, args = got, values
		return true
	})
	return key, args
}

func (d *precipitationFixture) condition(predicate string) bool {
	d.t.Helper()
	key, _ := d.command("execute "+predicate,
		"commands.execute.conditional.pass", "commands.execute.conditional.pass_count", "commands.execute.conditional.fail")
	return key != "commands.execute.conditional.fail"
}

func (d *precipitationFixture) requireCondition(predicate string) {
	d.t.Helper()
	if !d.condition(predicate) {
		d.t.Fatalf("missing arena precondition %q", predicate)
	}
}

func (d *precipitationFixture) fillBiome(text string) {
	d.t.Helper()
	_, args := d.command(text, "commands.fillbiome.success.count")
	if len(args) != 7 || unwrapComponentArgument(args[0]) != int32(48) {
		d.t.Errorf("unexpected biome edit receipt for %q: %#v, want 48 quart cells", text, args)
	}
	d.t.Logf("biome edit %q receipt %#v", text, args)
}

func (d *precipitationFixture) checkBiome(pos [3]int, want string) {
	d.t.Helper()
	// The corner water probe can select an adjacent quart. Record the
	// effective biome there and keep water persistence as its outcome.
	var matches []string
	for _, biome := range []string{"snowy_plains", "plains", "the_void"} {
		predicate := fmt.Sprintf("if biome %d %d %d minecraft:%s", pos[0], pos[1], pos[2], biome)
		if d.condition(predicate) {
			matches = append(matches, biome)
		}
	}
	if len(matches) != 1 {
		d.t.Errorf("biome at %v matched %v, want one typed match", pos, matches)
	} else if want != "" && matches[0] != want {
		d.t.Errorf("biome at %v was %s, want %s", pos, matches[0], want)
	} else {
		d.t.Logf("biome at %v is %s", pos, matches[0])
	}
}

func (d *precipitationFixture) requireArena() {
	d.t.Helper()
	if !d.ready() {
		d.t.Fatal("arena owner position, target chunks or batch receipt missing")
	}
	d.requireCondition("if loaded 103 -61 119 if loaded 119 -61 119")
	d.requireCondition("if entity @s[x=103.5,y=-60,z=119.5,distance=..0.001]")
}

func (d *precipitationFixture) rule(name, value string) {
	d.t.Helper()
	text := "gamerule minecraft:" + name
	d.command(text+" "+value, "commands.gamerule.set")
	_, args := d.command(text, "commands.gamerule.query")
	if len(args) != 2 || unwrapComponentArgument(args[0]) != name || unwrapComponentArgument(args[1]) != value {
		d.t.Fatalf("unexpected gamerule %s=%s receipt: %#v", name, value, args)
	}
}

func (d *precipitationFixture) gameTime() int64 {
	d.t.Helper()
	_, args := d.command("time query gametime", "commands.time.query.gametime")
	if len(args) == 1 {
		if age, ok := args[0].(int64); ok {
			return age
		}
	}
	d.t.Fatalf("invalid game time receipt %#v", args)
	return 0
}

func (d *precipitationFixture) step(count int) int64 {
	d.t.Helper()
	before := d.gameTime()
	current := before
	for remaining := count; remaining > 0; {
		// Bound outstanding world work before the next clock receipt.
		batch := min(32, remaining)
		d.command(fmt.Sprintf("tick step %d", batch), "commands.tick.step.success")
		want := current + int64(batch)
		for {
			age := d.gameTime()
			if age == want {
				break
			}
			if age < current || age > want {
				d.t.Fatalf("step %d from %d reached unexpected game time %d", batch, current, age)
			}
			// Only pace read-only queries. The receipt determines completion.
			time.Sleep(200 * time.Millisecond)
		}
		current = want
		remaining -= batch
	}
	d.t.Logf("verified %d game ticks (%d to %d)", count, before, current)
	return current
}
