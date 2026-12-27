//go:build blackbox

package blackbox

import (
	"fmt"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/server"
)

func TestLivingItemSlotsParity(t *testing.T) {
	kinds := strings.Fields(`
allay armadillo armor_stand axolotl bat bee blaze bogged breeze
camel camel_husk cat cave_spider chicken cod copper_golem cow creaking
creeper dolphin donkey drowned elder_guardian ender_dragon enderman endermite evoker
fox frog ghast giant glow_squid goat guardian happy_ghast hoglin
horse husk illusioner iron_golem llama magma_cube mannequin mooshroom mule
nautilus ocelot panda parched parrot phantom pig piglin piglin_brute
pillager polar_bear pufferfish rabbit ravager salmon sheep shulker silverfish
skeleton skeleton_horse slime sniffer snow_golem spider squid stray strider
sulfur_cube tadpole trader_llama tropical_fish turtle vex villager vindicator wandering_trader
warden witch wither wither_skeleton wolf zoglin zombie zombie_horse zombie_nautilus
zombie_villager zombified_piglin oak_boat minecart
`)
	parts := []string{
		"weapon.mainhand with stick",
		"weapon.offhand with bowl",
		"armor.head with torch",
		"armor.feet with stone",
		"armor.feet with iron_boots",
		"armor.legs with iron_leggings",
		"armor.chest with iron_chestplate",
		"armor.body with stone",
		"armor.body with red_harness",
		"saddle with stone",
		"saddle with saddle",
	}
	runEquipmentCommands(t, kinds, parts, nil, "living equipment slots", "e9d26617d5e339106b3a8692f4cd604d90ce3dfea0a950d1d203b6d6f3f2fc0c")
}
func TestLivingEquipmentFilterParity(t *testing.T) {
	kinds := strings.Fields(`
pig strider sulfur_cube donkey mule horse skeleton_horse zombie_horse camel
camel_husk happy_ghast nautilus zombie_nautilus llama trader_llama armor_stand wolf zombie
shulker creeper
`)
	parts := []string{
		"armor.head with stone",
		"armor.feet with stone",
		"armor.feet with stone[equippable={slot:'feet',allowed_entities:'creeper'}]",
		"armor.legs with stone",
		"armor.chest with stone",
		"armor.chest with elytra",
		"armor.chest with iron_chestplate[!equippable]",
		"armor.body with stone",
		"armor.body with stick",
		"armor.body with iron_boots",
		"armor.body with stone[equippable={slot:'mainhand'}]",
		"armor.body with red_harness",
		"armor.body with diamond_horse_armor",
		"armor.body with iron_nautilus_armor",
		"armor.body with stone[equippable={slot:'body',allowed_entities:'creeper'}]",
		"armor.body with stone[equippable={slot:'body'}]",
		"armor.body with air",
		"saddle with stone",
		"saddle with saddle",
		"saddle with saddle[equippable={slot:'saddle',allowed_entities:'creeper'}]",
		"saddle with stone[equippable={slot:'saddle'}]",
		"saddle with air",
		"weapon.mainhand from entity {target} saddle",
		"weapon.mainhand from entity {target} armor.body",
	}
	runEquipmentCommands(t, kinds, parts, equipmentAges(), "equipment filters", "74f0b58f1b382e26957890851f76bd9ddcd94a1549ed18bd8fa2f0b8d3f35407")
}
func TestCubeEquipmentFilterParity(t *testing.T) {
	kinds := strings.Fields(`
sulfur_cube zombie armadillo happy_ghast
`)
	parts := []string{
		"weapon.mainhand with stone",
		"weapon.offhand with stone",
		"armor.head with stone",
		"armor.head with stick",
		"armor.feet with stone[equippable={slot:'feet'}]",
		"armor.feet with gravel[equippable={slot:'feet'}]",
		"armor.feet with glass[equippable={slot:'feet'}]",
		"armor.feet with stick[equippable={slot:'feet'}]",
		"saddle with stone[equippable={slot:'saddle'}]",
		"saddle with stick[equippable={slot:'saddle'}]",
		"armor.body with red_harness",
		"armor.body with stick[equippable={slot:'body'}]",
		"armor.body with gravel",
		"armor.body with obsidian",
		"armor.body with glass",
		"armor.body with oak_slab",
		"armor.body with glass_pane",
		"armor.body with dirt",
		"armor.body with chest",
		"armor.body with beehive",
		"armor.body with white_wool",
		"armor.body with stone 10",
	}
	runEquipmentCommands(t, kinds, parts, equipmentAges(), "cube equipment slots", "684a71262ceb6ed689a23c3145915e22c7f23d88ab467159b613e2c67935aad6")
}

func equipmentAges() []string {
	return []string{"Age:0,Tame:0b", "Age:0,Tame:1b,Owner:[I;1,2,3,4]", "Age:-500,Tame:1b,Owner:[I;1,2,3,4]"}
}

// Bare summons check complete command keys and the resulting gear. For
// age and owner probes keep the ordered decisions and the actual fields
// each target retained, including entities that ignore the supplied tags.
func runEquipmentCommands(t *testing.T, kinds, parts, variants []string, title, digest string) {
	var reference []string
	if len(variants) == 0 {
		variants = []string{""}
	}
	runInitiallyFrozen(t, "EquipKeeper", func(m *entityReachProbe) {
		t := m.t
		prepareBookMenu(m)
		m.command("gamemode creative @s")
		var rows []string
		for n, variant := range variants {
			for _, kind := range kinds {
				subject, id := equipmentCommandTarget(m, len(rows), kind, variant)
				var keys []string
				for _, part := range parts {
					part = strings.ReplaceAll(part, "{target}", subject)
					reply := equipmentCommandReply(m, kind, subject, part)
					if variant != "" {
						switch reply {
						case "commands.item.entity.set.success.single":
							reply = "Y"
						case "commands.item.target.no_changed.known_item":
							reply = "N"
						case "commands.item.source.no_such_slot":
							reply = "-"
						}
					}
					keys = append(keys, reply)
				}
				v := m.query(id, nil)
				row := fmt.Sprintf("%s %v %v", kind, keys, v["equipment"])
				if variant != "" {
					row = fmt.Sprintf("%s%d %s %v/%v/%v", kind, n, strings.Join(keys, ""), v["Age"], v["Tame"], v["Owner"])
				}
				if reference != nil && row != reference[len(rows)] {
					t.Fatalf("got %s\nwant %s", row, reference[len(rows)])
				}
				rows = append(rows, row)
			}
		}
		checkHiveRows(t, title, rows, digest)
		reference = rows
	})
}

func equipmentCommandTarget(m *entityReachProbe, i int, kind, variant string) (string, int32) {
	t := m.t
	tag := fmt.Sprintf("NewArmor%d", i)
	subject := "@e[tag=" + tag + ",limit=1]"
	typ, ok := server.EntityTypeID(kind)
	if !ok {
		t.Fatalf("missing type %s", kind)
	}
	if variant != "" {
		variant = "," + variant
	}
	cmd := fmt.Sprintf("summon %s %d.5 164 %d.5 {Tags:['%s'],NoAI:1b,NoGravity:1b,Silent:1b,PersistenceRequired:1b%s}", kind, 1+(i%8)*2, 1+(i/8%8)*2, tag, variant)
	if err := m.client.Command(cmd); err != nil {
		t.Fatal(err)
	}
	var id int32
	waitNoteUsePacket(t, m.ctx, m.client, kind, func(p conformance.Packet) bool {
		if p.ID != server.IDPlaySpawnEntity {
			return false
		}
		add, ok := fwDecodeSpawn(fwPkt{id: p.ID, data: p.Data})
		if !ok || add.typ != typ {
			return false
		}
		id = add.eid
		return true
	})
	if !m.witness("if entity " + subject) {
		t.Fatalf("missing %s", kind)
	}
	return subject, id
}

func equipmentCommandReply(m *entityReachProbe, kind, subject, part string) string {
	for _, p := range m.command("item replace entity " + subject + " " + part) {
		if p.ID != server.IDPlaySystemChatCB {
			continue
		}
		key, _, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
		if ok && strings.HasPrefix(key, "commands.item.") {
			return key
		}
	}
	m.t.Fatalf("%s %s missing reply", kind, part)
	return ""
}
