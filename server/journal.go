package main

// The journal: a record of who changed what in the world, so damage can be
// looked into (/inspect) and one player's changes undone (/rollback)
// without restoring a whole backup.
//
// It is one text file per day in data/journal/, one JSON object per line,
// written as things happen. Pieces are recorded as they were before and
// after; ground is recorded as the height each point had before a player
// first changed it.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	journalGroundIdle = 5 * time.Second  // ground changes are written once a player pauses this long...
	journalGroundMax  = 30 * time.Second // ...or has been shaping the same chunk this long
	journalNearChunks = 3                // "/rollback ... near" reaches this far
	inspectDays       = 14               // /inspect looks back this many days
	inspectLines      = 10
	consoleFp         = "console" // changes made from the server's terminal are recorded under this
)

type jEntry struct {
	T      int64      `json:"t"`   // when: seconds since 1970
	Fp     string     `json:"fp"`  // who: their key
	Who    string     `json:"who"` // their name at the time
	Act    string     `json:"act"` // place, remove, change, ground, plants
	Cx     int64      `json:"cx"`
	Cz     int64      `json:"cz"`
	ID     uint32     `json:"id,omitempty"`
	Before *Object    `json:"before,omitempty"`
	After  *Object    `json:"after,omitempty"`
	Cells  []int32    `json:"cells,omitempty"` // ground: point, height before, point, height before, ...
	Bits   *[4]uint64 `json:"bits,omitempty"`  // plants: the cleared-plants map before
	Mask   *[4]uint64 `json:"mask,omitempty"`  // plants: which bits this player changed
	Note   string     `json:"note,omitempty"`  // "undo", or "rollback of name#tag"
}

type groundKey struct {
	fp     string
	cx, cz int64
}

type groundPend struct {
	who, note   string
	first, last time.Time
	cells       map[uint16]int16
	plants      *[4]uint64
}

type journal struct {
	dir      string
	day      string
	f        *os.File
	w        *bufio.Writer
	ground   map[groundKey]*groundPend
	keepDays int
	inline   bool // tests: run /inspect and /rollback before the command returns
	off      bool
}

func (s *server) jReady() bool {
	j := &s.jr
	if j.off {
		return false
	}
	if j.dir == "" {
		j.dir = filepath.Join(s.dir, "journal")
		j.ground = map[groundKey]*groundPend{}
		if err := os.MkdirAll(j.dir, 0o755); err != nil {
			log.Printf("journal: %v (changes will not be recorded)", err)
			j.off = true
			return false
		}
	}
	return true
}

func (s *server) jWrite(e *jEntry) {
	if !s.jReady() {
		return
	}
	j := &s.jr
	day := time.Unix(e.T, 0).UTC().Format("2006-01-02")
	if day != j.day || j.f == nil {
		s.jClose()
		f, err := os.OpenFile(filepath.Join(j.dir, day+".jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			log.Printf("journal: %v", err)
			return
		}
		j.f, j.w, j.day = f, bufio.NewWriterSize(f, 64<<10), day
	}
	line, err := json.Marshal(e)
	if err != nil {
		return
	}
	j.w.Write(line)
	j.w.WriteByte('\n')
}

func (s *server) jClose() {
	if s.jr.f != nil {
		s.jr.w.Flush()
		s.jr.f.Close()
		s.jr.f = nil
	}
}

// jPiece records a piece being placed (after), removed (before) or changed (both).
func (s *server) jPiece(fp, who, note, act string, cx, cz int64, before, after *Object) {
	e := &jEntry{T: time.Now().Unix(), Fp: fp, Who: who, Act: act, Cx: cx, Cz: cz, Before: before, After: after, Note: note}
	if after != nil {
		e.ID = after.ID
	} else if before != nil {
		e.ID = before.ID
	}
	s.jWrite(e)
}

func (s *server) jPend(fp, who, note string, cx, cz int64) *groundPend {
	k := groundKey{fp, cx, cz}
	g := s.jr.ground[k]
	if g == nil {
		g = &groundPend{who: who, note: note, first: time.Now(), cells: map[uint16]int16{}}
		s.jr.ground[k] = g
	}
	g.last = time.Now()
	return g
}

// jCell notes the height a point of ground had before this player changed it.
// Only the first change in a stretch of work counts: that is the height to go back to.
func (s *server) jCell(fp, who, note string, cx, cz int64, idx int, was int16) {
	if !s.jReady() {
		return
	}
	g := s.jPend(fp, who, note, cx, cz)
	if _, seen := g.cells[uint16(idx)]; !seen {
		g.cells[uint16(idx)] = was
	}
}

// jPlants notes a chunk's cleared-plants map before this player changed it.
func (s *server) jPlants(fp, who, note string, cx, cz int64, was [4]uint64) {
	if !s.jReady() {
		return
	}
	if g := s.jPend(fp, who, note, cx, cz); g.plants == nil {
		g.plants = &was
	}
}

// jFlush writes ground changes whose player has paused (or all of them),
// and pushes everything written so far out to the file.
func (s *server) jFlush(all bool) {
	if !s.jReady() {
		return
	}
	now := time.Now()
	for k, g := range s.jr.ground {
		if !all && now.Sub(g.last) < journalGroundIdle && now.Sub(g.first) < journalGroundMax {
			continue
		}
		delete(s.jr.ground, k)
		if len(g.cells) > 0 {
			e := &jEntry{T: g.last.Unix(), Fp: k.fp, Who: g.who, Act: "ground", Cx: k.cx, Cz: k.cz, Note: g.note}
			idx := make([]int, 0, len(g.cells))
			for i := range g.cells {
				idx = append(idx, int(i))
			}
			sort.Ints(idx)
			for _, i := range idx {
				e.Cells = append(e.Cells, int32(i), int32(g.cells[uint16(i)]))
			}
			s.jWrite(e)
		}
		if g.plants != nil {
			var mask [4]uint64
			changed := false
			if cd := s.store.Get(k.cx, k.cz); cd != nil {
				for i := range mask {
					mask[i] = g.plants[i] ^ cd.NoPlants[i]
					changed = changed || mask[i] != 0
				}
			}
			if changed {
				s.jWrite(&jEntry{T: g.last.Unix(), Fp: k.fp, Who: g.who, Act: "plants", Cx: k.cx, Cz: k.cz, Bits: g.plants, Mask: &mask, Note: g.note})
			}
		}
	}
	if s.jr.w != nil {
		s.jr.w.Flush()
	}
}

// jPrune deletes journal files older than the days to keep (0 keeps them all).
func (s *server) jPrune() {
	if !s.jReady() || s.jr.keepDays <= 0 {
		return
	}
	oldest := time.Now().UTC().AddDate(0, 0, -s.jr.keepDays).Format("2006-01-02")
	for _, name := range s.jDays() {
		if name < oldest {
			os.Remove(filepath.Join(s.jr.dir, name+".jsonl"))
		}
	}
}

// jDays lists the days the journal has, oldest first.
func (s *server) jDays() []string {
	var days []string
	files, _ := os.ReadDir(s.jr.dir)
	for _, f := range files {
		if d, ok := strings.CutSuffix(f.Name(), ".jsonl"); ok && len(d) == 10 {
			days = append(days, d)
		}
	}
	sort.Strings(days)
	return days
}

// jRead reads the journal from a moment on, oldest first, keeping what the
// filter accepts. It only touches files, so it may run without the server's lock
// (after a jFlush, so that everything is in the files).
func jRead(dir string, days []string, since time.Time, keep func(*jEntry) bool) []jEntry {
	var out []jEntry
	from := since.UTC().Format("2006-01-02")
	for _, d := range days {
		if d < from {
			continue
		}
		f, err := os.Open(filepath.Join(dir, d+".jsonl"))
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64<<10), 4<<20)
		for sc.Scan() {
			var e jEntry
			if json.Unmarshal(sc.Bytes(), &e) == nil && e.T >= since.Unix() && keep(&e) {
				out = append(out, e)
			}
		}
		f.Close()
	}
	return out
}

// sameObj: nothing a player can see or set differs.
func sameObj(a, b *Object) bool {
	return a.Kind == b.Kind && a.X == b.X && a.Y == b.Y && a.Z == b.Z && a.Rot == b.Rot && a.SX == b.SX && a.SY == b.SY &&
		a.SZ == b.SZ && a.Color == b.Color && a.Ch == b.Ch && a.Text == b.Text && slices.Equal(a.Ports, b.Ports)
}

func copyObj(o *Object) *Object {
	c := *o
	c.Ports = slices.Clone(o.Ports)
	return &c
}

// watch remembers some pieces as they are; the function it returns records
// any of them that have changed since. Used around settings, text and wiring.
func (s *server) watch(p *player, keys ...objKey) func() {
	before := make([]*Object, len(keys))
	for i, k := range keys {
		if cd, j := s.findObj(k.cx, k.cz, k.id); cd != nil {
			before[i] = copyObj(&cd.Objects[j])
		}
	}
	return func() {
		for i, k := range keys {
			if before[i] == nil {
				continue
			}
			if cd, j := s.findObj(k.cx, k.cz, k.id); cd != nil && !sameObj(before[i], &cd.Objects[j]) {
				s.jPiece(p.fp, p.nick, "", "change", k.cx, k.cz, before[i], copyObj(&cd.Objects[j]))
			}
		}
	}
}

var pieceNames = map[uint8]string{KindBox: "box", KindWedge: "wedge", KindComputer: "computer", KindSwitch: "switch", KindLamp: "lamp",
	KindTimer: "timer", KindGate: "gate", KindPlant: "plant", KindDisplay: "display", KindTerminal: "terminal", KindDoor: "door",
	KindSlider: "slider", KindLift: "lift", KindPiston: "piston", KindSign: "sign", KindSeat: "seat", KindPlate: "pressure plate",
	KindTripwire: "tripwire", KindCylinder: "cylinder", KindSphere: "sphere", KindArch: "arch", KindCamera: "camera",
	KindSpeaker: "speaker", KindAnd: "AND gate", KindOr: "OR gate", KindNot: "NOT gate", KindDelay: "delay", KindDisk: "disk", KindTill: "till", KindRadio: "radio", KindVendor: "vendor"}

func pieceName(o *Object) string {
	if o == nil {
		return "piece"
	}
	if n := pieceNames[o.Kind]; n != "" {
		return n
	}
	return "piece"
}

// describe is one journal entry as a line for /inspect.
func (e *jEntry) describe() string {
	what := ""
	switch e.Act {
	case "place":
		what = "placed a " + pieceName(e.After)
	case "remove":
		what = "removed a " + pieceName(e.Before)
	case "change":
		what = "changed a " + pieceName(e.After)
		if e.Before != nil && e.After != nil {
			switch {
			case e.Before.Text != e.After.Text:
				what += " (its text or program)"
			case e.Before.Ch != e.After.Ch || !slices.Equal(e.Before.Ports, e.After.Ports):
				what += " (its wiring)"
			}
		}
	case "ground":
		what = fmt.Sprintf("shaped the ground (%d points)", len(e.Cells)/2)
	case "plants":
		what = "cleared or regrew plants"
	default:
		what = e.Act
	}
	tag := e.Fp
	if len(tag) > 6 {
		tag = "#" + tag[:6]
	} else {
		tag = ""
	}
	line := fmt.Sprintf("%s  %s%s %s", ago(time.Unix(e.T, 0)), e.Who, tag, what)
	if e.Note != "" {
		line += "  [" + e.Note + "]"
	}
	return line
}

// near says whether an entry happened within some metres of a place.
func (e *jEntry) near(cx, cz int64, x, z float32, metres float64) bool {
	if !near(e.Cx, cx, 2) || !near(e.Cz, cz, 2) {
		return false
	}
	ox, oz := float64(e.Cx-cx)*ChunkSize-float64(x), float64(e.Cz-cz)*ChunkSize-float64(z) // the entry's chunk corner, seen from the place
	at := func(px, pz float64) bool { return math.Hypot(ox+px, oz+pz) <= metres }
	switch e.Act {
	case "ground":
		for i := 0; i+1 < len(e.Cells); i += 2 {
			if at(float64(e.Cells[i]%ChunkVerts)*CellSize, float64(e.Cells[i]/ChunkVerts)*CellSize) {
				return true
			}
		}
		return false
	case "plants":
		if e.Mask == nil {
			return false
		}
		for bit := 0; bit < 256; bit++ {
			if e.Mask[bit>>6]&(1<<(bit&63)) != 0 && at(float64(bit%16)*4+2, float64(bit/16)*4+2) {
				return true
			}
		}
		return false
	}
	for _, o := range []*Object{e.After, e.Before} {
		if o != nil && at(float64(o.X)/4, float64(o.Z)/4) {
			return true
		}
	}
	return false
}

// parseSpan reads "30m", "6h" or "2d".
func parseSpan(s string) (time.Duration, bool) {
	if len(s) < 2 {
		return 0, false
	}
	n, err := strconv.ParseFloat(s[:len(s)-1], 64)
	if err != nil || !(n > 0) || n > 100000 {
		return 0, false
	}
	switch s[len(s)-1] {
	case 'm':
		return time.Duration(n * float64(time.Minute)), true
	case 'h':
		return time.Duration(n * float64(time.Hour)), true
	case 'd':
		return time.Duration(n * 24 * float64(time.Hour)), true
	}
	return 0, false
}

// later runs slow journal work (reading files) off the server's lock, then
// finishes under it. Call with s.mu held; read must not touch the server.
func (s *server) jLater(read func() []jEntry, finish func([]jEntry)) {
	s.jFlush(true)
	if s.jr.inline {
		finish(read())
		return
	}
	go func() {
		entries := read()
		s.mu.Lock()
		defer s.mu.Unlock()
		finish(entries)
	}()
}

// inspect tells a player what happened lately around where they stand.
func (s *server) inspect(p *player, metres float64) {
	if !s.jReady() {
		s.tell(p, "the journal is not being kept on this server")
		return
	}
	cx, cz, x, z := p.cx, p.cz, p.x, p.z
	dir, days := s.jr.dir, s.jDays()
	since := time.Now().AddDate(0, 0, -inspectDays)
	s.jLater(func() []jEntry {
		return jRead(dir, days, since, func(e *jEntry) bool { return e.near(cx, cz, x, z, metres) })
	}, func(found []jEntry) {
		if len(found) == 0 {
			s.tell(p, fmt.Sprintf("nothing was changed within %.0f m of here in the last %d days", metres, inspectDays))
			return
		}
		s.tell(p, fmt.Sprintf("changes within %.0f m of here, newest first (%d in the last %d days):", metres, len(found), inspectDays))
		for i := len(found) - 1; i >= 0 && i >= len(found)-inspectLines; i-- {
			s.tell(p, "  "+found[i].describe())
		}
		s.tell(p, "to undo one player's changes: /rollback <name#tag> <how far back, like 6h>")
	})
}

// rollbackCmd is /rollback <who> <span> [near], from a player or (by == nil) the console.
// say receives the lines of the answer.
func (s *server) rollbackCmd(args []string, by *player, say func(string)) {
	if !s.jReady() {
		say("the journal is not being kept on this server")
		return
	}
	if len(args) < 2 || len(args) > 3 || (len(args) == 3 && (args[2] != "near" || by == nil)) {
		say("usage: rollback <name#tag> <how far back: 30m, 6h, 2d> [near]   (near: only close to where you stand)")
		return
	}
	span, ok := parseSpan(args[1])
	if !ok {
		say("how far back? write it like 30m, 6h or 2d")
		return
	}
	fp, name := consoleFp, "the console"
	if args[0] != consoleFp {
		w, problem := s.find(args[0])
		if problem != "" {
			say(problem)
			return
		}
		if s.outranks(w.fp, by) {
			say(w.nick + "'s rank (" + s.rankName(w.fp) + ") may do more than yours")
			return
		}
		fp, name = w.fp, w.nick+"#"+w.fp[:6]
	}
	actFp, actWho := consoleFp, "console"
	var cx, cz int64
	onlyNear := len(args) == 3
	if by != nil {
		actFp, actWho, cx, cz = by.fp, by.nick, by.cx, by.cz
	}
	dir, days := s.jr.dir, s.jDays()
	since := time.Now().Add(-span)
	say(fmt.Sprintf("rolling back %s over the last %s...", name, args[1]))
	s.jLater(func() []jEntry {
		return jRead(dir, days, since, func(e *jEntry) bool {
			return e.Fp == fp && (!onlyNear || (near(e.Cx, cx, journalNearChunks) && near(e.Cz, cz, journalNearChunks)))
		})
	}, func(entries []jEntry) {
		say(s.rollback(entries, actFp, actWho, "rollback of "+name))
		if len(entries) > 0 {
			log.Printf("rollback of %s over the last %s by %s: %d journal entries", name, args[1], actWho, len(entries))
			undo := "rollback " + consoleFp + " 10m"
			if by != nil {
				undo = "/rollback " + by.nick + "#" + by.tag + " 10m"
			}
			say("changed your mind? this puts it back:  " + undo)
		}
	})
}

// occupied: a piece of the same kind, size and turn already stands exactly there.
func (s *server) occupied(cx, cz int64, o *Object) bool {
	cd := s.store.Get(cx, cz)
	if cd == nil {
		return false
	}
	for i := range cd.Objects {
		x := &cd.Objects[i]
		if x.Kind == o.Kind && x.X == o.X && x.Y == o.Y && x.Z == o.Z && x.Rot == o.Rot && x.SX == o.SX && x.SY == o.SY && x.SZ == o.SZ {
			return true
		}
	}
	return false
}

// rollback undoes journal entries, newest first, and returns a summary.
// What it changes is itself recorded, under whoever asked for it.
func (s *server) rollback(entries []jEntry, actFp, actWho, note string) string {
	if len(entries) == 0 {
		return "nothing to roll back: the journal has no changes by them in that time"
	}
	moved := map[objKey]objKey{} // pieces that were put back get a new id
	// at finds the piece an entry is about: under the id it had then; under
	// its new id if this rollback has put it back; or, when an earlier
	// rollback (or its reversal) has put it back under another id, by looking
	// for the very same piece: same owner, place, shape, text and wiring.
	at := func(e *jEntry) objKey {
		k := objKey{e.Cx, e.Cz, e.ID}
		if n, ok := moved[k]; ok {
			return n
		}
		if cd, _ := s.findObj(k.cx, k.cz, k.id); cd == nil && e.After != nil {
			if cd := s.store.Get(e.Cx, e.Cz); cd != nil {
				for i := range cd.Objects {
					if x := &cd.Objects[i]; x.Owner == e.After.Owner && sameObj(x, e.After) {
						return objKey{e.Cx, e.Cz, x.ID}
					}
				}
			}
		}
		return k
	}
	touched := map[[2]int64]bool{}
	var removed, restored, changed, full int
	putBack := func(e *jEntry, o *Object) bool {
		id, ok := s.addRaw(e.Cx, e.Cz, *copyObj(o))
		if !ok {
			full++
			return false
		}
		moved[objKey{e.Cx, e.Cz, e.ID}] = objKey{e.Cx, e.Cz, id}
		after := copyObj(o)
		after.ID = id
		s.jPiece(actFp, actWho, note, "place", e.Cx, e.Cz, nil, after)
		return true
	}
	for i := len(entries) - 1; i >= 0; i-- {
		e := &entries[i]
		if !validChunk(e.Cx, e.Cz) {
			continue
		}
		switch e.Act {
		case "place": // take it away again
			k := at(e)
			if old, ok := s.removeRaw(k.cx, k.cz, k.id); ok {
				s.jPiece(actFp, actWho, note, "remove", k.cx, k.cz, &old, nil)
				removed++
			}
		case "remove": // put it back as it was, unless the same kind of piece already stands there
			// (someone rebuilt it by hand, or this rollback has been run before)
			if e.Before != nil && !s.occupied(e.Cx, e.Cz, e.Before) && putBack(e, e.Before) {
				restored++
			}
		case "change": // swap it for how it was before
			k := at(e)
			if e.Before == nil {
				continue
			}
			if old, ok := s.removeRaw(k.cx, k.cz, k.id); ok {
				s.jPiece(actFp, actWho, note, "remove", k.cx, k.cz, &old, nil)
				was := copyObj(e.Before)
				was.Data = old.Data // a computer keeps what it has stored
				if putBack(e, was) {
					changed++
				}
			}
		case "ground":
			cd := s.store.Ensure(e.Cx, e.Cz)
			if cd.Heights == nil {
				cd.Heights = GenChunk(s.seed, e.Cx, e.Cz)
			}
			for c := 0; c+1 < len(e.Cells); c += 2 {
				idx, was := int(e.Cells[c]), int16(e.Cells[c+1])
				if idx < 0 || idx >= len(cd.Heights) || cd.Heights[idx] == was {
					continue
				}
				s.jCell(actFp, actWho, note, e.Cx, e.Cz, idx, cd.Heights[idx])
				cd.Heights[idx] = was
				touched[[2]int64{e.Cx, e.Cz}] = true
			}
		case "plants":
			if e.Bits == nil || e.Mask == nil {
				continue
			}
			cd := s.store.Ensure(e.Cx, e.Cz)
			now := cd.NoPlants
			for w := range now {
				now[w] = now[w]&^e.Mask[w] | e.Bits[w]&e.Mask[w]
			}
			if now != cd.NoPlants {
				s.jPlants(actFp, actWho, note, e.Cx, e.Cz, cd.NoPlants)
				cd.NoPlants = now
				touched[[2]int64{e.Cx, e.Cz}] = true
			}
		}
	}
	for k := range touched {
		delete(s.cache, k)
		b := s.chunkFrame(k[0], k[1])
		s.eachNear(k[0], k[1], func(o *player) { o.send(b) })
	}
	s.jFlush(true)
	var parts []string
	add := func(n int, one, many string) {
		if n == 1 {
			parts = append(parts, "1 "+one)
		} else if n > 1 {
			parts = append(parts, fmt.Sprintf("%d %s", n, many))
		}
	}
	add(removed, "piece they placed was removed", "pieces they placed were removed")
	add(restored, "piece they removed was put back", "pieces they removed were put back")
	add(changed, "piece they changed was set back", "pieces they changed were set back")
	add(len(touched), "chunk of ground or plants was restored", "chunks of ground or plants were restored")
	add(full, "piece could not be put back (its chunk is full)", "pieces could not be put back (their chunks are full)")
	if len(parts) == 0 {
		return "nothing needed rolling back: everything they changed has already been changed back"
	}
	return "done: " + strings.Join(parts, "; ")
}
