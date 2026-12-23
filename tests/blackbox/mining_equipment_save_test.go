//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"mc-go/internal/nbt"
)

const miningSavePlayer = "MiningSave"

func checkMiningEquipmentSave(t *testing.T, world, helmet string, level int32) {
	t.Helper()
	root := readPlayerSaveNBT(t, world, miningSavePlayer)
	attrs, _ := root["attributes"].(nbt.List)
	pending := map[string]float64{"minecraft:mining_efficiency": 2, "minecraft:submerged_mining_speed": 0.1}
	for _, item := range attrs.Items {
		attr, _ := item.(map[string]any)
		id, _ := attr["id"].(string)
		if base, ok := pending[id]; ok {
			if attr["base"] != base || attr["modifiers"] != nil {
				t.Errorf("%s expected raw base %v without modifiers, got %#v", id, base, attr)
			}
			delete(pending, id)
		}
	}
	if len(pending) > 0 {
		t.Errorf("missing saved mining attributes %v", pending)
	}
	check := func(item map[string]any, name, ench string, want int32) {
		t.Helper()
		components, _ := item["components"].(map[string]any)
		levels, _ := components["minecraft:enchantments"].(map[string]any)
		if item["id"] != "minecraft:"+name || len(levels) != 1 || levels["minecraft:"+ench] != want {
			t.Errorf("expected %s with %s %d, got %#v", name, ench, want, item)
		}
	}
	gear, _ := root["equipment"].(map[string]any)
	head, _ := gear["head"].(map[string]any)
	check(head, helmet, "aqua_affinity", 1)
	inventory, _ := root["Inventory"].(nbt.List)
	var tool map[string]any
	for _, item := range inventory.Items {
		entry, _ := item.(map[string]any)
		if entry["Slot"] == int8(0) {
			tool = entry
		}
	}
	check(tool, "stone_shovel", "efficiency", level)
}

func TestMiningEquipmentNativeSaveParity(t *testing.T) {
	jar := blackboxJar(t)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	props := map[string]string{"view-distance": "2", "simulation-distance": "2"}
	files := map[string]string{"ops.json": opsJSONFor(miningSavePlayer)}
	boot := func(dir string) (string, func()) {
		t.Helper()
		port, ok := freePort()
		if !ok {
			t.Fatal("no port for official server")
		}
		return startVanillaInDir(t, jar, port, props, files, dir)
	}
	join := func(addr string) *miningProbe {
		t.Helper()
		c := compactSaveOpen(t, ctx, addr, 776, miningSavePlayer)
		return &miningProbe{movingBorderDriver: &movingBorderDriver{t: t, ctx: ctx, client: c}}
	}
	gear := func(m *miningProbe, helmet string, level int, install bool) {
		t.Helper()
		for _, slot := range []struct{ name, stack string }{
			{"armor.head", helmet + "[enchantments={aqua_affinity:1}]"},
			{"weapon.mainhand", fmt.Sprintf("stone_shovel[enchantments={efficiency:%d}]", level)},
		} {
			if install {
				movingBorderReply(t, m.command("item replace entity @s "+slot.name+" with "+slot.stack), "commands.item.entity.set.success.single")
			}
			noteUseCondition(t, m.movingBorderDriver, "if items entity @s "+slot.name+" "+slot.stack)
		}
		m.frames(5)
		m.expectMiningAttribute("submerged_mining_speed", "0.5")
		m.expectMiningAttribute("mining_efficiency", fmt.Sprint(2+level*level+1))
	}
	dir := t.TempDir()
	addr, stop := boot(dir)
	source := join(addr)
	movingBorderReply(t, source.command("tick freeze"), "commands.tick.status.frozen")
	source.initClock()
	for _, setting := range []string{"mining_efficiency base set 2", "submerged_mining_speed base set 0.1"} {
		movingBorderReply(t, source.command("attribute @s "+setting), "commands.attribute.base_value.set.success")
	}
	gear(source, "iron_helmet", 2, true)
	movingBorderReply(t, source.command("save-all flush"), "commands.save.success")
	world := filepath.Join(t.TempDir(), "world")
	cpWorld(t, filepath.Join(dir, "world"), world)
	source.client.Close()
	stop()
	checkMiningEquipmentSave(t, world, "iron_helmet", 2)

	runtime, addr, stopGo := nativeSavePublicServer(t, world)
	goPlayer := join(addr)
	gear(goPlayer, "iron_helmet", 2, false)
	gear(goPlayer, "diamond_helmet", 3, true)
	if err := runtime.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	// Preserve the exact SaveWorld result before logout can write again.
	dest := t.TempDir()
	cpWorld(t, world, filepath.Join(dest, "world"))
	goPlayer.client.Close()
	stopGo()
	checkMiningEquipmentSave(t, filepath.Join(dest, "world"), "diamond_helmet", 3)

	addr, stopReadback := boot(dest)
	defer stopReadback()
	readback := join(addr)
	defer readback.client.Close()
	gear(readback, "diamond_helmet", 3, false)
}
