//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type borderLerpState struct {
	current, target float64
	remaining       int64
}

type movingBorderDriver struct {
	t             *testing.T
	ctx           context.Context
	client        *conformance.PlayClient
	serial        int
	borderUpdates int
}

const (
	borderLerpPacketID = 0x59
	borderSizePacketID = 0x5a
)

func (d *movingBorderDriver) command(command string) []conformance.Packet {
	d.t.Helper()
	if err := d.client.Command(command); err != nil {
		d.t.Fatal(err)
	}
	d.serial++
	ctx, cancel := context.WithTimeout(d.ctx, 15*time.Second)
	defer cancel()
	var packets []conformance.Packet
	if err := compactSaveFence(ctx, d.client, fmt.Sprintf("border-fence-%d", d.serial), func(p conformance.Packet) {
		switch p.ID {
		case borderLerpPacketID, borderSizePacketID:
			d.borderUpdates++
			packets = append(packets, p)
		case server.IDPlaySystemChatCB:
			packets = append(packets, p)
		}
	}); err != nil {
		d.t.Fatalf("%s command fence: %v", command, err)
	}
	return packets
}

func movingBorderReply(t *testing.T, packets []conformance.Packet, key string) []any {
	t.Helper()
	for _, p := range packets {
		if p.ID == server.IDPlaySystemChatCB {
			if got, args, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data)); ok && got == key {
				return args
			}
		}
	}
	t.Fatalf("missing command receipt %q", key)
	return nil
}

func (d *movingBorderDriver) age() int64 {
	d.t.Helper()
	args := movingBorderReply(d.t, d.command("time query gametime"), "commands.time.query.gametime")
	if len(args) == 1 {
		if age, ok := args[0].(int64); ok {
			return age
		}
	}
	d.t.Fatalf("unexpected game-time arguments %#v", args)
	return 0
}

func (d *movingBorderDriver) expectAge(want int64) {
	d.t.Helper()
	if got := d.age(); got != want {
		d.t.Fatalf("frozen game time = %d, want %d", got, want)
	}
}

func (d *movingBorderDriver) step(from int64, count int) {
	d.t.Helper()
	movingBorderReply(d.t, d.command(fmt.Sprintf("tick step %d", count)), "commands.tick.step.success")
	want := from + int64(count)
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		age := d.age()
		if age == want {
			return
		}
		if age < from || age > want {
			d.t.Fatalf("step from %d by %d reached unexpected game time %d", from, count, age)
		}
		time.Sleep(10 * time.Millisecond)
	}
	d.t.Fatalf("step from %d by %d never reached game time %d", from, count, want)
}

func readBorderLerpState(t *testing.T, r *protocol.PacketReader) borderLerpState {
	t.Helper()
	current, currentErr := r.Double()
	target, targetErr := r.Double()
	remaining, remainingErr := r.VarLong()
	if currentErr != nil || targetErr != nil || remainingErr != nil {
		t.Fatalf("decode border sample: current %v, target %v, remaining %v", currentErr, targetErr, remainingErr)
	}
	return borderLerpState{current, target, remaining}
}

func movingBorderUpdate(t *testing.T, packets []conformance.Packet, want borderLerpState) {
	t.Helper()
	count := 0
	for _, p := range packets {
		if p.ID != borderLerpPacketID {
			continue
		}
		count++
		r := protocol.NewPacketReader(p.Data)
		got := readBorderLerpState(t, r)
		t.Logf("Set Border Lerp Size %+v", got)
		if got != want || r.Remaining() != 0 {
			t.Errorf("Set Border Lerp Size = %+v with %d trailing bytes, want %+v", got, r.Remaining(), want)
		}
	}
	if count != 1 {
		t.Errorf("Set Border Lerp Size packet count = %d, want 1", count)
	}
}

func readBorderLerpJoin(t *testing.T, c *conformance.PlayClient) borderLerpState {
	t.Helper()
	var body []byte
	for _, p := range c.InitialPackets() {
		if p.ID == server.IDPlayInitializeBorder {
			body = p.Data
			break
		}
	}
	if body == nil {
		body = mixedWait(t, c, func(p conformance.Packet) bool { return p.ID == server.IDPlayInitializeBorder }).Data
	}
	r := protocol.NewPacketReader(body)
	_, xErr := r.Double()
	_, zErr := r.Double()
	got := readBorderLerpState(t, r)
	_, boundaryErr := r.VarInt()
	_, warnDistanceErr := r.VarInt()
	_, warnTimeErr := r.VarInt()
	if xErr != nil || zErr != nil || boundaryErr != nil || warnDistanceErr != nil || warnTimeErr != nil || r.Remaining() != 0 {
		t.Fatalf("malformed Initialize Border body %x", body)
	}
	return got
}

func readBorderLerpSave(t *testing.T, dir string) borderLerpState {
	t.Helper()
	path := filepath.Join(dir, "dimensions", "minecraft", "overworld", "data", "minecraft", "world_border.dat")
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	native, err := readGzipNBTBlackbox(f)
	if err != nil {
		t.Fatal(err)
	}
	root, _ := native.(map[string]any)
	data, _ := root["data"].(map[string]any)
	current, currentOK := data["size"].(float64)
	target, targetOK := data["lerp_target"].(float64)
	remaining, remainingOK := data["lerp_time"].(int64)
	if root["DataVersion"] != int32(4903) || !currentOK || !targetOK || !remainingOK {
		t.Fatalf("SavedData = %#v, want DataVersion 4903 and Double size and target with Long duration", native)
	}
	return borderLerpState{current, target, remaining}
}

func TestWorldBorderLerpParity(t *testing.T) {
	jar := blackboxJar(t)
	const driverName = "BorderDriver"
	run := func(t *testing.T, addr, dir string, save func() error) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		client := compactSaveOpen(t, ctx, addr, 776, driverName)
		defer client.Close()
		d := movingBorderDriver{t: t, ctx: ctx, client: client}
		movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
		movingBorderReply(t, d.command("worldborder set 512"), "commands.worldborder.set.immediate")
		base := d.age()
		observe := func(name string, elapsed int64, want borderLerpState) {
			t.Helper()
			observer := compactSaveOpen(t, ctx, addr, 776, name)
			defer observer.Close()
			got := readBorderLerpJoin(t, observer)
			t.Logf("%s Initialize Border %+v", name, got)
			if got != want {
				t.Errorf("%s Initialize Border = %+v, want %+v", name, got, want)
			}
			d.expectAge(base + elapsed)
		}
		start := borderLerpState{512, 1536, 8}
		movingBorderUpdate(t, d.command("worldborder set 1536 8t"), start)
		startedUpdates := d.borderUpdates
		d.expectAge(base)
		observe("BorderPreStep", 0, start)

		d.step(base, 4)
		mid := borderLerpState{1024, 1536, 4}
		observe("BorderMidpoint", 4, mid)
		if save != nil {
			if err := save(); err != nil {
				t.Fatal(err)
			}
		} else {
			movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
		}
		got := readBorderLerpSave(t, dir)
		t.Logf("midpoint SavedData size=double(%g) target=double(%g) duration=long(%d)", got.current, got.target, got.remaining)
		if got != mid {
			t.Errorf("midpoint SavedData = %+v, want %+v", got, mid)
		}
		d.expectAge(base + 4)

		d.step(base+4, 3)
		observe("BorderLastLive", 7, borderLerpState{1408, 1536, 1})
		d.step(base+7, 1)
		observe("BorderTerminal", 8, borderLerpState{1536, 1536, 0})
		if d.borderUpdates != startedUpdates {
			t.Errorf("received %d extra border updates through completion", d.borderUpdates-startedUpdates)
		}

		// Timed add takes its target from the current diameter and extends the
		// active remainder. Keep this edit after the uninterrupted completion.
		shrink := d.command("worldborder set 512 8t")
		movingBorderReply(t, shrink, "commands.worldborder.set.shrink")
		movingBorderUpdate(t, shrink, borderLerpState{1536, 512, 8})
		d.step(base+8, 2)
		retarget := borderLerpState{1280, 1536, 8}
		movingBorderUpdate(t, d.command("worldborder add 256 2t"), retarget)
		observe("BorderRetarget", 10, retarget)

		d.step(base+10, 4)
		keepRemaining := borderLerpState{1408, 1664, 4}
		movingBorderUpdate(t, d.command("worldborder add 256 0t"), keepRemaining)
		observe("BorderKeepTicks", 14, keepRemaining)
		d.step(base+14, 2)
		count := 0
		for _, p := range d.command("worldborder add -256") {
			switch p.ID {
			case borderSizePacketID:
				count++
				r := protocol.NewPacketReader(p.Data)
				if got, err := r.Double(); err != nil || got != 1280 || r.Remaining() != 0 {
					t.Errorf("Set Border Size = %x, want one double 1280", p.Data)
				}
			case borderLerpPacketID:
				t.Errorf("untimed add sent Set Border Lerp Size %x", p.Data)
			}
		}
		if count != 1 {
			t.Errorf("untimed add sent %d Set Border Size packets, want 1", count)
		}
		observe("BorderImmediate", 16, borderLerpState{1280, 1280, 0})

		movingBorderUpdate(t, d.command("worldborder set 1281 2t"), borderLerpState{1280, 1281, 2})
		d.step(base+16, 1)
		observe("BorderFractional", 17, borderLerpState{1280.5, 1281, 1})
		d.command("scoreboard objectives add border_size dummy")
		args := movingBorderReply(t, d.command("execute store result score #size border_size run worldborder get"), "commands.worldborder.get")
		if len(args) != 1 || args[0] != "1281" {
			t.Errorf("fractional border query arguments = %#v, want 1281", args)
		}
		args = movingBorderReply(t, d.command("scoreboard players get #size border_size"), "commands.scoreboard.players.get.success")
		if len(args) != 3 {
			t.Fatalf("stored border query result = %#v, want three feedback arguments", args)
		}
		stored, _ := args[1].(map[string]any)
		if len(stored) != 1 || stored[""] != int32(1281) {
			t.Errorf("stored border query result = %#v, want 1281", args)
		}
		d.expectAge(base + 17)
	}
	t.Run("vanilla", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Skip("loopback binds blocked in this environment")
		}
		dir := t.TempDir()
		addr, stop := startVanillaInDir(t, jar, port, map[string]string{
			"view-distance": "2", "simulation-distance": "2",
		}, map[string]string{"ops.json": opsJSONFor(driverName)}, dir)
		defer stop()
		run(t, addr, filepath.Join(dir, "world"), nil)
	})
	t.Run("mc-go", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "world")
		s, addr, stop := nativeSavePublicServer(t, dir)
		defer stop()
		run(t, addr, dir, s.SaveWorld)
	})
}
