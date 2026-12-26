//go:build blackbox

package blackbox

import (
	"context"
	"crypto/sha256"
	"fmt"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestRecipeBookTargetsParity(t *testing.T) {
	checkRecipeRecipients(t, []string{
		"recipe take @a *",
		"recipe take @s *",
		"recipe take BookWest *",
		"recipe give @a map_cloning",
		"recipe give @a map_cloning",
		"recipe take BookWest map_cloning",
		"recipe give @a map_cloning",
		"recipe take @a map_cloning",
		"recipe take @a map_cloning",
		"recipe give @a book_cloning",
		"recipe give @a[name=BookEast] chest",
		"recipe give @a chest",
		"recipe take @p chest",
		"recipe take @a chest",
		"recipe give @e[type=player] stick",
		"recipe give @e stick",
		"recipe give @n stick",
		"recipe take @n[type=player] stick",
		"recipe take @a stick",
		"recipe give bookwest paper",
		"recipe give \"BookEast\" paper",
		"recipe take @a paper",
		"recipe give @a[name=None] chest",
		"recipe give @a bad_name",
		"recipe give @a test:missing",
		"recipe give @a Minecraft:chest",
		"recipe give @a minecraft:*",
		"recipe give @a chest more",
		"recipe take @a * extra",
		"recipe give @a[name=BookWest] minecraft:oak_planks",
		"recipe give @e[type=minecraft:player,name=BookEast] oak_planks",
		"recipe give @a[limit=2] glass",
		"recipe give @a[limit=0] glass",
		"recipe give @a[limit=1,sort=nearest] oak_log",
		"recipe give @a *",
		"recipe give @a *",
		"recipe take @a[name=BookWest] *",
		"recipe give @a *",
		"recipe take @a *",
		"recipe take @a *",
		"execute store result score #size Books run recipe give @a map_cloning",
		"scoreboard players get #size Books",
		"execute store result score #size Books run recipe give BookEast gold_block",
		"scoreboard players get #size Books",
		"execute store result score #size Books run recipe give @a gold_block",
		"scoreboard players get #size Books",
		"execute store result score #size Books run recipe give @a gold_block",
		"scoreboard players get #size Books",
		"execute store result score #size Books run recipe give @a *",
		"scoreboard players get #size Books",
		"execute store result score #size Books run recipe take @a *",
		"scoreboard players get #size Books",
		"recipe give @a chest",
		"recipe take @a *",
	}, "56d618a3da6920cba6dcdf3dc9977e05420702cbe345aae2db15c904faaaf9f9")
}

func TestRecipeBookArgumentsParity(t *testing.T) {
	checkRecipeRecipients(t, []string{
		"recipe",
		"recipe teach",
		"recipe foo @a chest",
		"recipe give",
		"recipe give @a",
		"recipe take @s",
		"recipe give @e",
		"recipe give @a[name=Missing]",
		"recipe take @a *",
		"recipe give @s :chest",
		"recipe take @s :chest",
		"recipe give @s minecraft:",
		"recipe give @s :",
		"recipe give @s test::name",
		"recipe give @s chest?",
		"recipe give @s @foo",
		"recipe give @s *a",
		"recipe give @s ..",
		"recipe give @s #recipe",
		"recipe give @s 'chest'",
		"recipe give @s \"minecraft:chest\"",
		"recipe give @s minecraft:bad_name",
		"recipe give Unknown nowhere",
		"recipe give Unknown bad*",
		"recipe give @s badname extra",
		"recipe give @s chest *",
		"recipe give b9f4b921-e397-3523-9797-ca37067c881c oak_planks",
		"recipe give e962befc-1b3b-3e03-ac49-7103705ddecb oak_planks",
		"recipe give e962befc1b3b3e03ac497103705ddecb oak_planks",
		"recipe give @s[name=BookWest] stick",
		"recipe give @p[name=BookWest] stick",
		"recipe give @e[type=!player] stick",
		"recipe give @a[distance=..2] stick",
		"recipe give @a[sort=furthest,limit=1] chest",
		"recipe give @a[sort=nearest,limit=1] chest",
		"recipe take @a *",
		"execute store result score #size Books run recipe give @s map_cloning",
		"scoreboard players get #size Books",
		"execute store result score #size Books run recipe take @s map_cloning",
		"scoreboard players get #size Books",
		"execute store success score #size Books run recipe give @a map_cloning",
		"scoreboard players get #size Books",
		"execute store success score #size Books run recipe give @a map_cloning",
		"scoreboard players get #size Books",
		"recipe give @a crafting_table",
		"recipe take @a *",
	}, "ec51bac33ee7ed9128573e7e28c127bfc0d59b1a61c33fb9689613b9fdaaa0cd")
}

func TestRecipeBookPlayerNamesParity(t *testing.T) {
	checkRecipeRecipients(t, []string{
		"recipe give 0123456789abcdef paper",
		"recipe give 0123456789abcdefg paper",
		"recipe give \"\" paper",
		"recipe give \"Book West\" paper",
		"recipe give BookWest# paper",
		"recipe give 'BookWest' paper",
		"recipe give 'BookEast' paper",
		"recipe give #tag paper",
		"recipe give @e[type= player] paper",
		"recipe give 'Long name player!!!' paper",
		"recipe give 0123456789abcdefg",
		"recipe give @a[limit=0]",
		"recipe give @a[limit=oops] paper",
		"recipe give @a[name=BookWest,limit=1,sort=nearest] minecraft:stick",
		"recipe take @a *",
		"spawnpoint 0123456789abcdefg",
		"spawnpoint \"\"",
		"spawnpoint @e",
		"spawnpoint @n",
		"spawnpoint 0123456789abcdef",
	}, "e196c72bab9039408bc55c6554ced2296613f0f9a299c5082dccbc7b8381eaf8")
}

func TestRecipeBookQuotedNamesParity(t *testing.T) {
	checkRecipeRecipients(t, []string{
		"recipe give \"BookWest glass",
		"recipe give \"BookWest\"x glass",
		"recipe give \"Book\\West\" glass",
		"recipe give \"Book\\\"West\" glass",
		"recipe give 'Book\\'East' glass",
		"recipe give \"Book\\\\West\" glass",
		"recipe give @z glass",
		"recipe give @s[ glass",
		"recipe give @a[name= glass",
		"recipe give @a[name=\"BookWest\"] glass",
		"recipe give BookWest! glass",
		"recipe give BookEast] glass",
		"recipe give + glass",
		"recipe give @p[limit=2] glass",
		"recipe give @e[type=player,limit=1] glass",
		"recipe give @s[gamemode=!survival] glass",
		"recipe give \"12345678901234🚪\" glass",
		"recipe give \"123456789012345🚪\" glass",
		"recipe give \"1234567890123456\" glass",
	}, "d1277539494b91148b18f4f8804dcc9b446b68315a3d5c6ab98c971b18ef1981")
}

// Keep both recipients in the same frozen world. Capture each private
// book delta and each feedback component in order, including the admin
// line on the other operator's connection. The two numbered player
// queries follow the issuing player's command receipt.
func checkRecipeRecipients(t *testing.T, commands []string, digest string) {
	t.Helper()
	const first, second = "BookEast", "BookWest"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": opsJSONFor(first, second)}, nil)
	defer targets.cleanup()
	var reference []string
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
			defer cancel()
			enter := func(name string) *entityReachProbe {
				c := compactSaveOpen(t, ctx, host.addr, 776, name)
				return &entityReachProbe{movingBorderDriver: &movingBorderDriver{t: t, ctx: ctx, client: c}}
			}
			a := enter(first)
			placeNoteUsePlayer(t, ctx, a.client, [3]float64{0.5, -60, 0.5})
			movingBorderReply(t, a.command("tick freeze"), "commands.tick.status.frozen")
			age := a.age()
			b := enter(second)
			placeNoteUsePlayer(t, ctx, b.client, [3]float64{4.5, -60, 0.5})
			enableInventoryClock(a)
			movingBorderReply(t, a.command("scoreboard objectives add Books dummy"), "commands.scoreboard.objectives.add.success")
			a.command("gamerule minecraft:send_command_feedback true")
			waitInventoryFrames(a, func(conformance.Packet) {})
			b.query(b.client.EntityID, func(conformance.Packet) {})
			rows := make([]string, 0, len(commands))
			for i, cmd := range commands {
				var events [2][]string
				capture := func(n int) func(conformance.Packet) {
					return func(p conformance.Packet) {
						switch p.ID {
						case server.IDPlayRecipeBookAdd, server.IDPlayRecipeBookRemove:
							count, err := protocol.NewPacketReader(p.Data).VarInt()
							if err != nil || count <= 0 {
								t.Fatalf("%s book %x", cmd, p.Data)
							}
							events[n] = append(events[n], fmt.Sprintf("%x/%d/%x", p.ID, count, sha256.Sum256(p.Data)))
						case server.IDPlaySystemChatCB:
							if compactSaveLiteralToken(p, fmt.Sprintf("roster-%d", i)) {
								return
							}
							key, _, _ := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))

							events[n] = append(events[n], fmt.Sprintf("%s/%x", key, sha256.Sum256(p.Data)))
						}
					}
				}
				if err := a.client.Command(cmd); err != nil {
					t.Fatal(err)
				}
				noteUseFence(t, ctx, a.client, fmt.Sprintf("roster-%d", i), capture(0))
				a.query(a.client.EntityID, capture(0))
				b.query(b.client.EntityID, capture(1))
				row := fmt.Sprintf("%s %v", cmd, events)
				if reference != nil && reference[i] != row {
					t.Fatalf("step %d got %s want %s", i, row, reference[i])
				}
				rows = append(rows, row)
			}
			a.expectAge(age)
			checkHiveRows(t, t.Name(), rows, digest)
			reference = rows
		})
	}
}
