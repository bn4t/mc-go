//go:build blackbox

package blackbox

import "testing"

// Check the oversized recipe inputs against a retained stone stack.
// A rejected command must not change that slot. TestCraftRecipeParity
// uses the admitted quantities in the actual table.
func TestRecipeIngredientLimitsParity(t *testing.T) {
	checkItemPatchCases(t, []patchCaseBB{
		{"milk_bucket", "0196080000", `{count: 1, id: "minecraft:milk_bucket"}`},
	}, []patchErrorBB{
		{"milk_bucket 3", "arguments.item.overstacked", []any{map[string]any{"": "minecraft:milk_bucket"}, map[string]any{"": int32(1)}}},
		{"stone_pickaxe[damage=80] 2", "arguments.item.overstacked", []any{map[string]any{"": "minecraft:stone_pickaxe"}, map[string]any{"": int32(1)}}},
	})
}
