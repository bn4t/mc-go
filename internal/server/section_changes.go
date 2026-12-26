package server

// sectionChanges accumulates the packed X/Z/Y coordinates in one
// section. The order is observable in Section Blocks Update. The
// measured order scans an open-addressed table backwards, with local
// position zero first. Duplicate writes keep their original placement.
type sectionChanges struct {
	slots []uint16
	count int
	zero  bool
}

func (c *sectionChanges) index(local uint16) int {
	mask := len(c.slots) - 1
	i := int(fastutilMix(int32(local))) & mask
	for c.slots[i] != 0 && c.slots[i] != local {
		i = (i + 1) & mask
	}
	return i
}

func (c *sectionChanges) has(local uint16) bool {
	if c == nil {
		return false
	}
	if local == 0 {
		return c.zero
	}
	return len(c.slots) != 0 && c.slots[c.index(local)] != 0
}

func (c *sectionChanges) add(local uint16) {
	if len(c.slots) == 0 {
		c.slots = make([]uint16, 32)
	}
	if local == 0 {
		if c.zero {
			return
		}
		c.zero = true
	} else {
		i := c.index(local)
		if c.slots[i] != 0 {
			return
		}
		c.slots[i] = local
	}
	c.count++
	if c.count <= len(c.slots)*3/4 {
		return
	}
	// Include the entry that crossed the load threshold in the scan.
	old := c.slots
	c.slots = make([]uint16, len(old)*2)
	for i := len(old) - 1; i >= 0; i-- {
		if v := old[i]; v != 0 {
			c.slots[c.index(v)] = v
		}
	}
}

// An immediate block update takes just that coordinate out of the
// batch. Keep colliding entries reachable through the same probe run.
func (c *sectionChanges) remove(local uint16) bool {
	if !c.has(local) {
		return false
	}
	c.count--
	if local == 0 {
		c.zero = false
		return true
	}
	mask := len(c.slots) - 1
	hole := c.index(local)
	for i := (hole + 1) & mask; c.slots[i] != 0; i = (i + 1) & mask {
		home := int(fastutilMix(int32(c.slots[i]))) & mask
		if (hole-home)&mask < (i-home)&mask {
			c.slots[hole] = c.slots[i]
			hole = i
		}
	}
	c.slots[hole] = 0
	return true
}

func (c *sectionChanges) positions() []uint16 {
	loc := make([]uint16, 0, c.count)
	if c.zero {
		loc = append(loc, 0)
	}
	for i := len(c.slots) - 1; i >= 0; i-- {
		if x := c.slots[i]; x != 0 {
			loc = append(loc, x)
		}
	}
	return loc
}
