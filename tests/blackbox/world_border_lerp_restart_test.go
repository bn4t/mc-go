//go:build blackbox

package blackbox

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"mc-go/internal/world"
)

type savedBorderCheckpoint struct {
	age   int64
	state borderLerpState
}

func frozenBorderRestartDriver(t *testing.T, ctx context.Context, address, name string) (*movingBorderDriver, func()) {
	t.Helper()
	client := compactSaveOpen(t, ctx, address, 776, name)
	driver := &movingBorderDriver{t: t, ctx: ctx, client: client}
	movingBorderReply(t, driver.command("tick freeze"), "commands.tick.status.frozen")
	return driver, func() { _ = client.Close() }
}

func checkMovingBorderCheckpoint(t *testing.T, dir string, want savedBorderCheckpoint) {
	t.Helper()
	level, err := world.ReadLevel(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := level.GameTime; got != want.age {
		t.Fatalf("level.dat game time = %d, want %d", got, want.age)
	}
	if got := readBorderLerpSave(t, dir); got != want.state {
		t.Fatalf("saved border at age %d = %+v, want %+v", want.age, got, want.state)
	}
}

func observeResumedBorder(t *testing.T, ctx context.Context, address string, driver *movingBorderDriver, saved savedBorderCheckpoint) savedBorderCheckpoint {
	t.Helper()
	age := driver.age()
	elapsed := age - saved.age
	if elapsed < 0 || elapsed >= saved.state.remaining {
		t.Fatalf("observed age %d outside saved border interval [%d, %d)", age, saved.age, saved.age+saved.state.remaining)
	}
	// This fixture uses one block per tick. Its saved segments retain that
	// slope after a restart, including any ticks before the freeze receipt.
	want := borderLerpState{current: saved.state.current + float64(elapsed), target: saved.state.target, remaining: saved.state.remaining - elapsed}
	observer := compactSaveOpen(t, ctx, address, 776, "BorderResumeRead")
	defer observer.Close()
	if got := readBorderLerpJoin(t, observer); got != want {
		t.Fatalf("restarted border at age %d (+%d ticks) = %+v, want %+v", age, elapsed, got, want)
	}
	driver.expectAge(age)
	t.Logf("resumed border at age %d (+%d ticks): %+v", age, elapsed, want)
	return savedBorderCheckpoint{age: age, state: want}
}

func TestWorldBorderLerpNativeRestartParity(t *testing.T) {
	jar := blackboxJar(t)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	const username = "BorderResumeCtl"
	vanillaProps := map[string]string{"view-distance": "2", "simulation-distance": "2"}
	vanillaFiles := map[string]string{"ops.json": opsJSONFor(username)}
	startVanilla := func(dir string) (string, func()) {
		t.Helper()
		port, ok := freePort()
		if !ok {
			t.Skip("loopback binds blocked in this environment")
		}
		return startVanillaInDir(t, jar, port, vanillaProps, vanillaFiles, dir)
	}

	source := t.TempDir()
	address, stop := startVanilla(source)
	driver, closeDriver := frozenBorderRestartDriver(t, ctx, address, username)
	startAge := driver.age()
	movingBorderReply(t, driver.command("worldborder set 512"), "commands.worldborder.set.immediate")
	movingBorderReply(t, driver.command("worldborder set 8704 8192t"), "commands.worldborder.set.grow")
	driver.step(startAge, 16)
	movingBorderReply(t, driver.command("save-all flush"), "commands.save.success")
	saved := savedBorderCheckpoint{age: startAge + 16, state: borderLerpState{current: 528, target: 8704, remaining: 8176}}
	sourceWorld := filepath.Join(source, "world")
	checkMovingBorderCheckpoint(t, sourceWorld, saved)
	driver.expectAge(saved.age)

	goWorld := filepath.Join(t.TempDir(), "world")
	cpWorld(t, sourceWorld, goWorld)
	closeDriver()
	stop()

	s, address, stop := nativeSavePublicServer(t, goWorld)
	driver, closeDriver = frozenBorderRestartDriver(t, ctx, address, username)
	loaded := observeResumedBorder(t, ctx, address, driver, saved)
	driver.step(loaded.age, 7)
	reverse := observeResumedBorder(t, ctx, address, driver, saved)
	if err := s.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	checkMovingBorderCheckpoint(t, goWorld, reverse)
	driver.expectAge(reverse.age)

	readback := t.TempDir()
	cpWorld(t, goWorld, filepath.Join(readback, "world"))
	closeDriver()
	stop()

	address, stop = startVanilla(readback)
	defer stop()
	driver, closeDriver = frozenBorderRestartDriver(t, ctx, address, username)
	defer closeDriver()
	loaded = observeResumedBorder(t, ctx, address, driver, reverse)
	driver.step(loaded.age, 5)
	observeResumedBorder(t, ctx, address, driver, reverse)
}
