package main

import (
	"fmt"
	"math"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newTestServer(t *testing.T) (*server, *player) {
	t.Helper()
	dir := t.TempDir()
	s := &server{
		seed: 1, dir: dir, started: time.Now(),
		players: map[uint32]*player{}, cache: map[[2]int64][]byte{},
		channels: map[uint16]float32{}, chDirty: map[uint16]struct{}{},
		comps: map[objKey]Machine{}, timers: map[objKey]*timerDev{},
		gates: map[string]gateLoc{}, logic: map[objKey]*logicGate{}, running: map[objKey]bool{},
		names: map[string]Machine{}, displays: map[objKey]string{}, sensors: map[objKey]sensor{}, cameras: map[objKey]*camera{},
		speakers: map[string]objKey{}, modData: map[string]map[string]string{},
		tillOn: map[objKey]tillRun{}, radios: map[string]map[objKey]bool{}, radioAt: map[objKey]string{}, radioSpoke: map[objKey]time.Time{},
		acc:  accessList{Bans: map[string]banEntry{}, Allowed: map[string]string{}},
		wild: map[[2]int64]*wildChunk{}, wildH: map[[2]int64]wildHeights{}, lures: map[objKey]*lure{}, wildOn: true,
	}
	s.store = NewStore(dir)
	s.store.onLoad = s.chunkLoaded
	os.MkdirAll(dir+"/players", 0o755)
	p := &player{id: 1, nick: "kat", fp: strings.Repeat("ab", 32), tag: "ababab", out: make(chan []byte, 4096), done: make(chan struct{})}
	s.players[p.id] = p
	return s, p
}

// heard returns everything the server has told the player since last asked.
func heard(p *player) string {
	var b strings.Builder
	for {
		select {
		case m := <-p.out:
			b.Write(m)
			b.WriteByte('\n')
		default:
			return b.String()
		}
	}
}

func TestWiresAndGates(t *testing.T) {
	s, p := newTestServer(t)
	add := func(kind uint8, text string) uint32 {
		t.Helper()
		before := 0
		if cd := s.store.Get(0, 0); cd != nil {
			before = len(cd.Objects)
		}
		s.place(p, 0, 0, Object{Kind: kind, X: int16(8 + 8*before), Y: 40, Z: 16, SX: 2, SY: 1, SZ: 2, Text: text})
		cd := s.store.Get(0, 0)
		if cd == nil || len(cd.Objects) != before+1 {
			t.Fatalf("piece %d was not placed: %q", kind, heard(p))
		}
		return cd.Objects[before].ID
	}
	obj := func(id uint32) *Object {
		cd, i := s.findObj(0, 0, id)
		if cd == nil {
			t.Fatalf("no object %d", id)
		}
		return &cd.Objects[i]
	}
	wire := func(a, b uint32) { s.wire(p, 0, 0, a, 0, 0, b) }
	now := time.Now()
	tick := func(d time.Duration) { now = now.Add(d); s.tickLogic(now) }
	on := func(id uint32) bool { return obj(id).Ch != 0 && s.channels[obj(id).Ch] != 0 }

	swA, swB := add(KindSwitch, ""), add(KindSwitch, "")
	and, lamp := add(KindAnd, ""), add(KindLamp, "")

	// an unwired switch does nothing and says so
	s.use(p, 0, 0, swA)
	if !strings.Contains(heard(p), "not wired") || len(s.channels) != 0 {
		t.Fatal("unwired switch should do nothing")
	}

	wire(swA, and)
	wire(swB, and)
	wire(and, lamp)
	if g := obj(and); len(g.Ports) != 2 || g.Ch == 0 || obj(lamp).Ch != g.Ch || obj(swA).Ch == obj(swB).Ch {
		t.Fatalf("AND wiring: gate %+v lamp ch %d: %q", g, obj(lamp).Ch, heard(p))
	}
	if !strings.Contains(heard(p), "an input of the AND gate") {
		t.Fatal("no confirmation of the wire")
	}
	tick(50 * time.Millisecond)
	s.use(p, 0, 0, swA)
	tick(50 * time.Millisecond)
	if on(lamp) {
		t.Fatal("AND is on with one input")
	}
	s.use(p, 0, 0, swB)
	tick(50 * time.Millisecond)
	if !on(lamp) {
		t.Fatal("AND is off with both inputs on")
	}
	s.use(p, 0, 0, swA)
	tick(50 * time.Millisecond)
	if on(lamp) {
		t.Fatal("AND stayed on")
	}

	// OR and NOT on the same two switches (A off, B on now)
	or, not := add(KindOr, ""), add(KindNot, "")
	orLamp, notLamp := add(KindLamp, ""), add(KindLamp, "")
	wire(swA, or)
	wire(swB, or)
	wire(or, orLamp)
	wire(swA, not)
	wire(not, notLamp)
	tick(50 * time.Millisecond)
	if !on(orLamp) || !on(notLamp) {
		t.Fatalf("OR %v (want on), NOT of an off switch %v (want on)", on(orLamp), on(notLamp))
	}
	s.use(p, 0, 0, swA) // A on
	s.use(p, 0, 0, swB) // B off
	tick(50 * time.Millisecond)
	if !on(orLamp) || on(notLamp) {
		t.Fatalf("OR %v (want on), NOT of an on switch %v (want off)", on(orLamp), on(notLamp))
	}
	// a NOT or delay has one input: wiring another replaces it
	wire(swB, not)
	if g := obj(not); len(g.Ports) != 1 || g.Ports[0] != obj(swB).Ch {
		t.Fatalf("NOT inputs %v", g.Ports)
	}

	// a NOT gate wired to itself blinks, one change per tick
	blink := add(KindNot, "")
	wire(blink, blink)
	var seen []bool
	for i := 0; i < 4; i++ {
		tick(50 * time.Millisecond)
		seen = append(seen, s.channels[obj(blink).Ch] != 0)
	}
	if seen[0] == seen[1] || seen[1] == seen[2] || seen[2] == seen[3] {
		t.Fatalf("self-wired NOT did not blink: %v", seen)
	}

	// delay: follows its input 0.2 s later (A is on now)
	delay, late := add(KindDelay, "0.2"), add(KindLamp, "")
	wire(swA, delay)
	wire(delay, late)
	tick(50 * time.Millisecond)
	if on(late) {
		t.Fatal("delay passed its input straight away")
	}
	tick(250 * time.Millisecond)
	if !on(late) {
		t.Fatal("delay never passed its input on")
	}
	s.use(p, 0, 0, swA)
	tick(50 * time.Millisecond)
	if !on(late) {
		t.Fatal("delay dropped at once")
	}
	tick(250 * time.Millisecond)
	if on(late) {
		t.Fatal("delay never dropped")
	}

	// computers: a gate's result becomes a port; a computer wired into a gate gets a channel to drive
	comp := add(KindComputer, "")
	wire(and, comp)
	if c := obj(comp); len(c.Ports) != 1 || c.Ports[0] != obj(and).Ch {
		t.Fatalf("computer ports %v", c.Ports)
	}
	gate2 := add(KindOr, "")
	wire(comp, gate2)
	if c, g := obj(comp), obj(gate2); len(c.Ports) != 2 || len(g.Ports) != 1 || g.Ports[0] != c.Ports[1] {
		t.Fatalf("computer into gate: computer %v gate %v", c.Ports, g.Ports)
	}
	wire(comp, comp)
	wire(comp, add(KindComputer, ""))
	if !strings.Contains(heard(p), "send() and recv()") {
		t.Fatal("computer to computer should explain messages")
	}

	// cutting a gate clears both sides; the channel command sets its result
	s.setCh(p, 0, 0, and, 0)
	if g := obj(and); g.Ch != 0 || len(g.Ports) != 0 {
		t.Fatalf("cut gate %+v", g)
	}
	s.setCh(p, 0, 0, and, 77)
	if obj(and).Ch != 77 || s.logic[objKey{0, 0, and}].out != 77 {
		t.Fatal("gate result channel not set by hand")
	}

	// removing a gate stops it
	s.remove(p, 0, 0, blink)
	if _, still := s.logic[objKey{0, 0, blink}]; still {
		t.Fatal("removed gate still ticking")
	}
}

func TestDisks(t *testing.T) {
	if diskName("-- module: utils\nreturn {}") != "utils" || diskName("--module my.lib-2\n") != "my.lib-2" ||
		diskName("local x = 1") != "" || diskName("-- module:\n") != "" || diskName("x\n-- module: late") != "" {
		t.Fatal("disk names")
	}
	s, p := newTestServer(t)
	s.place(p, 0, 0, Object{Kind: KindComputer, X: 40, Y: 40, Z: 40, SX: 2, SY: 2, SZ: 2})
	s.place(p, 0, 0, Object{Kind: KindDisk, X: 60, Y: 40, Z: 40, SX: 2, SY: 1, SZ: 2})                              // 5 m away
	s.place(p, 0, 0, Object{Kind: KindDisk, X: 200, Y: 40, Z: 40, SX: 2, SY: 1, SZ: 2})                             // 40 m away
	s.place(p, -1, 0, Object{Kind: KindDisk, X: 250, Y: 40, Z: 40, SX: 2, SY: 1, SZ: 2, Text: "-- module: west\n"}) // next chunk, 11.5 m away
	cd := s.store.Get(0, 0)
	s.setText(p, 0, 0, cd.Objects[1].ID, 0, "-- module: near\nreturn 1")
	s.setText(p, 0, 0, cd.Objects[2].ID, 0, "-- module: far\nreturn 2")
	heard(p)
	h := &compHost{s: s, key: objKey{0, 0, cd.Objects[0].ID}}
	if src, ok := h.Module("near"); !ok || !strings.Contains(src, "return 1") {
		t.Fatal("disk 5 m away not found")
	}
	if _, ok := h.Module("west"); !ok {
		t.Fatal("disk in the next chunk not found")
	}
	if _, ok := h.Module("far"); ok {
		t.Fatal("disk 40 m away was found")
	}
	if _, ok := h.Module("nothing"); ok {
		t.Fatal("found a module that does not exist")
	}
	s.setText(p, 0, 0, cd.Objects[1].ID, 0, "return 1")
	if !strings.Contains(heard(p), "-- module: mylib") {
		t.Fatal("no hint about the missing first line")
	}
}

func TestBansAndWhitelist(t *testing.T) {
	s, _ := newTestServer(t)
	s.players = map[uint32]*player{} // nobody online
	bob := strings.Repeat("0b", 32)
	eve := strings.Repeat("e5", 32)
	run := func(cmd string, args ...string) string {
		lines, ok := s.accessCmd(cmd, args, "test")
		if !ok {
			t.Fatalf("%s is not an access command", cmd)
		}
		return strings.Join(lines, "\n")
	}
	if s.admit(bob, "bob", "1.2.3.4") != "" {
		t.Fatal("open server refused someone")
	}
	// whitelist: strangers are turned away, and can then be added by name
	run("whitelist", "on")
	if r := s.admit(bob, "bob", "1.2.3.4"); !strings.Contains(r, "invite-only") || !strings.Contains(r, "bob#0b0b0b") {
		t.Fatalf("whitelist let bob in: %q", r)
	}
	if out := run("whitelist"); !strings.Contains(out, "turned away recently: bob#0b0b0b") {
		t.Fatalf("list: %s", out)
	}
	if out := run("whitelist", "add", "bob"); !strings.Contains(out, "may join") {
		t.Fatal(out)
	}
	if s.admit(bob, "bob", "1.2.3.4") != "" || s.admit(eve, "eve", "5.6.7.8") == "" {
		t.Fatal("whitelist: bob should be in, eve out")
	}
	s.rankCmd([]string{"set", "eve#e5e5e5", "admin"}, nil) // admins are always let in
	if s.admit(eve, "eve", "5.6.7.8") != "" {
		t.Fatal("admin kept out by the whitelist")
	}
	if out := run("ban", "eve#e5e5e5"); !strings.Contains(out, "admin") {
		t.Fatalf("banned an admin: %s", out)
	}
	s.rankCmd([]string{"set", "eve#e5e5e5", "player"}, nil)
	// bans
	if out := run("ban", "bob#0b0b0b", "griefing", "again"); !strings.Contains(out, "banned bob#0b0b0b") {
		t.Fatal(out)
	}
	if r := s.admit(bob, "bob", "1.2.3.4"); !strings.Contains(r, "banned") || !strings.Contains(r, "griefing again") {
		t.Fatalf("ban: %q", r)
	}
	if out := run("bans"); !strings.Contains(out, "bob#0b0b0b") || !strings.Contains(out, "griefing again") {
		t.Fatal(out)
	}
	if out := run("whitelist", "add", "bob#0b0b0b"); !strings.Contains(out, "unban") {
		t.Fatal(out)
	}
	run("whitelist", "off")
	if s.admit(bob, "bob", "1.2.3.4") == "" || s.admit(eve, "eve", "5.6.7.8") != "" {
		t.Fatal("after whitelist off: bob is still banned, eve may join")
	}
	// address bans stop a new key from the same address
	s.acc.Bans[bob] = banEntry{Nick: "bob", IP: "1.2.3.4"}
	if s.admit(strings.Repeat("77", 32), "bob2", "1.2.3.4") == "" || s.admit(strings.Repeat("77", 32), "bob2", "9.9.9.9") != "" {
		t.Fatal("address ban")
	}
	if out := run("unban", "bob#0b0b0b"); !strings.Contains(out, "may join again") {
		t.Fatal(out)
	}
	if s.admit(bob, "bob", "1.2.3.4") != "" {
		t.Fatal("unban did not work")
	}
	if out := run("ban", "nobody"); !strings.Contains(out, "nobody found") {
		t.Fatal(out)
	}
	// and it is all still there after a restart
	run("ban", "bob#0b0b0b")
	var again accessList
	if !loadJSON(s.dir+"/access.json", &again) || len(again.Bans) != 1 {
		t.Fatal("access.json not written")
	}
}

func TestWildlife(t *testing.T) {
	s, p := newTestServer(t)
	s.seed = 87
	now := time.Now()
	// find somewhere with both land and water nearby, as most coasts are
	var counts map[uint8]int
	for try := int64(0); try < 40; try++ {
		p.cx, p.cz = try*3, 0
		s.wild = map[[2]int64]*wildChunk{}
		s.refreshWild(now)
		counts = map[uint8]int{}
		for _, w := range s.wild {
			for _, c := range w.list {
				counts[c.kind]++
			}
		}
		if counts[AnimalBird] > 0 && counts[AnimalFish] > 0 && counts[AnimalCritter] > 2 {
			break
		}
	}
	t.Logf("around chunk %d,0: %d birds, %d fish, %d critters in %d chunks", p.cx, counts[AnimalBird], counts[AnimalFish], counts[AnimalCritter], len(s.wild))
	if len(s.wild) != 25 || counts[AnimalBird] == 0 || counts[AnimalFish] == 0 || counts[AnimalCritter] == 0 {
		t.Fatal("expected all three kinds of animal somewhere along 120 chunks")
	}
	// the same seed gives the same animals
	again := s.spawnWild(p.cx, p.cz, now)
	if first := s.wild[[2]int64{p.cx, p.cz}]; len(again.list) != len(first.list) {
		t.Fatal("animals differ between two visits")
	}
	// a minute of life with the player far overhead: critters stay on land, fish in water, and they do move
	p.x, p.y, p.z = 32, 500, 32
	start := map[*creature][2]float64{}
	for _, w := range s.wild {
		for _, c := range w.list {
			start[c] = [2]float64{c.x, c.z}
		}
	}
	moved := 0
	for i := 0; i < 600; i++ {
		now = now.Add(100 * time.Millisecond)
		s.tickWild(0.1, now)
	}
	for _, w := range s.wild {
		for _, c := range w.list {
			h := s.ground(w.cx, w.cz, c.x, c.z, now)
			if c.kind == AnimalCritter && h < waterLine+0.2 {
				t.Fatalf("a critter is in the water (ground %.2f)", h)
			}
			if c.kind == AnimalFish && h > waterLine-0.6 {
				t.Fatalf("a fish is on land (ground %.2f)", h)
			}
			if c.kind == AnimalBird && c.y < h+5 {
				t.Fatalf("a bird is %.1f m above the ground", c.y-h)
			}
			if math.Hypot(c.x-start[c][0], c.z-start[c][1]) > 1 {
				moved++
			}
			if c.kind != AnimalBird && math.Hypot(c.x-c.hx, c.z-c.hz) > 40 {
				t.Fatalf("an animal wandered %.0f m from home", math.Hypot(c.x-c.hx, c.z-c.hz))
			}
		}
	}
	if moved < len(start)/2 {
		t.Fatalf("only %d of %d animals moved in a minute", moved, len(start))
	}
	// a critter runs from a player who walks up to it
	var w *wildChunk
	var c *creature
	for _, cand := range s.wild {
		for _, a := range cand.list {
			if a.kind == AnimalCritter && c == nil {
				w, c = cand, a
			}
		}
	}
	p.cx, p.cz, p.x, p.y, p.z = w.cx, w.cz, float32(c.x+2), float32(c.y), float32(c.z)
	before := math.Hypot(c.x-float64(p.x), c.z-float64(p.z))
	for i := 0; i < 10; i++ {
		s.tickWild(0.1, now)
	}
	after := math.Hypot(c.x-float64(p.x), c.z-float64(p.z))
	if c.state != 2 && after <= before {
		t.Fatalf("critter did not run: %.1f m then %.1f m, state %d", before, after, c.state)
	}
	t.Logf("critter fled from %.1f m to %.1f m", before, after)

	// a computer senses animals, lures them in and scares them off
	p.y = 500
	for i := 0; i < 80; i++ { // let it calm down
		now = now.Add(100 * time.Millisecond)
		s.tickWild(0.1, now)
	}
	s.place(p, w.cx, w.cz, Object{Kind: KindComputer, X: int16(c.hx * 4), Y: int16(c.y * 4), Z: int16(c.hz * 4), SX: 2, SY: 2, SZ: 2})
	cd := s.store.Get(w.cx, w.cz)
	if cd == nil {
		t.Fatalf("computer not placed: %s", heard(p))
	}
	h := &compHost{s: s, key: objKey{w.cx, w.cz, cd.Objects[len(cd.Objects)-1].ID}}
	n, d, kind := h.Animals()
	if n < 1 || d < 0 || kind == "" {
		t.Fatalf("computer senses %d animals, nearest %.1f %q", n, d, kind)
	}
	for i := 0; i < 300; i++ {
		if i%50 == 0 {
			h.Lure()
		}
		now = now.Add(100 * time.Millisecond)
		s.tickWild(0.1, now)
	}
	lured := math.Hypot(c.x-c.hx, c.z-c.hz)
	if lured > 4 {
		t.Fatalf("the lure left the critter %.1f m away", lured)
	}
	h.Scare()
	for i := 0; i < 25; i++ {
		now = now.Add(100 * time.Millisecond)
		s.tickWild(0.1, now)
	}
	if away := math.Hypot(c.x-c.hx, c.z-c.hz); away < lured+3 {
		t.Fatalf("scare moved the critter from %.1f m to only %.1f m", lured, away)
	}
	// the message for a player has one record per animal near them
	p.cx, p.cz = w.cx, w.cz
	frame := s.wildFrame(p, map[[2]int64][]byte{})
	total, chunks := 0, 0
	for dz := int64(-wildRange); dz <= wildRange; dz++ {
		for dx := int64(-wildRange); dx <= wildRange; dx++ {
			if wc := s.wild[[2]int64{p.cx + dx, p.cz + dz}]; wc != nil && len(wc.list) > 0 {
				total += len(wc.list)
				chunks++
			}
		}
	}
	if want := 5 + 1 + chunks*17 + total*9; len(frame) != want || int(frame[5]) != chunks {
		t.Fatalf("frame is %d bytes for %d animals in %d chunks, want %d", len(frame), total, chunks, want)
	}
	// nobody around: the animals are forgotten
	s.players = map[uint32]*player{}
	s.refreshWild(now)
	if len(s.wild) != 0 {
		t.Fatal("animals kept with nobody near")
	}
}

// told returns the titles of the toasts (achievements, discoveries, notices)
// waiting for the player, and empties their queue.
func told(p *player) string { return heard(p) }

func TestLandmarks(t *testing.T) {
	s, p := newTestServer(t)
	s.seed = 87
	now := time.Now()
	// two cells in five hold a landmark, every kind turns up, and a cell always gives the same answer
	kinds := map[uint8]int{}
	total := 0
	for cz := int64(-20); cz < 20; cz++ {
		for cx := int64(-20); cx < 20; cx++ {
			lm, ok := s.landmarkIn(cx, cz, now)
			if !ok {
				continue
			}
			total++
			kinds[lm.kind]++
			if floorDiv(lm.cx, lmCell) != cx || floorDiv(lm.cz, lmCell) != cz || lm.x < 0 || lm.x >= ChunkSize || lm.z < 0 || lm.z >= ChunkSize {
				t.Fatalf("landmark of cell %d,%d lies outside it: %+v", cx, cz, lm)
			}
			if again, _ := s.landmarkIn(cx, cz, now); again != lm {
				t.Fatal("a cell gave two different landmarks")
			}
			// on dry land, all the way round its footprint, and well clear of the water
			reach := lmFootprint[lm.kind]
			for i := 0; i < 16; i++ {
				a := float64(i) * math.Pi / 8
				for _, r := range []float64{0, reach * 0.5, reach} {
					if h := s.ground(lm.cx, lm.cz, float64(lm.x)+math.Cos(a)*r, float64(lm.z)+math.Sin(a)*r, now); h < waterLine+0.5 {
						t.Fatalf("%s (kind %d) at chunk %d,%d stands in water: ground %.2f m, %.0f m from its middle", lm.name, lm.kind, lm.cx, lm.cz, h, r)
					}
				}
			}
			if lm.y < waterLine+lmDry-0.1 {
				t.Fatalf("%s has its base at %.2f m", lm.name, lm.y)
			}
			if lm.name == "" || !strings.HasPrefix(lm.name, "The ") {
				t.Fatalf("name %q", lm.name)
			}
		}
	}
	t.Logf("%d landmarks in 1600 cells, by kind: %v", total, kinds)
	if total < 30 || total > 140 || len(kinds) != 6 {
		t.Fatalf("expected landmarks to be rare (about 70 in 1600 cells) and of 6 kinds, got %d of %d kinds", total, len(kinds))
	}
	// a fresh server places every one of them in the same spot
	s2, _ := newTestServer(t)
	s2.seed = 87
	for cz := int64(-6); cz < 6; cz++ {
		for cx := int64(-6); cx < 6; cx++ {
			a, okA := s.landmarkIn(cx, cz, now)
			b, okB := s2.landmarkIn(cx, cz, now)
			if okA != okB || a != b {
				t.Fatalf("cell %d,%d differs between two servers with the same seed", cx, cz)
			}
		}
	}
	// negative cells work the same as positive ones
	if floorDiv(-1, 8) != -1 || floorDiv(-8, 8) != -1 || floorDiv(-9, 8) != -2 || floorDiv(7, 8) != 0 {
		t.Fatal("floorDiv")
	}

	// walking up to one discovers it, once
	var lm landmark
	for cz := int64(-20); cz < 20 && lm.id == ""; cz++ {
		for cx := int64(-20); cx < 20 && lm.id == ""; cx++ {
			lm, _ = s.landmarkIn(cx, cz, now)
		}
	}
	p.cx, p.cz, p.x, p.y, p.z = lm.cx, lm.cz, lm.x+100, lm.y, lm.z
	if p.x >= ChunkSize { // stand a chunk away instead
		p.cx, p.x = lm.cx+1, lm.x+100-ChunkSize
	}
	s.exploreTick(now)
	if len(p.found) != 0 {
		t.Fatal("found a landmark from 100 m away")
	}
	p.cx, p.x = lm.cx, lm.x+10
	if p.x >= ChunkSize {
		p.x = lm.x - 10
	}
	s.exploreTick(now)
	out := told(p)
	if len(p.found) != 1 || !strings.Contains(out, lm.name) || !strings.Contains(out, "Finder") || p.ach["finder"] == 0 || p.ach["arrival"] == 0 {
		t.Fatalf("discovery: found %v, achievements %v, heard %q", p.found, p.ach, out)
	}
	s.exploreTick(now)
	if strings.Contains(told(p), lm.name) {
		t.Fatal("discovered the same landmark twice")
	}
	// it is remembered across a restart
	s.savePlayer(p)
	var sp savedPlayer
	if !loadJSON(s.dir+"/players/"+p.fp+".json", &sp) || len(sp.Found) != 1 || sp.Ach["finder"] == 0 {
		t.Fatalf("not saved: %+v", sp)
	}
	// /landmarks points at the nearest one not found yet
	s.command(p, "/landmarks")
	if out := told(p); !strings.Contains(out, "landmarks found: 1") || strings.Contains(out, "to the north") || !(strings.Contains(out, "undiscovered")) {
		t.Fatalf("/landmarks: %q", out)
	}
	s.command(p, "/achievements")
	if out := told(p); !strings.Contains(out, "[x] Finder") || !strings.Contains(out, "[ ] The Long Way") {
		t.Fatalf("/achievements: %q", out)
	}
	if compass(0, -5) != "north" || compass(5, 0) != "east" || compass(0, 5) != "south" || compass(-5, -5) != "north-west" {
		t.Fatal("compass")
	}
}

func TestAchievements(t *testing.T) {
	s, p := newTestServer(t)
	s.claimSize, s.claimMax = 2, 3
	place := func(kind uint8, x int16) uint32 {
		s.place(p, 0, 0, Object{Kind: kind, X: x, Y: 40, Z: 16, SX: 2, SY: 1, SZ: 2})
		cd := s.store.Get(0, 0)
		return cd.Objects[len(cd.Objects)-1].ID
	}
	sw, lamp, gate, comp, disk := place(KindSwitch, 8), place(KindLamp, 16), place(KindNot, 24), place(KindComputer, 32), place(KindDisk, 40)
	if p.ach["builder"] == 0 || p.ach["architect"] != 0 || p.placed != 5 {
		t.Fatalf("after 5 pieces: %v", p.ach)
	}
	p.placed = 99
	place(KindBox, 48)
	if p.ach["architect"] == 0 {
		t.Fatal("100 pieces: no Architect")
	}
	s.wire(p, 0, 0, sw, 0, 0, lamp)
	if p.ach["wired"] == 0 || p.ach["logician"] != 0 {
		t.Fatalf("after a plain wire: %v", p.ach)
	}
	s.wire(p, 0, 0, sw, 0, 0, gate)
	if p.ach["logician"] == 0 {
		t.Fatal("gate wired: no Logician")
	}
	s.setText(p, 0, 0, disk, 0, "-- module: m\nreturn 1")
	s.setText(p, 0, 0, comp, 1, "print('hi')")
	s.brush(p, 0, 0, 30, 30, 1, 4, 1)
	s.command(p, "/claim")
	for _, id := range []string{"librarian", "hello", "sculptor", "landowner"} {
		if p.ach[id] == 0 {
			t.Errorf("missing %s: %v", id, p.ach)
		}
	}
	for _, vm := range s.comps {
		vm.Kill()
	}
	// places
	p.cx, p.y = 200, 600 // 12.8 km east, 600 m up
	s.exploreTick(time.Now())
	if p.ach["explorer"] != 0 {
		t.Fatal("Explorer given to someone who did not travel there from the origin")
	}
	p.journeyOK = true
	s.exploreTick(time.Now())
	if p.ach["explorer"] == 0 || p.ach["stratosphere"] == 0 || p.ach["voyager"] != 0 {
		t.Fatalf("places: %v", p.ach)
	}
	p.cx = 20000 // 1,280 km
	s.exploreTick(time.Now())
	if p.ach["voyager"] == 0 {
		t.Fatal("no Voyager at 1,280 km")
	}
	// another player right beside you
	q := &player{id: 2, nick: "bob", fp: strings.Repeat("cd", 32), tag: "cdcdcd", out: make(chan []byte, 4096), done: make(chan struct{})}
	q.cx, q.cz, q.x, q.y, q.z = p.cx, p.cz, p.x+2, p.y, p.z
	s.players[2] = q
	s.exploreTick(time.Now())
	if p.ach["company"] == 0 || q.ach["company"] == 0 {
		t.Fatal("no Company")
	}
	if !strings.Contains(heard(q), "kat#ababab earned") && !strings.Contains(heard(p), "bob#cdcdcd earned") {
		t.Log("(nobody nearby was told; fine if both earned at once)")
	}
	// earning twice does nothing
	n := len(p.ach)
	s.award(p, "company")
	s.award(p, "no-such-thing")
	if len(p.ach) != n {
		t.Fatal("award is not idempotent")
	}
}

func TestTheLongWay(t *testing.T) {
	s, p := newTestServer(t)
	now := time.Now()
	// the Spire is exactly ten years of fast flight north of the origin
	if spireMetres != 94_672_800_000 || spireCz != -1_479_262_500 || !validChunk(spireCx, spireCz) {
		t.Fatalf("spire at %d m, chunk %d", spireMetres, spireCz)
	}
	if got := time.Duration(float64(spireMetres) / fastFlight * float64(time.Second)); got != decade {
		t.Fatalf("flight time %v, decade %v", got, decade)
	}
	// even at the fastest the movement check lets anything through, the calendar rule holds
	if fastest := time.Duration(float64(spireMetres) / maxSpeed * float64(time.Second)); fastest >= decade {
		t.Fatal("expected the speed limit alone to allow slightly less than ten years")
	}
	lm, ok := s.landmarkIn(floorDiv(spireCx, lmCell), floorDiv(spireCz, lmCell), now)
	if !ok || lm.kind != LmSpire || lm.cx != spireCx || lm.cz != spireCz {
		t.Fatalf("no spire at the far point: %+v", lm)
	}
	arrive := func() string {
		p.cx, p.cz, p.x, p.z = spireCx, spireCz, 30, 30
		p.spireTold, p.lmSent = false, false
		s.exploreTick(now)
		return heard(p)
	}
	// 1. at the origin the journey is armed, and leaving on foot keeps it
	p.cx, p.cz = 0, 0
	s.exploreTick(now)
	if !p.journeyOK {
		t.Fatal("journey not armed at the origin")
	}
	p.cx, p.cz = 0, -5000
	s.exploreTick(now)
	if !p.journeyOK {
		t.Fatal("flying away broke the journey")
	}
	// 2. arriving early (as a hacked client might): unbroken, but the calendar says no
	p.journeyLeft = now.Add(-9 * 365 * 24 * time.Hour)
	if out := arrive(); p.ach["longway"] != 0 || !strings.Contains(out, "ten years have not yet passed") {
		t.Fatalf("arrived after 9 years: %v %q", p.ach, out)
	}
	// 3. a teleport ends it, however long ago they set out
	p.journeyLeft = now.Add(-11 * 365 * 24 * time.Hour)
	s.moveTo(p, spireCx, spireCz, 30, 10, 30, 1)
	if p.journeyOK {
		t.Fatal("/tp did not break the journey")
	}
	if out := arrive(); p.ach["longway"] != 0 || !strings.Contains(out, "not by the long way") {
		t.Fatalf("teleported to the spire: %v %q", p.ach, out)
	}
	// 4. a gate too; being put back by the speed check does not
	p.journeyOK = true
	s.moveTo(p, 5000, 5000, 1, 1, 1, 0)
	if p.journeyOK {
		t.Fatal("a gate did not break the journey")
	}
	p.journeyOK = true
	s.moveTo(p, 5000, 5000, 1, 1, 1, 2)
	if !p.journeyOK {
		t.Fatal("being put back broke the journey")
	}
	// 5. a teleport home is how you start again
	s.moveTo(p, 0, 0, 32, 10, 32, 1)
	s.exploreTick(now)
	if !p.journeyOK || now.Sub(p.journeyLeft) > time.Second {
		t.Fatal("back at the origin: the journey should begin afresh")
	}
	// 6. the real thing: unbroken, and ten years on the calendar
	p.journeyLeft = now.Add(-decade - time.Hour)
	p.journeyOK = true
	out := arrive()
	if p.ach["longway"] == 0 || !strings.Contains(out, "The Long Way") {
		t.Fatalf("the long way was not awarded: %v %q", p.ach, out)
	}
	// and it survives a restart, journey state included
	s.savePlayer(p)
	var sp savedPlayer
	if !loadJSON(s.dir+"/players/"+p.fp+".json", &sp) || sp.Ach["longway"] == 0 || !sp.JourneyOK || sp.JourneyLeft.IsZero() {
		t.Fatalf("not saved: %+v", sp)
	}
	s.command(p, "/journey")
	if out := heard(p); !strings.Contains(out, "94,672,800 km") || !strings.Contains(out, "You have made the journey") {
		t.Fatalf("/journey: %q", out)
	}
	p.ach = nil
	p.cx, p.cz = 0, -1000
	s.command(p, "/journey")
	if out := heard(p); !strings.Contains(out, "unbroken") || !strings.Contains(out, "years without stopping") {
		t.Fatalf("/journey on the way: %q", out)
	}
}

func TestWeather(t *testing.T) {
	s, p := newTestServer(t)
	s.weather = weather{on: true, forced: -1}
	now := time.Now()
	run := func(seconds int) {
		for i := 0; i < seconds; i++ {
			now = now.Add(time.Second)
			s.weatherTick(now)
		}
	}
	// one player, nothing running: calm
	run(120)
	if s.weather.level > 0.08 || weatherName(s.weather.level) != "calm" {
		t.Fatalf("an idle server has weather %.2f", s.weather.level)
	}
	heard(p)
	// eight computers flat out: it builds up over a minute or so, and players are told
	busy := func(seconds int, computers int64) {
		for i := 0; i < seconds; i++ {
			luaBusy.Store(computers * ticksPerSecond)
			run(1)
		}
	}
	busy(10, 8)
	early := s.weather.level
	busy(170, 8)
	if early > 0.25 || s.weather.level < 0.5 {
		t.Fatalf("with busy computers the weather went %.2f after 10 s and %.2f after 3 minutes", early, s.weather.level)
	}
	if !strings.Contains(heard(p), string([]byte{MsgWeather})) {
		t.Fatal("players were not told the weather changed")
	}
	t.Logf("8 busy computers: %s", s.weatherReport())
	// a server that cannot keep time is in a tempest, whoever is on it
	luaBusy.Store(0)
	s.weather.tickWork = 0.95
	run(240)
	if weatherName(s.weather.level) != "tempest" {
		t.Fatalf("a straining server has weather %.2f (%s)", s.weather.level, weatherName(s.weather.level))
	}
	// and it clears again
	s.weather.tickWork = 0.02
	run(400)
	if s.weather.level > 0.1 {
		t.Fatalf("the storm did not clear: %.2f", s.weather.level)
	}
	// an admin can hold it somewhere to see it, and let it go
	if out := s.weatherCommand([]string{"80"}); !strings.Contains(out, "held at 80%") {
		t.Fatal(out)
	}
	run(30)
	if math.Abs(s.weather.level-0.8) > 0.02 {
		t.Fatalf("held weather is %.2f", s.weather.level)
	}
	s.weatherCommand([]string{"auto"})
	run(400)
	if s.weather.level > 0.1 {
		t.Fatal("weather auto did not let it clear")
	}
	if out := s.weatherCommand([]string{"lots"}); !strings.Contains(out, "usage") {
		t.Fatal(out)
	}
	// measuring a tick
	var w weather
	for i := 0; i < 200; i++ {
		w.noteTick(25 * time.Millisecond)
	}
	if math.Abs(w.tickWork-0.5) > 0.02 {
		t.Fatalf("ticks of 25 ms measured as %.2f of their time", w.tickWork)
	}
	// switched off, it stays at nothing
	s.weather.on = false
	busy(100, 20)
	if s.weather.level != 0 {
		t.Fatal("weather is off but not calm")
	}
}

func TestMail(t *testing.T) {
	s, kat := newTestServer(t)
	bob := &player{id: 2, nick: "bob", fp: strings.Repeat("0b", 32), tag: "0b0b0b", out: make(chan []byte, 4096), done: make(chan struct{})}
	// bob has played here before but is not online
	saveJSON(s.dir+"/players/"+bob.fp+".json", savedPlayer{Nick: "bob"})
	send := func(p *player, line string) string {
		p.lastMail = time.Time{}
		s.command(p, line)
		return heard(p)
	}
	if out := send(kat, "/mail"); !strings.Contains(out, "empty") {
		t.Fatal(out)
	}
	if out := send(kat, "/mail bob#0b0b0b see you at the monolith  at 8"); !strings.Contains(out, "letter left for bob#0b0b0b") {
		t.Fatal(out)
	}
	if out := send(kat, "/mail nobody hello"); !strings.Contains(out, "nobody found") {
		t.Fatal(out)
	}
	// it waits for him, he is told when he joins, and reading marks it read
	s.players[2] = bob
	s.mailNotice(bob)
	if out := heard(bob); !strings.Contains(out, "1 unread letter") {
		t.Fatal(out)
	}
	if out := send(bob, "/mail"); !strings.Contains(out, "NEW kat#ababab") || !strings.Contains(out, "see you at the monolith  at 8") {
		t.Fatalf("reading: %q", out)
	}
	if out := send(bob, "/mail"); strings.Contains(out, "NEW") || !strings.Contains(out, "see you at the monolith") {
		t.Fatalf("second reading: %q", out)
	}
	// a reply to someone online also pops up at once
	if out := send(bob, "/mail kat on my way"); !strings.Contains(out, "letter left for kat") {
		t.Fatal(out)
	}
	if out := heard(kat); !strings.Contains(out, "Mail from bob") || !strings.Contains(out, "on my way") {
		t.Fatalf("no pop-up for an online player: %q", out)
	}
	// not too fast, and not a flood into one mailbox
	s.command(kat, "/mail bob one")
	heard(kat)
	s.command(kat, "/mail bob two")
	if out := heard(kat); !strings.Contains(out, "every few seconds") {
		t.Fatalf("rate limit: %q", out)
	}
	for i := 0; i < 10; i++ {
		send(kat, fmt.Sprintf("/mail bob flood %d", i))
	}
	box := s.loadMail(bob.fp)
	if box.unread() != mailMaxUnread {
		t.Fatalf("%d unread letters from one sender", box.unread())
	}
	if out := send(kat, "/mail bob again"); !strings.Contains(out, "has not read") {
		t.Fatal(out)
	}
	// blocking: the letters stop arriving, and the sender is not told
	send(bob, "/mail clear")
	if out := send(bob, "/mail block kat"); !strings.Contains(out, "can no longer write") {
		t.Fatal(out)
	}
	if out := send(kat, "/mail bob are you there"); !strings.Contains(out, "letter left for bob") {
		t.Fatal(out)
	}
	if len(s.loadMail(bob.fp).Letters) != 0 {
		t.Fatal("a blocked sender's letter arrived")
	}
	send(bob, "/mail unblock kat")
	send(kat, "/mail bob hello again")
	if len(s.loadMail(bob.fp).Letters) != 1 {
		t.Fatal("unblock did not work")
	}
	// someone offline is found by a plain name too, long names included
	saveJSON(s.dir+"/players/"+strings.Repeat("0e", 32)+".json", savedPlayer{Nick: "whitepaperdog"})
	for _, who := range []string{"whitepaperdog", "WhitePaperDog", "whitepaperdog#0e0e0e", "#0e0e0e", "0e0e0e0e"} {
		if w, problem := s.find(who); problem != "" || w.nick != "whitepaperdog" {
			t.Fatalf("find(%q): %v %s", who, w, problem)
		}
	}
	// a name that also appears earlier in the line does not confuse the letter's text
	mal := &player{id: 3, nick: "mail", fp: strings.Repeat("0a", 32), tag: "0a0a0a", out: make(chan []byte, 64), done: make(chan struct{})}
	s.players[3] = mal
	send(kat, "/mail   mail   meet me at mail o'clock")
	if l := s.loadMail(mal.fp).Letters; len(l) != 1 || l[0].Text != "meet me at mail o'clock" {
		t.Fatalf("letter text: %+v", l)
	}
	// long letters are cut, and a full mailbox drops its oldest
	send(kat, "/mail kat "+strings.Repeat("x", 1000))
	if l := s.loadMail(kat.fp).Letters; len(l[len(l)-1].Text) != mailMaxText {
		t.Fatalf("letter of %d characters kept", len(l[len(l)-1].Text))
	}
	for i := 0; i < mailMaxKept+10; i++ {
		send(kat, fmt.Sprintf("/mail kat note %d", i))
	}
	if l := s.loadMail(kat.fp).Letters; len(l) != mailMaxKept || !strings.HasSuffix(l[len(l)-1].Text, fmt.Sprint(mailMaxKept+9)) {
		t.Fatalf("mailbox holds %d", len(l))
	}
}

// closeSpy is a connection that only remembers whether it was closed.
type closeSpy struct {
	net.Conn
	closed *bool
}

func (c closeSpy) Close() error         { *c.closed = true; return nil }
func (c closeSpy) RemoteAddr() net.Addr { return &net.TCPAddr{IP: net.IPv4(10, 0, 0, 1), Port: 1} }

func TestRanks(t *testing.T) {
	s, kat := newTestServer(t)
	gone := map[*player]*bool{}
	spy := func(p *player) {
		gone[p] = new(bool)
		p.conn = closeSpy{closed: gone[p]}
	}
	spy(kat)
	mk := func(id uint32, nick, hex string) *player {
		p := &player{id: id, nick: nick, fp: strings.Repeat(hex, 32), tag: strings.Repeat(hex, 3), out: make(chan []byte, 4096), done: make(chan struct{})}
		s.players[id] = p
		spy(p)
		return p
	}
	bob, cat, dan := mk(2, "bob", "0b"), mk(3, "cat", "0c"), mk(4, "dan", "0d")
	console := func(line string) string { return strings.Join(s.rankCmd(strings.Fields(line), nil), "\n") }
	as := func(p *player, line string) string {
		heard(p)
		s.command(p, line)
		return heard(p)
	}

	// everyone starts as a player: the everyday things, nothing over other people
	if s.rankName(kat.fp) != "player" || !s.can(kat, "build") || !s.can(kat, "chat") || s.can(kat, "kick") || s.can(kat, "rank") || s.isAdmin(kat.fp) {
		t.Fatal("the starting rank is wrong")
	}
	if out := as(kat, "/rank"); !strings.Contains(out, "your rank: player") || !strings.Contains(out, "admin  [Admin] #ff2e97  may: *") {
		t.Fatalf("/rank: %s", out)
	}
	if out := as(kat, "/perms"); !strings.Contains(out, "terrain") || !strings.Contains(out, "everything") {
		t.Fatalf("/perms: %s", out)
	}
	if out := as(kat, "/rank set bob guest"); !strings.Contains(out, "may not change ranks") {
		t.Fatalf("a player changed a rank: %s", out)
	}
	if out := as(kat, "/kick 2"); !strings.Contains(out, "may not") {
		t.Fatalf("a player kicked: %s", out)
	}

	// the console makes kat an admin; chat then carries the prefix and its colour
	if out := console("set kat admin"); !strings.Contains(out, "kat#ababab now has the rank admin") {
		t.Fatal(out)
	}
	if !strings.Contains(heard(kat), "your rank is now admin") || !s.can(kat, "anything at all") == s.can(kat, "*") {
		t.Fatal("kat was not told, or is not an admin")
	}
	line := string(s.chatFrom(kat, "hello"))
	if !strings.Contains(line, "hello\x05\x00Admin\xff\x2e\x97") {
		t.Fatalf("chat line: %q", line)
	}
	if line := string(s.chatFrom(bob, "hi")); !strings.Contains(line, "hi\x00\x00\x9a\xa7\xc7") {
		t.Fatalf("chat line with no prefix: %q", line)
	}
	if msg := string(s.rankMsg(kat)); !strings.Contains(msg, "\x05\x00Admin\xff\x2e\x97") {
		t.Fatalf("name tag: %q", msg)
	}

	// guests look but do not touch, and are told why once, not every time
	as(kat, "/rank set bob guest")
	heard(bob)
	if s.allowed(bob, "build") || s.allowed(bob, "build") || s.allowed(bob, "terrain") || !s.allowed(bob, "chat") {
		t.Fatal("guest permissions")
	}
	if out := heard(bob); strings.Count(out, "your rank (guest) may not") != 1 || !strings.Contains(out, "place, change and remove pieces") {
		t.Fatalf("refusals: %q", out)
	}
	if out := as(bob, "/claim"); strings.Contains(out, "your plot") {
		t.Fatalf("a guest claimed land: %s", out)
	}
	bob.lastMail, bob.lastDeny = time.Time{}, time.Time{}
	if out := as(bob, "/mail kat hi"); !strings.Contains(out, "may not") {
		t.Fatalf("a guest sent mail: %s", out)
	}
	as(kat, "/rank set bob muted")
	if s.can(bob, "chat") || s.can(bob, "voice") || s.can(bob, "mail") || s.can(bob, "program") || !s.can(bob, "build") {
		t.Fatal("muted permissions")
	}

	// a helper rank that may give ranks, but never more than it has itself
	for _, l := range []string{"/rank create helper Helper", "/rank color helper #4dff88", "/rank allow helper rank", "/rank allow helper kick", "/rank set cat helper", "/rank set dan mod"} {
		if out := as(kat, l); strings.Contains(out, "usage") || strings.Contains(out, "cannot") || strings.Contains(out, "no ") {
			t.Fatalf("%s: %s", l, out)
		}
	}
	if !s.can(cat, "rank") || !s.can(cat, "kick") || s.can(cat, "ban") || !s.can(dan, "ban") {
		t.Fatal("helper or mod permissions")
	}
	if out := as(cat, "/rank set bob guest"); !strings.Contains(out, "now has the rank guest") {
		t.Fatalf("helper could not give guest: %s", out)
	}
	for _, l := range []string{
		"/rank set cat admin",      // give herself everything
		"/rank set bob mod",        // give a rank with a permission she lacks
		"/rank set kat guest",      // take an admin down
		"/rank set dan player",     // or a mod
		"/rank allow helper ban",   // add to her own rank what she does not have
		"/rank allow guest *",      // or to anyone's
		"/rank deny admin chat",    // change a higher rank
		"/rank delete mod",         // or delete it
		"/rank prefix admin Clown", // or rename it
		"/rank default guest",      // choose the starting rank
		"/kick 1",                  // kick an admin
		"/kick 4",                  // or a mod
		"/ban bob",                 // helpers may not ban at all
	} {
		before := fmt.Sprint(s.rankName(cat.fp), s.rankName(bob.fp), s.rankName(kat.fp), s.rankName(dan.fp), s.book().Ranks["helper"].Perms, s.book().Ranks["guest"].Perms, s.book().Ranks["admin"], s.book().Ranks["mod"] != nil, s.book().Default, len(s.acc.Bans))
		cat.lastDeny = time.Time{}
		out := as(cat, l)
		after := fmt.Sprint(s.rankName(cat.fp), s.rankName(bob.fp), s.rankName(kat.fp), s.rankName(dan.fp), s.book().Ranks["helper"].Perms, s.book().Ranks["guest"].Perms, s.book().Ranks["admin"], s.book().Ranks["mod"] != nil, s.book().Default, len(s.acc.Bans))
		if before != after || !(strings.Contains(out, "more than yours") || strings.Contains(out, "may not") || strings.Contains(out, "cannot") || strings.Contains(out, "only a rank")) {
			t.Fatalf("%s was not refused: %q", l, out)
		}
	}
	if *gone[kat] || *gone[dan] || *gone[bob] {
		t.Fatal("someone above a helper was kicked by one")
	}
	if as(cat, "/kick 2"); !*gone[bob] {
		t.Fatal("a helper could not kick a guest")
	}
	// a mod may ban a player but not an admin
	if out := as(dan, "/ban kat"); !strings.Contains(out, "more than yours") {
		t.Fatalf("a mod banned an admin: %s", out)
	}
	if out := as(dan, "/ban bob#0b0b0b being a pest"); !strings.Contains(out, "banned bob") {
		t.Fatalf("a mod could not ban: %s", out)
	}
	as(dan, "/unban bob")

	// prefixes and colours are tidied
	if out := as(kat, "/rank prefix helper [[The Very Long Helper Prefix Indeed]]"); !strings.Contains(out, "[The Very Long He]") {
		t.Fatalf("prefix: %s", out)
	}
	if out := as(kat, "/rank prefix helper none"); strings.Contains(out, "[") {
		t.Fatalf("prefix none: %s", out)
	}
	if out := as(kat, "/rank color helper purple"); !strings.Contains(out, "usage") {
		t.Fatalf("bad colour: %s", out)
	}
	if out := as(kat, "/rank create Bad Name!"); !strings.Contains(out, "usage") && !strings.Contains(out, "created") {
		t.Fatalf("create: %s", out)
	}
	if out := as(kat, "/rank allow helper fly"); !strings.Contains(out, "no permission") {
		t.Fatalf("unknown permission: %s", out)
	}

	// admins build in other people's plots; players do not
	s.claims = append(s.claims, claim{Cx: 50, Cz: 50, R: 1, Owner: dan.fp, Name: "dan"})
	if !s.canBuild(kat, 50, 50) || s.canBuild(cat, 50, 50) || !s.canBuild(dan, 50, 50) {
		t.Fatal("plots and ranks")
	}

	// it is all kept: a server started on the same folder knows the ranks
	s2 := &server{dir: s.dir, players: map[uint32]*player{}}
	if s2.rankName(kat.fp) != "admin" || s2.rankName(cat.fp) != "helper" || !s2.can(cat, "rank") || s2.book().Ranks["helper"].Color != "#4dff88" {
		t.Fatal("ranks were not saved")
	}
	// deleting a rank sends its players back to the start; the starting rank can change
	if out := as(kat, "/rank delete helper"); !strings.Contains(out, "1 players went back to player") || s.rankName(cat.fp) != "player" {
		t.Fatalf("delete: %s", out)
	}
	if out := as(kat, "/rank delete player"); !strings.Contains(out, "starts with") {
		t.Fatalf("deleted the starting rank: %s", out)
	}
	if out := as(kat, "/rank default guest"); !strings.Contains(out, "guest") || s.rankName(cat.fp) != "guest" || s.rankName(kat.fp) != "admin" {
		t.Fatalf("default: %s", out)
	}

	// a server from before ranks: its admins become the admin rank
	old := &server{dir: t.TempDir(), players: map[uint32]*player{}}
	saveJSON(old.dir+"/admins.json", map[string]bool{kat.fp: true})
	if !old.isAdmin(kat.fp) || old.isAdmin(bob.fp) {
		t.Fatal("old admins were not carried over")
	}
	// a ranks file that is not even JSON is put aside, not written over
	typo := &server{dir: t.TempDir(), players: map[uint32]*player{}}
	os.WriteFile(typo.dir+"/ranks.json", []byte(`{"Default": "player", oops`), 0o644)
	kept, _ := filepath.Glob(typo.dir + "/ranks.broken-*.json")
	if !typo.can(kat, "build") || typo.isAdmin(kat.fp) {
		t.Fatal("no working ranks after an unreadable file")
	}
	if kept, _ = filepath.Glob(typo.dir + "/ranks.broken-*.json"); len(kept) != 1 {
		t.Fatal("the unreadable ranks file was not kept")
	}
	if old, _ := os.ReadFile(kept[0]); !strings.Contains(string(old), "oops") {
		t.Fatal("the kept file is not the old one")
	}
	// a ranks file someone broke by hand still gives a working server
	broken := &server{dir: t.TempDir(), players: map[uint32]*player{}}
	os.WriteFile(broken.dir+"/ranks.json", []byte(`{"Default":"gone","Ranks":{"odd":{"Prefix":"[x]","Color":"red","Perms":["chat","nonsense","chat"]}},"Players":{"abc":{"Rank":"missing"}}}`), 0o644)
	if broken.rankName(kat.fp) != "player" || !broken.can(kat, "build") || fmt.Sprint(broken.book().Ranks["odd"].Perms) != "[chat]" || broken.book().Ranks["odd"].Color != "" || len(broken.book().Players) != 0 {
		t.Fatalf("a damaged ranks file: %+v", broken.book())
	}
}

func TestSpawn(t *testing.T) {
	s, kat := newTestServer(t)
	say := func(line string) string {
		heard(kat)
		kat.lastDeny = time.Time{}
		s.command(kat, line)
		return heard(kat)
	}
	// to begin with: the middle of chunk 0, 0, standing on the ground
	cx, cz, x, y, z := s.spawnAt()
	ground := float32(s.vertex(ChunkCells/2, ChunkCells/2) / HeightScale)
	if cx != 0 || cz != 0 || x != ChunkSize/2 || z != ChunkSize/2 || y != ground+1 {
		t.Fatalf("first spawn: %d %d %v %v %v", cx, cz, x, y, z)
	}
	// players may not move it; admins may
	kat.cx, kat.cz, kat.x, kat.y, kat.z = 40, -7, 10, 500, 20
	if out := say("/setspawn"); !strings.Contains(out, "may not") || s.spawn.Set {
		t.Fatalf("a player moved the spawn: %s", out)
	}
	s.rankCmd([]string{"set", "kat", "admin"}, nil)
	if out := say("/setspawn"); !strings.Contains(out, "new players now appear") {
		t.Fatal(out)
	}
	if cx, cz, x, y, z = s.spawnAt(); cx != 40 || cz != -7 || x != 10 || y != 500 || z != 20 {
		t.Fatalf("spawn after /setspawn: %d %d %v %v %v", cx, cz, x, y, z)
	}
	// /spawn takes anyone there
	kat.cx, kat.cz, kat.x, kat.y, kat.z = 0, 0, 1, 1, 1
	say("/spawn")
	if kat.cx != 40 || kat.cz != -7 || kat.y != 500 {
		t.Fatalf("/spawn went to %d, %d, y %v", kat.cx, kat.cz, kat.y)
	}
	// it is kept across restarts, and never puts anyone under the ground
	s2 := &server{dir: s.dir, seed: s.seed, players: map[uint32]*player{}, store: s.store, cache: map[[2]int64][]byte{}}
	if cx, cz, _, y, _ = s2.spawnAt(); cx != 40 || cz != -7 || y != 500 {
		t.Fatalf("spawn after a restart: %d %d %v", cx, cz, y)
	}
	kat.y = -3000
	say("/setspawn")
	here := float32(s.vertex(40*ChunkCells+5, -7*ChunkCells+10) / HeightScale)
	if _, _, _, y, _ = s.spawnAt(); y != here {
		t.Fatalf("spawn below the ground: y %v, ground %v", y, here)
	}
	// the console can set it by chunk, and anyone allowed can put it back
	if out := s.spawnConsole([]string{"12", "34"}); !strings.Contains(out, "chunk 12, 34") {
		t.Fatal(out)
	}
	if out := s.spawnConsole([]string{"far"}); !strings.Contains(out, "usage") {
		t.Fatal(out)
	}
	if out := s.spawnConsole([]string{"99999999999999999", "0"}); !strings.Contains(out, "outside the world") {
		t.Fatal(out)
	}
	if out := say("/setspawn reset"); !strings.Contains(out, "chunk 0, 0") || s.spawn.Set {
		t.Fatal(out)
	}
	// a damaged file means the usual spawn, not a crash or a place outside the world
	os.WriteFile(s.dir+"/spawn.json", []byte(`{"Set":true,"Cx":9223372036854775807,"Cz":0,"X":-5,"Y":0,"Z":1e30}`), 0o644)
	s3 := &server{dir: s.dir, seed: s.seed, players: map[uint32]*player{}, store: s.store, cache: map[[2]int64][]byte{}}
	if cx, cz, _, _, _ = s3.spawnAt(); cx != 0 || cz != 0 {
		t.Fatalf("a damaged spawn file gave %d, %d", cx, cz)
	}
}

// Saving a program checks it at once; a mistake shows without running it.
func TestSaveChecksProgram(t *testing.T) {
	s, kat := newTestServer(t)
	s.place(kat, 0, 0, Object{Kind: KindComputer, X: 40, Y: 40, Z: 40, SX: 4, SY: 4, SZ: 4})
	id := s.store.Ensure(0, 0).Objects[0].ID
	k := objKey{0, 0, id}
	// what the screen frame for this computer said last
	screen := func() (string, bool) {
		text, found := "", false
		for {
			select {
			case b := <-kat.out:
				if len(b) > 5 && b[4] == MsgScreen {
					r := &rbuf{b: b[5:]}
					r.i64()
					r.i64()
					r.u32()
					r.u8()
					r.u8()
					text, found = r.str(), true
				}
			default:
				return text, found
			}
		}
	}
	screen()
	s.setText(kat, 0, 0, id, 0, "while true do\n  print(1)\n")
	got, ok := screen()
	if !ok || !strings.Contains(strings.ReplaceAll(got, "\n", " "), "line 1: this 'while' is never closed") {
		t.Fatalf("saving a broken program showed %q", got)
	}
	for _, l := range strings.Split(got, "\n") {
		if len(l) > vmScreenCols {
			t.Fatalf("screen line too long: %q", l)
		}
	}
	if s.comps[k] != nil {
		t.Fatal("saving started the program")
	}
	// fixing it clears the complaint
	s.setText(kat, 0, 0, id, 0, "while true do\n  sleep(1)\nend")
	if got, ok := screen(); !ok || got != "" {
		t.Fatalf("after the fix the screen says %q", got)
	}
	// while a program runs, a broken save does not stop it; the player is told instead
	s.setText(kat, 0, 0, id, 1, "while true do\n  sleep(1)\nend")
	if s.comps[k] == nil {
		t.Fatal("the program did not start")
	}
	heard(kat)
	s.setText(kat, 0, 0, id, 0, "print('half")
	if out := heard(kat); !strings.Contains(out, "saved, but the new text has a mistake (line 1: a string is missing its closing quote mark)") {
		t.Fatalf("broken save while running: %q", out)
	}
	if s.comps[k] == nil {
		t.Fatal("a broken save stopped the running program")
	}
	s.comps[k].Kill()
	if got := wrapWords("one two three four", 9); got != "one two\nthree\nfour" {
		t.Fatalf("wrapWords: %q", got)
	}
	if got := wrapWords("abcdefghijkl mn", 5); got != "abcde\nfghij\nkl mn" {
		t.Fatalf("wrapWords long word: %q", got)
	}
}

// Pressing E on a door or slider opens and closes it, wired or not.
func TestDoorsOpenByHand(t *testing.T) {
	s, kat := newTestServer(t)
	s.nextCh = 1500
	s.place(kat, 0, 0, Object{Kind: KindDoor, X: 40, Y: 40, Z: 40, SX: 4, SY: 6, SZ: 1})
	s.place(kat, 0, 0, Object{Kind: KindSlider, X: 80, Y: 40, Z: 40, SX: 4, SY: 6, SZ: 1})
	s.place(kat, 0, 0, Object{Kind: KindSwitch, X: 120, Y: 40, Z: 40, SX: 2, SY: 2, SZ: 2})
	obj := func(i int) *Object { return &s.store.Ensure(0, 0).Objects[i] }
	for i := 0; i < 2; i++ {
		if obj(i).Ch != 0 {
			t.Fatal("a new door already has a channel")
		}
		s.use(kat, 0, 0, obj(i).ID)
		ch := obj(i).Ch
		if ch < firstWireCh || s.channels[ch] != 1 {
			t.Fatalf("piece %d did not open: channel %d is %v", i, ch, s.channels[ch])
		}
		s.use(kat, 0, 0, obj(i).ID)
		if obj(i).Ch != ch || s.channels[ch] != 0 {
			t.Fatalf("piece %d did not close", i)
		}
	}
	if obj(0).Ch == obj(1).Ch {
		t.Fatal("two doors opened by hand share a channel: one would open the other")
	}
	// a door wired to a switch: either one works it, and they stay in step
	s.wire(kat, 0, 0, obj(2).ID, 0, 0, obj(0).ID)
	ch := obj(0).Ch
	if ch == 0 || obj(2).Ch != ch {
		t.Fatalf("wiring: switch on %d, door on %d", obj(2).Ch, ch)
	}
	s.use(kat, 0, 0, obj(0).ID) // the door, by hand
	if s.channels[ch] != 1 {
		t.Fatal("a wired door did not open by hand")
	}
	s.use(kat, 0, 0, obj(2).ID) // the switch
	if s.channels[ch] != 0 {
		t.Fatal("the switch did not close the door that was opened by hand")
	}
	// too far away to reach
	kat.cx = 9
	s.use(kat, 0, 0, obj(0).ID)
	if s.channels[ch] != 0 {
		t.Fatal("a door was opened from chunks away")
	}
}
