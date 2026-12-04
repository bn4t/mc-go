package server

import (
	"net"
	"sync"
	"sync/atomic"

	"mc-go/internal/world"
	"mc-go/internal/worldgen"
)

// One scheduler turn can prepare one provider footprint. Only the worker
// count, coordinates and private generation batch are used outside ownership.
type joinRawTerrainWork struct {
	source    *terrainSource
	world     *world.World
	generator *worldgen.Generator
	key       [2]int // provider demand, which can be adjacent to the light column
	phase     joinPreparationStep
	index     int
	keys      [][2]int32
	workers   int
	batch     *worldgen.DetachedTerrainBatch
}

func captureJoinRawTerrain(d *dimension, key [2]int, phase joinPreparationStep, index int) *joinRawTerrainWork {
	source := d.terrain
	if d.name != dimOverworld || source == nil || !source.detachJoinFacts || source.workers <= 0 || !d.w.Provided() ||
		d.w.PeekBaseChunk(key[0], key[1]) != nil {
		return nil
	}
	source.tmu.Lock()
	var missing [][2]int32
	for _, neighbor := range around(int32(key[0]), int32(key[1]), source.prefetchRadius) {
		if source.terr[neighbor] == nil && !source.pruned[neighbor] {
			missing = append(missing, neighbor)
		}
	}
	source.tmu.Unlock()
	if len(missing) == 0 {
		return nil
	}
	batch := source.g.NewDetachedTerrainBatch(missing)
	if batch == nil {
		return nil
	}
	return &joinRawTerrainWork{source: source, world: d.w, generator: source.g,
		key: key, phase: phase, index: index, keys: missing, workers: source.workers, batch: batch}
}

// generateRawTerrain joins the bounded worker group before returning the private results.
// Cancellation can skip pending chunks and never hands unfinished work back.
func generateRawTerrain(keys [][2]int32, workerCount int, canceled *atomic.Bool, terrain func(int32, int32) *worldgen.ProtoChunk) []*worldgen.ProtoChunk {
	result := make([]*worldgen.ProtoChunk, len(keys))
	var workers sync.WaitGroup
	next := make(chan int)
	for range min(workerCount, len(keys)) {
		workers.Go(func() {
			for i := range next {
				if !canceled.Load() {
					key := keys[i]
					result[i] = terrain(key[0], key[1])
				}
			}
		})
	}
	for i := range keys {
		if canceled.Load() {
			break
		}
		next <- i
	}
	close(next)
	workers.Wait()
	return result
}

// firstJoinLightCountKey is the first dependency of ensureSkyChunkCore:
// section zero calls lightEligNow, which starts with the (-1, -1) column.
func firstJoinLightCountKey(key [2]int) [2]int {
	return [2]int{key[0] - 1, key[1] - 1}
}

func joinLightCountColdLocked(d *dimension, key [2]int) bool {
	_, warm := d.nonEmptyCnt[key]
	return d.skylight && d.sections() > 0 && !warm
}

func (s *Server) finishJoinRawTerrainOwned(job *joinPreparationJob, work *joinRawTerrainWork, result []*worldgen.ProtoChunk) (bool, error) {
	if job.live || !s.joinPreparationCurrentOwned(job) {
		return true, net.ErrClosed
	}
	d := job.plan.target.dimension
	switch work.phase {
	case joinPreparationFacts:
		if job.factIndex != work.index || job.factIndex >= len(job.plan.facts) || job.plan.facts[job.factIndex] != work.key {
			return false, nil
		}
		job.factIndex++
		if !s.joinColumnFactsWarmOwned(d, work.key) {
			work.installIfCurrentOwned(d, result)
			s.warmSectionFlags(d, work.key[0], work.key[1])
		}
	case joinPreparationLight:
		if job.factIndex != len(job.plan.facts) || job.lightIndex != work.index || job.lightIndex >= len(job.plan.light) {
			return false, nil
		}
		key := job.plan.light[job.lightIndex]
		if firstJoinLightCountKey(key) != work.key {
			return false, nil
		}
		job.lightIndex++
		d.lightMu.Lock()
		defer d.lightMu.Unlock()
		if !d.skyGen[key] {
			if joinLightCountColdLocked(d, work.key) {
				work.installIfCurrentOwned(d, result)
			}
			ensureSkyChunk(d, key[0], key[1])
		}
	}
	return false, nil
}

func (w *joinRawTerrainWork) installIfCurrentOwned(d *dimension, result []*worldgen.ProtoChunk) {
	if d.w == w.world && d.terrain == w.source && d.terrain.g == w.generator &&
		d.w.PeekBaseChunk(w.key[0], w.key[1]) == nil {
		w.installOwned(result)
	}
}

// installOwned publishes completed raw cache entries, never provided chunks.
// A demand that won during preparation keeps its entry. The ordinary provider
// still owns decoration, conversion and the world's publication.
func (w *joinRawTerrainWork) installOwned(result []*worldgen.ProtoChunk) {
	source := w.source
	source.tmu.Lock()
	defer source.tmu.Unlock()
	var keys [][2]int32
	for i, key := range w.keys {
		if result[i] != nil && source.terr[key] == nil && !source.pruned[key] {
			keys = append(keys, key)
		}
	}
	if len(keys) == 0 || !w.batch.PublishBiomes(keys) {
		return
	}
	for i, key := range w.keys {
		if result[i] != nil && source.terr[key] == nil && !source.pruned[key] {
			entry := &terrainEntry{}
			entry.once.Do(func() { entry.p = result[i] })
			source.terr[key] = entry
		}
	}
}
