package main

import "math"

// World geometry. Positions are never stored as one big float: a position is
// an integer chunk coordinate plus a small float offset inside that chunk, so
// precision is identical at the origin and at the far edge, 4.6e18 metres away.
const (
	ChunkCells    = 32                    // terrain cells per chunk side
	ChunkVerts    = ChunkCells + 1        // height samples per chunk side (edges shared)
	CellSize      = 2.0                   // metres per cell
	ChunkSize     = ChunkCells * CellSize // 64 m
	HeightScale   = 16                    // int16 height units per metre
	MaxChunkCoord = int64(1) << 56        // world spans +-2^56 chunks per axis: 2^63 m across, the most that whole-number metre coordinates can hold in 64 bits
)

type octave struct {
	shift uint    // lattice cell = 1<<shift grid points
	amp   float64 // metres
}

var octaves = []octave{
	{12, 260}, // 16 km continents
	{9, 140},  // 1 km hills
	{7, 45},   // 256 m
	{5, 12},   // 64 m
	{3, 2.5},  // 16 m detail
}

func hash2(seed uint64, oct int, x, z int64) uint64 {
	h := seed ^ (uint64(oct)+1)*0x9E3779B97F4A7C15
	h ^= uint64(x) * 0xBF58476D1CE4E5B9
	h = (h ^ h>>31) * 0x94D049BB133111EB
	h ^= uint64(z) * 0xD6E8FEB86659FD93
	h = (h ^ h>>29) * 0xBF58476D1CE4E5B9
	return h ^ h>>32
}

func grad(seed uint64, oct int, lx, lz int64, dx, dz float64) float64 {
	a := float64(hash2(seed, oct, lx, lz)&0xFFFF) * (2 * math.Pi / 65536)
	s, c := math.Sincos(a)
	return c*dx + s*dz
}

func fade(t float64) float64 { return t * t * t * (t*(t*6-15) + 10) }

// perlin samples gradient noise at an integer grid point. The lattice cell is
// found with integer shifts and the fraction from the low bits, so there is
// no floating-point error no matter how large gx/gz are.
func perlin(seed uint64, oct int, gx, gz int64, shift uint) float64 {
	size := int64(1) << shift
	lx, lz := gx>>shift, gz>>shift
	fx := float64(gx&(size-1)) / float64(size)
	fz := float64(gz&(size-1)) / float64(size)
	n00 := grad(seed, oct, lx, lz, fx, fz)
	n10 := grad(seed, oct, lx+1, lz, fx-1, fz)
	n01 := grad(seed, oct, lx, lz+1, fx, fz-1)
	n11 := grad(seed, oct, lx+1, lz+1, fx-1, fz-1)
	u, v := fade(fx), fade(fz)
	a := n00 + (n10-n00)*u
	b := n01 + (n11-n01)*u
	return a + (b-a)*v
}

// HeightAt returns terrain height in metres at a global grid point.
func HeightAt(seed uint64, gx, gz int64) float64 {
	h := 0.0
	for i, o := range octaves {
		h += o.amp * perlin(seed, i, gx, gz, o.shift)
	}
	return h
}

// GenChunk returns ChunkVerts*ChunkVerts heights (row-major, z then x) in
// 1/HeightScale metre units.
func GenChunk(seed uint64, cx, cz int64) []int16 {
	out := make([]int16, ChunkVerts*ChunkVerts)
	bx, bz := cx*ChunkCells, cz*ChunkCells
	for z := 0; z < ChunkVerts; z++ {
		for x := 0; x < ChunkVerts; x++ {
			h := math.Round(HeightAt(seed, bx+int64(x), bz+int64(z)) * HeightScale)
			out[z*ChunkVerts+x] = int16(math.Max(-32768, math.Min(32767, h)))
		}
	}
	return out
}

func validChunk(cx, cz int64) bool {
	return cx >= -MaxChunkCoord && cx < MaxChunkCoord && cz >= -MaxChunkCoord && cz < MaxChunkCoord
}
