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
	payee := coder(o)
	if payee == "" {
		s.tell(p, "this till has no owner to pay")
		return
	}
	if a := s.eco.asking[p.fp]; a != nil && a.state == 0 && time.Now().Before(a.expires) {
		if a.till == nil || *a.till != k {
			s.tell(p, "you are deciding about another payment: /accept or /decline that one first")
			return
		}
		if time.Since(a.made) < tillConfirm { // E pressed twice in a hurry is not a yes
			return
		}
		s.acceptAsk(p, a)
		return
	}
	if payee == p.fp {
		ch, secs := s.tillFire(k)
		s.tell(p, fmt.Sprintf("your own till, so no money moved. It switched channel %d on for %g seconds. Others would pay %s", ch, secs, s.money(price)))
		return
	}
	if have := s.acct(p.fp, p.nick).Balance; have < price {
		s.tell(p, fmt.Sprintf("that costs %s and you have %s", s.money(price), s.money(have)))
		return
	}
	s.eco.nextAsk++
	key := k
	a := &ask{id: s.eco.nextAsk, player: p.fp, payee: payee, amount: price, what: label, from: "a till", till: &key,
		made: time.Now(), expires: time.Now().Add(ecoAskSeconds * time.Second)}
	s.eco.asks[a.id], s.eco.asking[p.fp] = a, a
	line := fmt.Sprintf("this till (run by %s) asks %s", s.label(payee), s.money(price))
	if label != "" {
		line += ": " + label
	}
	s.toast(p, 4, s.money(price)+"?", line+".  E again or /accept to pay")
	s.tell(p, line+".   Press E again or type /accept to pay; /decline to refuse. You have "+s.money(s.acct(p.fp, p.nick).Balance))
}

// tillStill says whether the till an ask was made at is still what the player agreed to.
func (s *server) tillStill(a *ask) bool {
	cd, i := s.findObj(a.till.cx, a.till.cz, a.till.id)
	if cd == nil {
		return false
	}
	o := &cd.Objects[i]
	price, _, _ := tillSpec(o.Text)
	return o.Kind == KindTill && o.Ch != 0 && price == a.amount && coder(o) == a.payee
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

// broadcast sends a message from the computer at k on a frequency: to every
// running computer in reach of a radio tuned to it, and to players standing
// by one. It returns how many computers got it.
func (s *server) radioSend(k objKey, freq, msg string) int {
	got := map[objKey]bool{k: true} // not back to the sender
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
		if now.Sub(s.radioSpoke[rk]) < time.Second { // a radio says one thing a second out loud
			continue
		}
		for _, p := range s.players {
			if told[p.id] || !near(p.cx, rk.cx, 1) || !near(p.cz, rk.cz, 1) {
				continue
			}
			dx := float64(p.cx-rk.cx)*ChunkSize + float64(p.x) - float64(r.X)/4
			dz := float64(p.cz-rk.cz)*ChunkSize + float64(p.z) - float64(r.Z)/4
			dy := float64(p.y) - float64(r.Y)/4
			if dx*dx+dy*dy+dz*dz <= radioHear*radioHear {
				told[p.id] = true
				s.radioSpoke[rk] = now
				p.send(line)
			}
		}
	}
	return n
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
	s.radioSend(h.key, freq, msg)
	return ""
}

// Radios lists the frequencies this computer can use, nearest radio first.
func (h *compHost) Radios() []string {
	h.s.mu.Lock()
	defer h.s.mu.Unlock()
	return h.s.radiosNear(h.key)
}
