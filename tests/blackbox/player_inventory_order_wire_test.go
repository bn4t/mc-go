//go:build blackbox

package blackbox

import "testing"

func TestPlayerInventoryOrderWireParity(t *testing.T) {
	runEntityReach(t, "StorageOrder", func(m *entityReachProbe) {
		// Install in a different order from both native and menu slots.
		for _, args := range []string{
			"hotbar.7 with oak_planks 9", "inventory.26 with quartz 5",
			"hotbar.8 with stick 8", "inventory.0 with oak_planks 64",
			"hotbar.0 with diamond_sword", "armor.head with diamond_helmet",
			"weapon.offhand with shield",
		} {
			movingBorderReply(m.t, m.command("item replace entity @s "+args), "commands.item.entity.set.success.single")
		}
		tag := m.query(m.client.EntityID, nil)
		checkPlayerInventoryOrder(m.t, tag["Inventory"])
	})
}
