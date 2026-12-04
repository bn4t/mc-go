//go:build blackbox

package blackbox

import (
	"context"
	"testing"
	"time"
)

func TestAdvancementRewardExperienceParity(t *testing.T) {
	names := []string{"AdvRewardV", "AdvRewardM"}
	tg := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(names...)}, nil)
	defer tg.cleanup()

	for _, endpoint := range []struct{ name, addr, player string }{
		{"vanilla", tg.vanilla, names[0]},
		{"mc-go", tg.mcgo, names[1]},
	} {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			c := compactSaveOpen(t, ctx, endpoint.addr, 776, endpoint.player)
			d := movingBorderDriver{t: t, ctx: ctx, client: c}
			movingBorderReply(t, d.command("scoreboard objectives add reward_xp dummy"), "commands.scoreboard.objectives.add.success")
			movingBorderReply(t, d.command("experience set @s 0 levels"), "commands.experience.set.levels.success.single")
			movingBorderReply(t, d.command("experience set @s 0 points"), "commands.experience.set.points.success.single")

			checkXP := func(transaction int32, label string, want int32) {
				t.Helper()
				tag := queryCakeParityTag(t, ctx, c, transaction, c.EntityID)
				if xp, ok := tag["XpTotal"].(int32); !ok || xp != want {
					t.Errorf("%s owner transaction %d XpTotal = %v (%T), want TAG_Int %d", label, transaction, tag["XpTotal"], tag["XpTotal"], want)
				}
			}
			checkXP(640, "initial XP", 0)

			for i, step := range []struct {
				command, reply string
				total          int32
			}{
				{"advancement grant @s only minecraft:adventure/bullseye", "grant.one.to.one.success", 50},
				{"advancement grant @s only minecraft:adventure/bullseye", "grant.one.to.one.failure", 50},
				{"advancement revoke @s only minecraft:adventure/bullseye", "revoke.one.to.one.success", 50},
				{"advancement grant @s only minecraft:adventure/bullseye bullseye", "grant.criterion.to.one.success", 100},
				{"advancement grant @s only minecraft:adventure/bullseye bullseye", "grant.criterion.to.one.failure", 100},
				{"advancement grant @s only minecraft:nether/netherite_armor", "grant.one.to.one.success", 200},
			} {
				key := "commands.advancement." + step.reply
				args := movingBorderReply(t, d.command(step.command), key)
				if len(args) == 0 || componentPlain(unwrapComponentArgument(args[len(args)-1])) != endpoint.player {
					t.Errorf("%s returned %s %v, want target %s", step.command, key, args, endpoint.player)
				}
				checkXP(641+int32(i), step.command, step.total)

				// Reset the stored value so a missed store cannot satisfy a
				// second observation with the same XP total.
				movingBorderReply(t, d.command("scoreboard players set @s reward_xp -1"), "commands.scoreboard.players.set.success.single")
				d.command("execute store result score @s reward_xp run data get entity @s XpTotal")
				score := readEndReturnInteger(t, &d, "scoreboard players get @s reward_xp", "commands.scoreboard.players.get.success")
				if score != step.total {
					t.Errorf("%s stored XpTotal %d, want %d", step.command, score, step.total)
				}
				t.Logf("%s received %s and stored XpTotal %d", step.command, key, score)
			}
		})
	}
}
