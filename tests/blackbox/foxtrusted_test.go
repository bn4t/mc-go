package blackbox

import (
	"bytes"
	"fmt"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Fox.FoxBreedGoal gives the newborn both feeders as trusted players.
// Place and feed both parents in a frozen world. Verify each feeder
// reference before allowing either fox to move.
func TestFoxTrustedBreedParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor("BOATA", "BOATB")}, nil)
	defer targets.cleanup()
	t.Run("vanilla", func(t *testing.T) { captureFoxTrust(t, targets.vanilla) })
	t.Run("mc-go", func(t *testing.T) { captureFoxTrust(t, targets.mcgo) })
}

func captureFoxTrust(t *testing.T, addr string) {
	t.Helper()
	a := equinePlayer(t, addr, "BOATA", 5.5, 7.5)
	b := equinePlayer(t, addr, "BOATB", 9.5, 7.5)
	capturePlayCommand(t, a, "gamerule minecraft:spawn_mobs false")
	players := [2]*conformance.PlayClient{a, b}
	var parents [2]int32
	var feeders [2][16]byte
	tx := int32(100)
	query := func(c *conformance.PlayClient, id int32, observe func(conformance.Packet)) map[string]any {
		t.Helper()
		tx++
		requestEntityDataBB(t, c, tx, id)
		return readEntityDataBB(t, t.Context(), c, tx, observe)
	}
	for i, c := range players {
		capturePlayCommand(t, c, "clear @s")
		holdBreedFood(t, c, "sweet_berries")
		feeders[i] = server.OfflineUUID(c.Username())
		x := 6.5 + float64(i)*1.5
		if err := c.Command(fmt.Sprintf("summon fox %.2f -60 9.5 {PersistenceRequired:1b}", x)); err != nil {
			t.Fatal(err)
		}
		parents[i] = waitEntityAtBB(t, c, "fox", x, -60, 9.5)
		checkAnimalLove(t, query(c, parents[i], nil), 0, nil)
	}
	for i, c := range players {
		interactEquine(t, c, parents[i])
		checkAnimalLove(t, query(c, parents[i], nil), 600, coldMotionUUIDNBT(feeders[i]))
	}
	for i, id := range parents {
		checkAnimalLove(t, query(a, id, nil), 600, coldMotionUUIDNBT(feeders[i]))
	}
	kind, _ := server.EntityTypeID("fox")
	var child int32
	var bodies [][]byte
	trace := func(pkt conformance.Packet) {
		if pkt.ID != server.IDPlaySpawnEntity && pkt.ID != server.IDPlayEntityMetadata {
			return
		}
		r := protocol.NewPacketReader(pkt.Data)
		id, err := r.VarInt()
		if err != nil {
			t.Fatal(err)
		}
		if pkt.ID == server.IDPlaySpawnEntity {
			r.UUID()
			typ, err := r.VarInt()
			if err != nil {
				t.Fatal(err)
			}
			if typ == kind && id != parents[0] && id != parents[1] {
				if child != 0 {
					t.Fatalf("extra child %d", id)
				}
				child = id
			}
		} else if id == child {
			data, _ := r.Read(r.Remaining())
			bodies = append(bodies, bytes.Clone(data))
		}
	}
	sprintBreedingWorld(t, a, trace)
	for i, id := range parents {
		data := query(a, id, trace)
		if age, ok := data["Age"].(int32); !ok || age < 5799 || age > 6000 {
			t.Fatalf("fox %d age %v after breeding, baby=%d", id, data["Age"], child)
		}
		checkAnimalLove(t, data, 0, coldMotionUUIDNBT(feeders[i]))
	}
	if child == 0 {
		t.Fatal("no newborn fox")
	}
	data := query(a, child, trace)
	if age, ok := data["Age"].(int32); !ok || age < -24000 || age > -23799 {
		t.Fatalf("newborn %d age %v", child, data["Age"])
	}
	checkAnimalLove(t, data, 0, nil)

	// Either parent can initiate breeding. The saved list determines the
	// order on the wire, and must contain each actual feeder exactly once.
	trusted, ok := data["Trusted"].(nbt.List)
	if !ok || trusted.Elem != nbt.TagIntArray || len(trusted.Items) != 2 {
		t.Fatalf("newborn Trusted=%#v", data["Trusted"])
	}
	var want protocol.Buffer
	want.Byte(9)
	want.VarInt(3)
	want.Float(10)
	want.Byte(16)
	want.VarInt(8)
	want.Bool(true)
	seen := [2]bool{}
	for slot, value := range trusted.Items {
		words, ok := value.([]int32)
		feeder := slices.IndexFunc(feeders[:], func(u [16]byte) bool { return slices.Equal(words, coldMotionUUIDNBT(u)) })
		if !ok || feeder < 0 || seen[feeder] {
			t.Fatalf("unexpected trusted list %v, feeders %x", trusted, feeders)
		}
		seen[feeder] = true
		want.Byte(byte(20 + slot))
		want.VarInt(13)
		want.Bool(true)
		want.UUID(feeders[feeder])
	}
	want.Byte(0xff)
	// The initial component packet and first dirty flush both include
	// trust. Subsequent posture changes can update a different field.
	if len(bodies) < 2 || !bytes.Equal(bodies[0], want.Bytes()) || !bytes.Equal(bodies[1], want.Bytes()) {
		t.Fatalf("newborn %d metadata %x want first two %x", child, bodies, want.Bytes())
	}
}
