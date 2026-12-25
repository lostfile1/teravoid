package main

// Things to find and things to earn: landmarks scattered over the world,
// achievements, and the one journey that cannot be hurried.

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// ---------- landmarks ----------
//
// The world is divided into cells of lmCell x lmCell chunks. Whether a cell
// holds a landmark, which kind, where and what it is called all follow from
// the world seed, so nothing is stored and the far side of the world is as
// full of them as the middle.

const (
	lmCell    = 8    // chunks along one side of a landmark cell (512 m)
	lmFindAt  = 20.0 // metres: this close and you have found it
	lmOneIn   = 16   // one cell in this many may hold a landmark: about one every two kilometres
	lmMaxKept = 50000

	LmMonolith = 1
	LmRuins    = 2
	LmCrystals = 3
	LmIsland   = 4
	LmZiggurat = 5
	LmRing     = 6
	LmSpire    = 7 // the one at the end of the long way
)

var lmKindNames = map[uint8]string{LmMonolith: "Monolith", LmRuins: "Ruins", LmCrystals: "Crystals", LmIsland: "Isle",
	LmZiggurat: "Ziggurat", LmRing: "Ring", LmSpire: "Spire"}

type landmark struct {
	id      string
	cx, cz  int64
	x, y, z float32
	kind    uint8
	name    string
}

func mix64(v uint64) uint64 {
	v += 0x9e3779b97f4a7c15
	v = (v ^ (v >> 30)) * 0xbf58476d1ce4e5b9
	v = (v ^ (v >> 27)) * 0x94d049bb133111eb
	return v ^ (v >> 31)
}

func floorDiv(a, b int64) int64 {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

var lmSyllables = []string{"ve", "xa", "ru", "tor", "ix", "mo", "ka", "zen", "lu", "pho", "ar", "ne", "qui", "sol", "dra", "um",
	"ty", "ko", "sha", "el", "vor", "ni", "ax", "thu", "ra", "on", "ze", "mi", "gal", "os", "tri", "an"}

func lmName(kind uint8, h uint64) string {
	n := 2 + int(h>>40)%2
	var b strings.Builder
	for i := 0; i < n; i++ {
		b.WriteString(lmSyllables[(h>>(uint(i)*5))%uint64(len(lmSyllables))])
	}
	word := b.String()
	word = strings.ToUpper(word[:1]) + word[1:]
	switch kind {
	case LmRuins, LmCrystals:
		return "The " + lmKindNames[kind] + " of " + word
	case LmIsland:
		return "The Isle of " + word
	}
	return "The " + word + " " + lmKindNames[kind]
}

// lmFootprint is how far a landmark of each kind reaches from its middle, in metres.
var lmFootprint = map[uint8]float64{LmMonolith: 7, LmRuins: 18, LmCrystals: 13, LmIsland: 16, LmZiggurat: 23, LmRing: 9, LmSpire: 34}

const lmDry = 1.0 // metres above the water the ground under a landmark must be

// dryLand reports whether the ground at a spot, and all round it out to
// reach metres, is above the water. It looks at the terrain as the world
// made it, not as players have dug it, so a landmark never moves.
func (s *server) dryLand(cx, cz int64, x, z, reach float64) bool {
	gx := cx*ChunkCells + int64(math.Round(x/CellSize))
	gz := cz*ChunkCells + int64(math.Round(z/CellSize))
	if HeightAt(s.seed, gx, gz) < waterLine+lmDry { // the middle first: most wet spots fail here
		return false
	}
	n := int64(math.Ceil(reach/CellSize)) + 2 // every grid point under it, and one ring more
	for dz := -n; dz <= n; dz++ {
		for dx := -n; dx <= n; dx++ {
			if dx*dx+dz*dz <= n*n && HeightAt(s.seed, gx+dx, gz+dz) < waterLine+lmDry {
				return false
			}
		}
	}
	return true
}

type lmCached struct {
	lm landmark
	ok bool
}

// landmarkIn returns the landmark in a cell, if it has one. Landmarks only
// stand on dry land: a cell's landmark tries a number of spots in the cell
// and takes the first that is dry all the way round; a cell that is all
// water has none.
func (s *server) landmarkIn(cellX, cellZ int64, now time.Time) (landmark, bool) {
	key := [2]int64{cellX, cellZ}
	c, cached := s.lmCache[key]
	if !cached {
		c.lm, c.ok = s.placeLandmark(cellX, cellZ)
		if len(s.lmCache) > 8192 {
			s.lmCache = map[[2]int64]lmCached{}
		}
		if s.lmCache == nil {
			s.lmCache = map[[2]int64]lmCached{}
		}
		s.lmCache[key] = c
	}
	if !c.ok {
		return landmark{}, false
	}
	lm := c.lm
	lm.y = float32(math.Max(s.ground(lm.cx, lm.cz, float64(lm.x), float64(lm.z), now), waterLine)) // the ground as it is today
	return lm, true
}

func (s *server) placeLandmark(cellX, cellZ int64) (landmark, bool) {
	if cellX == floorDiv(spireCx, lmCell) && cellZ == floorDiv(spireCz, lmCell) {
		// The Spire's chunk is fixed (that is where the journey ends); within
		// it, it stands on the driest ground there is.
		lm := landmark{id: "spire", cx: spireCx, cz: spireCz, x: 32, z: 32, kind: LmSpire, name: "The Decade Spire"}
		best := math.Inf(-1)
		for z := 6.0; z <= 58; z += 4 {
			for x := 6.0; x <= 58; x += 4 {
				low := math.Inf(1) // the lowest ground under its base
				for i := 0; i < 8; i++ {
					a := float64(i) * math.Pi / 4
					gx := spireCx*ChunkCells + int64(math.Round((x+math.Cos(a)*20)/CellSize))
					gz := spireCz*ChunkCells + int64(math.Round((z+math.Sin(a)*20)/CellSize))
					low = math.Min(low, HeightAt(s.seed, gx, gz))
				}
				if low > best {
					best, lm.x, lm.z = low, float32(x), float32(z)
				}
			}
		}
		return lm, true
	}
	h := mix64(s.seed ^ mix64(uint64(cellX)) ^ mix64(uint64(cellZ)*0x9e3779b1+7))
	if h%lmOneIn != 0 { // most cells have none
		return landmark{}, false
	}
	lm := landmark{id: fmt.Sprintf("%d,%d", cellX, cellZ), kind: uint8(1 + (h>>48)%6)}
	lm.name = lmName(lm.kind, mix64(h))
	try := h
	for i := 0; i < 24; i++ {
		lm.cx, lm.cz = cellX*lmCell+int64((try>>8)%lmCell), cellZ*lmCell+int64((try>>16)%lmCell)
		lm.x, lm.z = 12+float32((try>>24)%40), 12+float32((try>>32)%40)
		if validChunk(lm.cx, lm.cz) && s.dryLand(lm.cx, lm.cz, float64(lm.x), float64(lm.z), lmFootprint[lm.kind]) {
			return lm, true
		}
		try = mix64(try)
	}
	return landmark{}, false // nowhere dry in this cell
}

// landmarksNear lists the landmarks in the cells around a chunk.
func (s *server) landmarksNear(cx, cz int64, now time.Time) []landmark {
	var out []landmark
	cellX, cellZ := floorDiv(cx, lmCell), floorDiv(cz, lmCell)
	for dz := int64(-2); dz <= 2; dz++ {
		for dx := int64(-2); dx <= 2; dx++ {
			if lm, ok := s.landmarkIn(cellX+dx, cellZ+dz, now); ok {
				out = append(out, lm)
			}
		}
	}
	return out
}

func (s *server) sendLandmarks(p *player, list []landmark) {
	m := newMsg(MsgLandmarks)
	m.u8(uint8(min(len(list), 255)))
	for i, lm := range list {
		if i >= 255 {
			break
		}
		m.i64(lm.cx)
		m.i64(lm.cz)
		m.f32(lm.x)
		m.f32(lm.y)
		m.f32(lm.z)
		m.u8(lm.kind)
		if _, found := p.found[lm.id]; found {
			m.u8(1)
		} else {
			m.u8(0)
		}
		m.str(lm.name)
	}
	p.send(m.done())
}

func (s *server) toast(p *player, kind uint8, title, text string) {
	m := newMsg(MsgToast)
	m.u8(kind)
	m.str(title)
	m.str(text)
	p.send(m.done())
}

// ---------- achievements ----------

type achievement struct{ id, title, text string }

var achievements = []achievement{
	{"arrival", "Arrival", "Set foot in the world."},
	{"builder", "First Piece", "Place a piece."},
	{"architect", "Architect", "Place 100 pieces."},
	{"metropolis", "Metropolis", "Place 1,000 pieces."},
	{"sculptor", "Sculptor", "Reshape the terrain."},
	{"landowner", "Landowner", "Claim a plot of your own."},
	{"hello", "Hello, World", "Run a program on a computer."},
	{"wired", "Wired", "Join two pieces with a wire."},
	{"logician", "Logician", "Wire up a logic gate."},
	{"librarian", "Librarian", "Write a module on a disk."},
	{"company", "Company", "Stand beside another player."},
	{"wingmate", "Wingmate", "Fly within reach of a bird."},
	{"stratosphere", "Stratosphere", "Climb 500 metres above the sea."},
	{"explorer", "Explorer", "Travel 10 km from the origin under your own power (no teleports or gates)."},
	{"voyager", "Voyager", "Travel 1,000 km from the origin under your own power."},
	{"finder", "Finder", "Discover a landmark."},
	{"surveyor", "Surveyor", "Discover 5 landmarks."},
	{"cartographer", "Cartographer", "Discover 25 landmarks."},
	{"collector", "One of Each", "Discover every kind of landmark."},
	{"longway", "The Long Way", "Reach the Decade Spire, 94,672,800 km due north of the origin, in one unbroken journey. At full speed, never stopping, that is ten years. Nothing shortens it."},
}

func achievementByID(id string) *achievement {
	for i := range achievements {
		if achievements[i].id == id {
			return &achievements[i]
		}
	}
	return nil
}

// award gives a player an achievement they do not have yet.
func (s *server) award(p *player, id string) {
	a := achievementByID(id)
	if a == nil || p.ach[id] != 0 {
		return
	}
	if p.ach == nil {
		p.ach = map[string]int64{}
	}
	p.ach[id] = time.Now().Unix()
	s.savePlayer(p)
	s.toast(p, 0, a.title, a.text)
	s.earn(p, s.eco.achReward, "achievement: "+a.title)
	line := chatMsg("*", fmt.Sprintf("%s#%s earned: %s", p.nick, p.tag, a.title))
	if id == "longway" {
		line = chatMsg("*", fmt.Sprintf("%s#%s has reached the Decade Spire. THE LONG WAY is theirs.", p.nick, p.tag))
		s.broadcast(line)
		return
	}
	s.eachNear(p.cx, p.cz, func(o *player) {
		if o != p {
			o.send(line)
		}
	})
}

// ---------- the long way ----------
//
// The Decade Spire stands due north of the origin, exactly as far as fast
// flight covers in ten years. Reaching it only counts as one unbroken
// journey from the origin: a teleport, a gate, or a jump the server cannot
// explain ends the journey, and it begins again the next time the traveller
// leaves the origin under their own power. As well as the distance, the
// server checks the calendar: ten years must have passed since they left.

const (
	fastFlight  = 300.0 // metres per second
	decade      = time.Duration(10 * 365.25 * 24 * float64(time.Hour))
	spireMetres = int64(fastFlight * 10 * 365.25 * 86400) // 94,672,800,000 m
	spireCx     = int64(0)
	spireCz     = -(spireMetres / ChunkSize) // north is -z
	originZone  = 16                         // chunks: within this of 0,0 you are "at the origin"
)

func atOrigin(cx, cz int64) bool { return near(cx, 0, originZone) && near(cz, 0, originZone) }

// breakJourney is called when a player gets somewhere other than by travelling.
func (s *server) breakJourney(p *player, cx, cz int64) {
	if !atOrigin(cx, cz) {
		p.journeyOK = false
	}
}

func metresNorth(p *player) float64 {
	return -(float64(p.cz)*ChunkSize + float64(p.z) - 32)
}

func bigDist(m float64) string {
	switch {
	case m >= 1e6:
		return fmt.Sprintf("%s km", commas(int64(m/1000)))
	case m >= 1000:
		return fmt.Sprintf("%.1f km", m/1000)
	}
	return fmt.Sprintf("%.0f m", m)
}

func commas(n int64) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func longTime(d time.Duration) string {
	days := d.Hours() / 24
	switch {
	case days >= 365.25:
		return fmt.Sprintf("%.2f years", days/365.25)
	case days >= 2:
		return fmt.Sprintf("%.1f days", days)
	case d >= time.Hour:
		return fmt.Sprintf("%.1f hours", d.Hours())
	}
	return d.Round(time.Second).String()
}

func (s *server) journeyReport(p *player) []string {
	now := time.Now()
	dx := float64(p.cx-spireCx)*ChunkSize + float64(p.x) - 32
	dz := float64(p.cz-spireCz)*ChunkSize + float64(p.z) - 32
	left := math.Hypot(dx, dz)
	out := []string{fmt.Sprintf("The Decade Spire stands %s due north of the origin (chunk %d, %d). You are %s from it.",
		bigDist(float64(spireMetres)), spireCx, spireCz, bigDist(left))}
	out = append(out, fmt.Sprintf("At full flight (%d m/s) that is %s without stopping.", int(fastFlight), longTime(time.Duration(left/fastFlight*float64(time.Second)))))
	switch {
	case p.ach["longway"] != 0:
		out = append(out, "You have made the journey. Nothing more to prove.")
	case atOrigin(p.cx, p.cz):
		out = append(out, "You are at the origin: the journey begins the moment you leave. Teleports and gates end it.")
	case p.journeyOK:
		out = append(out, fmt.Sprintf("Your journey is unbroken: %s since you left the origin, %.4f%% of the way.",
			longTime(now.Sub(p.journeyLeft)), math.Max(0, metresNorth(p))/float64(spireMetres)*100))
	default:
		out = append(out, "Your journey is broken (a teleport, a gate, or a jump). It only counts in one piece from the origin: go back to within 1 km of 0, 0 to begin again.")
	}
	return out
}

// ---------- once a second, for every player ----------

func (s *server) exploreTick(now time.Time) {
	for _, p := range s.players {
		// which landmarks are around
		cell := [2]int64{floorDiv(p.cx, lmCell), floorDiv(p.cz, lmCell)}
		if !p.lmSent || cell != p.lmCell {
			p.lmSent, p.lmCell = true, cell
			p.lmNear = s.landmarksNear(p.cx, p.cz, now)
			s.sendLandmarks(p, p.lmNear)
		}
		// discoveries
		for _, lm := range p.lmNear {
			if _, have := p.found[lm.id]; have {
				continue
			}
			dx := float64(lm.cx-p.cx)*ChunkSize + float64(lm.x-p.x)
			dz := float64(lm.cz-p.cz)*ChunkSize + float64(lm.z-p.z)
			if math.Hypot(dx, dz) > lmFindAt {
				continue
			}
			if p.found == nil {
				p.found = map[string]uint8{}
			}
			if len(p.found) < lmMaxKept {
				p.found[lm.id] = lm.kind
			}
			s.savePlayer(p)
			s.toast(p, 1, lm.name, fmt.Sprintf("Landmark discovered. That is %d so far.", len(p.found)))
			s.earn(p, s.eco.lmReward, "found "+lm.name)
			s.sendLandmarks(p, p.lmNear)
			s.award(p, "finder")
			if len(p.found) >= 5 {
				s.award(p, "surveyor")
			}
			if len(p.found) >= 25 {
				s.award(p, "cartographer")
			}
			kinds := map[uint8]bool{}
			for _, k := range p.found {
				kinds[k] = true
			}
			delete(kinds, LmSpire)
			if len(kinds) >= 6 {
				s.award(p, "collector")
			}
		}
		// where they are
		s.award(p, "arrival")
		far := math.Hypot(float64(p.cx)*ChunkSize+float64(p.x), float64(p.cz)*ChunkSize+float64(p.z))
		if p.journeyOK { // distance only counts if you travelled it: no teleports, no gates
			if far >= 10_000 {
				s.award(p, "explorer")
			}
			if far >= 1_000_000 {
				s.award(p, "voyager")
			}
		}
		if p.y >= 500 {
			s.award(p, "stratosphere")
		}
		if p.ach["company"] == 0 {
			for _, o := range s.players {
				if o != p && o.cx == p.cx && o.cz == p.cz && math.Hypot(float64(o.x-p.x), float64(o.z-p.z)) < 6 && math.Abs(float64(o.y-p.y)) < 6 {
					s.award(p, "company")
					break
				}
			}
		}
		if p.ach["wingmate"] == 0 {
			if w := s.wild[[2]int64{p.cx, p.cz}]; w != nil {
				for _, c := range w.list {
					if c.kind == AnimalBird && sq(c.x-float64(p.x))+sq(c.y-float64(p.y))+sq(c.z-float64(p.z)) < 12*12 {
						s.award(p, "wingmate")
						break
					}
				}
			}
		}
		// the long way
		if atOrigin(p.cx, p.cz) {
			p.journeyOK, p.journeyLeft = true, now
		}
		if p.cx == spireCx && p.cz == spireCz && p.ach["longway"] == 0 {
			switch {
			case p.journeyOK && now.Sub(p.journeyLeft) >= decade:
				s.award(p, "longway")
			case !p.spireTold:
				p.spireTold = true
				if p.journeyOK {
					s.toast(p, 2, "The Decade Spire", "You are here, but ten years have not yet passed since you left the origin. The Spire waits.")
				} else {
					s.toast(p, 2, "The Decade Spire", "You are here, but not by the long way. Only one unbroken journey from the origin counts.")
				}
			}
		}
	}
}

// exploreCommand answers /achievements, /landmarks and /journey.
func (s *server) exploreCommand(p *player, cmd string) bool {
	switch cmd {
	case "/achievements", "/ach":
		s.tell(p, fmt.Sprintf("achievements: %d of %d", len(p.ach), len(achievements)))
		for _, a := range achievements {
			mark := "[ ]"
			if p.ach[a.id] != 0 {
				mark = "[x]"
			}
			text := a.text
			if a.id == "longway" {
				text = "Reach the Decade Spire in one unbroken ten-year journey (/journey)."
			}
			s.tell(p, fmt.Sprintf("%s %s - %s", mark, a.title, text))
		}
	case "/landmarks":
		byKind := map[uint8]int{}
		for _, k := range p.found {
			byKind[k]++
		}
		var parts []string
		for k := uint8(LmMonolith); k <= LmSpire; k++ {
			if byKind[k] > 0 {
				parts = append(parts, fmt.Sprintf("%d x %s", byKind[k], lmKindNames[k]))
			}
		}
		sort.Strings(parts)
		if len(parts) == 0 {
			s.tell(p, "you have not found a landmark yet. They are rare, and nothing marks them until you have stood beside one.")
		} else {
			s.tell(p, fmt.Sprintf("landmarks found: %d (%s)", len(p.found), strings.Join(parts, ", ")))
		}
		best, bestD := -1, 0.0
		list := s.landmarksNear(p.cx, p.cz, time.Now())
		for i, lm := range list {
			if _, have := p.found[lm.id]; have {
				continue
			}
			d := math.Hypot(float64(lm.cx-p.cx)*ChunkSize+float64(lm.x-p.x), float64(lm.cz-p.cz)*ChunkSize+float64(lm.z-p.z))
			if best < 0 || d < bestD {
				best, bestD = i, d
			}
		}
		// no direction, only how warm you are: finding them is the point
		switch {
		case best < 0:
			s.tell(p, "nothing undiscovered within a kilometre or so: travel on")
		case bestD < 150:
			s.tell(p, "something undiscovered is very close")
		case bestD < 400:
			s.tell(p, "something undiscovered is near: within a few hundred metres")
		default:
			s.tell(p, "something undiscovered lies within a kilometre or so")
		}
	case "/journey":
		for _, l := range s.journeyReport(p) {
			s.tell(p, l)
		}
	default:
		return false
	}
	return true
}

// compass names the direction of an offset (north is -z, east is +x).
func compass(dx, dz float64) string {
	names := []string{"north", "north-east", "east", "south-east", "south", "south-west", "west", "north-west"}
	a := math.Atan2(dx, -dz) // 0 = north, clockwise
	if a < 0 {
		a += 2 * math.Pi
	}
	return names[int(a/(math.Pi/4)+0.5)%8]
}
