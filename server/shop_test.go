package main

import (
	"strings"
	"testing"
	"time"
)

func TestTill(t *testing.T) {
	s, kat := newTestServer(t)
	bob := &player{id: 2, nick: "bob", fp: strings.Repeat("0b", 32), tag: "0b0b0b", out: make(chan []byte, 1<<14), done: make(chan struct{})}
	s.players[2] = bob
	as := func(p *player, line string) string {
		heard(p)
		s.command(p, line)
		return heard(p)
	}
	bal := func(p *player) int64 { return s.acct(p.fp, p.nick).Balance }
	s.ecoJoin(kat)
	s.ecoJoin(bob)
	bob.x, bob.y, bob.z = 10, 10, 10

	if price, label, secs := tillSpec("25\nOpen the vault\n5"); price != 25 || label != "Open the vault" || secs != 5 {
		t.Fatalf("tillSpec: %d %q %g", price, label, secs)
	}
	if price, label, secs := tillSpec(" 40 "); price != 40 || label != "" || secs != tillSeconds {
		t.Fatalf("tillSpec, price only: %d %q %g", price, label, secs)
	}
	for _, bad := range []string{"", "free", "-5", "0", "2.5", "99999999999999999999"} {
		if price, _, _ := tillSpec(bad); price != 0 {
			t.Fatalf("tillSpec(%q) gave a price of %d", bad, price)
		}
	}
	if _, _, secs := tillSpec("5\nx\n99999"); secs != tillMaxSeconds {
		t.Fatalf("seconds are not capped: %g", secs)
	}

	// kat's shop: a till and a door
	s.place(kat, 0, 0, Object{Kind: KindTill, X: 40, Y: 40, Z: 40, SX: 2, SY: 3, SZ: 2})
	s.place(kat, 0, 0, Object{Kind: KindDoor, X: 60, Y: 40, Z: 40, SX: 4, SY: 6, SZ: 1})
	objs := s.store.Ensure(0, 0).Objects
	till, door := objs[0].ID, objs[1].ID
	use := func(p *player) string {
		heard(p)
		s.use(p, 0, 0, till)
		return heard(p)
	}
	age := func() { // let the "pressed twice by accident" second pass
		if a := s.eco.asking[bob.fp]; a != nil {
			a.made = time.Now().Add(-2 * tillConfirm)
		}
	}
	if out := use(bob); !strings.Contains(out, "no price yet") {
		t.Fatalf("a blank till: %q", out)
	}
	heard(kat)
	s.setText(kat, 0, 0, till, 0, "free")
	if out := heard(kat); !strings.Contains(out, "first line has to be the price") {
		t.Fatalf("a bad price: %q", out)
	}
	s.setText(kat, 0, 0, till, 0, "25\nOpen the vault\n5")
	if out := heard(kat); !strings.Contains(out, "asks 25 credits for 'Open the vault'") || !strings.Contains(out, "for 5 seconds") || !strings.Contains(out, "wire it") {
		t.Fatalf("setting the price: %q", out)
	}
	// not wired: it must not take money for nothing
	if out := use(bob); !strings.Contains(out, "not wired") || bal(bob) != 100 {
		t.Fatalf("an unwired till: %q", out)
	}
	s.wire(kat, 0, 0, till, 0, 0, door)
	if out := heard(kat); !strings.Contains(out, "the till and the door are on channel") {
		t.Fatalf("wiring: %q", out)
	}
	ch := s.store.Ensure(0, 0).Objects[0].Ch
	if ch == 0 || s.channels[ch] != 0 {
		t.Fatalf("channel %d = %v", ch, s.channels[ch])
	}
	k0 := bal(kat)

	// the first press only asks
	out := use(bob)
	if !strings.Contains(out, "this till (run by kat#ababab) asks 25 credits: Open the vault") || !strings.Contains(out, "E again") || bal(bob) != 100 || s.channels[ch] != 0 {
		t.Fatalf("first press: %q (bob %d)", out, bal(bob))
	}
	// a second press at once is a slip, not a yes
	if out := use(bob); out != "" || bal(bob) != 100 {
		t.Fatalf("pressing twice in a hurry paid: %q", out)
	}
	// saying no costs nothing
	if out := as(bob, "/decline"); !strings.Contains(out, "refused") || bal(bob) != 100 || s.channels[ch] != 0 {
		t.Fatalf("/decline: %q", out)
	}
	// E, then E again: paid, and the door opens for five seconds
	use(bob)
	age()
	out = use(bob)
	if !strings.Contains(out, "paid 25 credits to kat#ababab. You have 75 credits") || bal(bob) != 75 || bal(kat) != k0+25 || s.channels[ch] != 1 {
		t.Fatalf("second press: %q (bob %d, kat %d, channel %v)", out, bal(bob), bal(kat), s.channels[ch])
	}
	if out := heard(kat); !strings.Contains(out, "+25 credits from bob#0b0b0b at your till: Open the vault") {
		t.Fatalf("kat was told %q", out)
	}
	s.tillTick(time.Now().Add(4 * time.Second))
	if s.channels[ch] != 1 {
		t.Fatal("the door shut early")
	}
	s.tillTick(time.Now().Add(6 * time.Second))
	if s.channels[ch] != 0 || len(s.tillOn) != 0 {
		t.Fatal("the door stayed open")
	}
	// /accept works as well as a second press
	use(bob)
	if out := as(bob, "/accept"); !strings.Contains(out, "paid 25 credits") || bal(bob) != 50 || s.channels[ch] != 1 {
		t.Fatalf("/accept: %q", out)
	}
	s.tillTick(time.Now().Add(time.Minute))

	// the price changing between the ask and the yes: nothing is paid
	use(bob)
	s.setText(kat, 0, 0, till, 0, "45\nOpen the vault\n5")
	age()
	if out := use(bob); !strings.Contains(out, "has changed since it asked") || bal(bob) != 50 || s.channels[ch] != 0 {
		t.Fatalf("a price raised under the buyer's nose: %q (bob %d)", out, bal(bob))
	}
	// ...and the next press asks the new price
	if out := use(bob); !strings.Contains(out, "asks 45 credits") {
		t.Fatalf("after the change: %q", out)
	}
	as(bob, "/decline")
	// not enough money: told before being asked
	s.setText(kat, 0, 0, till, 0, "500")
	if out := use(bob); !strings.Contains(out, "costs 500 credits and you have 50 credits") || s.eco.asking[bob.fp] != nil {
		t.Fatalf("too dear: %q", out)
	}
	// the owner tries her own till: it works, no money moves
	s.setText(kat, 0, 0, till, 0, "25\n\n2")
	k1 := bal(kat)
	if out := use(kat); !strings.Contains(out, "your own till") || bal(kat) != k1 || s.channels[ch] != 1 {
		t.Fatalf("the owner's own press: %q", out)
	}
	// a till taken away while on lets go of its wire
	s.remove(kat, 0, 0, till)
	if s.channels[ch] != 0 || len(s.tillOn) != 0 {
		t.Fatal("removing a till left its wire on")
	}
	// a restart while a till is on: the wire is let go
	s.place(kat, 0, 0, Object{Kind: KindTill, X: 40, Y: 40, Z: 40, SX: 2, SY: 3, SZ: 2})
	objs = s.store.Ensure(0, 0).Objects
	till = objs[len(objs)-1].ID
	s.setText(kat, 0, 0, till, 0, "5\n\n600")
	s.wire(kat, 0, 0, till, 0, 0, door)
	use(kat)
	ch = s.store.Ensure(0, 0).Objects[len(objs)-1].Ch
	if s.channels[ch] != 1 {
		t.Fatal("not on")
	}
	s.tillOn = map[objKey]tillRun{} // what a restart forgets
	s.tillsReset()
	if s.channels[ch] != 0 {
		t.Fatal("a restart left a paid-for door open for good")
	}
	// whoever sets the price is the one paid
	s.setText(bob, 0, 0, till, 0, "5\nbob's now")
	if got := coder(&s.store.Ensure(0, 0).Objects[len(objs)-1]); got != bob.fp {
		t.Fatal("the till still pays its old keeper")
	}
	checkLedger(t, s)

	// no economy: tills say so and take nothing
	off, pat := newTestServer(t)
	off.eco = economy{on: false, currency: "credits"}
	off.place(pat, 0, 0, Object{Kind: KindTill, X: 40, Y: 40, Z: 40, SX: 2, SY: 3, SZ: 2})
	id := off.store.Ensure(0, 0).Objects[0].ID
	off.setText(pat, 0, 0, id, 0, "5")
	heard(pat)
	off.use(pat, 0, 0, id)
	if out := heard(pat); !strings.Contains(out, "need the economy") {
		t.Fatalf("without an economy: %q", out)
	}
}

func TestRadio(t *testing.T) {
	s, kat := newTestServer(t)
	for in, want := range map[string]string{"Market": "market", " 42 \nrest": "42", "my shop!": "my-shop", "": "", "!!!": "",
		strings.Repeat("x", 80): strings.Repeat("x", radioFreqLen)} {
		if got := radioFreq(in); got != want {
			t.Fatalf("radioFreq(%q) = %q", in, got)
		}
	}
	// computers a, b, c: a and b each beside a radio on "market", 30 chunks apart; c beside one on "other"
	comp := func(cx int64, x int16, src string) (objKey, *LuaVM) {
		s.place(kat, cx, 0, Object{Kind: KindComputer, X: x, Y: 40, Z: 40, SX: 4, SY: 4, SZ: 4})
		objs := s.store.Ensure(cx, 0).Objects
		id := objs[len(objs)-1].ID
		s.setText(kat, cx, 0, id, 1, src)
		k := objKey{cx, 0, id}
		vm, _ := s.comps[k].(*LuaVM)
		if vm == nil {
			t.Fatalf("computer did not start: %s", heard(kat))
		}
		return k, vm
	}
	radio := func(cx int64, x int16, freq string) uint32 {
		s.place(kat, cx, 0, Object{Kind: KindRadio, X: x, Y: 40, Z: 40, SX: 2, SY: 2, SZ: 1})
		objs := s.store.Ensure(cx, 0).Objects
		id := objs[len(objs)-1].ID
		s.setText(kat, cx, 0, id, 0, freq)
		return id
	}
	wait := "while true do sleep(1) end"
	ka, _ := comp(0, 40, wait)
	kb, vb := comp(30, 40, wait)
	_, vc := comp(60, 40, wait)
	kd, vd := comp(90, 40, wait) // no radio near it
	ha := &compHost{s: s, key: ka}
	hd := &compHost{s: s, key: kd}

	if problem := ha.Radio("", "hello"); !strings.Contains(problem, "no tuned radio") {
		t.Fatalf("no radio yet: %q", problem)
	}
	ra := radio(0, 60, "Market") // 5 m from a
	heard(kat)
	radio(30, 60, "market")
	if out := heard(kat); !strings.Contains(out, "tuned to market") {
		t.Fatalf("tuning: %q", out)
	}
	radio(60, 60, "other")
	radio(0, 200, "far") // 40 m from a: out of reach
	if got := ha.Radios(); len(got) != 1 || got[0] != "market" {
		t.Fatalf("radios(): %v", got)
	}

	// a player standing by b's radio hears it; kat by a's radio does too; one far away does not
	bob := &player{id: 2, nick: "bob", fp: strings.Repeat("0b", 32), tag: "0b0b0b", out: make(chan []byte, 1<<14), done: make(chan struct{})}
	cat := &player{id: 3, nick: "cat", fp: strings.Repeat("0c", 32), tag: "0c0c0c", out: make(chan []byte, 1<<14), done: make(chan struct{})}
	s.players[2], s.players[3] = bob, cat
	bob.cx, bob.x, bob.y, bob.z = 30, 16, 10, 10
	cat.cx, cat.x, cat.y, cat.z = 60, 16, 10, 10
	kat.cx, kat.x, kat.y, kat.z = 0, 16, 10, 10
	heard(kat)

	if problem := ha.Radio("", "wood for sale"); problem != "" {
		t.Fatal(problem)
	}
	next := func(vm *LuaVM) string {
		text, from, ok := vm.next()
		if !ok {
			return ""
		}
		return from + "|" + text
	}
	if got := next(vb); got != "radio:market|wood for sale" {
		t.Fatalf("b heard %q", got)
	}
	if got := next(vc) + next(vd) + next(s.comps[ka].(*LuaVM)); got != "" {
		t.Fatalf("someone who should not have heard did: %q", got)
	}
	if out := heard(bob); !strings.Contains(out, "[radio market]") || !strings.Contains(out, "wood for sale") {
		t.Fatalf("bob by the radio heard %q", out)
	}
	if out := heard(kat); !strings.Contains(out, "wood for sale") {
		t.Fatalf("kat by the sending radio heard %q", out)
	}
	if out := heard(cat); out != "" {
		t.Fatalf("cat, by a radio on another frequency, heard %q", out)
	}
	// limits and refusals
	if problem := ha.Radio("", "again"); !strings.Contains(problem, "one broadcast a second") {
		t.Fatalf("no rate limit: %q", problem)
	}
	ha.lastRadio = time.Time{}
	if problem := ha.Radio("other", "x"); !strings.Contains(problem, "no radio here is tuned to other") {
		t.Fatalf("a frequency with no radio here: %q", problem)
	}
	if problem := ha.Radio("", "   "); !strings.Contains(problem, "nothing to say") {
		t.Fatalf("an empty broadcast: %q", problem)
	}
	if problem := hd.Radio("market", "x"); !strings.Contains(problem, "no tuned radio") {
		t.Fatalf("a computer with no radio: %q", problem)
	}
	if problem := ha.Radio("MARKET", strings.Repeat("y", 500)); problem != "" {
		t.Fatal(problem)
	}
	if got := next(vb); len(got) != len("radio:market|")+radioMsgLen {
		t.Fatalf("a long broadcast came through %d long", len(got))
	}
	// a radio says one thing a second out loud, however many computers talk
	if out := heard(bob); strings.Contains(out, "yyy") {
		t.Fatal("players were told twice within a second")
	}

	// retuning and removing radios
	s.setText(kat, 0, 0, ra, 0, "other")
	ha.lastRadio = time.Time{}
	if problem := ha.Radio("", "to the others"); problem != "" {
		t.Fatal(problem)
	}
	if got := next(vc) + "/" + next(vb); got != "radio:other|to the others/" {
		t.Fatalf("after retuning: %q", got)
	}
	s.remove(kat, 0, 0, ra)
	ha.lastRadio = time.Time{}
	if problem := ha.Radio("", "x"); !strings.Contains(problem, "no tuned radio") || len(s.radios["other"]) != 1 {
		t.Fatalf("after removing the radio: %q, %d left", problem, len(s.radios["other"]))
	}
	// a blank radio is off
	rb := radio(0, 60, "")
	if _, tuned := s.radioAt[objKey{0, 0, rb}]; tuned {
		t.Fatal("a blank radio is tuned")
	}
	// a frequency holds only so many radios
	for i := 0; i < radioMaxPerFreq+3; i++ {
		s.place(kat, 200+int64(i), 0, Object{Kind: KindRadio, X: 40, Y: 40, Z: 40, SX: 2, SY: 2, SZ: 1})
		s.setText(kat, 200+int64(i), 0, s.store.Ensure(200+int64(i), 0).Objects[0].ID, 0, "crowd")
	}
	if n := len(s.radios["crowd"]); n != radioMaxPerFreq {
		t.Fatalf("%d radios on one frequency", n)
	}
	if out := heard(kat); !strings.Contains(out, "pick another") {
		t.Fatalf("a full frequency: %q", out)
	}
	// radios found again when their chunk comes back from disk
	s.radios, s.radioAt = map[string]map[objKey]bool{}, map[objKey]string{}
	s.chunkLoaded(30, 0, s.store.Ensure(30, 0))
	if len(s.radios["market"]) != 1 {
		t.Fatal("a stored radio was not registered on load")
	}
	_ = kb
}

func TestLuaRadio(t *testing.T) {
	_, h, scr := runLua(t, `
		print(radio("hello"))
		print(radio("hi there", "market"))
		print(radio("x", "nowhere"))
		print(#radios(), radios()[1], radios()[2])
	`, 2*time.Second)
	out := strings.Join(strings.Fields(flat(scr)), " ")
	for _, want := range []string{"true", "false no radio here is tuned to nowhere", "2 market 42"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
	said := strings.Join(h.said, ";")
	if !strings.Contains(said, "radio:=hello") || !strings.Contains(said, "radio:market=hi there") {
		t.Fatalf("host heard %q", said)
	}
}
