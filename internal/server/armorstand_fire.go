package server

// Fire changes the stand directly, without hurt feedback or immunity.
// Break the stand at half a health point or below. Only the fire
// counter changes on the first contact with a flame.
func (s *Server) burnArmorStand(e *Entity, kind string) bool {
	amount := float32(4)
	if kind != "on_fire" {
		if e.FireTicks <= 0 {
			e.FireTicks = 100
			return false
		}
		amount = .15
	} else if e.Health <= .5 {
		return false
	}
	if hp := e.Health - amount; hp > .5 {
		e.Health = hp
		e.MetaDirty = true
		return false
	}
	s.breakArmorStand(e, standEquipmentOnly)
	return true
}
