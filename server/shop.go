package main

// Two pieces that need no programming to be useful.
//
// A till is a shop counter. Its text is a price, what the money is for, and
// how long its wire stays on:
//
//	25
//	Open the vault
//	5
//
// A player presses E on it, is told the price, and confirms; the money goes
// to whoever set the till up and the till's channel switches on for those
// seconds. Wire it to a door, a lamp, a lift, or a computer.
//
// A radio is tuned to a frequency (its text). A computer within reach of a
// radio can broadcast on that frequency; every computer within reach of any
// radio on the same frequency receives it, and players standing by one hear
// it as a chat line.

import (
	"fmt"
	"math"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	tillSeconds    = 3.0 // how long a till's channel stays on unless its text says otherwise
	tillMaxSeconds = 600.0
	tillLabelLen   = 60
	tillConfirm    = time.Second // a second press of E this soon is taken for a slip, not a yes

	radioReach      = 16.0 // metres between a computer and a radio it can use
	radioHear       = 24.0 // metres at which a player hears a radio
	radioMaxPerFreq = 64   // radios on one frequency on a server
	radioFreqLen    = 24
	radioMsgLen     = 200
)

// ---------- tills ----------

// tillSpec reads a till's text: price, what it is for, seconds on.
func tillSpec(text string) (price int64, label string, secs float64) {
	lines := strings.Split(text, "\n")
	secs = tillSeconds
	if len(lines) > 0 {
		if n, ok := parseAmount(strings.TrimSpace(lines[0])); ok && n > 0 {
			price = n
		}
	}
	if len(lines) > 1 {
		label = cleanText(lines[1], tillLabelLen, false)
	}
	if len(lines) > 2 {
		var v float64
		if _, err := fmt.Sscanf(strings.TrimSpace(lines[2]), "%g", &v); err == nil && v == v {
			secs = math.Max(0.5, math.Min(v, tillMaxSeconds))
		}
	}
	return
}

type tillRun struct {
	ch    uint16
	until time.Time
}

func (s *server) tillsPath() string { return filepath.Join(s.dir, "tills.json") }

// saveTills notes which channels tills are holding on, so that a restart in
// the middle does not leave a paid-for door open for good.
func (s *server) saveTills() {
	list := []uint16{}
	for _, r := range s.tillOn {
		list = append(list, r.ch)
	}
	saveJSON(s.tillsPath(), list)
}

// tillsReset runs at start-up: whatever tills were holding on is let go.
func (s *server) tillsReset() {
	var list []uint16
	loadJSON(s.tillsPath(), &list)
	for _, ch := range list {
		s.setChannel(ch, 0)
	}
	if len(list) > 0 {
		saveJSON(s.tillsPath(), []uint16{})
	}
}

// tillFire switches a till's channel on for its seconds.
func (s *server) tillFire(k objKey) (ch uint16, secs float64) {
	cd, i := s.findObj(k.cx, k.cz, k.id)
	if cd == nil {
		return 0, 0
	}
	o := &cd.Objects[i]
	_, _, secs = tillSpec(o.Text)
	if old, ok := s.tillOn[k]; ok && old.ch != o.Ch { // rewired while on
		s.setChannel(old.ch, 0)
	}
	s.setChannel(o.Ch, 1)
	s.tillOn[k] = tillRun{o.Ch, time.Now().Add(time.Duration(secs * float64(time.Second)))}
	s.saveTills()
	return o.Ch, secs
}

// tillTick lets go of the tills whose time is up. Every tick.
func (s *server) tillTick(now time.Time) {
	if len(s.tillOn) == 0 {
		return
	}
	changed := false
	for k, r := range s.tillOn {
		if now.After(r.until) {
			s.tillRelease(k)
			changed = true
		}
	}
	if changed {
		s.saveTills()
	}
}

// tillRelease switches off what a till is holding on, unless another till holds the same channel.
func (s *server) tillRelease(k objKey) {
	r, ok := s.tillOn[k]
	if !ok {
		return
	}
	delete(s.tillOn, k)
	for _, other := range s.tillOn {
		if other.ch == r.ch {
			return
		}
	}
	s.setChannel(r.ch, 0)
}

// tillUse is a player pressing E on a till.
func (s *server) tillUse(p *player, k objKey, o *Object) {
	price, label, _ := tillSpec(o.Text)
	switch {
	case !s.ecoReady():
		s.tell(p, "tills need the economy, which is switched off on this server")
		return
	case price <= 0:
		s.tell(p, "this till has no price yet. Look at it and type /edit: first line the price, second what it is for, third how many seconds its wire stays on")
		return
	case o.Ch == 0:
		s.tell(p, "this till is not wired to anything yet, so it takes no money (wire tool: 8)")
		return
	}
	if s.counterAsk(p, k, o, "till", price, label) {
		ch, secs := s.tillFire(k)
		s.tell(p, fmt.Sprintf("your own till, so no money moved. It switched channel %d on for %g seconds. Others would pay %s", ch, secs, s.money(price)))
	}
}

// counterAsk is the paying part of pressing E on a till or a vendor: the
// first press asks, a second press (or /accept) pays. It reports true when
// the player is the keeper, who pays nothing: the caller then just does the thing.
func (s *server) counterAsk(p *player, k objKey, o *Object, thing string, price int64, label string) (own bool) {
	payee := coder(o)
	if payee == "" {
		s.tell(p, "this "+thing+" has no owner to pay")
		return false
	}
	if a := s.eco.asking[p.fp]; a != nil && a.state == 0 && time.Now().Before(a.expires) {
		if a.till == nil || *a.till != k {
			s.tell(p, "you are deciding about another payment: /accept or /decline that one first")
			return false
		}
		if time.Since(a.made) < tillConfirm { // E pressed twice in a hurry is not a yes
			return false
		}
		s.acceptAsk(p, a)
		return false
	}
	if payee == p.fp {
		return true
	}
	if have := s.acct(p.fp, p.nick).Balance; have < price {
		s.tell(p, fmt.Sprintf("that costs %s and you have %s", s.money(price), s.money(have)))
		return false
	}
	s.eco.nextAsk++
	key := k
	a := &ask{id: s.eco.nextAsk, player: p.fp, payee: payee, amount: price, what: label, from: "a " + thing, till: &key, text: o.Text,
		made: time.Now(), expires: time.Now().Add(ecoAskSeconds * time.Second)}
	s.eco.asks[a.id], s.eco.asking[p.fp] = a, a
	line := fmt.Sprintf("this %s (run by %s) asks %s", thing, s.label(payee), s.money(price))
	if label != "" {
		line += ": " + label
	}
	s.toast(p, 4, s.money(price)+"?", line+".  E again or /accept to pay")
	s.tell(p, line+".   Press E again or type /accept to pay; /decline to refuse. You have "+s.money(s.acct(p.fp, p.nick).Balance))
	return false
}

// counterStill says whether the till or vendor an ask was made at is still
// exactly what the player agreed to: same text, same keeper, and for a till still wired.
func (s *server) counterStill(a *ask) bool {
	cd, i := s.findObj(a.till.cx, a.till.cz, a.till.id)
	if cd == nil {
		return false
	}
	o := &cd.Objects[i]
	if o.Text != a.text || coder(o) != a.payee {
		return false
	}
	return o.Kind == KindVendor || (o.Kind == KindTill && o.Ch != 0)
}

// counterPaid hands over what was paid for.
func (s *server) counterPaid(p *player, a *ask) {
	cd, i := s.findObj(a.till.cx, a.till.cz, a.till.id)
	if cd == nil {
		return
	}
	if cd.Objects[i].Kind == KindVendor {
		s.vendGive(p, &cd.Objects[i])
		return
	}
	s.tillFire(*a.till)
}

// ---------- vendors ----------

// A vendor hands something over instead of switching a wire. Its text:
//
//	40
//	Plans for my tower
//	build tower
//
// The third line is "build <name>" (a build its keeper shared with the
// server: the buyer can fetch it from then on) or "letter <text>" (the text
// is given to the buyer and left in their mailbox: a ticket, a code, a clue).
func vendSpec(text string) (price int64, label, kind, arg string) {
	lines := strings.Split(text, "\n")
	if len(lines) > 0 {
		if n, ok := parseAmount(strings.TrimSpace(lines[0])); ok && n > 0 {
			price = n
		}
	}
	if len(lines) > 1 {
		label = cleanText(lines[1], tillLabelLen, false)
	}
	if len(lines) > 2 {
		word, rest, _ := strings.Cut(strings.TrimSpace(lines[2]), " ")
		switch strings.ToLower(word) {
		case "build":
			kind, arg = "build", buildName(strings.TrimSpace(rest))
		case "letter":
			kind, arg = "letter", cleanText(strings.TrimSpace(rest), mailMaxText, false)
		}
		if arg == "" {
			kind = ""
		}
	}
	return
}

// vendProblem says what is wrong with a vendor's text, or "".
func (s *server) vendProblem(o *Object) string {
	price, _, kind, arg := vendSpec(o.Text)
	switch {
	case price <= 0:
		return "the first line has to be the price, a whole number like 40"
	case kind == "":
		return "the third line says what is sold: 'build <name>' for a build you shared (/bp share), or 'letter <text>' for a note handed to the buyer"
	case kind == "build":
		m := s.buildIndex()[arg]
		if m == nil {
			return "there is no shared build called '" + arg + "' on this server (/bp share <name> shares one)"
		}
		if m.AuthorFp != coder(o) {
			return "only the player who shared '" + arg + "' can sell it"
		}
	}
	return ""
}

// vendUse is a player pressing E on a vendor.
func (s *server) vendUse(p *player, k objKey, o *Object) {
	if !s.ecoReady() {
		s.tell(p, "vendors need the economy, which is switched off on this server")
		return
	}
	if strings.TrimSpace(o.Text) == "" {
		s.tell(p, "this vendor sells nothing yet. Look at it and type /edit: first line the price, second what it is, third 'build <name>' or 'letter <text>'")
		return
	}
	if problem := s.vendProblem(o); problem != "" {
		s.tell(p, "this vendor is not set up right: "+problem)
		return
	}
	price, label, kind, arg := vendSpec(o.Text)
	if kind == "build" && coder(o) != p.fp && s.bought(arg, p.fp) {
		s.tell(p, fmt.Sprintf("you already own the build '%s'; here it is again, free", arg))
		s.buildFetch(p, arg)
		return
	}
	if label == "" {
		label = kind + " " + arg
		if kind == "letter" {
			label = "a letter"
		}
	}
	if s.counterAsk(p, k, o, "vendor", price, label) {
		s.tell(p, fmt.Sprintf("your own vendor, so no money moved. Others pay %s and get: %s %s", s.money(price), kind, arg))
	}
}

// vendGive hands a buyer what a vendor sells.
func (s *server) vendGive(p *player, o *Object) {
	_, _, kind, arg := vendSpec(o.Text)
	switch kind {
	case "build":
		if !s.bought(arg, p.fp) {
			s.eco.Bought[arg] = append(s.eco.Bought[arg], p.fp)
			s.eco.dirty = true
		}
		s.tell(p, fmt.Sprintf("the build '%s' is yours: it is in your blueprints now, and /bp get %s fetches it again any time", arg, arg))
		s.buildFetch(p, arg)
	case "letter":
		from := s.label(coder(o))
		s.postLetter(p.fp, from, coder(o), arg)
		s.tell(p, "the vendor hands you a letter (it is in your /mail too): "+arg)
	}
}

// postLetter leaves a letter in a mailbox without the limits of /mail: for things the reader asked for.
func (s *server) postLetter(to, from, fromFp, text string) {
	box := s.loadMail(to)
	box.Letters = append(box.Letters, letter{From: from, FromFp: fromFp, Text: text, When: time.Now(), Read: true})
	for len(box.Letters) > mailMaxKept {
		box.Letters = box.Letters[1:]
	}
	s.saveMail(to, box)
}

// ---------- radios ----------

// radioFreq is the frequency a radio's text tunes it to: its first line, in
// small letters, without anything but letters, digits, dots, dashes and underscores.
func radioFreq(text string) string {
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		text = text[:i]
	}
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(text)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('-')
		}
		if b.Len() >= radioFreqLen {
			break
		}
	}
	return b.String()
}

func (s *server) radioRegister(k objKey, o *Object) {
	s.radioUnregister(k)
	f := radioFreq(o.Text)
	if f == "" || len(s.radios[f]) >= radioMaxPerFreq {
		return
	}
	if s.radios[f] == nil {
		s.radios[f] = map[objKey]bool{}
	}
	s.radios[f][k] = true
	s.radioAt[k] = f
}

func (s *server) radioUnregister(k objKey) {
	if f, ok := s.radioAt[k]; ok {
		delete(s.radios[f], k)
		if len(s.radios[f]) == 0 {
			delete(s.radios, f)
		}
		delete(s.radioAt, k)
	}
	delete(s.radioSpoke, k)
}

// metresBetween is the distance between two pieces, which may be in different chunks.
func metresBetween(ak objKey, a *Object, bk objKey, b *Object) float64 {
	dx := float64(bk.cx-ak.cx)*ChunkSize + float64(b.X-a.X)/4
	dz := float64(bk.cz-ak.cz)*ChunkSize + float64(b.Z-a.Z)/4
	dy := float64(b.Y-a.Y) / 4
	return math.Sqrt(dx*dx + dy*dy + dz*dz)
}

// radiosNear lists the frequencies of the radios within reach of a piece, nearest first.
func (s *server) radiosNear(k objKey) []string {
	cd, i := s.findObj(k.cx, k.cz, k.id)
	if cd == nil {
		return nil
	}
	me := cd.Objects[i] // a copy: loading neighbours may move things about
	type hit struct {
		f string
		d float64
	}
	var hits []hit
	for dz := int64(-1); dz <= 1; dz++ {
		for dx := int64(-1); dx <= 1; dx++ {
			c := s.store.Get(k.cx+dx, k.cz+dz)
			if c == nil {
				continue
			}
			for j := range c.Objects {
				o := &c.Objects[j]
				if o.Kind != KindRadio {
					continue
				}
				rk := objKey{k.cx + dx, k.cz + dz, o.ID}
				f, tuned := s.radioAt[rk] // only radios that got a place on their frequency
				if !tuned {
					continue
				}
				if d := metresBetween(k, &me, rk, o); d <= radioReach {
					hits = append(hits, hit{f, d})
				}
			}
		}
	}
	sort.Slice(hits, func(a, b int) bool { return hits[a].d < hits[b].d })
	var out []string
	seen := map[string]bool{}
	for _, h := range hits {
		if !seen[h.f] {
			seen[h.f] = true
			out = append(out, h.f)
		}
	}
	return out
}

// radioSend puts a message on a frequency: to every running computer in
// reach of a radio tuned to it (but not back to the computer at from), and to
// players standing by one. A radio repeats computers out loud once a second
// at most; what a player says (loud) is always heard.
func (s *server) radioSend(from *objKey, freq, msg string, loud bool) int {
	got := map[objKey]bool{}
	if from != nil {
		got[*from] = true
	}
	told := map[uint32]bool{}
	line := chatMsg("[radio "+freq+"]", msg)
	now := time.Now()
	n := 0
	for rk := range s.radios[freq] {
		rcd, ri := s.findObj(rk.cx, rk.cz, rk.id)
		if rcd == nil {
			continue
		}
		r := rcd.Objects[ri]
		for ck, vm := range s.comps {
			if got[ck] || vm.Done() || !near(ck.cx, rk.cx, 1) || !near(ck.cz, rk.cz, 1) {
				continue
			}
			ccd, ci := s.findObj(ck.cx, ck.cz, ck.id)
			if ccd == nil || metresBetween(rk, &r, ck, &ccd.Objects[ci]) > radioReach {
				continue
			}
			got[ck] = true
			vm.Deliver("radio:"+freq, msg)
			n++
		}
		if !loud && now.Sub(s.radioSpoke[rk]) < time.Second {
			continue
		}
		for _, p := range s.players {
			if told[p.id] || !s.hears(p, rk, &r) {
				continue
			}
			told[p.id] = true
			s.radioSpoke[rk] = now
			p.send(line)
		}
	}
	return n
}

// hears: the player stands close enough to this radio to hear it.
func (s *server) hears(p *player, rk objKey, r *Object) bool {
	if !near(p.cx, rk.cx, 1) || !near(p.cz, rk.cz, 1) {
		return false
	}
	dx := float64(p.cx-rk.cx)*ChunkSize + float64(p.x) - float64(r.X)/4
	dz := float64(p.cz-rk.cz)*ChunkSize + float64(p.z) - float64(r.Z)/4
	dy := float64(p.y) - float64(r.Y)/4
	return dx*dx+dy*dy+dz*dz <= radioHear*radioHear
}

// radioCommand is /radio: a player speaking on the radio they stand by.
//
//	/radio hello            on the nearest radio's frequency
//	/radio market hello     on that one, if a radio here is tuned to it
func (s *server) radioCommand(p *player, f []string, text string) {
	var here []string // the frequencies in earshot
	seen := map[string]bool{}
	for dz := int64(-1); dz <= 1; dz++ {
		for dx := int64(-1); dx <= 1; dx++ {
			c := s.store.Get(p.cx+dx, p.cz+dz)
			if c == nil {
				continue
			}
			for j := range c.Objects {
				o := &c.Objects[j]
				rk := objKey{p.cx + dx, p.cz + dz, o.ID}
				if fq, tuned := s.radioAt[rk]; o.Kind == KindRadio && tuned && !seen[fq] && s.hears(p, rk, o) {
					seen[fq] = true
					here = append(here, fq)
				}
			}
		}
	}
	sort.Strings(here)
	if len(f) < 2 {
		if len(here) == 0 {
			s.tell(p, "/radio <text> speaks on a radio you are standing by (within 24 m); there is none here")
		} else {
			s.tell(p, "radios here: "+strings.Join(here, ", ")+".   /radio <text> speaks on one; with several, /radio <frequency> <text>")
		}
		return
	}
	if len(here) == 0 {
		s.tell(p, "there is no tuned radio within 24 m of you")
		return
	}
	if !s.allowed(p, "chat") {
		return
	}
	if time.Since(p.lastRadio) < time.Second {
		s.tell(p, "one line a second on the radio")
		return
	}
	body := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), f[0]))
	freq := here[0]
	if fq := radioFreq(f[1]); len(f) > 2 && seen[fq] {
		freq = fq
		body = strings.TrimSpace(strings.TrimPrefix(body, f[1]))
	} else if len(here) > 1 {
		s.tell(p, "several radios here: say which, like /radio "+here[0]+" hello   ("+strings.Join(here, ", ")+")")
		return
	}
	body = cleanText(body, radioMsgLen, false)
	if body == "" {
		return
	}
	p.lastRadio = time.Now()
	s.radioSend(nil, freq, p.nick+"#"+p.tag+": "+body, true)
}

// Radio broadcasts from this computer. freq "" means the nearest radio's. "" or why not.
func (h *compHost) Radio(freq, msg string) string {
	s := h.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(h.lastRadio) < time.Second {
		return "one broadcast a second"
	}
	near := s.radiosNear(h.key)
	if len(near) == 0 {
		return fmt.Sprintf("no tuned radio within %d m of this computer", int(radioReach))
	}
	if freq = radioFreq(freq); freq == "" {
		freq = near[0]
	} else {
		found := false
		for _, f := range near {
			found = found || f == freq
		}
		if !found {
			return "no radio here is tuned to " + freq
		}
	}
	msg = cleanText(msg, radioMsgLen, false)
	if msg == "" {
		return "nothing to say"
	}
	h.lastRadio = time.Now()
	s.radioSend(&h.key, freq, msg, false)
	return ""
}

// Radios lists the frequencies this computer can use, nearest radio first.
func (h *compHost) Radios() []string {
	h.s.mu.Lock()
	defer h.s.mu.Unlock()
	return h.s.radiosNear(h.key)
}
