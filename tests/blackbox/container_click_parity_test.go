package blackbox

// Container-click parity: an identical click script against a chest on
// both servers must leave identical logical slot states after every
// step. The script covers pickup/place, right-click half and single
// placement, merging, quick move, hotbar swap, throw one/all, drag
// splits, double-click collect, creative clone, and window-0 clicks
// after close. Closing with a cursor returns it to the inventory
// (order and full-inventory probes included).
// States are compared parsed (carried, menu slots, player slots), not
// byte for byte: state counters are folded, not matched.

import (
	"bytes"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// clickSnap is the logical inventory state after one script step.
type clickSnap struct {
	carried string
	menu    map[int32]string
	p0      map[int32]string
}

func stackKey(it server.ItemStack) string {
	if it.Empty() {
		return "-"
	}
	key := fmt.Sprintf("%d#%d", it.ID, it.Count)
	if it.Bundle != "" {
		key += "[bundle:" + it.Bundle + "]"
	}
	// Damage, repair cost, and custom name discriminate anvil inputs
	// from their outputs: a repaired pick reads back bare, its parents
	// worn; a renamed one carries its name.
	if it.Damage != 0 {
		key += fmt.Sprintf("[d%d]", it.Damage)
	}
	if it.Name != "" {
		key += fmt.Sprintf("[n%q]", it.Name)
	}
	if it.RepairCost != 0 {
		key += fmt.Sprintf("[rc%d]", it.RepairCost)
	}
	if it.PotionScaleSet {
		key += fmt.Sprintf("[ps%g]", it.PotionScale)
	}
	if it.PotionExtra != "" {
		key += "[px" + it.PotionExtra + "]"
	}
	if it.Potion != "" {
		key += fmt.Sprintf("[p%s]", it.Potion)
	}
	if it.StewEffects != "" {
		key += fmt.Sprintf("[stw%s]", it.StewEffects)
	}
	if it.PotDeco != "" {
		key += fmt.Sprintf("[deco%s]", it.PotDeco)
	}
	if it.StoredEnch != "" {
		key += fmt.Sprintf("[se%s]", it.StoredEnch)
	}
	if it.Ench != "" {
		key += fmt.Sprintf("[e%s]", it.Ench)
	}
	if it.BookWritable != "" {
		key += fmt.Sprintf("[bw%s]", it.BookWritable)
	}
	if it.BookWritten != "" {
		key += fmt.Sprintf("[bwr%s]", it.BookWritten)
	}
	if it.Trim != "" {
		key += fmt.Sprintf("[t%s]", it.Trim)
	}
	if it.BannerPatterns != "" {
		key += fmt.Sprintf("[bp%s]", it.BannerPatterns)
	}
	if it.BaseColor != 0 {
		key += fmt.Sprintf("[bc%d]", it.BaseColor-1)
	}
	if it.MapID != 0 {
		key += fmt.Sprintf("[mid%d]", it.MapID-1)
	}
	if it.MapPost != 0 {
		key += fmt.Sprintf("[mpp%d]", it.MapPost-1)
	}
	if it.FireworkExp != "" {
		key += fmt.Sprintf("[fwx%s]", it.FireworkExp)
	}
	if it.Fireworks != "" {
		key += fmt.Sprintf("[fw%s]", it.Fireworks)
	}
	if it.Dye != 0 {
		key += fmt.Sprintf("[dye%d]", it.Dye-1)
	}
	if it.DyedColor != 0 || it.DyedColorZero {
		key += fmt.Sprintf("[dyc%d]", it.DyedColor)
	}
	return key
}

// clickDriver runs clicks on one open chest and folds the resulting
// slot traffic into logical state.
type clickDriver struct {
	chestSnapshots int
	clickQuery     int32 // nonzero uses a numbered gameplay receipt in drag sequences
	t              *testing.T
	name           string
	sink           *useClient
	pw             *protocol.Writer
	stationX       int32
	win            int32
	state          int32
	p0state        int32
	snap           clickSnap
	opened         []usePkt
	debug          bool
	// cost is the last Container Property 0 seen on the open window
	// (the anvil's level cost), with costSeen false until the first
	// one arrives. xpLevel is the last Set Experience level, likewise
	// gated. sounds counts level-event 1030s (anvil use); sawClose
	// records a clientbound Container Close. invSets counts Set Player
	// Inventory packets (anvil close returns).
	cost     int32
	costSeen bool
	// props keeps every Container Property value by index (the
	// enchantment menu's ten offer slots), so menus other than the
	// anvil's single cost field can be read back.
	props   map[int16]int16
	xpLevel int32
	xpSeen  bool
	// announce counts advancement-announce system chats seen by the
	// fold (chat.type.advancement.* translate keys).
	announce int
	// sndPkts counts clientbound sound packets (id 0x75 on 26.2 — the
	// enchanting table's use sound).
	sndPkts int
	// brewDone counts level-event 1035s (brewing stand finished),
	// pageTurns level-event 1043s (lectern page changed).
	brewDone  int
	pageTurns int
	sounds    int
	sawClose  bool
	invSets   int
	// blkUps counts Block Update packets per position: the anvil's
	// 12%-per-take degrade roll is a block change at the menu's pos.
	blkUps map[[3]int32]int
	// soundIDs decodes every named-sound packet's registry id, so a
	// test can tell a book_put from a block break.
	soundIDs map[int32]int
	observe  func(usePkt)
	// grindSounds counts the 1042 level event (grindstone use);
	// orbSpawns/orbXP fold XP-orb spawns and their value metadata.
	grindSounds int
	orbSpawns   int
	orbXP       int
	// death holds the killer's entity id when a death chat arrives:
	// a dead survival player loses its menu, which makes every later
	// step silently diverge.
	death string
	// adv, when non-nil, receives every UpdateAdvancements packet the
	// fold sees — click flows that grant advancements (recipe_crafted)
	// can then assert progress without a rejoin.
	adv *advFlush
}

func newClickDriver(t *testing.T, addr, name string) *clickDriver {
	t.Helper()
	return newClickDriverAt(t, addr, name, "minecraft:chest", 2, [][2]string{
		{"hotbar.0", "minecraft:dirt 64"},
		{"hotbar.1", "minecraft:cobblestone 32"},
		{"inventory.0", "minecraft:oak_planks 16"},
	}, nil, true)
}

// newClickDriverOn runs the click setup against any menu block: it
// places the block, hands the player the gives, pre-fills the ender
// storage when prefill is set (for the ender chest's shared storage),
// and opens the menu with a use. wantMenu is the menu-registry id the
// open screen must carry (2 generic_9x3, 12 crafting, 16 hopper).
func newClickDriverOn(t *testing.T, addr, name, block string, wantMenu int32, gives [][2]string, prefill [][2]string) *clickDriver {
	t.Helper()
	return newClickDriverAt(t, addr, name, block, wantMenu, gives, prefill, false)
}

func newClickDriverAt(t *testing.T, addr, name, block string, wantMenu int32, gives, prefill [][2]string, keepLoaded bool) *clickDriver {
	t.Helper()
	// Spread ordinary drivers around the world. Suites with multiple
	// stations can select distinct sites explicitly.
	off := 0
	for _, c := range []byte(name) {
		off = (off*31 + int(c)) & 15
	}
	return newClickDriverStation(t, addr, name, block, wantMenu, gives, prefill, keepLoaded, int32(6+32*off))
}

func newClickDriverStation(t *testing.T, addr, name, block string, wantMenu int32, gives, prefill [][2]string, keepLoaded bool, x0 int32) *clickDriver {
	t.Helper()
	c, pr, pw := joinPlayBlackbox(t, addr, name)
	t.Cleanup(func() { c.Close() })
	_ = c.SetDeadline(time.Time{})
	d := &clickDriver{
		t:     t,
		name:  name,
		sink:  newUseClient(pr, pw, true),
		pw:    pw,
		snap:  clickSnap{carried: "-", menu: map[int32]string{}, p0: map[int32]string{}},
		debug: os.Getenv("MCGO_CLICKDEBUG") != "",
	}
	sendClientInformation(t, pw)
	if !digSentinel(t, pw, d.sink, "READY", 30*time.Second) {
		t.Fatalf("%s: never ready: %v", name, d.sink.err)
	}
	if err := pw.WritePacket(server.IDPlayPlayerLoadedSB, nil); err != nil {
		t.Fatal(err)
	}
	d.stationX = x0 + 2
	if keepLoaded {
		// A remote station may lose its backing block between opening
		// and the first validity check. A second observer also needs
		// the destination column in its completed chunk batches.
		sendCommand(t, pw, fmt.Sprintf("forceload add %d 0", d.stationX))
		loaded := false
		deadline := time.Now().Add(15 * time.Second)
		for !loaded && time.Now().Before(deadline) {
			for _, p := range d.sink.take() {
				if p.id != server.IDPlaySystemChatCB {
					continue
				}
				key, _, ok := componentArgs(fmt.Sprintf("%#x:%s", p.id, p.data))
				if ok && key == "commands.forceload.added.single" {
					loaded = true
				}
			}
			if !loaded {
				time.Sleep(10 * time.Millisecond)
			}
		}
		if !loaded {
			t.Fatalf("%s: no force-load receipt for station %d", name, d.stationX)
		}
	}
	sendCommand(t, pw, fmt.Sprintf("tp @s %d -60 2 0 0", x0))
	if !digSentinel(t, pw, d.sink, "TPOK", 10*time.Second) {
		t.Fatalf("%s: no tp", name)
	}
	sendCommand(t, pw, fmt.Sprintf("setblock %d -61 0 %s", d.stationX, block))
	if !digSentinel(t, pw, d.sink, "SBOK", 10*time.Second) {
		t.Fatalf("%s: no setblock", name)
	}
	for i, g := range gives {
		sendCommand(t, pw, "item replace entity @s "+g[0]+" with "+g[1])
		if !digSentinel(t, pw, d.sink, fmt.Sprintf("IT%d", i), 10*time.Second) {
			t.Fatalf("%s: no item%d", name, i)
		}
	}
	for i, g := range prefill {
		sendCommand(t, pw, "item replace entity @s "+g[0]+" with "+g[1])
		if !digSentinel(t, pw, d.sink, fmt.Sprintf("PF%d", i), 10*time.Second) {
			t.Fatalf("%s: no prefill%d", name, i)
		}
	}
	// Drop setup traffic: the sentinel polls consume packets as they wait
	// for the chat echo, so folding here is racy per server. Window-0
	// state and slots heal deterministically off the sync-w0 resync
	// after close instead.
	d.sink.take()
	d.reopen(d.stationX, -61, 0, 11, "use-open")
	v := judgeUse(d.opened)
	if !v.open || v.menu != wantMenu {
		t.Fatalf("%s: %s did not open (open=%v menu=%d)", name, block, v.open, v.menu)
	}
	return d
}

func (d *clickDriver) requireChestContent(tag string, seq int32) {
	d.t.Helper()
	v := judgeUse(d.opened)
	if !v.open || v.menu != 2 || !slices.Contains(v.acks, seq) {
		d.t.Fatalf("%s: %s did not open chest for sequence %d: %+v", d.name, tag, seq, v)
	}
	for _, p := range d.opened {
		if p.id == server.IDPlayContainerClose {
			d.t.Fatalf("%s: %s chest closed during open %x", d.name, tag, p.data)
		}
	}
	for _, p := range d.opened {
		if p.id != server.IDPlayContainerContent {
			continue
		}
		r := protocol.NewPacketReader(p.data)
		win, winErr := r.VarInt()
		_, stateErr := r.VarInt()
		slots, slotsErr := r.VarInt()
		if winErr != nil || stateErr != nil || slotsErr != nil || win != d.win || slots != 63 {
			continue
		}
		for range slots + 1 { // container slots and the carried stack
			if _, err := readSlotBB(r); err != nil {
				d.t.Fatalf("%s: %s invalid chest content: %v", d.name, tag, err)
			}
		}
		if r.Remaining() == 0 {
			return
		}
	}
	d.t.Fatalf("%s: %s missing full chest content for window %d", d.name, tag, d.win)
}

// reopen uses the menu block again (first open or after a close) and
// folds the answer, keeping the open packets for title checks.
func (d *clickDriver) reopen(x, y, z, seq int32, tag string) {
	d.t.Helper()
	sendUseItemOn(d.t, d.pw, x, y, z, 1, seq)
	var opened []usePkt
	settleUse(d.t, d.sink, func(pkts []usePkt) { opened = append(opened, pkts...) }, tag)
	// Wait for this original use's answer when chunk/tracker traffic delays
	// it past the quiet window. Do not retry the interaction: a refusal or
	// disconnected session must still fail with its actual packet evidence.
	if !judgeUse(opened).open {
		start := time.Now()
		deadline := start.Add(10 * time.Second)
		var readErr error
		for time.Now().Before(deadline) && !judgeUse(opened).open {
			d.sink.mu.Lock()
			readErr = d.sink.err
			d.sink.mu.Unlock()
			if readErr != nil {
				break
			}
			time.Sleep(50 * time.Millisecond)
			opened = append(opened, d.sink.take()...)
		}
		d.t.Logf("%s original menu response waited %s open=%v read=%v packets=%v", d.name, time.Since(start), judgeUse(opened).open, readErr, judgeUse(opened))
		if judgeUse(opened).open {
			settleUse(d.t, d.sink, func(pkts []usePkt) { opened = append(opened, pkts...) }, tag)
		}
	}
	d.opened = opened
	d.foldPkts(opened)
}

// fold merges newly arrived container traffic into the snapshot.
func (d *clickDriver) fold() {
	d.t.Helper()
	d.foldPkts(d.sink.take())
}

func (d *clickDriver) awaitSnapshot(tag string, matches func(clickSnap) bool) {
	d.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !matches(d.snap) && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
		d.fold()
	}
	if !matches(d.snap) {
		d.t.Fatalf("%s: %s missing inventory receipt: cursor=%s player=%v menu=%v", d.name, tag, d.snap.carried, d.snap.p0, d.snap.menu)
	}
}

// foldPkts merges already-captured packets, so setup can judge the
// open and still fold its content. It reports whether the batch
// changed menu slots and whether it carried a cursor update: vanilla
// omits SetCursorItem when a click empties the cursor. An unrelated
// player-inventory update is not evidence that a click emptied it.
func (d *clickDriver) foldPkts(pkts []usePkt) (slotsTouched, sawCarried bool) {
	for _, p := range pkts {
		if d.observe != nil {
			d.observe(p)
		}
		if d.debug {
			d.t.Logf("%s recv id=%#x %x", d.name, p.id, p.data)
		}
		// Death messages are translated chat payloads naming the
		// killer (death.attack.mob, entity.minecraft.slime). Flag any
		// packet carrying one so a stale menu surfaces as a death,
		// not a string of slot diffs.
		if bytes.Contains(p.data, []byte("death.")) {
			i := bytes.Index(p.data, []byte("entity.minecraft."))
			if i >= 0 {
				d.death = string(p.data[i:])
			}
		}
		if d.adv != nil && p.id == server.IDPlayUpdateAdvance {
			decodeUpdateAdv(d.t, p.data, d.adv)
		}
		if bytes.Contains(p.data, []byte("chat.type.advancement")) {
			d.announce++
		}
		if p.id == 0x75 {
			d.sndPkts++
			if id, err := protocol.NewPacketReader(p.data).VarInt(); err == nil {
				if d.soundIDs == nil {
					d.soundIDs = map[int32]int{}
				}
				d.soundIDs[id]++
			}
		}
		r := protocol.NewPacketReader(p.data)
		switch p.id {
		case server.IDPlayOpenScreen:
			if id, err := r.VarInt(); err == nil {
				d.win = id
				d.state = 0
			}
		case server.IDPlayContainerContent:
			wid, err1 := r.VarInt()
			st, err2 := r.VarInt()
			n, err3 := r.VarInt()
			if err1 != nil || err2 != nil || err3 != nil {
				continue
			}
			m := d.snap.p0
			if wid == d.win {
				m = d.snap.menu
				d.state = st
				slotsTouched = true
			} else if wid == 0 {
				d.p0state = st
				slotsTouched = true
			} else {
				continue
			}
			var decoded int32
			for ; decoded < n; decoded++ {
				it, err := readSlotBB(r)
				if err != nil {
					break
				}
				m[decoded] = stackKey(it)
			}
			// A background inventory refresh cannot replace the active
			// menu's cursor. A negative win means the menu has closed.
			if it, err := readSlotBB(r); err == nil && (wid == d.win || d.win < 0) {
				d.snap.carried = stackKey(it)
				sawCarried = true
				if wid == d.win && n == 63 && decoded == n && r.Remaining() == 0 {
					d.chestSnapshots++
				}
			}
		case server.IDPlayContainerSlot:
			wid, err1 := r.VarInt()
			st, err2 := r.VarInt()
			slot16, err3 := r.Short()
			slot := int32(slot16)
			it, err4 := readSlotBB(r)
			if err1 != nil || err2 != nil || err3 != nil || err4 != nil {
				continue
			}
			if wid == d.win {
				d.state = st
				d.snap.menu[slot] = stackKey(it)
				slotsTouched = true
			} else if wid == 0 {
				d.p0state = st
				d.snap.p0[slot] = stackKey(it)
				slotsTouched = true
			}
		case server.IDPlaySetCarriedItem:
			if it, err := readSlotBB(r); err == nil {
				d.snap.carried = stackKey(it)
				sawCarried = true
			}
		case server.IDPlayContainerProperty:
			wid, err1 := r.VarInt()
			prop16, err2 := r.Short()
			val16, err3 := r.Short()
			if err1 != nil || err2 != nil || err3 != nil {
				continue
			}
			if wid == d.win && prop16 == 0 {
				d.cost = int32(val16)
				d.costSeen = true
			}
			if wid == d.win {
				if d.props == nil {
					d.props = map[int16]int16{}
				}
				d.props[prop16] = val16
			}
		case server.IDPlaySetExperience:
			bar, err1 := r.Float()
			lv, err2 := r.VarInt()
			if err1 != nil || err2 != nil {
				continue
			}
			_ = bar
			d.xpLevel = lv
			d.xpSeen = true
		case server.IDPlayLevelEvent:
			ev, err := r.Int()
			if err != nil {
				continue
			}
			if ev == 1030 {
				d.sounds++
			}
			if ev == 1035 {
				d.brewDone++
			}
			if ev == 1043 {
				d.pageTurns++
			}
			if ev == 1042 {
				d.grindSounds++
			}
		case server.IDPlayContainerClose:
			d.sawClose = true
		case server.IDPlayBlockUpdateCB:
			x, y, z, err := r.Position()
			if err != nil {
				continue
			}
			if d.blkUps == nil {
				d.blkUps = map[[3]int32]int{}
			}
			d.blkUps[[3]int32{x, y, z}]++
		case server.IDPlaySetPlayerInventory:
			// One moved stack outside a click, by player-inventory
			// container index (0-8 hotbar, 9-35 main): fold it into
			// the window-0 snapshot under its window slot.
			slot, err1 := r.VarInt()
			it, err2 := readSlotBB(r)
			if err1 != nil || err2 != nil {
				continue
			}
			d.invSets++
			if d.debug {
				d.t.Logf("%s SPI slot=%d it=%s", d.name, slot, stackKey(it))
			}
			w0 := slot
			if slot >= 0 && slot < 9 {
				w0 = slot + 36
			}
			d.snap.p0[w0] = stackKey(it)
		case server.IDPlaySpawnEntity:
			r := protocol.NewPacketReader(p.data)
			if _, err := r.VarInt(); err != nil {
				continue
			}
			if _, err := r.UUID(); err != nil {
				continue
			}
			if et, err := r.VarInt(); err == nil && et == 49 { // experience_orb in entity_types
				d.orbSpawns++
			}
		case server.IDPlayEntityMetadata:
			r := protocol.NewPacketReader(p.data)
			if _, err := r.VarInt(); err != nil {
				continue
			}
			// The orb's value rides as a lone index-8 VarInt entry;
			// any other shape is not an orb payload.
			idx, err1 := r.Byte()
			typ, err2 := r.Byte()
			if err1 != nil || err2 != nil || idx != 8 || typ != 1 {
				continue
			}
			if v, err := r.VarInt(); err == nil {
				d.orbXP += int(v)
			}
		}
	}
	return slotsTouched, sawCarried
}

// click sends one Container Click on the open window, or on window 0
// when w0 is set, then folds the answer. A stale state id requests a
// full resync, but does not prevent an otherwise valid click from acting.
func (d *clickDriver) click(tag string, slot int16, button byte, mode int32, w0 bool, badState bool, updatedSlots ...int16) {
	d.t.Helper()
	win := d.win
	st := d.state
	if w0 {
		win = 0
		st = d.p0state
	}
	if badState {
		st += 999
	}
	var b protocol.Buffer
	b.VarInt(win)
	b.VarInt(st)
	b.Short(slot)
	b.Byte(button)
	b.VarInt(mode)
	b.VarInt(0) // changed slots
	b.VarInt(0) // carried count 0
	if d.debug {
		d.t.Logf("%s send tag=%s win=%d state=%d slot=%d btn=%d mode=%d", d.name, tag, win, st, slot, button, mode)
	}
	if err := d.pw.WritePacket(server.IDPlayClickContainerSB, b.Bytes()); err != nil {
		d.t.Fatal(err)
	}
	pending := make(map[int16]bool, len(updatedSlots))
	for _, slot := range updatedSlots {
		pending[slot] = true
	}
	var touched, carried bool
	fold := func(pkts []usePkt) {
		mt, sc := d.foldPkts(pkts)
		touched = touched || mt
		carried = carried || sc
		for _, p := range pkts {
			if len(pending) == 0 || p.id != server.IDPlayContainerSlot {
				continue
			}
			r := protocol.NewPacketReader(p.data)
			id, idErr := r.VarInt()
			_, stateErr := r.VarInt()
			i, slotErr := r.Short()
			if idErr == nil && stateErr == nil && slotErr == nil && id == win {
				delete(pending, i)
			}
		}
	}
	if d.clickQuery != 0 {
		d.awaitClickQuery(tag, fold)
	} else {
		settleUse(d.t, d.sink, fold, tag)
	}
	if len(pending) != 0 {
		deadline := time.Now().Add(10 * time.Second)
		for len(pending) != 0 && time.Now().Before(deadline) {
			time.Sleep(50 * time.Millisecond)
			fold(d.sink.take())
		}
		if len(pending) != 0 {
			d.t.Fatalf("%s: %s missing window %d slot updates %v", d.name, tag, win, pending)
		}
	}
	if touched && !carried {
		d.snap.carried = "-"
	}
}

// rename sends a Rename Item packet (the anvil's text field) and folds
// the answer: a recomputed output slot and level cost, or nothing.
func (d *clickDriver) rename(tag, name string) {
	d.t.Helper()
	var b protocol.Buffer
	b.String(name)
	if err := d.pw.WritePacket(server.IDPlayRenameItemSB, b.Bytes()); err != nil {
		d.t.Fatal(err)
	}
	settleUse(d.t, d.sink, func(pkts []usePkt) { d.foldPkts(pkts) }, tag)
}

// button sends one Container Button Click (the enchantment table's
// option buttons, the lectern's take-book, the beacon's confirm) and
// folds the answer.
func (d *clickDriver) button(tag string, btn int32) {
	d.t.Helper()
	var b protocol.Buffer
	b.VarInt(d.win)
	b.VarInt(btn)
	if err := d.pw.WritePacket(server.IDPlayContainerButtonClickSB, b.Bytes()); err != nil {
		d.t.Fatal(err)
	}
	settleUse(d.t, d.sink, func(pkts []usePkt) { d.foldPkts(pkts) }, tag)
}

func (d *clickDriver) close() {
	d.t.Helper()
	var b protocol.Buffer
	b.VarInt(d.win)
	if err := d.pw.WritePacket(server.IDPlayCloseContainerSB, b.Bytes()); err != nil {
		d.t.Fatal(err)
	}
	fold := func(pkts []usePkt) { d.foldPkts(pkts) }
	if d.clickQuery != 0 {
		d.awaitClickQuery("close", fold)
	} else {
		settleUse(d.t, d.sink, fold, "close")
	}
	d.win = -1
}

func diffSnaps(a, b clickSnap) []string {
	var out []string
	if a.carried != b.carried {
		out = append(out, fmt.Sprintf("carried: vanilla=%s mc-go=%s", a.carried, b.carried))
	}
	// Slots a server never re-sent read back missing; that is the
	// same logical state as an explicit empty.
	norm := func(m map[int32]string, i int32) string {
		if s, ok := m[i]; ok {
			return s
		}
		return "-"
	}
	for i := int32(0); i < 63; i++ {
		if norm(a.menu, i) != norm(b.menu, i) {
			out = append(out, fmt.Sprintf("menu[%d]: vanilla=%s mc-go=%s", i, norm(a.menu, i), norm(b.menu, i)))
		}
	}
	for i := int32(0); i < 46; i++ {
		if norm(a.p0, i) != norm(b.p0, i) {
			out = append(out, fmt.Sprintf("p0[%d]: vanilla=%s mc-go=%s", i, norm(a.p0, i), norm(b.p0, i)))
		}
	}
	return out
}

// fullFillInv fills every player-inventory slot the close-return can
// reach (hotbar, main, offhand) so closing with a full cursor has
// nowhere to put it.
func fullFillInv() []string {
	ops := []string{}
	for i := 0; i < 9; i++ {
		ops = append(ops, fmt.Sprintf("item replace entity @s hotbar.%d with minecraft:stone 64", i))
	}
	for i := 0; i < 27; i++ {
		ops = append(ops, fmt.Sprintf("item replace entity @s inventory.%d with minecraft:stone 64", i))
	}
	return append(ops, "item replace entity @s weapon.offhand with minecraft:stone 64")
}

// TestContainerClickParity replays the click script on both servers,
// comparing logical slot state after every step.
func TestContainerClickParity(t *testing.T) {
	tg := requireBlackboxFiles(t, nil, map[string]string{
		"ops.json": opsJSONFor("ClickV", "ClickM"),
	}, nil)
	defer tg.cleanup()
	clonedCobble := stackKey(server.ItemStack{ID: world.ItemIDs["cobblestone"], Count: 64})

	steps := []struct {
		tag          string
		slot         int16
		button       byte
		mode         int32
		w0           bool
		badState     bool
		closeFirst   bool
		reopen       bool
		ops          []string
		expectSetup  bool
		updatedSlots []int16
	}{
		{tag: "setup", expectSetup: true},
		{tag: "pickup-dirt", slot: 54, button: 0, mode: 0, updatedSlots: []int16{54}},
		{tag: "place-chest0", slot: 0, button: 0, mode: 0, updatedSlots: []int16{0}},
		{tag: "half-cobble", slot: 55, button: 1, mode: 0, updatedSlots: []int16{55}},
		{tag: "place-one", slot: 1, button: 1, mode: 0, updatedSlots: []int16{1}},
		{tag: "merge-rest", slot: 1, button: 0, mode: 0, updatedSlots: []int16{1}},
		{tag: "pickup-back", slot: 1, button: 0, mode: 0, updatedSlots: []int16{1}},
		{tag: "place-back", slot: 1, button: 0, mode: 0, updatedSlots: []int16{1}},
		{tag: "shift-chest0", slot: 0, button: 0, mode: 1, updatedSlots: []int16{0, 62}},
		{tag: "swap-num", slot: 54, button: 1, mode: 2, updatedSlots: []int16{54, 55}},
		{tag: "throw-one", slot: 54, button: 0, mode: 4},
		{tag: "throw-rest", slot: 54, button: 1, mode: 4},
		{tag: "pickup-cobble", slot: 55, button: 0, mode: 0},
		{tag: "drag-start", slot: 2, button: 0, mode: 5},
		{tag: "drag-add3", slot: 3, button: 1, mode: 5},
		{tag: "drag-add4", slot: 4, button: 1, mode: 5},
		{tag: "drag-end", slot: 2, button: 2, mode: 5},
		{tag: "dblclick", slot: 2, button: 0, mode: 6},
		// Resync the menu with an empty target.
		{tag: "stale-menu", slot: 5, button: 0, mode: 0, badState: true},
		// Creative clone copies the full stack onto an empty cursor and
		// leaves the slot alone. Later clone attempts find an occupied cursor.
		{tag: "clone-menu1", slot: 1, button: 2, mode: 3},
		{tag: "clone-menu1-left", slot: 1, button: 0, mode: 3},
		{tag: "clone-empty", slot: 5, button: 2, mode: 3},
		// Put the clone back: it merges into its source, leaving 16 on
		// the cursor; closing returns those to the inventory.
		{tag: "merge-back", slot: 1, button: 0, mode: 0},
		{tag: "close", closeFirst: true},
		// Heal window-0 state: setup traffic is dropped above, so this
		// stale click forces a full inventory resync on both servers.
		{tag: "sync-w0", slot: 10, button: 0, mode: 0, w0: true, badState: true},
		// Creative clone on window 0, then ignored variants.
		{tag: "w0-clone", slot: 37, button: 2, mode: 3, w0: true},
		{tag: "w0-clone-left", slot: 37, button: 0, mode: 3, w0: true},
		// The clone sits on the cursor, so this swaps with hotbar.8's
		// shift-moved dirt64 on both servers.
		{tag: "w0-pickup", slot: 44, button: 0, mode: 0, w0: true},
		{tag: "w0-place", slot: 10, button: 0, mode: 0, w0: true},
		{tag: "w0-shift", slot: 10, button: 0, mode: 1, w0: true},
		// Resync the inventory with an empty target.
		{tag: "stale-w0", slot: 10, button: 0, mode: 0, w0: true, badState: true},
		// Close with a full cursor returns it to the inventory. With
		// hotbar.0 occupied and main slot 1 cleared, hotbar-first and
		// main-first orders pick different slots.
		{tag: "ord-fill", ops: []string{
			"item replace entity @s hotbar.0 with minecraft:stone 64",
			"item replace entity @s hotbar.1 with minecraft:air",
			"item replace entity @s hotbar.2 with minecraft:air",
			"item replace entity @s hotbar.3 with minecraft:air",
			"item replace entity @s hotbar.4 with minecraft:air",
			"item replace entity @s hotbar.5 with minecraft:air",
			"item replace entity @s hotbar.6 with minecraft:air",
			"item replace entity @s hotbar.7 with minecraft:air",
			"item replace entity @s hotbar.8 with minecraft:air",
			"item replace entity @s inventory.1 with minecraft:air",
		}},
		{tag: "ord-reopen", reopen: true},
		{tag: "ord-heal"},
		{tag: "ord-clone", slot: 1, button: 2, mode: 3},
		{tag: "ord-close", closeFirst: true},
		// A full inventory leaves the cursor nowhere to go.
		{tag: "full-fill", ops: fullFillInv()},
		{tag: "full-reopen", reopen: true},
		{tag: "full-heal"},
		{tag: "full-clone", slot: 1, button: 2, mode: 3},
		{tag: "full-close", closeFirst: true},
	}

	run := func(addr, name string) []clickSnap {
		d := newClickDriver(t, addr, name)
		d.requireChestContent("setup", 11)
		seq := int32(12)
		opN := 0
		cobble := stackKey(server.ItemStack{ID: world.ItemIDs["cobblestone"], Count: 64})
		stone := stackKey(server.ItemStack{ID: world.ItemIDs["stone"], Count: 64})
		// Read full content, including the cursor, after each reopen,
		// clone and close. A stale state requests a resync but vanilla
		// may still execute the click, so use a non-mutating click.
		syncWindow := func(tag string, closed bool) {
			// Cloning an empty chest slot cannot change the cursor, even
			// if the server applies the stale-state action.
			win, state, slot, mode, count := d.win, d.state, int16(5), int32(3), int32(63)
			if closed {
				// Window 0's empty crafting result is take-only.
				win, state, slot, mode, count = 0, d.p0state, 0, 0, 46
			}
			var b protocol.Buffer
			b.VarInt(win)
			b.VarInt(state + 999)
			b.Short(slot)
			b.Byte(0)
			b.VarInt(mode)
			b.VarInt(0)
			b.VarInt(0)
			if err := d.pw.WritePacket(server.IDPlayClickContainerSB, b.Bytes()); err != nil {
				t.Fatal(err)
			}
			fresh := false
			fold := func(pkts []usePkt) {
				for _, p := range pkts {
					if p.id == server.IDPlayContainerClose {
						t.Fatalf("%s: unexpected close %x while synchronizing %s", name, p.data, tag)
					}
					if p.id != server.IDPlayContainerContent {
						continue
					}
					r := protocol.NewPacketReader(p.data)
					wid, e1 := r.VarInt()
					_, e2 := r.VarInt()
					n, e3 := r.VarInt()
					if e1 != nil || e2 != nil || e3 != nil || wid != win {
						continue
					}
					if n != count {
						t.Fatalf("%s: %s window %d content has %d slots, want %d", name, tag, win, n, count)
					}
					for i := int32(0); i < n; i++ {
						it, err := readSlotBB(r)
						if err != nil {
							t.Fatalf("%s: %s window %d slot %d: %v", name, tag, win, i, err)
						}
						if closed && i == 0 && !it.Empty() {
							t.Fatalf("%s: %s crafting output is not empty: %s", name, tag, stackKey(it))
						}
						if !closed && i == int32(slot) && !it.Empty() {
							t.Fatalf("%s: %s resync target is not empty: %s", name, tag, stackKey(it))
						}
					}
					if _, err := readSlotBB(r); err != nil {
						t.Fatalf("%s: %s window %d cursor: %v", name, tag, win, err)
					}
					if r.Remaining() != 0 {
						t.Fatalf("%s: %s window %d has %d trailing bytes", name, tag, win, r.Remaining())
					}
					fresh = true
				}
				d.foldPkts(pkts)
			}
			// The stale click requests a full snapshot. A quiet interval
			// before that packet says nothing about the server's reply.
			deadline := time.Now().Add(20 * time.Second)
			for !fresh && time.Now().Before(deadline) {
				fold(d.sink.take())
				if !fresh {
					time.Sleep(10 * time.Millisecond)
				}
			}
			if !fresh {
				t.Fatalf("%s: %s had no fresh window %d content", name, tag, win)
			}
		}
		snaps := make([]clickSnap, 0, len(steps))
		for _, s := range steps {
			priorSnapshots := d.chestSnapshots
			switch {
			case s.expectSetup:
			case s.closeFirst:
				d.close()
				if s.tag == "ord-close" || s.tag == "full-close" {
					syncWindow(s.tag, true)
				}
			case s.reopen:
				d.reopen(d.stationX, -61, 0, seq, s.tag)
				d.requireChestContent(s.tag, seq)
				seq++
			case len(s.ops) > 0:
				for _, cmd := range s.ops {
					sendCommand(t, d.pw, cmd)
					opN++
					if !digSentinel(t, d.pw, d.sink, fmt.Sprintf("CLKOP%d", opN), 10*time.Second) {
						t.Fatalf("%s: no op ack", name)
					}
				}
				d.fold()
			case s.tag == "ord-heal" || s.tag == "full-heal":
				syncWindow(s.tag, false)
			default:
				d.click(s.tag, s.slot, s.button, s.mode, s.w0, s.badState, s.updatedSlots...)
			}
			switch s.tag {
			case "ord-heal", "full-heal":
				d.awaitSnapshot(s.tag, func(snap clickSnap) bool {
					return d.chestSnapshots > priorSnapshots && snap.carried == "-"
				})
			case "ord-clone", "full-clone":
				d.awaitSnapshot(s.tag, func(snap clickSnap) bool { return snap.carried == clonedCobble })
			case "ord-close":
				d.awaitSnapshot(s.tag, func(snap clickSnap) bool { return snap.p0[37] == clonedCobble })
				if s.tag == "ord-clone" || s.tag == "full-clone" {
					syncWindow(s.tag, false)
				}
			}
			switch s.tag {
			case "ord-heal", "full-heal":
				if d.snap.menu[1] != cobble || d.snap.carried != "-" {
					t.Fatalf("%s: %s menu slot 1=%s cursor=%s", name, s.tag, d.snap.menu[1], d.snap.carried)
				}
			case "ord-clone", "full-clone":
				if d.snap.menu[1] != cobble || d.snap.carried != cobble {
					t.Fatalf("%s: %s menu slot 1=%s cursor=%s, want %s", name, s.tag, d.snap.menu[1], d.snap.carried, cobble)
				}
			case "ord-close":
				if d.snap.carried != "-" || d.snap.p0[37] != cobble {
					t.Fatalf("%s: %s cursor=%s hotbar.1=%s, want empty/%s", name, s.tag, d.snap.carried, d.snap.p0[37], cobble)
				}
			case "full-close":
				if d.snap.carried != "-" || d.snap.p0[37] != stone {
					t.Fatalf("%s: %s cursor=%s hotbar.1=%s, want empty/%s", name, s.tag, d.snap.carried, d.snap.p0[37], stone)
				}
			}
			cp := clickSnap{carried: d.snap.carried, menu: map[int32]string{}, p0: map[int32]string{}}
			for k, v := range d.snap.menu {
				cp.menu[k] = v
			}
			for k, v := range d.snap.p0 {
				cp.p0[k] = v
			}
			snaps = append(snaps, cp)
		}
		return snaps
	}

	want := run(tg.vanilla, "ClickV")
	got := run(tg.mcgo, "ClickM")
	for i, s := range steps {
		if diffs := diffSnaps(want[i], got[i]); len(diffs) > 0 {
			for _, df := range diffs {
				t.Errorf("step %s: %s", s.tag, df)
			}
		}
	}
}
