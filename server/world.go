package main

// World changes: terrain brushes, placed objects, devices, gates, claims.
// Every function here expects s.mu to be held.

import (
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

func (s *server) heights(cx, cz int64) []int16 {
	if cd := s.store.Get(cx, cz); cd != nil && cd.Heights != nil {
		return cd.Heights
	}
	return GenChunk(s.seed, cx, cz)
}

func (s *server) chunkFrame(cx, cz int64) []byte {
	key := [2]int64{cx, cz}
	if b, ok := s.cache[key]; ok {
		return b
	}
	m := newMsg(MsgChunk)
	m.i64(cx)
	m.i64(cz)
	for _, v := range s.heights(cx, cz) {
		m.u16(uint16(v))
	}
	cd := s.store.Get(cx, cz)
	if cd == nil {
		for i := 0; i < 4; i++ {
			m.u64(0)
		}
		m.u16(0)
	} else {
		for _, w := range cd.NoPlants {
			m.u64(w)
		}
		m.u16(uint16(len(cd.Objects)))
		for i := range cd.Objects {
			m.obj(&cd.Objects[i])
		}
	}
	b := m.done()
	if len(s.cache) >= cacheMax {
		s.cache = map[[2]int64][]byte{}
	}
	s.cache[key] = b
	return b
}

func (s *server) canBuild(p *player, cx, cz int64) bool {
	for i := range s.claims {
		if s.claims[i].covers(cx, cz) && !s.claims[i].allows(p) && !s.can(p, "claims") {
			return false
		}
	}
	return true
}

func (s *server) saveClaims() { saveJSON(filepath.Join(s.dir, "claims.json"), s.claims) }

// claimAt returns the plot covering a chunk, or nil.
func (s *server) claimAt(cx, cz int64) *claim {
	for i := range s.claims {
		if s.claims[i].covers(cx, cz) {
			return &s.claims[i]
		}
	}
	return nil
}

func (s *server) playerNamed(who string) *player {
	who = strings.ToLower(strings.TrimPrefix(who, "#"))
	for _, o := range s.players {
		if strings.ToLower(o.nick) == who || o.tag == who || strconv.Itoa(int(o.id)) == who {
			return o
		}
	}
	return nil
}

// ---- undo ----

// An undoRec is everything one action changed. Actions made in quick
// succession (a held brush stroke, a pasted blueprint) share one record, so a
// single undo takes back the whole thing.
type undoChunk struct {
	heights  []int16
	noPlants [4]uint64
}

type undoRec struct {
	at      time.Time
	placed  []objKey
	removed []removedObj
	chunks  map[[2]int64]*undoChunk
}

type removedObj struct {
	cx, cz int64
	o      Object
}

const (
	undoDepth  = 40
	undoWindow = 400 * time.Millisecond
)

func (s *server) rec(p *player) *undoRec {
	if n := len(p.undo); n > 0 && time.Since(p.undo[n-1].at) < undoWindow {
		p.undo[n-1].at = time.Now()
		return p.undo[n-1]
	}
	r := &undoRec{at: time.Now(), chunks: map[[2]int64]*undoChunk{}}
	p.undo = append(p.undo, r)
	if len(p.undo) > undoDepth {
		p.undo = p.undo[1:]
	}
	return r
}

// snapshot remembers how a chunk's terrain looked before this record touched it.
func (r *undoRec) snapshot(k [2]int64, cd *ChunkData) {
	if _, ok := r.chunks[k]; ok || len(r.chunks) >= 64 {
		return
	}
	u := &undoChunk{noPlants: cd.NoPlants}
	if cd.Heights != nil {
		u.heights = append([]int16(nil), cd.Heights...)
	}
	r.chunks[k] = u
}

func (s *server) undo(p *player) {
	n := len(p.undo)
	if n == 0 {
		s.tell(p, "nothing to undo")
		return
	}
	r := p.undo[n-1]
	p.undo = p.undo[:n-1]
	for i := len(r.placed) - 1; i >= 0; i-- {
		if old, ok := s.removeRaw(r.placed[i].cx, r.placed[i].cz, r.placed[i].id); ok {
			s.jPiece(p.fp, p.nick, "undo", "remove", r.placed[i].cx, r.placed[i].cz, &old, nil)
		}
	}
	for _, ro := range r.removed {
		if id, ok := s.addRaw(ro.cx, ro.cz, ro.o); ok {
			back := copyObj(&ro.o)
			back.ID = id
			s.jPiece(p.fp, p.nick, "undo", "place", ro.cx, ro.cz, nil, back)
		}
	}
	for k, u := range r.chunks {
		cd := s.store.Ensure(k[0], k[1])
		was, will := cd.Heights, u.heights
		if was == nil && will != nil {
			was = GenChunk(s.seed, k[0], k[1])
		} else if will == nil && was != nil {
			will = GenChunk(s.seed, k[0], k[1])
		}
		for i := range was {
			if was[i] != will[i] {
				s.jCell(p.fp, p.nick, "undo", k[0], k[1], i, was[i])
			}
		}
		if cd.NoPlants != u.noPlants {
			s.jPlants(p.fp, p.nick, "undo", k[0], k[1], cd.NoPlants)
		}
		cd.Heights = u.heights
		cd.NoPlants = u.noPlants
		delete(s.cache, k)
		b := s.chunkFrame(k[0], k[1])
		s.eachNear(k[0], k[1], func(o *player) { o.send(b) })
	}
	s.tell(p, "undone")
}

// ---- terrain brush ----

func (s *server) vertex(gx, gz int64) float64 {
	cx, cz := gx>>5, gz>>5
	if cd := s.store.Get(cx, cz); cd != nil && cd.Heights != nil {
		return float64(cd.Heights[(gz&31)*ChunkVerts+(gx&31)])
	}
	return math.Round(HeightAt(s.seed, gx, gz) * HeightScale)
}

// plantBrush clears (or regrows) the plants in every 4 m cell near a point.
// Plants themselves are never stored; only this mask is.
func (s *server) plantBrush(p *player, cx, cz int64, x, z float32, clear bool, radius float64) {
	r := s.rec(p)
	const cell = 4.0
	const perChunk = 16
	ccx := cx*perChunk + int64(math.Floor(float64(x)/cell)) // centre cell, global
	ccz := cz*perChunk + int64(math.Floor(float64(z)/cell))
	fx := float64(x)/cell - math.Floor(float64(x)/cell) // centre inside its cell
	fz := float64(z)/cell - math.Floor(float64(z)/cell)
	rc := int64(math.Ceil(radius/cell)) + 1
	touched := map[[2]int64]bool{}
	for gz := ccz - rc; gz <= ccz+rc; gz++ {
		for gx := ccx - rc; gx <= ccx+rc; gx++ {
			dx := (float64(gx-ccx) + 0.5 - fx) * cell
			dz := (float64(gz-ccz) + 0.5 - fz) * cell
			if math.Hypot(dx, dz) > radius+cell*0.5 {
				continue
			}
			kx, kz := gx>>4, gz>>4
			if !validChunk(kx, kz) {
				continue
			}
			bit := uint((gz&15)*perChunk + (gx & 15))
			cd := s.store.Get(kx, kz)
			has := cd != nil && cd.NoPlants[bit>>6]&(1<<(bit&63)) != 0
			if has == clear {
				continue
			}
			cd = s.store.Ensure(kx, kz)
			r.snapshot([2]int64{kx, kz}, cd)
			s.jPlants(p.fp, p.nick, "", kx, kz, cd.NoPlants)
			if clear {
				cd.NoPlants[bit>>6] |= 1 << (bit & 63)
			} else {
				cd.NoPlants[bit>>6] &^= 1 << (bit & 63)
			}
			touched[[2]int64{kx, kz}] = true
		}
	}
	for k := range touched {
		delete(s.cache, k)
		b := s.chunkFrame(k[0], k[1])
		s.eachNear(k[0], k[1], func(o *player) { o.send(b) })
	}
}

// brush modes: 1 raise, 2 lower, 3 flatten, 4 smooth, 5 clear plants, 6 regrow plants
func (s *server) brush(p *player, cx, cz int64, x, z float32, mode uint8, radius, strength float64) {
	radius = math.Max(1, math.Min(24, radius))
	if mode == 5 || mode == 6 {
		s.plantBrush(p, cx, cz, x, z, mode == 5, radius)
		return
	}
	strength = math.Max(0.05, math.Min(4, strength))
	// The centre vertex is found in whole numbers; only the small leftover
	// (how far the brush is from that vertex) is a fraction. Nothing here ever
	// holds a large coordinate in a float, so brushes are exact at any distance.
	rx, rz := math.Round(float64(x)/CellSize), math.Round(float64(z)/CellSize)
	offX, offZ := float64(x)/CellSize-rx, float64(z)/CellSize-rz
	ccx, ccz := cx*ChunkCells+int64(rx), cz*ChunkCells+int64(rz)
	rg := int64(math.Ceil(radius / CellSize))
	target := s.vertex(ccx, ccz)

	type change struct {
		gx, gz int64
		h      int16
	}
	var changes []change
	for gz := ccz - rg; gz <= ccz+rg; gz++ {
		for gx := ccx - rg; gx <= ccx+rg; gx++ {
			// distances are taken relative to the centre vertex so they stay small and exact
			dx := (float64(gx-ccx) - offX) * CellSize
			dz := (float64(gz-ccz) - offZ) * CellSize
			d := math.Hypot(dx, dz)
			if d >= radius {
				continue
			}
			w := 1 - d/radius
			w = w * w * (3 - 2*w)
			h := s.vertex(gx, gz)
			switch mode {
			case 1:
				h += strength * HeightScale * w
			case 2:
				h -= strength * HeightScale * w
			case 3:
				h += (target - h) * math.Min(1, w*strength)
			case 4:
				avg := (s.vertex(gx-1, gz) + s.vertex(gx+1, gz) + s.vertex(gx, gz-1) + s.vertex(gx, gz+1)) / 4
				h += (avg - h) * math.Min(1, w*strength)
			default:
				return
			}
			h = math.Max(-32000, math.Min(32000, math.Round(h)))
			changes = append(changes, change{gx, gz, int16(h)})
		}
	}

	touched := map[[2]int64]bool{}
	r := s.rec(p)
	if len(changes) > 0 {
		s.award(p, "sculptor")
	}
	for _, c := range changes {
		// a vertex on a chunk edge belongs to both neighbours: write every copy
		xs := [][2]int64{{c.gx >> 5, c.gx & 31}}
		if c.gx&31 == 0 {
			xs = append(xs, [2]int64{c.gx>>5 - 1, ChunkCells})
		}
		zs := [][2]int64{{c.gz >> 5, c.gz & 31}}
		if c.gz&31 == 0 {
			zs = append(zs, [2]int64{c.gz>>5 - 1, ChunkCells})
		}
		for _, xc := range xs {
			for _, zc := range zs {
				if !validChunk(xc[0], zc[0]) {
					continue
				}
				cd := s.store.Ensure(xc[0], zc[0])
				r.snapshot([2]int64{xc[0], zc[0]}, cd)
				if cd.Heights == nil {
					cd.Heights = GenChunk(s.seed, xc[0], zc[0])
				}
				if at := int(zc[1]*ChunkVerts + xc[1]); cd.Heights[at] != c.h {
					s.jCell(p.fp, p.nick, "", xc[0], zc[0], at, cd.Heights[at])
				}
				cd.Heights[zc[1]*ChunkVerts+xc[1]] = c.h
				touched[[2]int64{xc[0], zc[0]}] = true
			}
		}
	}
	for k := range touched {
		delete(s.cache, k)
		b := s.chunkFrame(k[0], k[1])
		s.eachNear(k[0], k[1], func(o *player) { o.send(b) })
	}
}

// ---- objects ----

func (s *server) findObj(cx, cz int64, id uint32) (*ChunkData, int) {
	cd := s.store.Get(cx, cz)
	if cd == nil {
		return nil, -1
	}
	for i := range cd.Objects {
		if cd.Objects[i].ID == id {
			return cd, i
		}
	}
	return nil, -1
}

func (s *server) objChanged(cx, cz int64, o *Object) {
	s.store.Ensure(cx, cz) // marks the region dirty
	delete(s.cache, [2]int64{cx, cz})
	m := newMsg(MsgObjAdd)
	m.i64(cx)
	m.i64(cz)
	m.obj(o)
	b := m.done()
	s.eachNear(cx, cz, func(p *player) { p.send(b) })
}

// A gate's text is "name>target", optionally followed by "@channel": then the
// gate only works while that logic channel is on, so a switch or a computer
// can open and close it.
func gateNames(text string) (name, target string) {
	text, _, _ = strings.Cut(text, "@")
	a, b, _ := strings.Cut(text, ">")
	return strings.ToLower(strings.TrimSpace(a)), strings.ToLower(strings.TrimSpace(b))
}

// gateServer: a target that starts with // is another server ("//host" or
// "//host:port"). far says it is one; addr is "" if the address is not usable.
func gateServer(target string) (addr string, far bool) {
	if !strings.HasPrefix(target, "//") {
		return "", false
	}
	addr = strings.TrimSuffix(strings.TrimPrefix(target, "//"), "/")
	if addr == "" || len(addr) > 80 || strings.HasPrefix(addr, "-") || strings.HasPrefix(addr, ".") {
		return "", true
	}
	for _, r := range addr {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == ':' || r == '[' || r == ']') {
			return "", true
		}
	}
	return addr, true
}

func gateChannel(text string) (uint16, bool) {
	_, c, ok := strings.Cut(text, "@")
	n, err := strconv.Atoi(strings.TrimSpace(c))
	if !ok || err != nil || n < 0 || n > 0xFFFF {
		return 0, false
	}
	return uint16(n), true
}

func (s *server) saveGates() { saveJSON(filepath.Join(s.dir, "gates.json"), s.gates) }

// register hooks a device into the running world (timers tick, gates get a name).
func (s *server) register(cx, cz int64, o *Object, persist bool) {
	k := objKey{cx, cz, o.ID}
	switch o.Kind {
	case KindTimer:
		sec, _ := strconv.ParseFloat(strings.TrimSpace(o.Text), 64)
		if !(sec >= 0.1) {
			sec = 1
		}
		sec = math.Min(sec, 3600)
		p := time.Duration(sec * float64(time.Second))
		s.timers[k] = &timerDev{ch: o.Ch, period: p, next: time.Now().Add(p)}
	case KindDisplay:
		s.displays[k] = strings.ToLower(strings.TrimSpace(o.Text))
	case KindCamera:
		s.cameras[k] = &camera{strings.ToLower(strings.TrimSpace(o.Text)), float32(o.X) / 4, float32(o.Y) / 4, float32(o.Z) / 4, map[uint32]string{}}
	case KindSpeaker:
		if name := strings.ToLower(strings.TrimSpace(o.Text)); name != "" {
			s.speakers[name] = k
		}
	case KindAnd, KindOr, KindNot, KindDelay:
		s.logic[k] = newLogicGate(o)
	case KindRadio:
		s.radioRegister(k, o)
	case KindPlate, KindTripwire:
		hx, hz := float32(o.SX)/4, float32(o.SZ)/4 // half size in metres
		if o.Rot&1 == 1 {
			hx, hz = hz, hx
		}
		x, y, z := float32(o.X)/4, float32(o.Y)/4, float32(o.Z)/4
		top := y + float32(o.SY)/2
		if o.Kind == KindPlate {
			top += 1.5 // someone standing on it
		}
		s.sensors[k] = sensor{o.Ch, x - hx - 0.3, x + hx + 0.3, y - 0.5, top, z - hz - 0.3, z + hz + 0.3}
	case KindGate:
		if !persist {
			return
		}
		s.unregisterGate(k)
		if name, _ := gateNames(o.Text); name != "" {
			if _, taken := s.gates[name]; !taken {
				s.gates[name] = gateLoc{cx, cz, o.ID, float32(o.X) / 4, float32(o.Y) / 4, float32(o.Z) / 4}
			}
		}
		s.saveGates()
	}
}

func (s *server) unregisterGate(k objKey) {
	for name, g := range s.gates {
		if g.Cx == k.cx && g.Cz == k.cz && g.ID == k.id {
			delete(s.gates, name)
		}
	}
}

func (s *server) unregister(cx, cz int64, o *Object) {
	k := objKey{cx, cz, o.ID}
	delete(s.timers, k)
	delete(s.displays, k)
	delete(s.sensors, k)
	delete(s.cameras, k)
	delete(s.logic, k)
	s.radioUnregister(k)
	if _, on := s.tillOn[k]; on { // a till taken away while its wire is on lets go of it
		s.tillRelease(k)
		s.saveTills()
	}
	for name, sk := range s.speakers {
		if sk == k {
			delete(s.speakers, name)
		}
	}
	if vm := s.comps[k]; vm != nil {
		vm.Kill()
		delete(s.comps, k)
	}
	if s.running[k] {
		delete(s.running, k)
		s.runDirty = true
	}
	if o.Kind == KindGate {
		s.unregisterGate(k)
		s.saveGates()
	}
}

// chunkLoaded runs when stored chunks come back from disk.
func (s *server) chunkLoaded(cx, cz int64, cd *ChunkData) {
	for i := range cd.Objects {
		s.register(cx, cz, &cd.Objects[i], false)
	}
}

// addRaw puts an object into the world with a fresh id; no permission checks.
func (s *server) addRaw(cx, cz int64, o Object) (uint32, bool) {
	cd := s.store.Ensure(cx, cz)
	if len(cd.Objects) >= maxObjectsPerChunk || chunkText(cd)+len(o.Text) > maxChunkText {
		return 0, false
	}
	cd.NextID++
	o.ID = cd.NextID
	cd.Objects = append(cd.Objects, o)
	no := &cd.Objects[len(cd.Objects)-1]
	s.register(cx, cz, no, true)
	s.objChanged(cx, cz, no)
	return o.ID, true
}

// removeRaw takes an object out of the world; no permission checks.
func (s *server) removeRaw(cx, cz int64, id uint32) (Object, bool) {
	cd, i := s.findObj(cx, cz, id)
	if cd == nil {
		return Object{}, false
	}
	old := cd.Objects[i]
	s.unregister(cx, cz, &cd.Objects[i])
	cd.Objects = append(cd.Objects[:i], cd.Objects[i+1:]...)
	s.store.Ensure(cx, cz)
	delete(s.cache, [2]int64{cx, cz})
	m := newMsg(MsgObjDel)
	m.i64(cx)
	m.i64(cz)
	m.u32(id)
	b := m.done()
	s.eachNear(cx, cz, func(o *player) { o.send(b) })
	return old, true
}

func (s *server) place(p *player, cx, cz int64, o Object) {
	if o.Kind < 1 || o.Kind > kindMax || o.Rot > 3 || o.X < 0 || o.X >= 256 || o.Z < 0 || o.Z >= 256 ||
		o.SX < 1 || o.SY < 1 || o.SZ < 1 || o.SX > 64 || o.SY > 64 || o.SZ > 64 {
		return
	}
	if !s.canBuild(p, cx, cz) {
		s.tell(p, "this area is protected")
		return
	}
	o.Owner = p.fp
	o.Text = cleanText(o.Text, maxTextLen, true)
	id, ok := s.addRaw(cx, cz, o)
	if !ok {
		s.tell(p, "this chunk is full")
		return
	}
	r := s.rec(p)
	r.placed = append(r.placed, objKey{cx, cz, id})
	o.ID = id
	s.jPiece(p.fp, p.nick, "", "place", cx, cz, nil, &o)
	p.placed++
	s.award(p, "builder")
	if p.placed >= 100 {
		s.award(p, "architect")
	}
	if p.placed >= 1000 {
		s.award(p, "metropolis")
	}
}

func (s *server) remove(p *player, cx, cz int64, id uint32) {
	if cd, _ := s.findObj(cx, cz, id); cd == nil {
		return
	}
	if !s.canBuild(p, cx, cz) {
		s.tell(p, "this area is protected")
		return
	}
	if old, ok := s.removeRaw(cx, cz, id); ok {
		r := s.rec(p)
		r.removed = append(r.removed, removedObj{cx, cz, old})
		s.jPiece(p.fp, p.nick, "", "remove", cx, cz, &old, nil)
	}
}

func (s *server) use(p *player, cx, cz int64, id uint32) {
	cd, i := s.findObj(cx, cz, id)
	if cd == nil || !near(cx, p.cx, 1) || !near(cz, p.cz, 1) {
		return
	}
	o := &cd.Objects[i]
	switch o.Kind {
	case KindSwitch:
		if o.Ch == 0 {
			s.tell(p, "this switch is not wired to anything yet (tool 8 is the wire tool)")
			return
		}
		if s.channels[o.Ch] != 0 {
			s.setChannel(o.Ch, 0)
		} else {
			s.setChannel(o.Ch, 1)
		}
	case KindDoor, KindSlider:
		// Opened and closed by hand. A door moves with its channel, so one
		// that is not wired to anything is given a channel of its own first;
		// a wired door flips its channel, which keeps its switch in step.
		if o.Ch == 0 {
			defer s.watch(p, objKey{cx, cz, id})()
			s.moveToChannel(cx, cz, o, s.freshChannel())
		}
		if s.channels[o.Ch] != 0 {
			s.setChannel(o.Ch, 0)
		} else {
			s.setChannel(o.Ch, 1)
		}
	case KindTill:
		s.tillUse(p, objKey{cx, cz, id}, o)
	case KindVendor:
		s.vendUse(p, objKey{cx, cz, id}, o)
	case KindGate:
		if ch, locked := gateChannel(o.Text); locked && s.channels[ch] == 0 {
			s.tell(p, "this gate is closed")
			return
		}
		_, target := gateNames(o.Text)
		if addr, far := gateServer(target); far {
			if addr == "" {
				s.tell(p, "this gate's server address is not one: it should look like //play.example.org or //203.0.113.5:4790")
				return
			}
			m := newMsg(MsgGoto) // the game asks the player before going anywhere
			m.str(addr)
			p.send(m.done())
			return
		}
		g, ok := s.gates[target]
		if target == "" || !ok {
			s.tell(p, "this gate leads nowhere yet")
			return
		}
		s.moveTo(p, g.Cx, g.Cz, g.X, g.Y, g.Z, 0)
	}
}

// wrapWords breaks a line into lines of at most so many characters, at spaces.
func wrapWords(text string, cols int) string {
	var lines []string
	line := ""
	for _, w := range strings.Fields(text) {
		for len(w) > cols { // a word longer than a line is cut
			if line != "" {
				lines, line = append(lines, line), ""
			}
			lines, w = append(lines, w[:cols]), w[cols:]
		}
		switch {
		case line == "":
			line = w
		case len(line)+1+len(w) <= cols:
			line += " " + w
		default:
			lines, line = append(lines, line), w
		}
	}
	if line != "" {
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func (s *server) setText(p *player, cx, cz int64, id uint32, action uint8, text string) {
	defer s.watch(p, objKey{cx, cz, id})()
	cd, i := s.findObj(cx, cz, id)
	if cd == nil {
		return
	}
	if !s.canBuild(p, cx, cz) {
		s.tell(p, "this area is protected")
		return
	}
	o := &cd.Objects[i]
	k := objKey{cx, cz, id}
	switch o.Kind {
	case KindComputer, KindGate, KindTimer, KindDisplay, KindTerminal, KindLift, KindPiston, KindSign, KindCamera, KindSpeaker, KindDelay, KindDisk, KindTill, KindRadio, KindVendor:
	default:
		return
	}
	if action != 2 {
		text = cleanText(text, maxTextLen, true)
		if chunkText(cd)-len(o.Text)+len(text) > maxChunkText {
			s.tell(p, "there is too much program text in this chunk; put this computer a little further away")
			return
		}
		if (o.Kind == KindComputer || o.Kind == KindTill || o.Kind == KindVendor) && o.Text != text {
			o.Coder = p.fp // whoever writes the program, or sets the price, is the one whose money it handles
		}
		o.Text = text
		switch o.Kind {
		case KindTill:
			price, label, secs := tillSpec(text)
			switch {
			case strings.TrimSpace(text) == "":
			case price <= 0:
				s.tell(p, "saved, but the first line has to be the price, a whole number like 25")
			case s.ecoReady():
				what := ""
				if label != "" {
					what = " for '" + label + "'"
				}
				wired := ""
				if o.Ch == 0 {
					wired = " Now wire it to what it should switch (wire tool: 8)"
				}
				s.tell(p, fmt.Sprintf("this till asks %s%s, pays you, and switches its wire on for %g seconds.%s", s.money(price), what, secs, wired))
			default:
				s.tell(p, "saved, but the economy is switched off on this server, so the till will not take money")
			}
		case KindVendor:
			if strings.TrimSpace(text) == "" {
			} else if problem := s.vendProblem(o); problem != "" {
				s.tell(p, "saved, but "+problem)
			} else if price, _, kind, arg := vendSpec(text); s.ecoReady() {
				s.tell(p, fmt.Sprintf("this vendor asks %s, pays you, and gives the buyer: %s %s", s.money(price), kind, arg))
			} else {
				s.tell(p, "saved, but the economy is switched off on this server, so the vendor will not take money")
			}
		case KindRadio:
			if f := radioFreq(text); f != "" && len(s.radios[f]) >= radioMaxPerFreq && s.radioAt[k] != f {
				s.tell(p, fmt.Sprintf("the frequency %s already has %d radios on this server, which is the most; pick another", f, radioMaxPerFreq))
			} else if f != "" {
				s.tell(p, "tuned to "+f+". Computers within 16 m send on it with radio(\"hello\") and hear it with recv() or event()")
			}
		}
		if o.Kind == KindDisk && diskName(text) != "" {
			s.award(p, "librarian")
		}
		if o.Kind == KindDisk && text != "" && diskName(text) == "" {
			s.tell(p, "saved, but no computer can load it yet: start the disk with a line like   -- module: mylib")
		}
		if o.Kind != KindComputer {
			delete(s.timers, k)
			delete(s.logic, k)
			delete(s.cameras, k)
			for name, sk := range s.speakers {
				if sk == k {
					delete(s.speakers, name)
				}
			}
			s.register(cx, cz, o, true)
			if o.Kind == KindDisplay {
				s.showOnDisplay(k, nil)
			}
		}
		s.objChanged(cx, cz, o)
	}
	if o.Kind == KindComputer && action == 0 {
		// saving without running still checks the program, so a slip shows at once
		err := checkLua(o.Text)
		switch {
		case s.comps[k] != nil && err != nil:
			s.tell(p, "saved, but the new text has a mistake ("+err.Error()+"). The program that is running is the old one")
		case s.comps[k] == nil && err != nil:
			b := screenMsg(k, false, wrapWords("! "+err.Error(), vmScreenCols), nil, vmScreenCols)
			s.eachNear(cx, cz, func(q *player) { q.send(b) })
		case s.comps[k] == nil:
			b := screenMsg(k, false, "", nil, vmScreenCols)
			s.eachNear(cx, cz, func(q *player) { q.send(b) })
		}
	}
	if o.Kind != KindComputer || action == 0 {
		return
	}
	if vm := s.comps[k]; vm != nil {
		vm.Kill()
		delete(s.comps, k)
	}
	delete(s.running, k)
	s.runDirty = true
	show := func(running bool, text string) {
		b := screenMsg(k, running, text, nil, vmScreenCols)
		s.eachNear(cx, cz, func(q *player) { q.send(b) })
	}
	if action == 2 {
		show(false, "")
		return
	}
	if len(s.comps) >= maxComputers {
		show(false, "! too many computers running on this server")
		return
	}
	vm, err := NewMachine(o.Text, &compHost{s: s, key: k})
	if err != nil {
		show(false, wrapWords("! "+err.Error(), vmScreenCols))
		return
	}
	s.comps[k] = vm
	s.running[k] = true
	vm.Start()
	show(true, "")
	s.award(p, "hello")
}

// showOnDisplay sends a display the current screen of the computer it names
// (to one player, or to everyone nearby when p is nil).
func (s *server) showOnDisplay(dk objKey, p *player) {
	vm := s.names[s.displays[dk]]
	b := screenMsg(dk, false, "", nil, vmScreenCols)
	if vm != nil && !vm.Done() {
		text, gfx, _ := vm.Screen()
		vm.MarkDirty() // we only peeked; the regular broadcast must still see the change
		b = screenMsg(dk, true, text, gfx, vm.Cols())
	}
	if p != nil {
		p.send(b)
		return
	}
	s.eachNear(dk.cx, dk.cz, func(o *player) { o.send(b) })
}

// input delivers a line a player typed at a terminal (or directly at a
// computer) to the program, which reads it with recv().
func (s *server) input(p *player, cx, cz int64, id uint32, text string) {
	cd, i := s.findObj(cx, cz, id)
	if cd == nil {
		return
	}
	o := &cd.Objects[i]
	var vm Machine
	switch o.Kind {
	case KindComputer:
		vm = s.comps[objKey{cx, cz, id}]
	case KindTerminal:
		vm = s.names[strings.ToLower(strings.TrimSpace(o.Text))]
	default:
		return
	}
	if vm == nil || vm.Done() {
		s.tell(p, "nothing is listening: no running computer is connected to this")
		return
	}
	who := p.nick + "#" + p.tag
	// single keys from someone sitting at the terminal go to the keyboard, not the inbox
	if name, ok := strings.CutPrefix(text, "keyup:"); ok {
		if name == "*" {
			vm.ReleaseKeys(who)
		} else {
			vm.Key(who, strings.ToLower(cleanText(name, 16, false)), false)
		}
		return
	}
	if name, ok := strings.CutPrefix(text, "key:"); ok {
		vm.Key(who, strings.ToLower(cleanText(name, 16, false)), true)
		return
	}
	vm.Deliver(who, cleanText(text, vmMsgMax, false))
}

// moveTo puts a player somewhere and tells their client why.
// why: 0 gate, 1 command, 2 moved too fast (put back).
func (s *server) moveTo(p *player, cx, cz int64, x, y, z float32, why uint8) {
	if why != 2 { // a gate or /tp (2 is the server putting someone back where they were)
		s.breakJourney(p, cx, cz)
	}
	p.cx, p.cz, p.x, p.y, p.z = cx, cz, x, y, z
	p.lastMove = time.Now()
	m := newMsg(MsgTeleport)
	m.i64(cx)
	m.i64(cz)
	m.f32(x)
	m.f32(y)
	m.f32(z)
	m.u8(why)
	p.send(m.done())
}

// A sensor turns its channel on while a player is inside its box.
type sensor struct {
	ch                     uint16
	x0, x1, y0, y1, z0, z1 float32 // metres from the chunk corner
}

// A camera tells one computer who is near it. The computer receives
// "enter:name#tag" and "leave:name#tag" messages from "camera".
type camera struct {
	target  string
	x, y, z float32
	inside  map[uint32]string // player id -> name#tag currently in view
}

const cameraRange = 12.0 // metres

func (s *server) checkCameras() {
	for k, cam := range s.cameras {
		vm := s.names[cam.target]
		if vm == nil || vm.Done() {
			if len(cam.inside) > 0 {
				cam.inside = map[uint32]string{}
			}
			continue
		}
		now := map[uint32]string{}
		for id, p := range s.players {
			if !near(p.cx, k.cx, 1) || !near(p.cz, k.cz, 1) {
				continue
			}
			dx := float64(float32(p.cx-k.cx)*ChunkSize + p.x - cam.x)
			dz := float64(float32(p.cz-k.cz)*ChunkSize + p.z - cam.z)
			dy := float64(p.y - cam.y)
			if dx*dx+dy*dy+dz*dz < cameraRange*cameraRange {
				now[id] = p.nick + "#" + p.tag
			}
		}
		for id, who := range now {
			if _, was := cam.inside[id]; !was {
				vm.Deliver("camera", "enter:"+who)
			}
		}
		for id, who := range cam.inside {
			if _, still := now[id]; !still {
				vm.Deliver("camera", "leave:"+who)
			}
		}
		cam.inside = now
	}
}

// checkSensors runs a few times a second. A channel shared by several
// sensors is on if any of them is triggered.
func (s *server) checkSensors() {
	s.checkCameras()
	if len(s.sensors) == 0 {
		return
	}
	want := map[uint16]bool{}
	for k, sn := range s.sensors {
		on := false
		for _, p := range s.players {
			if !near(p.cx, k.cx, 1) || !near(p.cz, k.cz, 1) {
				continue
			}
			x := float32(p.cx-k.cx)*ChunkSize + p.x
			z := float32(p.cz-k.cz)*ChunkSize + p.z
			if x > sn.x0 && x < sn.x1 && z > sn.z0 && z < sn.z1 && p.y > sn.y0 && p.y < sn.y1 {
				on = true
				break
			}
		}
		want[sn.ch] = want[sn.ch] || on
	}
	for ch, on := range want {
		if on {
			s.setChannel(ch, 1)
		} else {
			s.setChannel(ch, 0)
		}
	}
}

// ---- chat commands handled by the server ----

func (s *server) command(p *player, text string) {
	f := strings.Fields(text)
	if s.exploreCommand(p, f[0]) {
		return
	}
	if f[0] == "/mail" {
		s.mailCommand(p, f, text)
		return
	}
	switch f[0] {
	case "/balance", "/bal":
		f[0] = "/money"
		fallthrough
	case "/money", "/pay", "/accept", "/decline":
		s.moneyCommand(p, f, text)
		return
	case "/jobs", "/job":
		s.jobCommand(p, f, text)
		return
	case "/radio":
		s.radioCommand(p, f, text)
		return
	case "/friends", "/friend":
		s.friendCommand(p, f)
		return
	case "/party", "/p":
		s.partyCommand(p, f, text)
		return
	case "/motd", "/rules":
		s.noticeCommand(p, f, text)
		return
	case "/builds":
		s.buildsCommand(p, f)
		return
	case "/key":
		s.tell(p, "your key: "+p.fp)
		s.tell(p, "a server's owner makes you an admin for good by writing its first 16 characters ("+p.fp[:16]+") after  owner =  in server.conf")
		return
	}
	switch f[0] {
	case "/tp":
		if !s.allowTP && !s.can(p, "*") {
			s.tell(p, "teleporting is turned off on this server")
			return
		}
		if !s.allowed(p, "tp") {
			return
		}
		if len(f) != 3 {
			s.tell(p, "usage: /tp <chunk x> <chunk z>")
			return
		}
		tx, e1 := strconv.ParseInt(f[1], 10, 64)
		tz, e2 := strconv.ParseInt(f[2], 10, 64)
		if e1 != nil || e2 != nil || !validChunk(tx, tz) {
			s.tell(p, "that is outside the world")
			return
		}
		y := float32(s.vertex(tx*ChunkCells+16, tz*ChunkCells+16) / HeightScale)
		s.moveTo(p, tx, tz, ChunkSize/2, y, ChunkSize/2, 1)
	case "/spawn":
		cx, cz, x, y, z := s.spawnAt()
		s.moveTo(p, cx, cz, x, y, z, 1)
	case "/setspawn":
		if !s.allowed(p, "setspawn") {
			return
		}
		switch {
		case len(f) == 1:
			s.setSpawn(p.cx, p.cz, clamp(p.x, 0, ChunkSize), p.y, clamp(p.z, 0, ChunkSize), p.nick+"#"+p.tag)
			s.tell(p, "new players now appear right here, and /spawn brings everyone here.   /setspawn reset puts it back")
		case f[1] == "reset":
			s.resetSpawn(p.nick + "#" + p.tag)
			s.tell(p, s.spawnReport())
		default:
			s.tell(p, "usage: /setspawn (where you stand), or /setspawn reset")
		}
	case "/who":
		var names []string
		for _, o := range s.players {
			names = append(names, o.nick+"#"+o.tag+" (id "+strconv.Itoa(int(o.id))+")")
		}
		s.tell(p, strings.Join(names, ", "))
	case "/gates":
		var names []string
		for n := range s.gates {
			names = append(names, n)
		}
		s.tell(p, "gates: "+strings.Join(names, ", "))
	case "/claim", "/protect": // a plot only you, and the people you trust, can build in
		if !s.allowed(p, "claim") {
			return
		}
		over := s.can(p, "claims")
		r := int64(1)
		if len(f) > 1 {
			n, _ := strconv.Atoi(f[1])
			r = int64(max(0, min(64, n)))
		}
		mine := 0
		for i := range s.claims {
			c := &s.claims[i]
			if c.Owner == p.fp {
				mine++
			}
			// two plots overlap when their middles are closer than their sizes added together
			if near(p.cx, c.Cx, c.R+r) && near(p.cz, c.Cz, c.R+r) && c.Owner != p.fp && !over {
				s.tell(p, "too close to "+c.Name+"'s plot; move further away or ask for a smaller size")
				return
			}
		}
		if !over && r > s.claimSize {
			s.tell(p, "the largest plot here is /claim "+strconv.Itoa(int(s.claimSize)))
			return
		}
		if !over && mine >= s.claimMax {
			s.tell(p, "you already have "+strconv.Itoa(mine)+" plots, the most allowed here; /unclaim one first")
			return
		}
		cost := s.plotCost(r)
		if over {
			cost = 0
		}
		if cost > 0 {
			if problem := s.transfer(p.fp, ecoBank, cost, "a plot"); problem != "" {
				s.tell(p, "a plot that size costs "+s.money(cost)+" here. "+problem)
				return
			}
		}
		s.claims = append(s.claims, claim{Cx: p.cx, Cz: p.cz, R: r, Owner: p.fp, Name: p.nick, Paid: cost})
		s.saveClaims()
		s.award(p, "landowner")
		side := strconv.Itoa(int(2*r + 1))
		paid := ""
		if cost > 0 {
			paid = " It cost " + s.money(cost) + "; half comes back if you /unclaim it."
		}
		s.tell(p, "this is now your plot: "+side+" x "+side+" chunks around you. /trust <name> lets a friend build here."+paid)
	case "/unclaim", "/unprotect":
		kept := s.claims[:0]
		n := 0
		for _, c := range s.claims {
			if c.covers(p.cx, p.cz) && (s.can(p, "claims") || c.Owner == p.fp) {
				n++
				if back := c.Paid / 2; back > 0 && s.ecoReady() { // to whoever paid for it, whoever removes it
					s.acct(c.Owner, "")
					if s.transfer(ecoBank, c.Owner, back, "a plot given up") == "" {
						s.note(c.Owner, "your plot was given up: "+s.money(back)+" came back")
					}
				}
				continue
			}
			kept = append(kept, c)
		}
		s.claims = kept
		s.saveClaims()
		s.tell(p, "removed "+strconv.Itoa(n)+" plot(s) here")
	case "/trust", "/untrust":
		c := s.claimAt(p.cx, p.cz)
		if c == nil || (c.Owner != p.fp && !s.can(p, "claims")) {
			s.tell(p, "stand in a plot you own first")
			return
		}
		if len(f) < 2 {
			s.tell(p, "usage: "+f[0]+" <player name, tag or id>")
			return
		}
		if f[0] == "/trust" && strings.EqualFold(f[1], "party") { // everyone in your party, at once
			pt := s.partyOf(p.fp)
			if pt == nil {
				s.tell(p, "you are not in a party (/party invite <name> starts one)")
				return
			}
			if c.Trusted == nil {
				c.Trusted = map[string]string{}
			}
			var names []string
			for fp := range pt.members {
				if o := s.online(fp); o != nil && fp != c.Owner {
					c.Trusted[fp] = o.nick
					names = append(names, o.nick)
					if o != p {
						s.tell(o, p.nick+" has let your party build in their plot")
					}
				}
			}
			sort.Strings(names)
			s.tell(p, "your party can now build in this plot: "+strings.Join(names, ", ")+".   /untrust <name> takes one off again")
			return
		}
		if f[0] == "/trust" {
			o := s.playerNamed(f[1])
			if o == nil {
				s.tell(p, "nobody called "+f[1]+" is online (they need to be here so their key can be recorded)")
				return
			}
			if c.Trusted == nil {
				c.Trusted = map[string]string{}
			}
			c.Trusted[o.fp] = o.nick
			s.tell(p, o.nick+" can now build in this plot")
			s.tell(o, p.nick+" has let you build in their plot")
		} else {
			removed := false
			for fp, name := range c.Trusted {
				if strings.EqualFold(name, f[1]) {
					delete(c.Trusted, fp)
					removed = true
				}
			}
			if o := s.playerNamed(f[1]); o != nil {
				if _, ok := c.Trusted[o.fp]; ok {
					delete(c.Trusted, o.fp)
					removed = true
				}
			}
			if removed {
				s.tell(p, f[1]+" can no longer build in this plot")
			} else {
				s.tell(p, f[1]+" was not on this plot's list")
			}
		}
		s.saveClaims()
	case "/plot":
		c := s.claimAt(p.cx, p.cz)
		if c == nil {
			s.tell(p, "nobody has claimed this spot; /claim makes it yours")
			return
		}
		names := make([]string, 0, len(c.Trusted))
		for _, n := range c.Trusted {
			names = append(names, n)
		}
		sort.Strings(names)
		who := "nobody else"
		if len(names) > 0 {
			who = strings.Join(names, ", ")
		}
		side := strconv.Itoa(int(2*c.R + 1))
		s.tell(p, c.Name+"'s plot, "+side+" x "+side+" chunks. Also allowed to build: "+who)
	case "/kick", "/clearavatar":
		if !s.allowed(p, f[0][1:]) {
			return
		}
		if len(f) < 2 {
			s.tell(p, "usage: "+f[0]+" <player id>   (/who lists them)")
			return
		}
		id, _ := strconv.Atoi(f[1])
		if o := s.players[uint32(id)]; o != nil {
			if s.outranks(o.fp, p) {
				s.tell(p, o.nick+"'s rank ("+s.rankName(o.fp)+") may do more than yours")
				return
			}
			if f[0] == "/kick" {
				o.close()
			} else {
				s.setAvatar(o, 0, [32]byte{})
			}
		}
	case "/ban", "/banip", "/unban", "/bans", "/whitelist":
		need := "ban"
		if f[0] == "/whitelist" {
			need = "whitelist"
		}
		if !s.allowed(p, need) {
			return
		}
		if (f[0] == "/ban" || f[0] == "/banip") && len(f) > 1 {
			if w, problem := s.find(f[1]); problem == "" && s.outranks(w.fp, p) {
				s.tell(p, w.nick+"'s rank ("+s.rankName(w.fp)+") may do more than yours")
				return
			}
		}
		lines, _ := s.accessCmd(f[0][1:], f[1:], p.nick+"#"+p.tag)
		for _, l := range lines {
			s.tell(p, l)
		}
	case "/inspect": // who changed what around here
		if !s.allowed(p, "inspect") {
			return
		}
		metres := 6.0
		if len(f) > 1 {
			if v, err := strconv.ParseFloat(f[1], 64); err == nil {
				metres = math.Max(1, math.Min(64, v))
			}
		}
		s.inspect(p, metres)
	case "/rollback": // undo one player's changes
		if !s.allowed(p, "rollback") {
			return
		}
		s.rollbackCmd(f[1:], p, func(line string) { s.tell(p, line) })
	case "/rank", "/ranks", "/perms":
		args := f[1:]
		if f[0] == "/perms" {
			args = []string{"perms"}
		}
		for _, l := range s.rankCmd(args, p) {
			s.tell(p, l)
		}
	default:
		s.tell(p, "server commands: /spawn, /tp <chunk x> <chunk z>, /who, /gates, /claim [size], /unclaim, /trust <name>, /untrust <name>, /plot, /protect [chunks], /unprotect, /kick <id>, /clearavatar <id>")
		s.tell(p, "exploring: /achievements, /landmarks, /journey      letters: /mail, /mail <name#tag> <message>")
		s.tell(p, "ranks: /rank shows yours and the others, /perms what a rank can be allowed")
		if s.ecoReady() {
			s.tell(p, "friends: /friend add <name>, /friends, /friend go <name>.   parties: /party invite <name>, /p <text> talks to your party, /trust party")
			s.tell(p, "radio: /radio <text> speaks on a radio you stand by.   map: M")
			s.tell(p, "jobs: /jobs lists paid work; /job post <reward> <what you want done> posts some; /job shows the rest")
			s.tell(p, "money: /money (yours, and how it is earned), /pay <name#tag> <amount>, /money log, /money top, /builds buy <name>")
		}
		s.tell(p, "this server: /motd, /rules, /key      shared builds: /builds, /bp share <name>, /bp get <name>")
		if s.can(p, "inspect") || s.can(p, "rollback") {
			s.tell(p, "griefing: /inspect [metres] shows who changed what around you; /rollback <name#tag> <30m|6h|2d> [near] undoes one player's changes")
		}
		if s.can(p, "setspawn") {
			s.tell(p, "spawn: /setspawn makes where you stand the place new players appear; /setspawn reset")
		}
		if s.can(p, "ban") || s.can(p, "whitelist") {
			s.tell(p, "admin: /ban <who> [reason], /banip <who>, /unban <who>, /bans, /whitelist on|off|add <who>|remove <who>|list")
		}
	}
}

func (s *server) setAvatar(p *player, kind uint8, hash [32]byte) {
	p.avKind, p.avHash = kind, hash
	s.savePlayer(p)
	m := newMsg(MsgAvatarInfo)
	m.u32(p.id)
	m.u8(kind)
	m.raw(hash[:])
	s.broadcast(m.done())
}

// ---------- wires ----------
//
// A wire is two pieces sharing a channel. Devices (switches, lamps, doors...)
// sit on one channel each. A logic gate has an output channel and a list of
// input channels. A computer has up to maxPorts channels wired to it, which
// its program reads with ports().

const (
	maxPorts    = 16
	maxGateIns  = 8
	firstWireCh = 1000 // channels handed out by the wire tool start here
)

func usesChannel(kind uint8) bool {
	switch kind {
	case KindSwitch, KindLamp, KindTimer, KindDoor, KindSlider, KindLift, KindPiston, KindPlate, KindTripwire, KindTill:
		return true
	}
	return false
}

func isLogic(kind uint8) bool { return kind >= KindAnd && kind <= KindDelay }

var kindNames = map[uint8]string{KindSwitch: "switch", KindLamp: "lamp", KindTimer: "timer", KindDoor: "door",
	KindSlider: "sliding door", KindLift: "lift", KindPiston: "piston", KindPlate: "pressure plate",
	KindTripwire: "tripwire", KindComputer: "computer", KindAnd: "AND gate", KindOr: "OR gate",
	KindNot: "NOT gate", KindDelay: "delay", KindTill: "till"}

// freshChannel hands out a channel nobody has been given by a wire before.
func (s *server) freshChannel() uint16 {
	if s.nextCh < firstWireCh || s.nextCh == 0xFFFF {
		s.nextCh = firstWireCh
	}
	ch := s.nextCh
	s.nextCh++
	saveJSON(filepath.Join(s.dir, "wires.json"), s.nextCh)
	return ch
}

// moveToChannel puts a device (or a gate's output) on another channel and
// tells everyone nearby.
func (s *server) moveToChannel(cx, cz int64, o *Object, ch uint16) {
	if o.Ch == ch {
		return
	}
	k := objKey{cx, cz, o.ID}
	o.Ch = ch
	delete(s.timers, k)
	delete(s.sensors, k)
	delete(s.logic, k)
	s.register(cx, cz, o, true)
	s.objChanged(cx, cz, o)
}

// portsChanged is called after a computer's wires or a gate's inputs change.
func (s *server) portsChanged(cx, cz int64, o *Object) {
	if isLogic(o.Kind) {
		s.logic[objKey{cx, cz, o.ID}] = newLogicGate(o)
	}
	s.objChanged(cx, cz, o)
}

func hasPort(o *Object, ch uint16) int {
	for i, c := range o.Ports {
		if c == ch {
			return i
		}
	}
	return -1
}

// setCh is the manual way: put a device or a gate's output on a channel by
// number (0 unwires it), or add or drop one of a computer's wires (0 drops
// them all).
func (s *server) setCh(p *player, cx, cz int64, id uint32, ch uint16) {
	defer s.watch(p, objKey{cx, cz, id})()
	cd, i := s.findObj(cx, cz, id)
	if cd == nil {
		return
	}
	if !s.canBuild(p, cx, cz) {
		s.tell(p, "this area is protected")
		return
	}
	o := &cd.Objects[i]
	switch {
	case usesChannel(o.Kind):
		s.moveToChannel(cx, cz, o, ch)
		if ch == 0 {
			s.tell(p, fmt.Sprintf("the %s is no longer wired to anything", kindNames[o.Kind]))
		} else {
			s.tell(p, fmt.Sprintf("the %s is now on channel %d", kindNames[o.Kind], ch))
		}
	case isLogic(o.Kind):
		if ch == 0 {
			o.Ports = nil
			s.portsChanged(cx, cz, o)
			s.moveToChannel(cx, cz, o, 0)
			s.tell(p, fmt.Sprintf("the %s's wires are cut", kindNames[o.Kind]))
		} else {
			s.moveToChannel(cx, cz, o, ch)
			s.tell(p, fmt.Sprintf("the %s now puts its result on channel %d", kindNames[o.Kind], ch))
		}
	case o.Kind == KindComputer:
		switch at := hasPort(o, ch); {
		case ch == 0:
			o.Ports = nil
			s.tell(p, "the computer's wires are cut")
		case at >= 0:
			o.Ports = append(o.Ports[:at:at], o.Ports[at+1:]...)
			s.tell(p, fmt.Sprintf("channel %d is no longer wired to the computer", ch))
		case len(o.Ports) >= maxPorts:
			s.tell(p, fmt.Sprintf("a computer can have %d wires", maxPorts))
			return
		default:
			o.Ports = append(o.Ports, ch)
			s.tell(p, fmt.Sprintf("channel %d is wired to the computer: ports()[%d] in its program", ch, len(o.Ports)))
		}
		s.objChanged(cx, cz, o)
	}
}

// wire joins two pieces, in the order they were clicked. Between plain
// devices the order does not matter: the second takes the first one's
// channel (a fresh one if neither has any). Into a logic gate it does:
// the first piece becomes one of the gate's inputs, and a gate clicked first
// sends its result to the second piece.
func (s *server) wire(p *player, acx, acz int64, aid uint32, bcx, bcz int64, bid uint32) {
	defer s.watch(p, objKey{acx, acz, aid}, objKey{bcx, bcz, bid})()
	acd, ai := s.findObj(acx, acz, aid)
	bcd, bi := s.findObj(bcx, bcz, bid)
	if acd == nil || bcd == nil {
		return
	}
	if !s.canBuild(p, acx, acz) || !s.canBuild(p, bcx, bcz) {
		s.tell(p, "this area is protected")
		return
	}
	a, b := &acd.Objects[ai], &bcd.Objects[bi]
	same := acx == bcx && acz == bcz && aid == bid
	aDev, bDev := usesChannel(a.Kind), usesChannel(b.Kind)
	aGate, bGate := isLogic(a.Kind), isLogic(b.Kind)
	aComp, bComp := a.Kind == KindComputer, b.Kind == KindComputer
	if same && !aGate { // only a gate can be wired to itself (a NOT gate then blinks)
		return
	}
	// channel gives a device or a gate's output a channel if it has none.
	channel := func(cx, cz int64, o *Object) uint16 {
		if o.Ch == 0 {
			s.moveToChannel(cx, cz, o, s.freshChannel())
		}
		return o.Ch
	}
	addPort := func(cx, cz int64, comp *Object, ch uint16) (int, bool) {
		at := hasPort(comp, ch)
		if at < 0 {
			if len(comp.Ports) >= maxPorts {
				s.tell(p, fmt.Sprintf("a computer can have %d wires", maxPorts))
				return 0, false
			}
			comp.Ports = append(comp.Ports, ch)
			at = len(comp.Ports) - 1
			s.objChanged(cx, cz, comp)
		}
		return at + 1, true
	}
	switch {
	case bGate && (aDev || aGate || aComp): // into a gate: a becomes an input
		single := b.Kind == KindNot || b.Kind == KindDelay
		if !single && len(b.Ports) >= maxGateIns {
			s.tell(p, fmt.Sprintf("an %s can have %d inputs", kindNames[b.Kind], maxGateIns))
			return
		}
		var ch uint16
		if aComp { // the computer drives the gate: a fresh channel its program sets with out()
			ch = s.freshChannel()
			if _, ok := addPort(acx, acz, a, ch); !ok {
				return
			}
		} else {
			ch = channel(acx, acz, a)
		}
		if single {
			b.Ports = []uint16{ch}
		} else if hasPort(b, ch) < 0 {
			b.Ports = append(b.Ports, ch)
		}
		s.portsChanged(bcx, bcz, b)
		what := "an input of"
		if single {
			what = "the input of"
		}
		if aComp {
			s.tell(p, fmt.Sprintf("wired: channel %d is %s the %s; the computer sets it with out(ports()[%d], 1)", ch, what, kindNames[b.Kind], hasPort(a, ch)+1))
			s.award(p, "wired")
			s.award(p, "logician")
		} else {
			s.tell(p, fmt.Sprintf("wired: the %s (channel %d) is %s the %s", kindNames[a.Kind], ch, what, kindNames[b.Kind]))
			s.award(p, "wired")
			s.award(p, "logician")
		}
	case aGate && bDev: // out of a gate: the device follows the gate's result
		ch := a.Ch
		if ch == 0 {
			ch = b.Ch
		}
		if ch == 0 {
			ch = s.freshChannel()
		}
		s.moveToChannel(acx, acz, a, ch)
		s.moveToChannel(bcx, bcz, b, ch)
		s.tell(p, fmt.Sprintf("wired: the %s's result goes to the %s on channel %d", kindNames[a.Kind], kindNames[b.Kind], ch))
		s.award(p, "wired")
		s.award(p, "logician")
	case aGate && bComp:
		ch := channel(acx, acz, a)
		if n, ok := addPort(bcx, bcz, b, ch); ok {
			s.tell(p, fmt.Sprintf("wired: the %s's result is channel %d, which is ports()[%d] in the computer's program", kindNames[a.Kind], ch, n))
			s.award(p, "wired")
			s.award(p, "logician")
		}
	case aDev && bDev:
		ch := a.Ch
		if ch == 0 {
			ch = b.Ch
		}
		if ch == 0 {
			ch = s.freshChannel()
		}
		s.moveToChannel(acx, acz, a, ch)
		s.moveToChannel(bcx, bcz, b, ch)
		s.tell(p, fmt.Sprintf("wired: the %s and the %s are on channel %d", kindNames[a.Kind], kindNames[b.Kind], ch))
		s.award(p, "wired")
	case aDev && bComp, bDev && aComp:
		dev, comp := a, b
		dcx, dcz, ccx, ccz := acx, acz, bcx, bcz
		if !aDev {
			dev, comp = b, a
			dcx, dcz, ccx, ccz = bcx, bcz, acx, acz
		}
		if hasPort(comp, dev.Ch) < 0 && len(comp.Ports) >= maxPorts {
			s.tell(p, fmt.Sprintf("a computer can have %d wires", maxPorts))
			return
		}
		ch := channel(dcx, dcz, dev)
		if n, ok := addPort(ccx, ccz, comp, ch); ok {
			s.tell(p, fmt.Sprintf("wired: the %s is on channel %d, which is ports()[%d] in the computer's program", kindNames[dev.Kind], ch, n))
			s.award(p, "wired")
		}
	case aComp && bComp:
		s.tell(p, "computers talk to each other with name(), send() and recv(), not wires")
	default:
		s.tell(p, "wires join switches, lamps, timers, doors, lifts, pistons, plates, tripwires, tills, logic gates and computers")
	}
}

// ---------- logic gates ----------

type logicGate struct {
	kind  uint8
	out   uint16
	ins   []uint16
	delay time.Duration
	last  float32 // what it last put on its output
	has   bool    // false until it has written once
	seen  float32 // delay: the input value last looked at
	due   []pendingOut
}

type pendingOut struct {
	at time.Time
	v  float32
}

func newLogicGate(o *Object) *logicGate {
	g := &logicGate{kind: o.Kind, out: o.Ch, ins: append([]uint16(nil), o.Ports...), seen: -1}
	if o.Kind == KindDelay {
		sec, _ := strconv.ParseFloat(strings.TrimSpace(o.Text), 64)
		if !(sec >= 0.05) {
			sec = 1
		}
		g.delay = time.Duration(math.Min(sec, 3600) * float64(time.Second))
	}
	return g
}

// tickLogic works every gate's result out from the channels as they stand,
// then applies them all, so each gate takes one tick (a twentieth of a
// second) and loops of gates behave the same way every time.
func (s *server) tickLogic(now time.Time) {
	if len(s.logic) == 0 {
		return
	}
	type write struct {
		ch uint16
		v  float32
	}
	var writes []write
	on := func(ch uint16) bool { return s.channels[ch] != 0 }
	for _, g := range s.logic {
		if g.out == 0 {
			continue
		}
		var v float32
		switch g.kind {
		case KindAnd:
			if len(g.ins) > 0 {
				v = 1
			}
			for _, in := range g.ins {
				if !on(in) {
					v = 0
				}
			}
		case KindOr:
			for _, in := range g.ins {
				if on(in) {
					v = 1
				}
			}
		case KindNot:
			if len(g.ins) == 0 || !on(g.ins[0]) {
				v = 1
			}
		case KindDelay:
			var in float32
			if len(g.ins) > 0 && on(g.ins[0]) {
				in = 1
			}
			if in != g.seen {
				g.seen = in
				if len(g.due) < 64 {
					g.due = append(g.due, pendingOut{now.Add(g.delay), in})
				}
			}
			v = g.last
			for len(g.due) > 0 && !now.Before(g.due[0].at) {
				v = g.due[0].v
				g.due = g.due[1:]
			}
		}
		if !g.has || v != g.last {
			g.has, g.last = true, v
			writes = append(writes, write{g.out, v})
		}
	}
	for _, w := range writes {
		s.setChannel(w.ch, w.v)
	}
}

// ---------- disks ----------

const diskReach = 16.0 // metres between a computer and a disk it can load from

var diskHeader = regexp.MustCompile(`^\s*--+\s*module:?\s+([A-Za-z0-9_.-]{1,32})\s*(\r?\n|$)`)

// diskName is the module a disk holds: its first line says "-- module: name".
func diskName(text string) string {
	if m := diskHeader.FindStringSubmatch(text); m != nil {
		return m[1]
	}
	return ""
}

// maxChunkText keeps a chunk small enough to send in one message however
// many computers are packed into it.
const maxChunkText = 512 << 10

func chunkText(cd *ChunkData) int {
	n := 0
	for i := range cd.Objects {
		n += len(cd.Objects[i].Text)
	}
	return n
}
