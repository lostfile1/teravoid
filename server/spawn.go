package main

// The spawn point: where new players appear and where /spawn takes you.
// It starts in the middle of chunk 0, 0 and can be moved with /setspawn.
// Kept in data/spawn.json.

import (
	"fmt"
	"log"
	"path/filepath"
	"strconv"
)

type spawnPoint struct {
	Set     bool
	Cx, Cz  int64
	X, Y, Z float32
	By      string // who set it
	loaded  bool
}

func (s *server) spawnPath() string { return filepath.Join(s.dir, "spawn.json") }

// spawnAt is where the spawn point is now. Call with s.mu held.
// It never puts anyone under the ground, even if the land there was raised
// after the spawn was set.
func (s *server) spawnAt() (cx, cz int64, x, y, z float32) {
	sp := &s.spawn
	if !sp.loaded {
		loadJSON(s.spawnPath(), sp)
		sp.loaded = true
		if !validChunk(sp.Cx, sp.Cz) || !finite(sp.X, sp.Y, sp.Z) || sp.X < 0 || sp.X > ChunkSize || sp.Z < 0 || sp.Z > ChunkSize {
			*sp = spawnPoint{loaded: true}
		}
	}
	if !sp.Set {
		ground := float32(s.vertex(ChunkCells/2, ChunkCells/2) / HeightScale)
		return 0, 0, ChunkSize / 2, ground + 1, ChunkSize / 2
	}
	cell := func(v float32) int64 { return int64(clamp(v, 0, ChunkSize-1) / (ChunkSize / ChunkCells)) }
	ground := float32(s.vertex(sp.Cx*ChunkCells+cell(sp.X), sp.Cz*ChunkCells+cell(sp.Z)) / HeightScale)
	return sp.Cx, sp.Cz, sp.X, max(clamp(sp.Y, -4096, 16384), ground), sp.Z
}

func (s *server) setSpawn(cx, cz int64, x, y, z float32, by string) {
	s.spawn = spawnPoint{Set: true, Cx: cx, Cz: cz, X: x, Y: y, Z: z, By: by, loaded: true}
	saveJSON(s.spawnPath(), &s.spawn)
	log.Printf("spawn set to chunk %d, %d by %s", cx, cz, by)
}

func (s *server) resetSpawn(by string) {
	s.spawn = spawnPoint{loaded: true}
	saveJSON(s.spawnPath(), &s.spawn)
	log.Printf("spawn put back to chunk 0, 0 by %s", by)
}

func (s *server) spawnReport() string {
	cx, cz, x, y, z := s.spawnAt()
	if !s.spawn.Set {
		return "the spawn point is where it began: the middle of chunk 0, 0"
	}
	return fmt.Sprintf("the spawn point is in chunk %d, %d at x %.0f, y %.0f, z %.0f (set by %s)", cx, cz, x, y, z, s.spawn.By)
}

// spawnConsole is "setspawn ..." typed in the server's terminal.
func (s *server) spawnConsole(args []string) string {
	switch {
	case len(args) == 1 && args[0] == "reset":
		s.resetSpawn("the console")
		return s.spawnReport()
	case len(args) == 2:
		cx, e1 := strconv.ParseInt(args[0], 10, 64)
		cz, e2 := strconv.ParseInt(args[1], 10, 64)
		if e1 != nil || e2 != nil || !validChunk(cx, cz) {
			return "that is outside the world"
		}
		y := float32(s.vertex(cx*ChunkCells+ChunkCells/2, cz*ChunkCells+ChunkCells/2)/HeightScale) + 1
		s.setSpawn(cx, cz, ChunkSize/2, y, ChunkSize/2, "the console")
		return s.spawnReport()
	}
	return "usage: setspawn <chunk x> <chunk z>, or setspawn reset   (in the game, /setspawn uses where you stand)"
}
