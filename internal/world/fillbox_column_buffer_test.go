package world

import "testing"

func TestFillBoxColumnBufferOwnershipAndStop(t *testing.T) {
	w := New(nil, 1)
	t.Cleanup(w.Stop)
	s := w.shards[0]

	var out [4]Block
	w.FillBox(Pos{}, Pos{Y: len(out) - 1}, out[:])
	if cap(s.columnBuffer) != len(out) {
		t.Fatal("completed FillBox did not release its shard buffer")
	}

	first := s.takeColumnBuffer(4)
	second := s.takeColumnBuffer(4)
	if &first[0] == &second[0] {
		t.Fatal("concurrent results share a backing array")
	}
	s.returnColumnBuffer(first)
	reused := s.takeColumnBuffer(4)
	if &first[0] != &reused[0] {
		t.Fatal("released buffer was not reused")
	}
	s.returnColumnBuffer(s.takeColumnBuffer(maxColumnBufferBlocks + 1))
	if cap(s.columnBuffer) != 0 {
		t.Fatal("oversized buffer was retained")
	}

	s.returnColumnBuffer(second)
	w.Stop()
	if cap(s.columnBuffer) != 0 {
		t.Fatal("stopped world retained an idle buffer")
	}
	s.returnColumnBuffer(reused)
	if cap(s.columnBuffer) != 0 {
		t.Fatal("late return refilled a stopped shard")
	}
}
