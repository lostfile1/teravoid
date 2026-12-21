package main

// Wildlife: small creatures that live in the chunks around players. The
// server moves them, so everyone sees the same animals and computers can
// sense them. They are not saved: each chunk's animals are worked out from
// the world seed whenever someone comes near, so they cost nothing while
// nobody is around.

import (
	"math"
	"math/rand"
	"time"
)

const (
	AnimalBird    = 1 // circles overhead in a flock
	AnimalFish    = 2 // swims just under the surface
	AnimalCritter = 3 // scuttles about on land, runs from players

	wildRange    = 2    // chunks around a player where animals live
	wildSense    = 24.0 // metres: how far a computer senses animals
	wildLureDist = 30.0 // metres: how far a lure reaches
	wildLureTime = 10.0 // seconds one lure() lasts
	wildScare    = 20.0 // metres: how far scare() reaches
	waterLine    = 0.0  // terrain below this is under water
	wildMaxLures = 64
)

var animalNames = map[uint8]string{AnimalBird: "bird", AnimalFish: "fish", AnimalCritter: "critter"}

type creature struct {
	kind    uint8
	x, y, z float64 // metres from the home chunk's corner
	hx, hz  float64 // the spot it lives around
	tx, tz  float64 // where it is heading
	heading float64
	state   uint8   // 0 resting, 1 moving, 2 fleeing
	wait    float64 // seconds left resting, or fleeing
	// birds: place in the flock's circle
	phase, radius, alt, lag float64
}

type wildChunk struct {
	cx, cz int64
	list   []*creature
	rng    *rand.Rand
}

type wildHeights struct {
	h    []int16
	when time.Time
}

type lure struct {
	cx, cz int64
	x, z   float64
	until  time.Time
}

// ground is the terrain height at a point given in metres from a chunk's
// corner (the point may lie outside that chunk).
func (s *server) ground(cx, cz int64, x, z float64, now time.Time) float64 {
	dx, dz := math.Floor(x/ChunkSize), math.Floor(z/ChunkSize)
	cx, cz = cx+int64(dx), cz+int64(dz)
	x, z = x-dx*ChunkSize, z-dz*ChunkSize
	if !validChunk(cx, cz) {
		return -100
	}
	k := [2]int64{cx, cz}
	e, ok := s.wildH[k]
	if !ok || now.Sub(e.when) > 5*time.Second { // terrain can be edited: look again now and then
		if len(s.wildH) > 600 {
			for old, v := range s.wildH {
				if now.Sub(v.when) > 20*time.Second {
					delete(s.wildH, old)
				}
			}
		}
		e = wildHeights{s.heights(cx, cz), now}
		s.wildH[k] = e
	}
	gx := math.Min(math.Max(x/CellSize, 0), ChunkCells-0.0001)
	gz := math.Min(math.Max(z/CellSize, 0), ChunkCells-0.0001)
	ix, iz := int(gx), int(gz)
	fx, fz := gx-float64(ix), gz-float64(iz)
	at := func(a, b int) float64 { return float64(e.h[b*ChunkVerts+a]) / HeightScale }
	top := at(ix, iz)*(1-fx) + at(ix+1, iz)*fx
	bot := at(ix, iz+1)*(1-fx) + at(ix+1, iz+1)*fx
	return top*(1-fz) + bot*fz
}

func (c *creature) fits(h float64) bool {
	switch c.kind {
	case AnimalCritter:
		return h > waterLine+0.25
	case AnimalFish:
		return h < waterLine-0.7
	}
	return true
}

// spawnWild works out which animals live in a chunk. The same seed always
// gives the same animals.
func (s *server) spawnWild(cx, cz int64, now time.Time) *wildChunk {
	rng := rand.New(rand.NewSource(int64(s.seed) ^ cx*73856093 ^ cz*19349663 ^ 0x5eed))
	w := &wildChunk{cx: cx, cz: cz, rng: rng}
	find := func(kind uint8) (float64, float64, bool) {
		probe := creature{kind: kind}
		for try := 0; try < 12; try++ {
			x, z := 4+rng.Float64()*(ChunkSize-8), 4+rng.Float64()*(ChunkSize-8)
			if probe.fits(s.ground(cx, cz, x, z, now)) {
				return x, z, true
			}
		}
		return 0, 0, false
	}
	for _, kind := range []uint8{AnimalCritter, AnimalFish} {
		for n := rng.Intn(4); n > 0; n-- {
			if x, z, ok := find(kind); ok {
				c := &creature{kind: kind, x: x, z: z, hx: x, hz: z, tx: x, tz: z, heading: rng.Float64() * 2 * math.Pi, wait: rng.Float64() * 4}
				c.y = s.ground(cx, cz, x, z, now)
				if kind == AnimalFish {
					c.y = waterLine - 0.25
				}
				w.list = append(w.list, c)
			}
		}
	}
	if rng.Intn(5) == 0 { // a flock of birds circling over this chunk
		hx, hz := 16+rng.Float64()*32, 16+rng.Float64()*32
		radius := 18 + rng.Float64()*20
		alt := math.Max(s.ground(cx, cz, hx, hz, now), waterLine) + 16 + rng.Float64()*14
		start := rng.Float64() * 2 * math.Pi
		for i, n := 0, 4+rng.Intn(4); i < n; i++ {
			w.list = append(w.list, &creature{kind: AnimalBird, hx: hx, hz: hz, radius: radius + rng.Float64()*4 - 2,
				alt: alt + rng.Float64()*3, phase: start, lag: float64(i)*0.22 + rng.Float64()*0.08, state: 1})
		}
	}
	return w
}

// refreshWild keeps animals in the chunks near players and forgets the rest.
func (s *server) refreshWild(now time.Time) {
	want := map[[2]int64]bool{}
	for _, p := range s.players {
		for dz := int64(-wildRange); dz <= wildRange; dz++ {
			for dx := int64(-wildRange); dx <= wildRange; dx++ {
				if validChunk(p.cx+dx, p.cz+dz) {
					want[[2]int64{p.cx + dx, p.cz + dz}] = true
				}
			}
		}
	}
	for k := range s.wild {
		if !want[k] {
			delete(s.wild, k)
		}
	}
	for k := range want {
		if s.wild[k] == nil {
			s.wild[k] = s.spawnWild(k[0], k[1], now)
		}
	}
	for k, l := range s.lures {
		if now.After(l.until) {
			delete(s.lures, k)
		}
	}
}

// tickWild moves every animal by dt seconds.
func (s *server) tickWild(dt float64, now time.Time) {
	for _, w := range s.wild {
		// players and lures near this chunk, in its own coordinates
		type spot struct{ x, y, z float64 }
		var people, lures []spot
		for _, p := range s.players {
			if near(p.cx, w.cx, wildRange+1) && near(p.cz, w.cz, wildRange+1) {
				people = append(people, spot{float64(p.cx-w.cx)*ChunkSize + float64(p.x), float64(p.y), float64(p.cz-w.cz)*ChunkSize + float64(p.z)})
			}
		}
		for _, l := range s.lures {
			if near(l.cx, w.cx, 1) && near(l.cz, w.cz, 1) {
				lures = append(lures, spot{float64(l.cx-w.cx)*ChunkSize + l.x, 0, float64(l.cz-w.cz)*ChunkSize + l.z})
			}
		}
		for _, c := range w.list {
			if c.kind == AnimalBird {
				c.phase += 9 / c.radius * dt
				a := c.phase - c.lag
				c.x = c.hx + math.Cos(a)*c.radius
				c.z = c.hz + math.Sin(a)*c.radius
				// keep well clear of hills in the way, without snapping up and down
				want := math.Max(c.alt, math.Max(s.ground(w.cx, w.cz, c.x, c.z, now), waterLine)+10) + math.Sin(a*3+c.lag*7)*1.5
				if c.y == 0 {
					c.y = want
				}
				c.y += (want - c.y) * math.Min(1, dt*1.5)
				c.heading = a + math.Pi/2
				continue
			}
			walk, run, scared := 2.2, 7.0, 7.0
			if c.kind == AnimalFish {
				walk, run, scared = 1.8, 5.0, 5.0
			}
			// run from the nearest player who is close
			for _, p := range people {
				dx, dz := c.x-p.x, c.z-p.z
				if d := math.Hypot(dx, dz); d < scared && math.Abs(p.y-c.y) < 6 {
					if d < 0.01 {
						dx, dz, d = 1, 0, 1
					}
					c.state, c.wait = 2, 1.5
					c.tx, c.tz = c.x+dx/d*12, c.z+dz/d*12
				}
			}
			if c.state == 2 {
				c.wait -= dt
				if c.wait <= 0 {
					c.state, c.wait = 0, 0.5+w.rng.Float64()
				}
			} else {
				lured := false
				for _, l := range lures {
					if d := math.Hypot(c.x-l.x, c.z-l.z); d < wildLureDist {
						lured = true
						if d > 2.5 {
							c.state, c.tx, c.tz = 1, l.x, l.z
						} else {
							c.state, c.wait = 0, 1
						}
					}
				}
				if !lured && c.state == 0 {
					c.wait -= dt
					if c.wait <= 0 {
						for try := 0; try < 4; try++ {
							tx, tz := c.hx+(w.rng.Float64()*2-1)*18, c.hz+(w.rng.Float64()*2-1)*18
							if c.fits(s.ground(w.cx, w.cz, tx, tz, now)) {
								c.state, c.tx, c.tz = 1, tx, tz
								break
							}
						}
						if c.state == 0 {
							c.wait = 1
						}
					}
				}
			}
			if c.state == 0 {
				continue
			}
			dx, dz := c.tx-c.x, c.tz-c.z
			d := math.Hypot(dx, dz)
			if d < 0.3 {
				if c.state == 1 {
					c.state, c.wait = 0, 1+w.rng.Float64()*4
				}
				continue
			}
			speed := walk
			if c.state == 2 {
				speed = run
			}
			step := math.Min(speed*dt, d)
			nx, nz := c.x+dx/d*step, c.z+dz/d*step
			h := s.ground(w.cx, w.cz, nx, nz, now)
			if !c.fits(h) { // the shore: go no further that way
				if c.state == 2 { // slide along it instead of standing still in front of a player
					c.tx, c.tz = c.x-dz/d*8, c.z+dx/d*8
				} else {
					c.state, c.wait = 0, 0.5+w.rng.Float64()*2
				}
				continue
			}
			c.x, c.z = nx, nz
			c.heading = math.Atan2(dz, dx)
			c.y = h
			if c.kind == AnimalFish {
				c.y = waterLine - 0.25
			}
		}
	}
}

// wildFrame is the message that tells one player where the animals near
// them are. Positions are sixteenths of a metre from each chunk's corner.
func (s *server) wildFrame(p *player, blobs map[[2]int64][]byte) []byte {
	m := newMsg(MsgCreatures)
	at := len(m.b)
	m.u8(0)
	n := 0
	for dz := int64(-wildRange); dz <= wildRange; dz++ {
		for dx := int64(-wildRange); dx <= wildRange; dx++ {
			k := [2]int64{p.cx + dx, p.cz + dz}
			w := s.wild[k]
			if w == nil || len(w.list) == 0 {
				continue
			}
			b, ok := blobs[k]
			if !ok {
				part := &wbuf{}
				part.i64(k[0])
				part.i64(k[1])
				part.u8(uint8(min(len(w.list), 255)))
				for i, c := range w.list {
					if i >= 255 {
						break
					}
					part.u8(c.kind)
					part.u16(uint16(int16(c.x * 16)))
					part.u16(uint16(int16(c.y * 16)))
					part.u16(uint16(int16(c.z * 16)))
					turn := math.Mod(c.heading, 2*math.Pi)
					if turn < 0 {
						turn += 2 * math.Pi
					}
					part.u8(uint8(turn / (2 * math.Pi) * 256))
					part.u8(c.state)
				}
				b = part.b
				blobs[k] = b
			}
			m.raw(b)
			n++
		}
	}
	m.b[at] = uint8(n)
	return m.done()
}

func (s *server) sendWild() {
	blobs := map[[2]int64][]byte{}
	for _, p := range s.players {
		p.send(s.wildFrame(p, blobs))
	}
}

// animalsNear lists what a computer can sense: how many animals are within
// wildSense metres, and the nearest one.
func (s *server) animalsNear(k objKey) (count int, nearest float64, kind uint8) {
	nearest = -1
	cd, i := s.findObj(k.cx, k.cz, k.id)
	if cd == nil {
		return
	}
	o := &cd.Objects[i]
	ox, oy, oz := float64(o.X)/4, float64(o.Y)/4, float64(o.Z)/4
	for dz := int64(-1); dz <= 1; dz++ {
		for dx := int64(-1); dx <= 1; dx++ {
			w := s.wild[[2]int64{k.cx + dx, k.cz + dz}]
			if w == nil {
				continue
			}
			for _, c := range w.list {
				d := math.Sqrt(sq(float64(dx)*ChunkSize+c.x-ox) + sq(c.y-oy) + sq(float64(dz)*ChunkSize+c.z-oz))
				if d <= wildSense {
					count++
				}
				if nearest < 0 || d < nearest {
					nearest, kind = d, c.kind
				}
			}
		}
	}
	if nearest > wildSense*4 {
		nearest, kind = -1, 0
	}
	return
}

func sq(v float64) float64 { return v * v }

// lureFrom makes land animals and fish near a computer come to it for a while.
func (s *server) lureFrom(k objKey, now time.Time) {
	cd, i := s.findObj(k.cx, k.cz, k.id)
	if cd == nil || (len(s.lures) >= wildMaxLures && s.lures[k] == nil) {
		return
	}
	o := &cd.Objects[i]
	s.lures[k] = &lure{k.cx, k.cz, float64(o.X) / 4, float64(o.Z) / 4, now.Add(wildLureTime * time.Second)}
}

// scareFrom sends the animals near a computer running, and ends its lure.
func (s *server) scareFrom(k objKey) {
	delete(s.lures, k)
	cd, i := s.findObj(k.cx, k.cz, k.id)
	if cd == nil {
		return
	}
	o := &cd.Objects[i]
	ox, oz := float64(o.X)/4, float64(o.Z)/4
	for dz := int64(-1); dz <= 1; dz++ {
		for dx := int64(-1); dx <= 1; dx++ {
			w := s.wild[[2]int64{k.cx + dx, k.cz + dz}]
			if w == nil {
				continue
			}
			for _, c := range w.list {
				if c.kind == AnimalBird {
					continue
				}
				ax, az := c.x+float64(dx)*ChunkSize-ox, c.z+float64(dz)*ChunkSize-oz
				if d := math.Hypot(ax, az); d < wildScare {
					if d < 0.01 {
						ax, az, d = 1, 0, 1
					}
					c.state, c.wait = 2, 3
					c.tx, c.tz = c.x+ax/d*20, c.z+az/d*20
				}
			}
		}
	}
}
