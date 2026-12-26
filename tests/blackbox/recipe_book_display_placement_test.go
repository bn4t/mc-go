//go:build blackbox

package blackbox

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestRecipeBookEmptyPlayerParity(t *testing.T) {
	exerciseEmptyBook(t, "BookPocket", "", "8716f4c2ea068e56e5c308c4c3bcb1c497ce76f3f8d96d962675bcfd1d79d2f6")
}

func TestRecipeBookEmptyTableParity(t *testing.T) {
	exerciseEmptyBook(t, "BookDesk", "crafting_table", "0e1279e5380f4379917e4345363a205383aeb04da6e2ec595cf65be403b1d222")
}

func TestRecipeBookEmptyFurnaceParity(t *testing.T) {
	exerciseEmptyBook(t, "BookHearth", "furnace", "2e98c8c7158e173deac78417801de35a0b4785f0fc32213acd1417685be85d1c")
}

// Request every unlocked display with alternating normal and maximum
// flags. Compare complete ordered packets, including the window, result
// revisions and recipe display body. Bracket each group with player frames.
func exerciseEmptyBook(t *testing.T, actor, station, digest string) {
	t.Helper()
	var reference []string
	runEntityReach(t, actor, func(m *entityReachProbe) {
		var rows []string
		prepareBookMenu(m)
		enableInventoryClock(m)
		m.command("clear @s")
		m.command("recipe take @s *")
		if err := m.client.Command("recipe give @s *"); err != nil {
			m.t.Fatal(err)
		}
		var total int32
		noteUseFence(m.t, m.ctx, m.client, "book-grant", func(p conformance.Packet) {
			if p.ID != server.IDPlayRecipeBookAdd {
				return
			}
			n, e := protocol.NewPacketReader(p.Data).VarInt()
			if e != nil || n <= 0 || total != 0 {
				m.t.Fatalf("grant %d len %d", n, len(p.Data))
			}
			total = n
		})
		m.t.Logf("granted %d", total)
		if total != 1568 {
			m.t.Fatal("missing full recipe grant")
		}
		c := &bookMenuCapture{m: m}
		if station != "" {
			movingBorderReply(m.t, m.command("setblock 7 162 8 "+station), "commands.setblock.success")
			c = openBookMenu(m, 1301)
		}
		waitInventoryFrames(m, c.observe)
		c.seen = nil
		// Prime the menu separately so the first cooking total, if any,
		// cannot land in the middle of a later group of display requests.
		if station == "furnace" {
			c.place(0, false)
			waitInventoryFrames(m, c.observe)
			if got := fmt.Sprint(c.seen); got != "[3f=01010302060a010443000a0104430a0104430a0104430a01044305830701000004e802 13=01000300c8]" {
				m.t.Fatalf("first furnace request %s", got)
			}
		}
		c.seen = nil
		for start := int32(0); start < total; start += 16 {
			end := min(total, start+16)
			for id := start; id < end; id++ {
				var b protocol.Buffer
				b.VarInt(c.window)
				b.VarInt(id)
				b.Bool(id%2 != 0)
				sendChatWirePacket(m.t, m.client, server.IDPlayPlaceRecipeSB, b.Bytes())
			}
			waitInventoryFrames(m, c.observe)
			var ghosts, results int
			for _, p := range c.seen {
				if strings.HasPrefix(p, "14=") {
					results++
				} else if strings.HasPrefix(p, "3f=") {
					ghosts++
				} else {
					m.t.Fatalf("%d unexpected %s", start, p)
				}
			}
			row := fmt.Sprintf("%d %d %d %x", end, ghosts, results, sha256.Sum256([]byte(strings.Join(c.seen, " "))))
			if reference != nil && row != reference[len(rows)] {
				m.t.Fatalf("displays %d..%d got %s want %s, packets %v", start, end-1, row, reference[len(rows)], c.seen)
			}
			rows = append(rows, row)
			c.seen = nil
		}
		waitInventoryFrames(m, c.observe)
		inv := m.query(m.client.EntityID, c.observe)
		if fmt.Sprint(inv["Inventory"]) != "{0 []}" || len(c.seen) != 0 {
			m.t.Fatalf("residual inventory %v packets %v", inv["Inventory"], c.seen)
		}
		checkHiveRows(m.t, actor, rows, digest)
		reference = rows
		c.close()
	})
}
