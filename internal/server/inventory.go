package server

import (
	"fmt"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"mc-go/internal/data"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

// errUnknownComponent reports a data component type the slot parser
// does not know the payload shape of. Failing closed keeps the stream
// aligned by rejecting the click; extend the switch in readSlot (by
// measurement against vanilla) when a new type shows up in the wild.
func errUnknownComponent(typ, id int32) error {
	return fmt.Errorf("server: unknown data component type %d on item %d", typ, id)
}

// ItemStack is one inventory slot value. Count<=0 means empty. A plain
// stack has an empty component patch. Modeled components can carry
// additional values such as the stored items inside a shulker box.
// ID is a catalog-local canonical item handle, initially in776 registration
// order for existing behavior tables. It must be projected at every wire boundary.
type ItemStack struct {
	ID         int32
	Count      int32
	patchOrder string // canonical component IDs for ordered additions and removals
	// Damage and RepairCost are plain values so stacks stay comparable.
	// Limits distinguishes inherited damage, explicit zero and removal.
	Limits            ItemLimits       `json:"limits,omitzero"`
	Damage            int32            `json:"damage,omitempty"`
	RepairCost        int32            `json:"repair_cost,omitempty"`
	RepairCostRemoved bool             `json:"repair_cost_removed,omitempty"`
	ContainerRemoved  bool             `json:"container_removed,omitempty"`
	Glider            gliderPatch      `json:"glider,omitempty"`
	Equippable        equipmentPatch   `json:"equippable,omitempty"`
	Weapon            WeaponPatch      `json:"weapon,omitzero"`
	UseCooldown       UseCooldownPatch `json:"use_cooldown,omitzero"`
	// SwingSet and SwingRemoved distinguish a patch from the item prototype.
	SwingType     int32 `json:"swing_type,omitempty"`
	SwingDuration int32 `json:"swing_duration,omitempty"`
	SwingSet      bool  `json:"swing_set,omitempty"`
	SwingRemoved  bool  `json:"swing_removed,omitempty"`
	// Name is the minecraft:custom_name component's literal text (the
	// anvil's rename product), absent when empty: an empty rename field
	// clears the component, so no custom_name is ever the empty string.
	// A plain string keeps ItemStack comparable with ==.
	NameComp        bool                `json:"name_comp,omitempty"`
	Name            string              `json:"name,omitempty"`
	BlockEntityData itemBlockEntityData `json:"block_entity_data,omitzero"`
	CustomData      itemCustomData      `json:"custom_data,omitempty"`
	// Item containers keep the first 27 slots inline in a separate array.
	// The pointers keep ItemStack comparable and avoid allocating slots on
	// every item. A nil pointer inherits the default unless removed.
	Contents       *[shulkerSlots]ItemStack `json:"contents,omitempty"`
	ExtraContents  *extraItemSlots          `json:"extra_contents,omitempty"`
	ContainerWidth uint16                   `json:"container_width,omitempty"`
	// Bundle holds a canonical JSON list of nested stacks; selection is transient
	// and absent from both the vanilla wire component and persistent NBT.
	Bundle         string `json:"bundle,omitempty"`
	BundleSelected int32  `json:"-"`

	// Ench is the minecraft:enchantments component as a canonical
	// "name:level,name:level" string sorted by name, names stripped of
	// the minecraft: prefix. A plain string keeps ItemStack comparable
	// with ==.
	Ench string `json:"ench,omitempty"`
	// StoredEnch is the minecraft:stored_enchantments component — the
	// list an enchanted_book carries — same canonical encoding as Ench.
	StoredEnch string `json:"stored_ench,omitempty"`
	// Trim is the minecraft:trim component: "<material>/<pattern>" with
	// bare registry names (a lapis bolt trim reads "lapis/bolt"),
	// absent when empty. One plain string keeps ItemStack comparable.
	Trim string `json:"trim,omitempty"`
	// Bees is the minecraft:bees component's occupant count — a
	// bee_nest/beehive item remembers how many bees it carries into
	// placement. Only the count matters for the triggers we model;
	// the entity payloads are never inspected.
	Bees int32 `json:"bees,omitempty"`
	// BucketEntity is the minecraft:bucket_entity_data component as the
	// canonical "Key=value" string bucketEntityDataString renders. A
	// plain string keeps ItemStack comparable with ==.
	BucketEntity string `json:"bucket_entity,omitempty"`
	// SalmonSize is the separately stored salmon/size component. Empty
	// means absent; small, medium and large retain their explicit presence.
	SalmonSize string `json:"salmon_size,omitempty"`
	// AxolotlVariant is the separate axolotl/variant component. Empty is
	// absent, while "lucy" is an explicitly present default variant.
	AxolotlVariant string `json:"axolotl_variant,omitempty"`
	// Tropical fish pattern and colors are three independent components;
	// an empty string denotes absence rather than the explicit default.
	TropicalPattern      string `json:"tropical_pattern,omitempty"`
	TropicalBaseColor    string `json:"tropical_base_color,omitempty"`
	TropicalPatternColor string `json:"tropical_pattern_color,omitempty"`
	// BlockState is the minecraft:block_state component — the flat
	// property map a silk-touched block item carries (a bee nest's
	// honey_level) so placement restores it. Canonical "key=val"
	// pairs sorted by key keeps ItemStack comparable with ==.
	BlockState string `json:"block_state,omitempty"`
	// Potion is the minecraft:potion_contents component's potion id,
	// minecraft: prefix stripped; empty means the holder is absent —
	// a bare potion item ships the component EMPTY (the uncraftable
	// potion), not water. Extra fields live in PotionExtra.
	Potion string `json:"potion,omitempty"`
	// PotionExtra preserves the optional color, custom effects and name.
	PotionExtra    string  `json:"potion_extra,omitempty"`
	PotionScaleSet bool    `json:"potion_scale_set,omitempty"`
	PotionScale    float32 `json:"potion_scale,omitempty"`
	// StewEffects is the minecraft:suspicious_stew_effects component:
	// "name:dur,..." in list order. Empty means the component is absent.
	StewEffects string `json:"stew_effects,omitempty"`
	// Ominous marks the raid-captain ominous banner: a white_banner
	// carrying getBannerComponentPatch — banner_patterns (8 layers),
	// tooltip_display hiding them, item_name block.minecraft.ominous_banner,
	// and rarity uncommon.
	Ominous bool `json:"ominous,omitempty"`
	// BannerPatterns is the minecraft:banner_patterns component's
	// canonical "pattern:color,..." layer list in application order
	// (the loom appends one layer per take) — absent when empty, which
	// is also a fresh banner's default so only loomed banners carry it.
	BannerPatterns string `json:"banner_patterns,omitempty"`
	// BaseColor is the minecraft:base_color component's DyeColor
	// ordinal +1 (0 absent): the shield-decorating recipe copies the
	// banner's color onto the shield.
	BaseColor int32 `json:"base_color,omitempty"`
	// BottleAmpSet/BottleAmp carry minecraft:ominous_bottle_amplifier —
	// set_ominous_bottle_amplifier rolls uniform 0-4 into the bottle a
	// raid captain drops. Amplifier 0 is a legal value, so presence
	// needs its own flag.
	BottleAmpSet bool  `json:"bottle_amp_set,omitempty"`
	BottleAmp    int32 `json:"bottle_amp,omitempty"`
	// Instrument is the minecraft:instrument component's instrument
	// name (ponder_goat_horn, ...) — empty means the component is
	// absent; goat_horn's default component fills ponder_goat_horn.
	// InstrumentRemoved marks an explicit !instrument patch, which is
	// what makes use FAIL instead of falling back to the default.
	Instrument        string `json:"instrument,omitempty"`
	InstrumentRemoved bool   `json:"instrument_removed,omitempty"`
	// Writable books usually inherit an empty page list. An explicit
	// removal suppresses that default and disables editing.
	BookWritableRemoved bool `json:"book_writable_removed,omitempty"`
	// Profile holds normalized player identity, signed properties and
	// optional appearance overrides. An empty profile is still present.
	Profile itemCustomData `json:"profile,omitempty"`
	// NoteBlockSound is a namespaced Identifier. Empty denotes absence.
	NoteBlockSound string `json:"note_block_sound,omitempty"`
	// A lock is an item predicate. The unrolled loot reference stays
	// separate from the current contents, including on copper chests.
	ContainerLock itemCustomData `json:"container_lock,omitempty"`
	LootTable     string         `json:"loot_table,omitempty"`
	LootSeed      int64          `json:"loot_seed,omitempty"`
	// BookWritable / BookWritten are the minecraft:writable_book_content
	// and minecraft:written_book_content components' canonical SNBT —
	// {pages:[...]} and {author,generation,pages,resolved,title}. A
	// component patch applies to any item, so a stack may carry both;
	// empty means there is no positive patch for that component.
	BookWritable string `json:"book_writable,omitempty"`
	BookWritten  string `json:"book_written,omitempty"`
	// MapID is the minecraft:map_id component's MapId — stored as the
	// map's data id +1 so the zero value means absent (vanilla's first
	// map id is itself 0). MapPost is minecraft:map_post_processing
	// stored likewise: 0 absent, mapPostLock / mapPostScale the
	// internal encodings — the wire writes MapPost-1 (lock 0, scale 1).
	MapID    int32        `json:"map_id,omitempty"`
	MapPatch mapItemPatch `json:"map_patch,omitzero"`
	MapPost  int32        `json:"map_post,omitempty"`
	// FireworkExp is the minecraft:firework_explosion component — the
	// one explosion a firework_star carries. Canonical string
	// "shape|c1,c2|f1,f2|trail|twinkle" (shape name, comma-separated
	// int color and fade lists, 0/1 flags) keeps ItemStack comparable
	// with ==; absent when empty.
	FireworkExp string `json:"firework_explosion,omitempty"`
	// Fireworks is the minecraft:fireworks component on a
	// firework_rocket: canonical "flight;exp;exp;..." — the
	// flight_duration VarInt, then each explosion in the same
	// canonical form as FireworkExp.
	Fireworks string `json:"fireworks,omitempty"`
	// Dye is the minecraft:dye component — a DyeColor ordinal stored
	// +1 so 0 means absent (the DyeColor wire codec is its bare id).
	// Every one of the sixteen dye items carries it by default, so a
	// normal dye never emits it; only an explicit give override lands
	// here.
	Dye int32 `json:"dye,omitempty"`
	// DyedColor is the minecraft:dyed_color component — the DyedItemColor
	// record's single rgb int. Nonzero values imply presence;
	// DyedColorZero preserves an explicitly present RGB zero.
	DyedColor     int32 `json:"dyed_color,omitempty"`
	DyedColorZero bool  `json:"dyed_color_zero,omitempty"`
	// PotDeco is the minecraft:pot_decorations component — the four
	// side item names "back,left,right,front" (brick for a blank side).
	// An empty string leaves the default unless explicitly removed.
	PotDeco        string `json:"pot_deco,omitempty"`
	PotDecoRemoved bool   `json:"pot_deco_removed,omitempty"`
}

// setItemCustomName keeps literal strings distinct from structured component
// NBT. Reject measured invalid forms and trees that cannot round-trip.
func setItemCustomName(it *ItemStack, value any) bool {
	if componentInvalid(value) != nil {
		return false
	}
	value = normalizedComponentNBT(value)
	if text, ok := value.(string); ok {
		if text == "" {
			it.Name, it.NameComp = emptyStoredComponent, true
		} else {
			it.Name, it.NameComp = text, false
		}
		return true
	}
	switch value.(type) {
	case map[string]any, nbt.List:
	default:
		return false
	}
	raw := componentSNBT(value)
	tag, end, err := parseSNBTTag(raw, 0)
	if err != nil || end != len(raw) || !reflect.DeepEqual(snbtToValue(tag), value) {
		return false
	}
	if text, ok := componentNBTValue(raw, true).(string); ok {
		it.Name, it.NameComp = text, false
	} else {
		it.Name, it.NameComp = raw, true
	}
	return true
}

func (it ItemStack) hasDyedColor() bool { return it.DyedColor != 0 || it.DyedColorZero }

// Empty reports whether the slot holds nothing.
func (it ItemStack) Empty() bool { return it.Count <= 0 || it.ID == 0 }

// Stackable compares the item and component values. Callers check
// available space against the effective stack limit separately.
func (it ItemStack) Stackable(other ItemStack) bool {
	if it.Empty() || other.Empty() || it.ID != other.ID {
		return false
	}
	if it.Contents != nil || other.Contents != nil {
		// Contents are templates. Compare counts, slot positions and nested
		// components by value, ignoring the order used for serialization.
		return samePickItem(it, other)
	}
	return it.Bundle == other.Bundle &&
		it.Limits == other.Limits && it.Damage == other.Damage && it.RepairCost == other.RepairCost &&
		it.RepairCostRemoved == other.RepairCostRemoved && it.ContainerRemoved == other.ContainerRemoved &&
		it.SwingType == other.SwingType && it.SwingDuration == other.SwingDuration &&
		it.SwingSet == other.SwingSet && it.SwingRemoved == other.SwingRemoved &&
		it.Glider == other.Glider && it.Equippable == other.Equippable &&
		it.Weapon == other.Weapon &&
		it.UseCooldown == other.UseCooldown &&
		it.Name == other.Name && it.NameComp == other.NameComp && it.BlockEntityData == other.BlockEntityData && it.CustomData == other.CustomData && it.Ench == other.Ench &&
		it.StoredEnch == other.StoredEnch && it.Bees == other.Bees &&
		it.BucketEntity == other.BucketEntity && it.SalmonSize == other.SalmonSize && it.AxolotlVariant == other.AxolotlVariant &&
		it.TropicalPattern == other.TropicalPattern && it.TropicalBaseColor == other.TropicalBaseColor && it.TropicalPatternColor == other.TropicalPatternColor &&
		it.BlockState == other.BlockState &&
		it.Potion == other.Potion && it.PotionExtra == other.PotionExtra && it.PotionScaleSet == other.PotionScaleSet && it.PotionScale == other.PotionScale && it.StewEffects == other.StewEffects &&
		it.Ominous == other.Ominous &&
		it.BannerPatterns == other.BannerPatterns &&
		it.BottleAmpSet == other.BottleAmpSet && it.BottleAmp == other.BottleAmp &&
		it.Instrument == other.Instrument && it.InstrumentRemoved == other.InstrumentRemoved &&
		it.Profile == other.Profile && it.NoteBlockSound == other.NoteBlockSound &&
		it.ContainerLock == other.ContainerLock && it.LootTable == other.LootTable && it.LootSeed == other.LootSeed &&
		it.BookWritableRemoved == other.BookWritableRemoved &&
		it.BookWritable == other.BookWritable && it.BookWritten == other.BookWritten &&
		it.Trim == other.Trim &&
		it.MapID == other.MapID && it.MapPost == other.MapPost && it.MapPatch == other.MapPatch &&
		it.BaseColor == other.BaseColor &&
		it.FireworkExp == other.FireworkExp && it.Fireworks == other.Fireworks &&
		it.Dye == other.Dye && it.DyedColor == other.DyedColor && it.hasDyedColor() == other.hasDyedColor() &&
		it.PotDeco == other.PotDeco && it.PotDecoRemoved == other.PotDecoRemoved
}

// enchLevel reports the stack's level of one enchantment, or 0 when
// absent. Ench is stored canonical — "silk_touch:1" — so a scan is the
// whole lookup and names match with or without the minecraft: prefix.
func (it ItemStack) enchLevel(name string) int32 {
	want := strings.TrimPrefix(name, "minecraft:")
	for _, e := range strings.Split(it.Ench, ",") {
		if n, lv, ok := strings.Cut(e, ":"); ok && n == want {
			v, err := strconv.Atoi(lv)
			if err == nil {
				return int32(v)
			}
		}
	}
	return 0
}

// withCount returns the stack with another count, keeping every
// component: splitting a damaged tool must not repair it.
func (it ItemStack) withCount(n int32) ItemStack {
	it.Count = n
	return it
}

// Player inventory window layout (menu slots):
//
//	0      crafting result
//	1-4    crafting grid
//	5-8    armor
//	9-35   main inventory (27)
//	36-44  hotbar (9)
//	45     offhand
const (
	slotCraftResult = 0
	slotCraftStart  = 1
	slotArmorStart  = 5
	slotMainStart   = 9
	slotHotbarStart = 36
	slotOffhand     = 45
	slotCount       = 46
)

// invSlotForHotbar maps a selected hotbar index (0-8) to its menu slot.
func invSlotForHotbar(held int32) int16 { return int16(slotHotbarStart + held) }

// Component type ids on the Slot wire format, measured on 26.2: a
// half-worn pick reads damage (3) with a bare VarInt payload, and a
// repaired one carries repair_cost (19) right after it, also a bare
// VarInt. The add list is written in ascending type order.
const (
	compDamage       = 3
	compCustomData   = 0
	compCustomName   = 6
	compEnchantments = 13
	compRepairCost   = 19
	compStoredEnch   = 42
	compTrim         = 56
	// writable_book_content / written_book_content carry the book
	// payload a lectern (or book-and-quill editor) reads; payloads are
	// lists of Filterable<String>/<Component> wrappers (measured 26.2).
	compWritableBook = 54
	compWrittenBook  = 55
	// potion_contents, measured on 26.2: presence bool, potion
	// registry id (raw, not holder +1), then three absent-option
	// bytes — custom color, custom effects list (VarInt 0), custom
	// name.
	compPotionContents      = 51
	compPotionDurationScale = 52
	compStewEffects         = 53
	// instrument carries InstrumentComponent: a VarInt registry holder (id+1)
	// into the minecraft:instrument registry (admire=0, call=1,
	// dream=2, feel=3, ponder=4, seek=5, sing=6, yearn=7 in dump order).
	compInstrument      = 61
	compBlockEntityData = 60
)

// instrumentIDs/instrumentNames map the minecraft:instrument registry
// in its registry_data dump order (alphabetical: admire=0, call=1,
// dream=2, feel=3, ponder=4, seek=5, sing=6, yearn=7).
var instrumentIDs = map[string]int32{
	"admire_goat_horn": 0, "call_goat_horn": 1, "dream_goat_horn": 2,
	"feel_goat_horn": 3, "ponder_goat_horn": 4, "seek_goat_horn": 5,
	"sing_goat_horn": 6, "yearn_goat_horn": 7,
}

var instrumentNames = map[int32]string{
	0: "admire_goat_horn", 1: "call_goat_horn", 2: "dream_goat_horn",
	3: "feel_goat_horn", 4: "ponder_goat_horn", 5: "seek_goat_horn",
	6: "sing_goat_horn", 7: "yearn_goat_horn",
}

const (
	compPotDeco = 74
	// The ominous-banner patch components: banner_patterns carries a
	// layer list of (pattern holder, dye ordinal) pairs; tooltip_display
	// is a hide bool plus a HolderSet of hidden component types;
	// item_name is a text component (NBT); rarity an enum VarInt
	// (common=0, uncommon=1).
	compBannerPatterns = 72
	// base_color is a bare DyeColor ordinal VarInt, registered 73rd.
	compBaseColor      = 73
	compTooltipDisplay = 18
	compItemName       = 9
	compRarity         = 12
	rarityUncommon     = 1
	// ominous_bottle_amplifier is a bare VarInt, registered 64th in the
	// data_component_type registry (measured on 26.2).
	compOminousBottleAmplifier = 63
	// map_id is a bare VarInt (MapId wraps the data id); the map
	// post-processing enum is a bare VarInt too — lock 0, scale 1
	// (measured on 26.2: MapPostProcessing { LOCK, SCALE }).
	compMapColor       = 45
	compMapID          = 46
	compMapDecorations = 47
	compMapPost        = 48

	// dye is a bare DyeColor VarInt (DyeColor.STREAM_CODEC is BY_ID);
	// dyed_color is the DyedItemColor rgb as one big-endian int
	// (ByteBufCodecs.INT composite) — both measured on 26.2.
	compDye       = 43
	compDyedColor = 44

	compFireworkExp = 68
	compFireworks   = 69
	compProfile     = 70
	// note_block_sound uses Identifier.STREAM_CODEC, a namespaced string.
	compNoteBlockSound = 71
	// block_state is BlockItemStateProperties' flat map — VarInt
	// pairs of UTF8 property name to value (measured on 26.2:
	// PROPERTIES_STREAM_CODEC is ByteBufCodecs.map of STRING_UTF8).
	// container is ItemContainerContents: a VarInt length and that many
	// optional ItemStackTemplate slots (bool + id + count + patch).
	compContainer  = 75
	compBlockState = 76
	// bees is a VarInt-counted list of BeehiveBlockEntity.Occupant:
	// TypedEntityData (entity-type holder VarInt, then the entity
	// compound tag) plus ticks_in_hive and min_ticks_in_hive VarInts.
	compBees          = 77
	compLock          = 79
	compContainerLoot = 80
	// bucket_entity_data is CustomData (a compound tag), registered
	// 59th: use_effects is 0 and the five earlier components shift the
	// measured custom_name=6/tooltip_display=18/bees=77 anchors by +5
	// from their position in the generated registry list.
	compBucketEntityData = 59
	// salmon/size is the Salmon.Variant enum encoded as a VarInt.
	compSalmonSize = 87
	// The tropical pattern and two DyeColor values are VarInt enums.
	compTropicalPattern      = 89
	compTropicalBaseColor    = 90
	compTropicalPatternColor = 91
	// axolotl/variant is the Axolotl.Variant enum encoded as a VarInt.
	compAxolotlVariant = 105
)

// potionNamesByID inverts data.PotionIDs for the decode path; the
// potion registry is static (never synced), so the generated table is
// authoritative both ways.
var potionNamesByID = func() map[int32]string {
	m := make(map[int32]string, len(data.PotionIDs))
	for n, id := range data.PotionIDs {
		m[id] = n
	}
	return m
}()

// writeSlot writes one Slot value: VarInt count, then (when non-empty)
// item id and empty component add/remove counts.
func writeSlot(b *protocol.Buffer, it ItemStack) {
	if it.Empty() {
		b.VarInt(0)
		return
	}
	b.VarInt(it.Count)
	b.VarInt(it.ID)
	writeSlotPatch(b, it)
}

// writeDefaultSlotPatch writes the add/remove component patch of a slot (and,
// recursively, of each ItemStackTemplate inside a container component —
// the nested template is id + count + this same patch shape).
func writeDefaultSlotPatch(b *protocol.Buffer, it ItemStack) {
	var add int32
	customData := it.CustomData.wire()
	if customData != nil {
		add++
	}
	if it.Bundle != "" {
		add++
	}
	if it.Limits.MaxStackSize > 0 {
		add++
	}
	if it.Limits.MaxDamage > 0 {
		add++
	}
	if it.addsDamage() {
		add++
	}
	if it.Limits.Unbreakable {
		add++
	}
	if it.RepairCost != 0 {
		add++
	}
	if it.Name != "" {
		add++
	}
	if it.Ench != "" {
		add++
	}
	if it.StoredEnch != "" {
		add++
	}
	if it.PotionScaleSet {
		add++
	}
	if it.Potion != "" || it.PotionExtra != "" {
		add++
	}
	if it.StewEffects != "" {
		add++
	}
	if it.Ominous {
		add += 4
	}
	if it.BottleAmpSet {
		add++
	}
	if it.Instrument != "" {
		add++
	}
	if it.Profile != "" {
		add++
	}
	if it.NoteBlockSound != "" {
		add++
	}
	if it.BookWritable != "" {
		add++
	}
	if it.BookWritten != "" {
		add++
	}
	if it.BlockState != "" {
		add++
	}
	if it.Bees > 0 {
		add++
	}
	if it.BucketEntity != "" {
		add++
	}
	if it.SalmonSize != "" {
		add++
	}
	if it.AxolotlVariant != "" {
		add++
	}
	if it.TropicalPattern != "" {
		add++
	}
	if it.TropicalBaseColor != "" {
		add++
	}
	if it.TropicalPatternColor != "" {
		add++
	}
	if it.Trim != "" {
		add++
	}
	if it.Contents != nil {
		add++
	}
	lock := it.ContainerLock.wire()
	if lock != nil {
		add++
	}
	if it.LootTable != "" {
		add++
	}
	if it.BannerPatterns != "" && !it.Ominous {
		add++
	}
	if it.MapID != 0 {
		add++
	}
	add += it.MapPatch.count()
	if it.MapPost != 0 {
		add++
	}
	if it.BaseColor != 0 {
		add++
	}
	if it.FireworkExp != "" {
		add++
	}
	if it.Fireworks != "" {
		add++
	}
	if it.Dye != 0 {
		add++
	}
	if it.hasDyedColor() {
		add++
	}
	if it.PotDeco != "" {
		add++
	}
	blockEntityID, blockEntityData := it.BlockEntityData.wire()
	if blockEntityData != nil {
		add++
	}
	if it.Weapon.Set {
		add++
	}
	if it.UseCooldown.Seconds > 0 {
		add++
	}
	var equip protocol.Buffer
	if e, ok := it.Equippable.override(); ok {
		if err := e.write(&equip, 776); err == nil {
			add++
		} else {
			equip = protocol.Buffer{}
		}
	}
	if it.Glider == gliderAdded {
		add++
	}
	if it.SwingSet {
		add++
	}
	b.VarInt(add)
	var removed int32
	if it.Limits.MaxStackSize < 0 {
		removed++
	}
	if it.Limits.MaxDamage < 0 {
		removed++
	}
	if it.Limits.DamageRemoved {
		removed++
	}
	if it.PotDecoRemoved {
		removed++
	}
	if it.ContainerRemoved {
		removed++
	}
	if it.RepairCostRemoved {
		removed++
	}
	if it.BookWritableRemoved {
		removed++
	}
	if it.InstrumentRemoved {
		removed++
	}
	if it.Weapon.Removed {
		removed++
	}
	if it.UseCooldown.Removed {
		removed++
	}
	if it.Equippable == equipmentRemoved {
		removed++
	}
	if it.Glider == gliderRemoved {
		removed++
	}
	if it.SwingRemoved {
		removed++
	}
	b.VarInt(removed)
	if customData != nil {
		b.VarInt(compCustomData)
		b.Raw(customData)
	}
	if it.Bundle != "" {
		b.VarInt(compBundleContents)
		writeBundleContents(b, it)
	}
	if it.Limits.MaxStackSize > 0 {
		b.VarInt(compMaxStackSize)
		b.VarInt(it.Limits.MaxStackSize)
	}
	if it.Limits.MaxDamage > 0 {
		b.VarInt(compMaxDamage)
		b.VarInt(it.Limits.MaxDamage)
	}
	if it.addsDamage() {
		b.VarInt(compDamage)
		b.VarInt(it.Damage)
	}
	if it.Limits.Unbreakable {
		b.VarInt(compUnbreakable)
	}
	if it.Name != "" {
		// Component NBT uses the shared modified-UTF8 codec, including
		// the UTF-16 surrogate form of supplementary characters.
		b.VarInt(compCustomName)
		// Text and bold share a compound bucket. The content is written
		// before the style, including on siblings nested under extra.
		_ = nbt.WriteUnnamedSeq(b, componentNBTValue(it.Name, it.NameComp), nameComponentSeq)
	}
	if it.Ench != "" {
		// enchantments' payload is a VarInt-counted map of VarInt
		// enchantment registry id to VarInt level (measured on 26.2;
		// ItemEnchantments.STREAM_CODEC is the flat pair map).
		b.VarInt(compEnchantments)
		parts := strings.Split(it.Ench, ",")
		b.VarInt(int32(len(parts)))
		for _, e := range parts {
			n, lv, _ := strings.Cut(e, ":")
			v, _ := strconv.Atoi(lv)
			b.VarInt(registryEntryID("minecraft:enchantment", "minecraft:"+n))
			b.VarInt(int32(v))
		}
	}
	if it.StoredEnch != "" {
		b.VarInt(compStoredEnch)
		parts := strings.Split(it.StoredEnch, ",")
		b.VarInt(int32(len(parts)))
		for _, e := range parts {
			n, lv, _ := strings.Cut(e, ":")
			v, _ := strconv.Atoi(lv)
			b.VarInt(registryEntryID("minecraft:enchantment", "minecraft:"+n))
			b.VarInt(int32(v))
		}
	}
	if it.PotionScaleSet {
		b.VarInt(compPotionDurationScale)
		b.Float(it.PotionScale)
	}
	if it.Potion != "" || it.PotionExtra != "" {
		b.VarInt(compPotionContents)
		writePotionContents(b, it)
	}
	if it.StewEffects != "" {
		// SuspiciousStewEffects STREAM_CODEC: VarInt count, then
		// (MobEffect holder id, duration VarInt) pairs.
		parts := strings.Split(it.StewEffects, ",")
		b.VarInt(compStewEffects)
		b.VarInt(int32(len(parts)))
		for _, p := range parts {
			n, dur, _ := strings.Cut(p, ":")
			eid, _ := MobEffectID(n)
			b.VarInt(eid)
			d, _ := strconv.Atoi(dur)
			b.VarInt(int32(d))
		}
	}
	if it.Instrument != "" {
		if iid, ok := instrumentIDs[it.Instrument]; ok {
			b.VarInt(compInstrument)
			b.VarInt(iid + 1)
		}
	}
	if it.Profile != "" {
		b.VarInt(compProfile)
		fields, _ := itemProfileFields(it.Profile.compound())
		writeItemProfile(b, fields)
	}
	if it.NoteBlockSound != "" {
		b.VarInt(compNoteBlockSound)
		b.String(it.NoteBlockSound)
	}
	if blockEntityData != nil {
		b.VarInt(compBlockEntityData)
		b.VarInt(blockEntityID)
		b.Raw(blockEntityData)
	}
	if it.PotDeco != "" {
		// PotDecorations STREAM_CODEC: ByteBufCodecs.list(4) of item
		// registry ids — a VarInt count then four raw item ids in
		// back, left, right, front order.
		b.VarInt(compPotDeco)
		b.VarInt(4)
		for _, n := range strings.Split(it.PotDeco, ",") {
			b.VarInt(int32(world.ItemIDs[n]))
		}
	}
	if it.RepairCost != 0 {
		b.VarInt(compRepairCost)
		b.VarInt(it.RepairCost)
	}
	if it.Ominous {
		// getBannerComponentPatch's insertion order: banner_patterns,
		// tooltip_display, item_name, rarity. Holder encoding is the
		// registry id +1 (0 is the named-tag form); pattern ids are the
		// sorted datapack order, dye ids the DyeColor ordinals
		// (light_gray 8, cyan 9, gray 7, black 15).
		b.VarInt(compBannerPatterns)
		b.VarInt(8)
		for _, l := range ominousBannerLayers {
			b.VarInt(l.pattern + 1)
			b.VarInt(l.color)
		}
		b.VarInt(compTooltipDisplay)
		b.Byte(0)   // hide_tooltip false
		b.VarInt(1) // hidden_components count
		b.VarInt(compBannerPatterns)
		b.VarInt(compItemName)
		// A translatable component writes as an NBT compound:
		// {translate:"block.minecraft.ominous_banner"}.
		b.Byte(0x0A)
		b.Byte(0x08)
		b.UShort(9)
		b.Raw([]byte("translate"))
		b.UShort(uint16(len("block.minecraft.ominous_banner")))
		b.Raw([]byte("block.minecraft.ominous_banner"))
		b.Byte(0)
		b.VarInt(compRarity)
		b.VarInt(rarityUncommon)
	}
	if it.BannerPatterns != "" && !it.Ominous {
		// BannerPatternLayers STREAM_CODEC: a VarInt layer count and
		// (pattern holder, dye ordinal) pairs — the holder writes its
		// registry id +1, the dye its DyeColor ordinal.
		layers := strings.Split(it.BannerPatterns, ",")
		b.VarInt(compBannerPatterns)
		b.VarInt(int32(len(layers)))
		for _, l := range layers {
			pat, col, _ := strings.Cut(l, ":")
			pid, _ := loomPatternID(pat)
			b.VarInt(pid + 1)
			var ord int32
			for i, d := range loomDyeNames {
				if d == col {
					ord = int32(i)
					break
				}
			}
			b.VarInt(ord)
		}
	}
	if it.BaseColor != 0 {
		b.VarInt(compBaseColor)
		b.VarInt(it.BaseColor - 1)
	}
	if it.BottleAmpSet {
		// OminousBottleAmplifier.STREAM_CODEC is a bare VarInt.
		b.VarInt(compOminousBottleAmplifier)
		b.VarInt(it.BottleAmp)
	}
	if it.MapID != 0 {
		b.VarInt(compMapID)
		b.VarInt(it.MapID - 1)
	}
	it.MapPatch.write(b)
	if it.MapPost != 0 {
		b.VarInt(compMapPost)
		b.VarInt(it.MapPost - 1)
	}
	if it.BookWritable != "" || it.BookWritten != "" {
		writeBookContentPatch(b, it)
	}
	if lock != nil {
		b.VarInt(compLock)
		b.Raw(lock)
	}
	if it.Contents != nil {
		b.VarInt(compContainer)
		n := it.containedLength()
		b.VarInt(int32(n))
		for i := range n {
			inner := it.containedAt(i)
			if inner.Empty() {
				b.Bool(false)
				continue
			}
			b.Bool(true)
			b.VarInt(inner.ID)
			b.VarInt(inner.Count)
			writeSlotPatch(b, inner)
		}
	}
	if it.LootTable != "" {
		b.VarInt(compContainerLoot)
		_ = nbt.WriteUnnamed(b, it.containerLootNBT())
	}
	if it.BlockState != "" {
		b.VarInt(compBlockState)
		parts := strings.Split(it.BlockState, ",")
		b.VarInt(int32(len(parts)))
		for _, kv := range parts {
			k, v, _ := strings.Cut(kv, "=")
			b.String(k)
			b.String(v)
		}
	}
	if it.Bees > 0 {
		b.VarInt(compBees)
		b.VarInt(it.Bees)
		for i := int32(0); i < it.Bees; i++ {
			// TypedEntityData: raw entity_type registry id, then
			// anonymous occupant compound with id stripped — the
			// count-only model ships an empty tag.
			if bid, ok := EntityTypeID("bee"); ok {
				b.VarInt(bid)
			} else {
				b.VarInt(0)
			}
			_ = nbt.WriteUnnamed(b, map[string]any{})
			b.VarInt(0)   // ticks_in_hive
			b.VarInt(600) // min_ticks_in_hive
		}
	}
	if it.BucketEntity != "" {
		b.VarInt(compBucketEntityData)
		_ = nbt.WriteUnnamed(b, bucketEntityDataNBT(it.BucketEntity))
	}
	if it.SalmonSize != "" {
		b.VarInt(compSalmonSize)
		b.VarInt(salmonVariantID(it.SalmonSize))
	}
	if it.AxolotlVariant != "" {
		id, _ := axolotlVariantID(it.AxolotlVariant)
		b.VarInt(compAxolotlVariant)
		b.VarInt(id)
	}
	if it.TropicalPattern != "" {
		id, _ := tropicalPatternID(it.TropicalPattern)
		b.VarInt(compTropicalPattern)
		b.VarInt(id)
	}
	if it.TropicalBaseColor != "" {
		id, _ := tropicalColorID(it.TropicalBaseColor)
		b.VarInt(compTropicalBaseColor)
		b.VarInt(id)
	}
	if it.TropicalPatternColor != "" {
		id, _ := tropicalColorID(it.TropicalPatternColor)
		b.VarInt(compTropicalPatternColor)
		b.VarInt(id)
	}
	if it.Trim != "" {
		// ItemTrim's holders write material first, then pattern —
		// each a registry id +1 (measured on 26.2: a lapis bolt
		// trim emits 07 01, lapis=6 and bolt=0). SmithingTrimRecipe
		// sets TRIM on a copy of the base, so it lands last in the
		// patch after whatever components the base carried.
		mat, pat, _ := strings.Cut(it.Trim, "/")
		b.VarInt(compTrim)
		b.VarInt(registryEntryID("minecraft:trim_material", "minecraft:"+mat) + 1)
		b.VarInt(registryEntryID("minecraft:trim_pattern", "minecraft:"+pat) + 1)
	}
	if it.FireworkExp != "" {
		b.VarInt(compFireworkExp)
		writeFireworkExplosion(b, it.FireworkExp)
	}
	if it.Fireworks != "" {
		b.VarInt(compFireworks)
		// Fireworks.STREAM_CODEC: flight_duration VAR_INT, then a
		// VarInt-counted list of FireworkExplosion (max 256).
		parts := strings.SplitN(it.Fireworks, ";", 2)
		fl, _ := strconv.Atoi(parts[0])
		b.VarInt(int32(fl))
		var exps []string
		if len(parts) == 2 && parts[1] != "" {
			exps = strings.Split(parts[1], ";")
		}
		b.VarInt(int32(len(exps)))
		for _, e := range exps {
			writeFireworkExplosion(b, e)
		}
	}
	if it.Dye != 0 {
		b.VarInt(compDye)
		b.VarInt(it.Dye - 1)
	}
	if it.hasDyedColor() {
		b.VarInt(compDyedColor)
		b.Int(it.DyedColor)
	}
	if it.Weapon.Set {
		b.VarInt(compWeapon)
		it.Weapon.write(b)
	}
	if it.UseCooldown.Seconds > 0 {
		b.VarInt(compUseCooldown)
		it.UseCooldown.write(b)
	}
	if len(equip.Bytes()) > 0 {
		b.VarInt(compEquippable)
		b.Raw(equip.Bytes())
	}
	if it.Glider == gliderAdded {
		b.VarInt(compGlider)
	}
	if it.SwingSet {
		b.VarInt(compSwingAnimation)
		b.VarInt(it.SwingType)
		b.VarInt(it.SwingDuration)
	}
	if it.Limits.MaxStackSize < 0 {
		b.VarInt(compMaxStackSize)
	}
	if it.Limits.MaxDamage < 0 {
		b.VarInt(compMaxDamage)
	}
	if it.Limits.DamageRemoved {
		b.VarInt(compDamage)
	}
	if it.RepairCostRemoved {
		b.VarInt(compRepairCost)
	}
	if it.Weapon.Removed {
		b.VarInt(compWeapon)
	}
	if it.UseCooldown.Removed {
		b.VarInt(compUseCooldown)
	}
	if it.BookWritableRemoved {
		b.VarInt(compWritableBook)
	}
	if it.InstrumentRemoved {
		b.VarInt(compInstrument)
	}
	if it.Equippable == equipmentRemoved {
		b.VarInt(compEquippable)
	}
	if it.Glider == gliderRemoved {
		b.VarInt(compGlider)
	}
	if it.SwingRemoved {
		b.VarInt(compSwingAnimation)
	}
	if it.PotDecoRemoved {
		b.VarInt(compPotDeco)
	}
	if it.ContainerRemoved {
		b.VarInt(compContainer)
	}
}

// writeFireworkExplosion writes one FireworkExplosion payload:
// shape VarInt ordinal, colors as an INT list (VarInt count + 4-byte
// ints), fade_colors likewise, then has_trail and has_twinkle bools.
func writeFireworkExplosion(b *protocol.Buffer, exp string) {
	shape, colors, fades, trail, twinkle := fireworkExpParse(exp)
	b.VarInt(fireworkShapeOrd(shape))
	b.VarInt(int32(len(colors)))
	for _, c := range colors {
		b.Int(c)
	}
	b.VarInt(int32(len(fades)))
	for _, f := range fades {
		b.Int(f)
	}
	b.Bool(trail)
	b.Bool(twinkle)
}

// readFireworkExplosion decodes the wire payload back to canonical.
func readFireworkExplosion(r *protocol.PacketReader) (string, error) {
	shape, err := r.VarInt()
	if err != nil || shape < 0 || shape >= 5 {
		return "", err
	}
	rd := func() ([]int32, error) {
		n, err := r.VarInt()
		if err != nil || n < 0 {
			return nil, err
		}
		out := make([]int32, 0, n)
		for ; n > 0; n-- {
			v, err := r.Int()
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	}
	colors, err := rd()
	if err != nil {
		return "", err
	}
	fades, err := rd()
	if err != nil {
		return "", err
	}
	trail, err := r.Byte()
	if err != nil {
		return "", err
	}
	twinkle, err := r.Byte()
	if err != nil {
		return "", err
	}
	return fireworkExpCanon(fireworkShapeNames[shape], colors, fades, trail != 0, twinkle != 0), nil
}

// ominousBannerLayers is the ominous banner's 8-layer pattern list
// (Raid.getOminousBannerInstance / getBannerComponentPatch): pattern
// registry ids are the sorted datapack file order, colors the DyeColor
// ordinals.
var ominousBannerLayers = [...]struct {
	pattern int32
	color   int32
}{
	{23, 9},  // rhombus cyan
	{31, 8},  // stripe_bottom light_gray
	{32, 7},  // stripe_center gray
	{1, 8},   // border light_gray
	{36, 15}, // stripe_middle black
	{17, 8},  // half_horizontal light_gray
	{3, 8},   // circle light_gray
	{1, 15},  // border black
}

// readSlot reads one Slot value, decoding the minecraft:damage and
// minecraft:repair_cost components (both bare VarInts, measured on
// vanilla 26.2) into the stack so the stream stays aligned and clicks
// carrying a worn tool parse. Any other component fails the parse and
// the click is rejected, instead of silently desyncing every field
// after it.
func readSlot(r *protocol.PacketReader) (ItemStack, error) {
	profile, _ := javaProfileFor(776)
	return profile.readSlot(r)
}

// readSlotComponent decodes one component-add entry's payload into
// *it by type id; the container case recurses for inner stacks.
func readSlotComponent(r *protocol.PacketReader, it *ItemStack, typ int32) error {
	var err error
	switch typ {
	case compLock, compContainerLoot:
		value, err := r.UnnamedTag()
		if err != nil {
			return err
		}
		fields, ok := value.(map[string]any)
		if !ok {
			return fmt.Errorf("slot: invalid storage compound")
		}
		if typ == compLock {
			it.ContainerLock, err = newContainerLockData(fields)
			return err
		}
		table, ok := fields["loot_table"].(string)
		id, valid := jigsawIdentifier(table)
		if !ok || !valid {
			return fmt.Errorf("slot: invalid loot table")
		}
		it.LootTable = id
		if raw, present := fields["seed"]; present {
			seed, ok := nbtCodecLong(raw)
			if !ok {
				return fmt.Errorf("slot: invalid loot seed")
			}
			it.LootSeed = seed
		}
		return nil
	case compCustomData:
		value, err := r.UnnamedTag()
		if err != nil {
			return err
		}
		data, ok := value.(map[string]any)
		if !ok {
			return fmt.Errorf("slot: custom data is not a compound")
		}
		it.CustomData, err = newItemCustomData(data)
		return err
	case compGlider:
		it.Glider = gliderAdded
		return nil
	case compEquippable:
		e, err := readEquipmentSpec(r, 776)
		if err != nil {
			return err
		}
		it.Equippable = e.patch()
		return nil
	case compWeapon:
		it.Weapon, err = readWeapon(r)
		return err
	case compUseCooldown:
		it.UseCooldown, err = readUseCooldown(r)
		return err
	case compSwingAnimation:
		kind, duration, err := readItemSwingAnimation(r)
		if err != nil {
			return err
		}
		it.SwingType, it.SwingDuration, it.SwingSet = kind, duration, true
	case compMaxStackSize, compMaxDamage, compDamage:
		n, err := r.VarInt()
		if err != nil {
			return err
		}
		switch typ {
		case compMaxStackSize:
			if n < 1 || n > 99 {
				return &componentFailure{codec: true}
			}
			it.Limits.MaxStackSize = n
		case compMaxDamage:
			if n < 1 {
				return &componentFailure{codec: true}
			}
			it.Limits.MaxDamage = n
		case compDamage:
			if n < 0 {
				return &componentFailure{codec: true}
			}
			it.Damage = n
			it.Limits.ZeroDamage = n == 0
		}
	case compUnbreakable:
		it.Limits.Unbreakable = true
	case compBlockEntityData:
		id, err := r.VarInt()
		if err != nil {
			return err
		}
		domain := builtinDomain(ProtocolVersion, blockEntityTypeRegistry)
		if id < 0 || int(id) >= len(domain.names) {
			return fmt.Errorf("slot: invalid block entity type %d", id)
		}
		value, err := r.UnnamedTag()
		if err != nil {
			return err
		}
		data, ok := value.(map[string]any)
		if !ok {
			return fmt.Errorf("slot: block entity data is not a compound")
		}
		it.BlockEntityData, err = newItemBlockEntityData(domain.names[id], data)
		return err
	case compCustomName: // minecraft:custom_name, component NBT
		value, err := (&slotProjector{}).readNBT(r, false, 0)
		if err != nil {
			return err
		}
		if failure := componentInvalid(value); failure != nil {
			return failure
		}
		if !setItemCustomName(it, value) {
			return fmt.Errorf("server: unsupported custom_name component")
		}
	case compEnchantments: // minecraft:enchantments, VarInt id->level map
		n, err := r.VarInt()
		if err != nil {
			return err
		}
		parts := make([]string, 0, n)
		for ; n > 0; n-- {
			eid, err := r.VarInt()
			if err != nil {
				return err
			}
			lv, err := r.VarInt()
			if err != nil {
				return err
			}
			if name := registryEntryName("minecraft:enchantment", eid); name != "" {
				parts = append(parts, strings.TrimPrefix(name, "minecraft:")+":"+strconv.Itoa(int(lv)))
			}
		}
		sort.Strings(parts)
		it.Ench = strings.Join(parts, ",")
	case compStoredEnch: // minecraft:stored_enchantments, same map payload
		n, err := r.VarInt()
		if err != nil {
			return err
		}
		parts := make([]string, 0, n)
		for ; n > 0; n-- {
			eid, err := r.VarInt()
			if err != nil {
				return err
			}
			lv, err := r.VarInt()
			if err != nil {
				return err
			}
			if name := registryEntryName("minecraft:enchantment", eid); name != "" {
				parts = append(parts, strings.TrimPrefix(name, "minecraft:")+":"+strconv.Itoa(int(lv)))
			}
		}
		sort.Strings(parts)
		it.StoredEnch = strings.Join(parts, ",")
	case compPotionDurationScale:
		return readPotionScale(r, it)
	case compPotionContents:
		return readPotionContents(r, it)
	case compStewEffects: // minecraft:suspicious_stew_effects
		n, err := r.VarInt()
		if err != nil {
			return err
		}
		var parts []string
		for ; n > 0; n-- {
			eid, err := r.VarInt()
			if err != nil {
				return err
			}
			dur, err := r.VarInt()
			if err != nil {
				return err
			}
			name, ok := MobEffectName(eid)
			if !ok {
				name = strconv.Itoa(int(eid))
			}
			parts = append(parts, name+":"+strconv.Itoa(int(dur)))
		}
		it.StewEffects = strings.Join(parts, ",")
	case compInstrument: // minecraft:instrument — holder VarInt id
		iid, err := r.VarInt()
		if err != nil {
			return err
		}
		if iid <= 0 {
			return errUnknownComponent(typ, -1)
		}
		it.Instrument = instrumentNames[iid-1]
		it.InstrumentRemoved = false
	case compProfile:
		fields, err := readItemProfile(r)
		if err != nil {
			return err
		}
		it.Profile, err = newItemCustomData(fields)
		return err
	case compNoteBlockSound:
		raw, err := r.String()
		if err != nil {
			return err
		}
		name, ok := jigsawIdentifier(raw)
		if !ok {
			return fmt.Errorf("slot: invalid note block sound %q", raw)
		}
		it.NoteBlockSound = name
	case compPotDeco:
		n, err := slotWireCount(r, 4)
		if err != nil {
			return err
		}
		parts := make([]string, 0, n)
		for range n {
			id, err := r.VarInt()
			if err != nil {
				return err
			}
			name, ok := world.ItemName(id)
			if !ok {
				return fmt.Errorf("slot: unknown pot decoration %d", id)
			}
			parts = append(parts, name)
		}
		it.PotDeco = potSides(parts)
		it.PotDecoRemoved = false
	case compRepairCost: // minecraft:repair_cost, VarInt payload
		if it.RepairCost, err = r.VarInt(); err != nil {
			return err
		}
	case compBlockState: // minecraft:block_state, UTF8 pair map
		n, err := r.VarInt()
		if err != nil {
			return err
		}
		parts := make([]string, 0, n)
		for ; n > 0; n-- {
			k, err := r.String()
			if err != nil {
				return err
			}
			v, err := r.String()
			if err != nil {
				return err
			}
			parts = append(parts, k+"="+v)
		}
		sort.Strings(parts)
		it.BlockState = strings.Join(parts, ",")
	case compTrim: // minecraft:trim — material holder, then pattern holder
		mid, err := r.VarInt()
		if err != nil {
			return err
		}
		pid, err := r.VarInt()
		if err != nil {
			return err
		}
		mat := strings.TrimPrefix(registryEntryName("minecraft:trim_material", mid-1), "minecraft:")
		pat := strings.TrimPrefix(registryEntryName("minecraft:trim_pattern", pid-1), "minecraft:")
		if mat == "" || pat == "" {
			return fmt.Errorf("server: trim material/pattern ids %d/%d unknown", mid, pid)
		}
		it.Trim = mat + "/" + pat
	case compBees: // minecraft:bees, occupant list — count only
		n, err := r.VarInt()
		if err != nil {
			return err
		}
		for ; n > 0; n-- {
			if _, err := r.VarInt(); err != nil { // entity-type holder
				return err
			}
			if _, err := (&slotProjector{}).readNBT(r, false, 0); err != nil { // bounded anonymous entity compound
				return err
			}
			if _, err := r.VarInt(); err != nil { // ticks_in_hive
				return err
			}
			if _, err := r.VarInt(); err != nil { // min_ticks_in_hive
				return err
			}
			it.Bees++
		}
	case compBucketEntityData: // minecraft:bucket_entity_data, compound
		v, err := (&slotProjector{}).readNBT(r, false, 0)
		if err != nil {
			return err
		}
		it.BucketEntity = bucketEntityDataFromNBT(v)
	case compSalmonSize:
		v, err := r.VarInt()
		if err != nil {
			return err
		}
		it.SalmonSize = salmonVariantName(v)
	case compAxolotlVariant:
		v, err := r.VarInt()
		if err != nil {
			return err
		}
		it.AxolotlVariant = axolotlVariantName(v)
	case compTropicalPattern, compTropicalBaseColor, compTropicalPatternColor:
		v, err := r.VarInt()
		if err != nil {
			return err
		}
		switch typ {
		case compTropicalPattern:
			it.TropicalPattern = tropicalPatternName(v)
		case compTropicalBaseColor:
			it.TropicalBaseColor = tropicalColorName(v)
		case compTropicalPatternColor:
			it.TropicalPatternColor = tropicalColorName(v)
		}
	case compBundleContents:
		var err error
		it.Bundle, err = readBundleContents(r, 0)
		return err
	case compContainer: // minecraft:container, optional-template list
		n, err := r.VarInt()
		if err != nil || n < 0 || n > itemContainerSize {
			return errUnknownComponent(typ, -1)
		}
		it.Contents, it.ExtraContents = new([shulkerSlots]ItemStack), nil
		for i := int32(0); i < n; i++ {
			present, err := r.Byte()
			if err != nil {
				return err
			}
			if present == 0 {
				continue
			}
			iid, err := r.VarInt()
			if err != nil {
				return err
			}
			icount, err := r.VarInt()
			if err != nil {
				return err
			}
			inner := ItemStack{ID: iid, Count: icount}
			iadd, err := r.VarInt()
			if err != nil {
				return err
			}
			for ; iadd > 0; iadd-- {
				t2, err := r.VarInt()
				if err != nil {
					return err
				}
				if err := readSlotComponent(r, &inner, t2); err != nil {
					return err
				}
			}
			irem, err := r.VarInt()
			if err != nil {
				return err
			}
			for ; irem > 0; irem-- {
				if _, err := r.VarInt(); err != nil {
					return err
				}
			}
			it.putContained(int(i), inner)
		}
		it.rememberContainerWidth(n)
	case compFireworkExp: // minecraft:firework_explosion
		exp, err := readFireworkExplosion(r)
		if err != nil {
			return err
		}
		it.FireworkExp = exp
	case compFireworks: // minecraft:fireworks — flight, explosion list
		fl, err := r.VarInt()
		if err != nil {
			return err
		}
		n, err := r.VarInt()
		if err != nil {
			return err
		}
		var b strings.Builder
		b.WriteString(strconv.Itoa(int(fl)))
		for ; n > 0; n-- {
			exp, err := readFireworkExplosion(r)
			if err != nil {
				return err
			}
			b.WriteString(";" + exp)
		}
		it.Fireworks = b.String()

	default:
		return errUnknownComponent(typ, -1)
	}
	return nil
}

// setSlot records one inventory slot; count<=0 clears it.
func (sess *Session) setSlot(slot int16, item int32, count int32) {
	if slot < 0 || slot >= slotCount {
		return
	}
	sess.invMu.Lock()
	defer sess.invMu.Unlock()
	if count <= 0 {
		sess.inv[slot] = ItemStack{}
		return
	}
	sess.inv[slot] = ItemStack{ID: item, Count: count}
}

// setStack stores one stack value.
func (sess *Session) setStack(slot int16, it ItemStack) {
	if slot < 0 || slot >= slotCount {
		return
	}
	sess.invMu.Lock()
	sess.inv[slot] = it
	sess.invMu.Unlock()
}

// stackAt reads one slot value.
func (sess *Session) stackAt(slot int16) ItemStack {
	if slot < 0 || slot >= slotCount {
		return ItemStack{}
	}
	sess.invMu.RLock()
	defer sess.invMu.RUnlock()
	return sess.inv[slot]
}

// heldStack returns the selected hotbar slot's stack.
func (sess *Session) heldStack() ItemStack {
	return sess.stackAt(invSlotForHotbar(sess.held.Load()))
}

// stackForHand resolves the InteractionHand a packet named: 0 is the
// selected hotbar slot, 1 the offhand. Out-of-range hands fall back to
// the main hand. Returns the stack and its menu slot so callers can
// write back to the same hand.
func (sess *Session) stackForHand(hand int32) (ItemStack, int16) {
	slot := invSlotForHotbar(sess.held.Load())
	if hand == 1 {
		slot = slotOffhand
	}
	return sess.stackAt(slot), slot
}

// consumeSlot shrinks the stack in one menu slot by n.
func (sess *Session) consumeSlot(slot int16, n int32) {
	if slot < 0 || slot >= slotCount {
		return
	}
	sess.invMu.Lock()
	it := sess.inv[slot]
	if it.Empty() {
		sess.invMu.Unlock()
		return
	}
	it.Count -= n
	if it.Count <= 0 {
		it = ItemStack{}
	}
	sess.inv[slot] = it
	sess.invMu.Unlock()
	_ = sess.server.sendContainerSlot(sess, slot, it)
}

// firstEmptySlot follows player-inventory order: hotbar first, then
// main inventory, excluding armor and offhand.
func (sess *Session) firstEmptySlot() int16 {
	sess.invMu.RLock()
	defer sess.invMu.RUnlock()
	return sess.firstEmptySlotLocked()
}

func (sess *Session) firstEmptySlotLocked() int16 {
	for slot := int16(slotHotbarStart); slot < slotOffhand; slot++ {
		if sess.inv[slot].Empty() {
			return slot
		}
	}
	for slot := int16(slotMainStart); slot < slotHotbarStart; slot++ {
		if sess.inv[slot].Empty() {
			return slot
		}
	}
	return -1
}

// heldItem keeps the old (id, ok) shape used by placement code.
func (sess *Session) heldItem() (int32, bool) {
	it := sess.heldStack()
	if it.Empty() {
		return 0, false
	}
	return it.ID, true
}

// placeBackInInventory restores a removed menu stack. Matching held and
// offhand stacks have merge priority, followed by hotbar/main inventory;
// empty destinations use hotbar/main only. Continue until all destinations
// are exhausted, then drop what remains (including in creative mode).
func (s *Server) placeBackInInventory(sess *Session, it ItemStack) uint64 {
	remainder, updates := sess.mergePickupStack(it)
	var changed uint64
	for _, u := range updates {
		s.sendPlayerInventorySlot(sess, playerContainerIndex(u.slot), u.stack)
		changed |= 1 << u.slot
	}
	if !remainder.Empty() {
		if sess.ver.Protocol == ProtocolVersion {
			// A clean close uses a forward toss without attributing a
			// voluntary drop or giving the stack a pickup owner.
			s.tossMenuRemainder(sess, remainder)
		} else {
			s.dropMenuItem(sess, remainder)
		}
	}
	return changed
}

// Returning menu overflow does not count as a throw by the player.
func (s *Server) tossMenuRemainder(sess *Session, stack ItemStack) {
	drop := s.newPlayerToss(sess, stack)
	drop.Yaw = float32(s.rng.next()>>40) * (360.0 / (1 << 24))
	s.spawnTrackedItem(drop)
}

// sendContainerSlot syncs one inventory slot to the client.
func (s *Server) sendContainerSlot(sess *Session, slot int16, it ItemStack) error {
	return s.sendWindowSlot(sess, 0, sess.invState.Load(), slot, it)
}

func (s *Server) sendWindowSlot(sess *Session, window, state int32, slot int16, it ItemStack) error {
	var b protocol.Buffer
	b.VarInt(window)
	b.VarInt(state)
	b.Short(slot)
	sess.writeSlot(&b, it)
	return sess.write(sess.ids().PlayContainerSlot, b.Bytes())
}

// sendCarriedItem syncs the click cursor stack.
func (s *Server) sendCarriedItem(sess *Session, it ItemStack) error {
	var b protocol.Buffer
	sess.writeSlot(&b, it)
	return sess.write(sess.ids().PlaySetCarriedItem, b.Bytes())
}

// Opening a player inventory and refreshing it after a throw both
// advance the 776 menu state once for the full snapshot.
func (s *Server) sendInventorySnapshot(sess *Session) error {
	if sess.ver.Protocol == ProtocolVersion {
		sess.invState.Store((sess.invState.Load() + 1) & 32767)
	}
	return s.sendContainerContent(sess)
}

// sendContainerContent syncs the full player inventory window.
func (s *Server) sendContainerContent(sess *Session) error {
	sess.pendingInventoryChanges.Store(0)
	var b protocol.Buffer
	b.VarInt(0) // window 0: player inventory
	b.VarInt(sess.invState.Load())
	b.VarInt(slotCount)
	sess.invMu.RLock()
	for i := 0; i < slotCount; i++ {
		sess.writeSlot(&b, sess.inv[i])
	}
	sess.invMu.RUnlock()
	sess.writeSlot(&b, sess.carried)
	return sess.write(sess.ids().PlayContainerContent, b.Bytes())
}

// maxStack is the vanilla stack limit for unstackable-unaware items.
const maxStack = 64

// maxStackOfID is the most of one item a slot holds: the measured table
// in maxstack_gen.go by item id, defaulting to 64 for anything outside
// it. Air stacks to 1 - the real server refuses `air 5` naming a cap of
// one - and as id 0 is outside the table it is pinned here.
func maxStackOfID(id int32) int32 {
	if id == 0 {
		return 1
	}
	if name, ok := world.ItemName(id); ok {
		return maxStackOfItem(name)
	}
	return maxStack
}

// Protocol 776's Clone action copies an occupied slot onto an empty
// creative cursor. The action type already identifies the gesture.
func creativeClone(sess *Session, carried, it ItemStack, button byte) (ItemStack, bool) {
	if sess.mode() != GameModeCreative || it.Empty() {
		return ItemStack{}, false
	}
	if sess.ver.Protocol == ProtocolVersion {
		if !carried.Empty() {
			return ItemStack{}, false
		}
	} else if button != 2 {
		return ItemStack{}, false
	}
	out := it
	out.Count = it.stackLimit()
	return out, true
}

// handleClickContainer implements the core click modes on the player
// inventory. Click modes: 0 pickup, 1 quick-move, 2 swap, 3 creative
// clone, 4 throw. Exotic modes are acknowledged with a state bump and
// a full resync rather than silently diverging. The return value
// reports whether an equipment slot changed, so the caller can
// broadcast it after the inventory lock is released.
func (s *Server) handleClickContainer(sess *Session, p protocol.Packet) bool {
	if !s.vehicleCargoClickAllowed(sess, p) {
		return false
	}
	if s.handleQuickCraftPacket(sess, p, false) {
		return false
	}
	if s.handlePickupAllPacket(sess, p, false) {
		return false
	}
	if s.handleBundleClickPacket(sess, p, false) {
		return false
	}
	r := protocol.NewPacketReader(p.Data)
	win, err := r.VarInt()
	if err != nil {
		return false
	}
	if win != 0 {
		// A container window is open: route to its menu.
		sess.windowMu.Lock()
		w := sess.window
		sess.windowMu.Unlock()
		if w != nil && w.craft != nil {
			s.handleCraftTableClickPacket(sess, p)
			return false
		}
		if w != nil && w.hopper != nil {
			s.handleHopperClickPacket(sess, p)
			return false
		}
		if w != nil && (w.container != nil || w.mount != nil || w.merchant != nil) {
			s.handleContainerClickPacket(sess, p)
			return false
		}
		s.handleChestClickPacket(sess, p)
		return false
	}
	sess.windowMu.Lock()
	menuOpen := sess.window != nil
	sess.windowMu.Unlock()
	if menuOpen {
		// Clicks on window 0 while a menu is open are ignored on
		// vanilla 26.2 (measured): the menu owns the cursor until it
		// closes.
		return false
	}
	st, err := r.VarInt() // state id
	if err != nil {
		return false
	}
	// Protocol 776's dispatcher reconciles a stale inventory ID
	// before the click reaches this handler.
	if st != sess.invState.Load() {
		_ = s.sendContainerContent(sess)
		return false
	}
	slot, err := r.Short()
	if err != nil {
		return false
	}
	button, err := r.Byte()
	if err != nil {
		return false
	}
	mode, err := r.VarInt()
	if err != nil {
		return false
	}
	if sess.ver.Protocol == ProtocolVersion && s.handlePlayerPickup776(sess, slot, button, mode, r, false) {
		return false
	}
	changed, ok := sess.readChangedSlots(r)
	if !ok {
		return false
	}
	carriedPrediction, ok := sess.readHashedSlot(r)
	if !ok || r.Remaining() != 0 {
		return false
	}
	if s.handleOutsidePickup(sess, slot, button, mode, &carriedPrediction) {
		return false
	}

	// A click outside the 46 player slots (a slot from another menu,
	// a stale client view) touches nothing instead of crashing: it
	// falls through with no state change, like any other bad input.
	if slot < 0 || slot >= slotCount {
		return false
	}

	// The crafting result is take-only and drives crafting.
	if slot == slotCraftResult {
		s.handleCraftResultClick(sess, button, mode)
		return false
	}

	sess.invMu.Lock()
	defer sess.invMu.Unlock()

	// Remember whether the click touched the 2x2 grid so the result can
	// refresh after the normal handling, and whether it touched any
	// equipment slot so armor changes can be broadcast.
	gridTouched := slot >= slotCraftStart && slot < slotCraftStart+4
	equipTouched := (slot >= slotArmorStart && slot < slotArmorStart+4) || slot == slotOffhand

	var touched []int16
	touch := func(sl int16) { touched = append(touched, sl) }

	switch mode {
	case 0: // pickup / place with cursor
		cur := sess.carried
		target := sess.inv[slot]
		if button == 0 { // left click: whole stack
			if cur.Empty() {
				sess.carried = target
				sess.inv[slot] = ItemStack{}
			} else if target.Empty() {
				sess.inv[slot] = cur
				sess.carried = ItemStack{}
			} else if target.Stackable(cur) {
				room := max(0, target.stackLimit()-target.Count)
				move := cur.Count
				if move > room {
					move = room
				}
				sess.inv[slot].Count += move
				sess.carried.Count -= move
				if sess.carried.Count <= 0 {
					sess.carried = ItemStack{}
				}
			} else {
				sess.inv[slot] = cur
				sess.carried = target
			}
		} else { // right click: split / place one
			if cur.Empty() {
				if !target.Empty() {
					half := (target.Count + 1) / 2
					sess.carried = target.withCount(half)
					sess.inv[slot].Count -= half
					if sess.inv[slot].Count <= 0 {
						sess.inv[slot] = ItemStack{}
					}
				}
			} else if target.Empty() {
				sess.inv[slot] = cur.withCount(1)
				sess.carried.Count--
				if sess.carried.Count <= 0 {
					sess.carried = ItemStack{}
				}
			} else if target.Stackable(cur) && target.Count < target.stackLimit() {
				sess.inv[slot].Count++
				sess.carried.Count--
				if sess.carried.Count <= 0 {
					sess.carried = ItemStack{}
				}
			}
		}
		touch(slot)
	case 1: // quick move: merge into the other half, else swap half
		target := sess.inv[slot]
		if target.Empty() {
			break
		}
		if slot >= slotHotbarStart && slot <= slotOffhand {
			s.quickMoveLocked(sess, slot, slotMainStart, slotHotbarStart-1, &touched)
		} else {
			s.quickMoveLocked(sess, slot, slotHotbarStart, slotOffhand, &touched)
			if !sess.inv[slot].Empty() {
				s.quickMoveLocked(sess, slot, slotMainStart, slotHotbarStart-1, &touched)
			}
		}
	case 2: // hotbar 0..8 or offhand 40
		swap, valid := inventorySwapSlot(button)
		if !valid {
			return false
		}
		if swap >= slotHotbarStart && swap <= slotOffhand {
			sess.inv[slot], sess.inv[swap] = sess.inv[swap], sess.inv[slot]
			touch(slot)
			touch(swap)
		}
	case 3: // creative clone
		if out, ok := creativeClone(sess, sess.carried, sess.inv[slot], button); ok {
			sess.carried = out
		}
		touch(slot)
	case 4: // throw
		if !sess.inv[slot].Empty() {
			dropped := sess.inv[slot]
			if button == 0 {
				dropped = dropped.withCount(1)
			}
			sess.inv[slot].Count -= dropped.Count
			if sess.inv[slot].Count <= 0 {
				sess.inv[slot] = ItemStack{}
			}
			s.dropItemLocked(sess, dropped)
			touch(slot)
		}
	default:
		// Unsupported mode: fall through to a full resync.
	}

	if gridTouched {
		// Recompute the 2x2 result while still holding the lock.
		grid := craftGrid{
			sess.inv[slotCraftStart],
			sess.inv[slotCraftStart+1], {},
			sess.inv[slotCraftStart+2],
			sess.inv[slotCraftStart+3], {}, {},
			{}, {},
		}
		want, _, built := craftResult(grid, &s.maps)
		if !built {
			want = ItemStack{}
		}
		if prev := sess.inv[slotCraftResult]; prev != want {
			sess.inv[slotCraftResult] = want
			touched = append(touched, slotCraftResult)
		}
	}

	sess.invState.Add(1)
	state := sess.invState.Load()
	_ = changed
	updates := make([]struct {
		slot int16
		it   ItemStack
	}, 0, len(touched))
	for _, sl := range touched {
		updates = append(updates, struct {
			slot int16
			it   ItemStack
		}{sl, sess.inv[sl]})
	}
	carried := sess.carried

	for _, u := range updates {
		var b protocol.Buffer
		b.VarInt(0)
		b.VarInt(state)
		b.Short(u.slot)
		sess.writeSlot(&b, u.it)
		_ = sess.write(sess.ids().PlayContainerSlot, b.Bytes())
	}
	var cb protocol.Buffer
	sess.writeSlot(&cb, carried)
	_ = sess.write(sess.ids().PlaySetCarriedItem, cb.Bytes())
	return equipTouched
}

// handleCraftResultClick implements taking from the 2x2 result slot.
func (s *Server) handleCraftResultClick(sess *Session, button byte, mode int32) {
	switch mode {
	case 0: // one craft to the cursor
		take, ok := sess.takeCraftResult(false)
		if !ok {
			return
		}
		s.sendCraftUpdates(sess, take.inputs, take.carried)
		s.placeCraftLeftovers(sess, take.leftovers)
	case 1: // shift-click: craft everything into the inventory
		for i := 0; i < maxStack; i++ {
			sess.invMu.Lock()
			empty := sess.inv[slotCraftResult].Empty()
			sess.invMu.Unlock()
			if empty {
				break
			}
			take, ok := sess.takeCraftResult(false)
			if !ok {
				break
			}
			s.placeCraftLeftovers(sess, take.leftovers)
			remainder, _ := sess.addStack(take.carried)
			sess.invMu.Lock()
			sess.carried = remainder
			sess.invMu.Unlock()
		}
		sess.invMu.Lock()
		carried := sess.carried
		sess.invMu.Unlock()
		_ = s.sendContainerContent(sess)
		_ = s.sendCarriedItem(sess, carried)
		s.refreshCraftResult(sess)
	}
}

// placeCraftLeftovers is ResultSlot.onTake's fallback for a crafting
// remainder that could not land in or merge onto its grid slot:
// Inventory.add, dropping whatever the inventory cannot take.
func (s *Server) placeCraftLeftovers(sess *Session, leftovers []ItemStack) {
	for _, rem := range leftovers {
		if rest, _ := sess.addStack(rem); !rest.Empty() {
			s.dropItemLocked(sess, rest)
		}
	}
}

// sendCraftUpdates syncs the grid slots, cursor, and result after a
// craft.
func (s *Server) sendCraftUpdates(sess *Session, slots []int, carried ItemStack) {
	sess.invMu.Lock()
	state := sess.invState.Add(1)
	updates := make([]struct {
		slot int16
		it   ItemStack
	}, 0, len(slots)+2)
	seen := map[int16]bool{}
	add := func(sl int16) {
		if seen[sl] {
			return
		}
		seen[sl] = true
		updates = append(updates, struct {
			slot int16
			it   ItemStack
		}{sl, sess.inv[sl]})
	}
	for _, sl := range slots {
		add(int16(sl))
	}
	// Always sync the result slot so the client drops the crafted
	// stack even when recomputation lands on empty.
	add(slotCraftResult)
	sess.invMu.Unlock()
	for _, u := range updates {
		var b protocol.Buffer
		b.VarInt(0)
		b.VarInt(state)
		b.Short(u.slot)
		sess.writeSlot(&b, u.it)
		_ = sess.write(sess.ids().PlayContainerSlot, b.Bytes())
	}
	_ = s.sendCarriedItem(sess, carried)
	s.refreshCraftResult(sess)
}

// quickMoveLocked moves from slot into the first stackable/empty slots
// of [from,to]. Caller holds invMu.
func (s *Server) quickMoveLocked(sess *Session, slot int16, from, to int16, touched *[]int16) {
	moving := sess.inv[slot]
	if moving.Empty() {
		return
	}
	touch := func(sl int16) {
		for _, t := range *touched {
			if t == sl {
				return
			}
		}
		*touched = append(*touched, sl)
	}
	// Merge into existing stacks first.
	for i := from; i <= to && !moving.Empty(); i++ {
		if !sess.inv[i].Stackable(moving) {
			continue
		}
		room := sess.inv[i].stackLimit() - sess.inv[i].Count
		if room <= 0 {
			continue
		}
		move := moving.Count
		if move > room {
			move = room
		}
		sess.inv[i].Count += move
		moving.Count -= move
		touch(i)
	}
	// Then fill empty slots, one capped stack at a time.
	for i := from; i <= to && !moving.Empty(); i++ {
		if !sess.inv[i].Empty() {
			continue
		}
		put := moving.Count
		if limit := moving.stackLimit(); put > limit {
			put = limit
		}
		sess.inv[i] = moving.withCount(put)
		moving.Count -= put
		if moving.Count <= 0 {
			moving = ItemStack{}
		}
		touch(i)
	}
	sess.inv[slot] = moving
	touch(slot)
}

// addStack merges a stack into the inventory (hotbar first), returning
// the remainder and whether anything was picked up. Slot updates are
// sent for every slot the stack touched.
func (sess *Session) addStack(it ItemStack) (ItemStack, bool) {
	return sess.addStackToSlots(it, true)
}

// addStackToSlots can reserve an empty offhand for commands that only place
// new stacks in storage. An existing compatible offhand stack can still merge.
func (sess *Session) addStackToSlots(it ItemStack, allowEmptyOffhand bool) (ItemStack, bool) {
	if it.Empty() {
		return ItemStack{}, false
	}
	sess.invMu.Lock()
	order := make([]int16, 0, slotCount)
	for i := int16(slotHotbarStart); i <= slotOffhand; i++ {
		order = append(order, i)
	}
	for i := int16(slotMainStart); i < slotHotbarStart; i++ {
		order = append(order, i)
	}
	var touched []int16
	picked := false
	for _, sl := range order {
		if it.Empty() {
			break
		}
		cur := sess.inv[sl]
		if !cur.Stackable(it) {
			continue
		}
		room := cur.stackLimit() - cur.Count
		if room <= 0 {
			continue
		}
		move := it.Count
		if move > room {
			move = room
		}
		sess.inv[sl].Count += move
		it.Count -= move
		touched = append(touched, sl)
		picked = true
	}
	for _, sl := range order {
		if it.Empty() {
			break
		}
		if !sess.inv[sl].Empty() || (!allowEmptyOffhand && sl == slotOffhand) {
			continue
		}
		put := it.Count
		if limit := it.stackLimit(); put > limit {
			put = limit
		}
		sess.inv[sl] = it.withCount(put)
		it.Count -= put
		if it.Count <= 0 {
			it = ItemStack{}
		}
		touched = append(touched, sl)
		picked = true
	}
	updates := make([]struct {
		slot int16
		it   ItemStack
	}, 0, len(touched))
	for _, sl := range touched {
		updates = append(updates, struct {
			slot int16
			it   ItemStack
		}{sl, sess.inv[sl]})
	}
	sess.invMu.Unlock()
	for _, u := range updates {
		_ = sess.server.sendContainerSlot(sess, u.slot, u.it)
	}
	if picked {
		// vanilla's container.changed() listener evaluates the
		// inventory_changed advancement criteria after each mutation
		sess.server.fireInventoryChanged(sess)
	}
	return it, picked
}

// readChangedSlots consumes the Changed Slots array from a click
// packet (Prefixed Array of (Short slot, Hashed Slot)).
func readChangedSlots(r *protocol.PacketReader) (int, bool) {
	n, err := r.VarInt()
	if err != nil || n < 0 || n > 128 {
		return 0, false
	}
	for i := int32(0); i < n; i++ {
		if _, err := r.Short(); err != nil {
			return 0, false
		}
		if _, ok := readHashedSlot(r); !ok {
			return 0, false
		}
	}
	return int(n), true
}

// readHashedSlot consumes one Hashed Slot: Bool has item, then when
// true item id, count, component hashes.
func readHashedSlot(r *protocol.PacketReader) (ItemStack, bool) {
	has, err := r.Bool()
	if err != nil {
		return ItemStack{}, false
	}
	if !has {
		return ItemStack{}, true
	}
	id, err := r.VarInt()
	if err != nil {
		return ItemStack{}, false
	}
	count, err := r.VarInt()
	if err != nil {
		return ItemStack{}, false
	}
	add, err := r.VarInt()
	if err != nil || add < 0 || add > 256 {
		return ItemStack{}, false
	}
	for i := int32(0); i < add; i++ {
		if _, err := r.VarInt(); err != nil { // component type
			return ItemStack{}, false
		}
		if _, err := r.Int(); err != nil { // hash
			return ItemStack{}, false
		}
	}
	rem, err := r.VarInt()
	if err != nil || rem < 0 || rem > 256 {
		return ItemStack{}, false
	}
	for i := int32(0); i < rem; i++ {
		if _, err := r.VarInt(); err != nil {
			return ItemStack{}, false
		}
	}
	return ItemStack{ID: id, Count: count}, true
}

// dropItemLocked spawns the thrown stack as an item entity above the
// player and counts the drop statistics — one custom "drop" per throw
// and the item count under dropped[item].
func (s *Server) dropItemLocked(sess *Session, it ItemStack) *Entity {
	return s.dropPlayerItem(sess, it, true)
}

// Menu cleanup drops do not award voluntary throw statistics.
func (s *Server) dropMenuItem(sess *Session, it ItemStack) *Entity {
	return s.dropPlayerItem(sess, it, false)
}

func (s *Server) dropPlayerItem(sess *Session, it ItemStack, awardStats bool) *Entity {
	if it.Empty() {
		return nil
	}
	x, y, z, yaw, pitch, _ := sess.Pos()
	itemType, ok := EntityTypeID("item")
	if !ok {
		return nil
	}
	// Vanilla's Player.drop tosses the stack forward along the look
	// vector at ~0.3 blocks/tick with a small upward pop.
	lx, _, lz := lookVector(yaw, pitch)
	e := &Entity{
		Type:        itemType,
		Dim:         sess.dimName(),
		X:           x + lx*0.3,
		Y:           y + 1.32, // eye height minus vanilla's 0.3 offset
		Z:           z + lz*0.3,
		Yaw:         yaw,
		MotionX:     lx * 0.3,
		MotionZ:     lz * 0.3,
		MotionY:     0.2,
		Item:        it,
		PickupDelay: 40,
		Thrower:     sess.entityID.Load(),
	}
	if awardStats {
		e.ThrowerUUID = sess.getUUID()
		e.HasThrowerUUID = true
	}
	s.entities.Spawn(e)
	s.broadcastEntitySpawn(nil, *e)
	if awardStats {
		sess.recordStackDrop(it)
	}
	return e
}

func (sess *Session) recordStackDrop(it ItemStack) {
	sess.addCustomStat("drop", 1)
	sess.addItemStat(statDropped, it.ID, it.Count)
}

func (s *Server) throwPlayerStack(sess *Session, it ItemStack) {
	s.spawnTrackedItem(s.newPlayerThrownItem(sess, it))
	sess.recordStackDrop(it)
}

func (s *Server) spawnTrackedItem(e *Entity) {
	s.entities.Spawn(e)
	s.broadcastEntitySpawn(nil, *e)
	// Pairing already sent the initial stack. The tracker publishes
	// the dirty stack after its first position update, even while frozen.
	e.dataSync = encodeItemMetadata(e.Item)
	e.dataSyncTick = s.gameTime()
}

func (s *Server) handleOutsidePickup(sess *Session, slot int16, button byte, mode int32, prediction *hashedSlotPrediction) bool {
	if sess.ver.Protocol != ProtocolVersion || slot != menuOutsideSlot || mode != 0 {
		return false
	}
	s.dropCarriedStack(sess, button)
	s.reconcileContainerCursor(sess, prediction)
	return true
}

func (s *Server) dropCarriedStack(sess *Session, button byte) {
	cursor := sess.carriedBuffer()
	if cursor.Empty() || button > 1 {
		return
	}
	drop, remainder := cursor, ItemStack{}
	if button == 1 {
		drop = cursor.withCount(1)
		if cursor.Count > 1 {
			remainder = cursor.withCount(cursor.Count - 1)
		}
	}
	s.setCarriedLocked(sess, remainder)
	s.throwPlayerStack(sess, drop)
}

// newPlayerThrownItem creates a forward throw from the player's
// pose, with the standard pickup delay and native thrower identity.
func (s *Server) newPlayerThrownItem(sess *Session, it ItemStack) *Entity {
	item := s.newPlayerToss(sess, it)
	item.Thrower = sess.entityID.Load()
	item.ThrowerUUID, item.HasThrowerUUID = sess.getUUID(), true
	return item
}

// Command grants use the same trajectory without a voluntary thrower.
func (s *Server) newPlayerToss(sess *Session, it ItemStack) *Entity {
	return s.newPlayerDrop(sess, it, false)
}

func (s *Server) newPlayerDrop(sess *Session, it ItemStack, scatter bool) *Entity {
	x, y, z, yaw, pitch, _ := sess.Pos()
	thrower := sess.entityID.Load()
	pose := playerDesiredPose(sess)
	if player, ok := s.entities.Get(thrower); ok {
		pose = player.Pose
	}
	vx, vy, vz := s.playerDropVelocity(yaw, pitch, scatter)
	return &Entity{
		Type:        mustEntityType("item"),
		Dim:         sess.dimName(),
		X:           x,
		Y:           y + sess.eyeHeightAtPose(pose) - float64(float32(0.3)),
		Z:           z,
		MotionX:     vx,
		MotionY:     vy,
		MotionZ:     vz,
		VX:          int16(vx * 8000),
		VY:          int16(vy * 8000),
		VZ:          int16(vz * 8000),
		Item:        it,
		PickupDelay: 40,
	}
}

// Death scatters stored items in a horizontal disk independently of
// where the player looked. Hand and menu throws use the look direction.
func (s *Server) playerDropVelocity(yaw, pitch float32, scatter bool) (float64, float64, float64) {
	randomFloat := func() float32 { return float32(s.rng.next()>>40) * (1.0 / 16777216.0) }
	if scatter {
		speed := randomFloat() * .5
		angle := float64(randomFloat() * float32(6.2831855))
		return float64(-mthSin(angle) * speed), float64(float32(.2)), float64(mthCos(angle) * speed)
	}
	rad := float32(0.017453292)
	sy, cy := mthSin(float64(yaw*rad)), mthCos(float64(yaw*rad))
	sp, cp := mthSin(float64(pitch*rad)), mthCos(float64(pitch*rad))
	jitterAngle := float64(randomFloat() * float32(6.2831855))
	jitter := float64(float32(0.02) * randomFloat())
	vx := float64(-sy*cp*float32(0.3)) + math.Cos(jitterAngle)*jitter
	vz := float64(cy*cp*float32(0.3)) + math.Sin(jitterAngle)*jitter
	vy := float64(-sp*float32(0.3) + float32(0.1) + (randomFloat()-randomFloat())*float32(0.1))
	return vx, vy, vz
}
