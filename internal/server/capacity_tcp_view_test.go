package server

import (
	"errors"
	"math"
	"slices"
	"sync"
	"testing"

	"mc-go/internal/protocol"
)

// Only the sender appends to want. Inspect it after all senders stop.
// Socket readers can keep reporting deliveries throughout the drain.
type capacityMovingView struct {
	radius                int
	home                  [2]int32
	want                  [][2]int32
	mu                    sync.Mutex
	centers               [][2]int32
	loaded                map[[2]int32]struct{}
	newColumns, forgotten int
}

func newCapacityMovingView(x, z int32, view int) *capacityMovingView {
	home := [2]int32{x >> 4, z >> 4}
	return &capacityMovingView{radius: view, home: home, want: [][2]int32{home}, loaded: make(map[[2]int32]struct{})}
}

func (v *capacityMovingView) moved(x, z float64) {
	c := [2]int32{int32(math.Floor(x / 16)), int32(math.Floor(z / 16))}
	if v.want[len(v.want)-1] != c {
		v.want = append(v.want, c)
	}
}

func (v *capacityMovingView) add(x, z int32) {
	v.mu.Lock()
	defer v.mu.Unlock()
	k := [2]int32{x, z}
	if _, exists := v.loaded[k]; !exists && !chunkInWindow(v.radius, int(x-v.home[0]), int(z-v.home[1])) {
		v.newColumns++
	}
	v.loaded[k] = struct{}{}
}

// A forget packet carries the packed column (Z first). Center uses
// two signed VarInts in the opposite order.
func (v *capacityMovingView) control(p protocol.Packet) error {
	r := protocol.NewPacketReader(p.Data)
	if p.ID == IDPlayForgetChunk {
		z, a := r.Int()
		x, b := r.Int()
		if a != nil || b != nil || r.Remaining() != 0 {
			return errors.New("invalid forget packet")
		}
		v.mu.Lock()
		defer v.mu.Unlock()
		k := [2]int32{x, z}
		if _, ok := v.loaded[k]; ok {
			delete(v.loaded, k)
			v.forgotten++
		}
		return nil
	}
	x, a := r.VarInt()
	z, b := r.VarInt()
	if p.ID != IDPlaySetCenterChunk || a != nil || b != nil || r.Remaining() != 0 {
		return errors.New("invalid view center")
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	k := [2]int32{x, z}
	if n := len(v.centers); n == 0 || v.centers[n-1] != k {
		v.centers = append(v.centers, k)
	}
	return nil
}

func (v *capacityMovingView) completeLocked() bool {
	if !slices.Equal(v.want, v.centers) {
		return false
	}
	if len(v.want) > 1 && (v.newColumns == 0 || v.forgotten == 0) {
		return false
	}
	center := v.want[len(v.want)-1]
	limit := v.radius + 1
	count := 0
	for x := -limit; x <= limit; x++ {
		for z := -limit; z <= limit; z++ {
			if !chunkInWindow(v.radius, x, z) {
				continue
			}
			if _, ok := v.loaded[[2]int32{center[0] + int32(x), center[1] + int32(z)}]; !ok {
				return false
			}
			count++
		}
	}
	return count == len(v.loaded)
}

func (run *capacityTCPRun) viewsDrained() bool {
	for _, c := range run.clients {
		v := c.movingView
		if v == nil {
			continue
		}
		v.mu.Lock()
		ready := v.completeLocked()
		v.mu.Unlock()
		if !ready {
			return false
		}
	}
	return true
}

func (run *capacityTCPRun) verifyMovingViews(t *testing.T) {
	total, crossed, centers, columns, forgotten, incomplete := 0, 0, 0, 0, 0, 0
	for _, c := range run.clients {
		v := c.movingView
		if v == nil {
			continue
		}
		total++
		v.mu.Lock()
		centers += max(0, len(v.centers)-1)
		columns += v.newColumns
		forgotten += v.forgotten
		if len(v.want) > 1 {
			crossed++
		}
		if !v.completeLocked() || c.x&15 == 0 && len(v.want) == 1 {
			incomplete++
			if incomplete <= 3 {
				t.Logf("%s view centers=%d expected=%d loaded=%d new=%d forgotten=%d", c.name, len(v.centers), len(v.want), len(v.loaded), v.newColumns, v.forgotten)
			}
		}
		v.mu.Unlock()
	}
	if total > 0 {
		t.Logf("movingViews=%d crossed=%d centerChanges=%d newColumns=%d forgotten=%d incompleteViews=%d", total, crossed, centers, columns, forgotten, incomplete)
		if crossed == 0 || incomplete != 0 {
			t.Error("incomplete moving views")
		}
	}
}

func TestCapacityViewReceipts(t *testing.T) {
	v := newCapacityMovingView(0, 40, 2)
	run := &capacityTCPRun{clients: []*capacityClient{{x: 0, z: 40, movingView: v}}}
	center := func(x, z int32) {
		t.Helper()
		var b protocol.Buffer
		b.VarInt(x)
		b.VarInt(z)
		if err := v.control(protocol.Packet{ID: IDPlaySetCenterChunk, Data: b.Bytes()}); err != nil {
			t.Fatal(err)
		}
	}
	forget := func(x, z int32) {
		t.Helper()
		var b protocol.Buffer
		b.Int(z)
		b.Int(x)
		if err := v.control(protocol.Packet{ID: IDPlayForgetChunk, Data: b.Bytes()}); err != nil {
			t.Fatal(err)
		}
	}
	// At radius two the complete view is seven by seven columns.
	center(0, 2)
	center(0, 2)
	for x := int32(-3); x <= 3; x++ {
		for z := int32(-1); z <= 5; z++ {
			v.add(x, z)
		}
	}
	if !run.viewsDrained() {
		t.Fatal("initial window")
	}
	v.moved(-.01, 40.5)
	v.moved(-.05, 40.7)
	if run.viewsDrained() {
		t.Fatal("missing center")
	}
	center(-1, 2)
	for z := int32(-1); z <= 5; z++ {
		v.add(-4, z)
	}
	if run.viewsDrained() {
		t.Fatal("stale columns")
	}
	for z := int32(-1); z <= 5; z++ {
		forget(3, z)
	}
	if !run.viewsDrained() || v.newColumns != 7 || v.forgotten != 7 {
		t.Fatal("west", v.newColumns, v.forgotten)
	}
	v.moved(.05, 40.5)
	center(0, 2)
	for z := int32(-1); z <= 5; z++ {
		forget(-4, z)
		if z < 5 {
			v.add(3, z)
		}
	}
	if run.viewsDrained() {
		t.Fatal("missing column")
	}
	v.add(3, 5)
	if !run.viewsDrained() || v.newColumns != 7 || v.forgotten != 14 || len(v.centers) != 3 {
		t.Fatal("return")
	}
	run.verifyMovingViews(t)
	center(-1, 2)
	center(0, 2)
	if run.viewsDrained() {
		t.Fatal("unrequested excursion")
	}
}

func TestCapacityViewFraming(t *testing.T) {
	v := newCapacityMovingView(-16, -8, 2)
	for _, p := range []protocol.Packet{
		{ID: IDPlaySetCenterChunk, Data: []byte{0}},
		{ID: IDPlaySetCenterChunk, Data: []byte{0, 0, 0}},
		{ID: IDPlayForgetChunk, Data: make([]byte, 7)},
		{ID: IDPlayForgetChunk, Data: make([]byte, 9)},
		{ID: IDPlayMovePosSB, Data: make([]byte, 2)},
	} {
		if err := v.control(p); err == nil {
			t.Fatal("accepted invalid view packet", p)
		}
	}
	if len(v.centers) != 0 || v.forgotten != 0 {
		t.Fatal("invalid frame took effect")
	}
}
