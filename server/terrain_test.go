package main

import "testing"

func roughness(seed uint64, cx, cz int64) float64 {
	c := GenChunk(seed, cx, cz)
	sum := 0.0
	for i := 1; i < len(c); i++ {
		d := float64(c[i] - c[i-1])
		if d < 0 {
			d = -d
		}
		sum += d
	}
	return sum / float64(len(c))
}

func TestSeamsAndFarPrecision(t *testing.T) {
	const seed = 1234
	for _, base := range []int64{0, -5, 1 << 20, MaxChunkCoord - 2, -MaxChunkCoord} {
		a := GenChunk(seed, base, base)
		b := GenChunk(seed, base+1, base)
		c := GenChunk(seed, base, base+1)
		for i := 0; i < ChunkVerts; i++ {
			if a[i*ChunkVerts+ChunkCells] != b[i*ChunkVerts] {
				t.Fatalf("x seam mismatch at chunk %d", base)
			}
			if a[ChunkCells*ChunkVerts+i] != c[i] {
				t.Fatalf("z seam mismatch at chunk %d", base)
			}
		}
		r := roughness(seed, base, base)
		t.Logf("chunk %d: roughness %.2f", base, r)
		if r < 0.5 || r > 200 {
			t.Fatalf("terrain degenerate at chunk %d: roughness %.2f", base, r)
		}
	}
}
