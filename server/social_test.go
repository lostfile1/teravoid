package main

import (
	"strings"
	"testing"
	"time"
)

func threePlayers(t *testing.T) (*server, *player, *player, *player, func(*player, string) string) {
	s, kat := newTestServer(t)
	mk := func(id uint32, nick, hex string) *player {
		p := &player{id: id, nick: nick, fp: strings.Repeat(hex, 32), tag: strings.Repeat(hex, 3), out: make(chan []byte, 1<<14), done: make(chan struct{}), found: map[string]uint8{}}
		s.players[id] = p
		return p
	}
	bob, cat := mk(2, "bob", "0b"), mk(3, "cat", "0c")
	as := func(p *player, line string) string {
		heard(p)
		p.lastDeny, p.lastRadio, p.lastMap = time.Time{}, time.Time{}, time.Time{}
		s.command(p, line)
		return heard(p)
	}
	return s, kat, bob, cat, as
}

func TestFriends(t *testing.T) {
	s, kat, bob, cat, as := threePlayers(t)
	s.allowTP = true
	if out := as(kat, "/friends"); !strings.Contains(out, "no friends yet") {
		t.Fatal(out)
	}
	for line, want := range map[string]string{"/friend add kat": "that is you", "/friend add nobody": "", "/friend accept bob": "has not asked", "/friend go bob": "not a friend",
		"/friend remove bob": "not on your friend list", "/friend let bob": "has not asked to join", "/friend": "/friend add"} {
		if out := as(kat, line); !strings.Contains(out, want) || out == "" {
			t.Fatalf("%s: %q", line, out)
		}
	}
	// asking, and the other side agreeing
	if out := as(kat, "/friend add bob"); !strings.Contains(out, "asked bob") || !strings.Contains(heard(bob), "kat#ababab wants to be your friend") {
		t.Fatal(out)
	}
	if out := as(kat, "/friend add bob"); !strings.Contains(out, "asked bob already") {
		t.Fatal(out)
	}
	if s.areFriends(kat.fp, bob.fp) {
		t.Fatal("friends before the other side agreed")
	}
	if out := as(bob, "/friends"); !strings.Contains(out, "kat#ababab wants to be your friend") {
		t.Fatal(out)
	}
	if out := as(bob, "/friend accept kat"); !strings.Contains(out, "you and kat are friends now") || !strings.Contains(heard(kat), "bob#0b0b0b is your friend now") {
		t.Fatal(out)
	}
	if !s.areFriends(kat.fp, bob.fp) || !s.areFriends(bob.fp, kat.fp) {
		t.Fatal("not friends both ways")
	}
	// asking someone who already asked you is a yes
	as(cat, "/friend add kat")
	if out := as(kat, "/friend add cat"); !strings.Contains(out, "friends now") {
		t.Fatal(out)
	}
	// declining is quiet
	as(cat, "/friend add bob")
	if out := as(bob, "/friend decline cat"); !strings.Contains(out, "declined cat") || heard(cat) != "" || s.areFriends(bob.fp, cat.fp) {
		t.Fatal(out)
	}
	bob.cx, bob.cz = 7, -2
	if out := as(kat, "/friends"); !strings.Contains(out, "bob#0b0b0b (chunk 7, -2)") || !strings.Contains(out, "cat#0c0c0c") {
		t.Fatal(out)
	}

	// joining a friend needs their yes
	bob.x, bob.y, bob.z = 11, 22, 33
	if out := as(kat, "/friend go bob"); !strings.Contains(out, "asked bob") || kat.cx == 7 {
		t.Fatal(out)
	}
	if out := heard(bob); !strings.Contains(out, "/friend let kat") {
		t.Fatalf("bob was told %q", out)
	}
	if out := as(bob, "/friend let cat"); !strings.Contains(out, "has not asked to join") || kat.cx == 7 {
		t.Fatal("the wrong name let someone in: " + out)
	}
	if out := as(bob, "/friend let kat"); !strings.Contains(out, "kat has joined you") || kat.cx != 7 || kat.cz != -2 || kat.x != 11 {
		t.Fatalf("let: %s (kat at %d, %d)", out, kat.cx, kat.cz)
	}
	if out := as(bob, "/friend let kat"); !strings.Contains(out, "has not asked") {
		t.Fatal("one yes let them in twice")
	}
	// strangers cannot ask to join; neither can anyone where teleporting is off
	if out := as(cat, "/friend go bob"); !strings.Contains(out, "not a friend") {
		t.Fatal(out)
	}
	s.allowTP = false
	if out := as(bob, "/friend go kat"); !strings.Contains(out, "teleporting is not allowed") {
		t.Fatal(out)
	}
	s.allowTP = true
	// a request that is not answered in a minute is gone
	as(bob, "/friend go kat")
	v := s.friends.visits[kat.fp]
	v.until = time.Now().Add(-time.Second)
	s.friends.visits[kat.fp] = v
	if out := as(kat, "/friend let bob"); !strings.Contains(out, "has not asked") {
		t.Fatal("a stale request still worked")
	}

	// friends hear each other come and go
	heard(kat)
	s.friendsJoin(bob)
	if out := heard(kat); !strings.Contains(out, "your friend bob#0b0b0b is here") {
		t.Fatalf("join: %q", out)
	}
	if out := heard(bob); !strings.Contains(out, "friends here: kat") {
		t.Fatalf("join, own: %q", out)
	}
	heard(cat)
	s.socialLeave(bob)
	if out := heard(kat); !strings.Contains(out, "your friend bob#0b0b0b left") || heard(cat) != "" {
		t.Fatalf("leave: %q", out)
	}

	// removing is both ways and quiet
	if out := as(kat, "/friend remove bob"); !strings.Contains(out, "no longer your friend") || s.areFriends(bob.fp, kat.fp) || heard(bob) != "" {
		t.Fatal(out)
	}
	// friends are kept
	s.saveFriends()
	s2 := &server{dir: s.dir, players: map[uint32]*player{}}
	if !s2.areFriends(kat.fp, cat.fp) || s2.areFriends(kat.fp, bob.fp) {
		t.Fatal("friends were not saved")
	}
	// an away friend can be removed by name
	delete(s.players, cat.id)
	if out := as(kat, "/friends"); !strings.Contains(out, "away: cat#0c0c0c") {
		t.Fatal(out)
	}
	if out := as(kat, "/friend remove cat"); !strings.Contains(out, "no longer") {
		t.Fatal(out)
	}
}

func TestParties(t *testing.T) {
	s, kat, bob, cat, as := threePlayers(t)
	if out := as(kat, "/p hello"); !strings.Contains(out, "not in a party") {
		t.Fatal(out)
	}
	if out := as(bob, "/party join kat"); !strings.Contains(out, "no invitation") {
		t.Fatal(out)
	}
	if out := as(kat, "/party invite bob"); !strings.Contains(out, "invited bob") || !strings.Contains(heard(bob), "/party join kat") {
		t.Fatal(out)
	}
	if s.partyOf(bob.fp) != nil {
		t.Fatal("in the party before saying yes")
	}
	if out := as(bob, "/party join kat"); !strings.Contains(out, "bob#0b0b0b joined the party") || !strings.Contains(heard(kat), "joined the party") {
		t.Fatal(out)
	}
	// party chat reaches the party and nobody else
	s.command(bob, "/p over here")
	if out := heard(kat); !strings.Contains(out, "[party] bob#0b0b0b") || !strings.Contains(out, "over here") {
		t.Fatalf("party chat: %q", out)
	}
	if !strings.Contains(heard(bob), "over here") || heard(cat) != "" {
		t.Fatal("party chat went to the wrong people")
	}
	// only the leader invites; someone in a party cannot be poached
	if out := as(bob, "/party invite cat"); !strings.Contains(out, "only the party's leader") {
		t.Fatal(out)
	}
	if out := as(cat, "/party invite bob"); !strings.Contains(out, "in a party already") {
		t.Fatal(out)
	}
	as(kat, "/party invite cat")
	as(cat, "/party join")
	bob.cx, bob.cz = 4, 5
	if out := as(kat, "/party"); !strings.Contains(out, "bob#0b0b0b (chunk 4, 5)") || !strings.Contains(out, "kat#ababab (chunk 0, 0) leads") || !strings.Contains(out, "cat#") {
		t.Fatal(out)
	}

	// /trust party: everyone in it may build in the plot
	s.claims = append(s.claims, claim{Cx: 0, Cz: 0, R: 1, Owner: kat.fp})
	if out := as(kat, "/trust party"); !strings.Contains(out, "bob, cat") {
		t.Fatal(out)
	}
	if !s.claims[0].allows(bob) || !s.claims[0].allows(cat) {
		t.Fatal("the party cannot build")
	}
	if out := as(bob, "/trust party"); !strings.Contains(out, "stand in a plot you own") {
		t.Fatal("a guest shared someone else's plot: " + out)
	}

	// kicking, leaving, and the leader leaving
	if out := as(bob, "/party kick cat"); !strings.Contains(out, "only a party's leader") {
		t.Fatal(out)
	}
	if out := as(kat, "/party kick cat"); !strings.Contains(heard(cat), "taken out") || s.partyOf(cat.fp) != nil {
		t.Fatal(out)
	}
	as(kat, "/party invite cat")
	as(cat, "/party join kat")
	heard(bob)
	s.socialLeave(kat) // the leader goes
	if out := heard(bob); !strings.Contains(out, "kat left the server and the party") || !strings.Contains(out, "leads the party now") {
		t.Fatalf("leader left: %q", out)
	}
	if pt := s.partyOf(bob.fp); pt == nil || pt.leader == kat.fp || len(pt.members) != 2 {
		t.Fatal("the party did not survive its leader")
	}
	as(bob, "/party leave")
	if len(s.parties) != 0 || !strings.Contains(heard(cat), "the party is over") {
		t.Fatal("a party of one is still a party")
	}
	// a full party
	for i := 0; i < partyMax+2; i++ {
		p := &player{id: uint32(100 + i), nick: "p" + itoa(i), fp: strings.Repeat("a", 60) + itoa(1000+i), tag: "t" + itoa(i), out: make(chan []byte, 1<<12), done: make(chan struct{})}
		s.players[p.id] = p
		as(bob, "/party invite "+p.nick)
		as(p, "/party join")
	}
	if n := len(s.partyOf(bob.fp).members); n != partyMax {
		t.Fatalf("a party of %d", n)
	}
}

func TestPlayerRadio(t *testing.T) {
	s, kat, bob, cat, as := threePlayers(t)
	if out := as(kat, "/radio hello"); !strings.Contains(out, "no tuned radio within 24 m") {
		t.Fatal(out)
	}
	put := func(cx int64, freq string, x int16) {
		s.place(kat, cx, 0, Object{Kind: KindRadio, X: x, Y: 40, Z: 40, SX: 2, SY: 2, SZ: 1})
		objs := s.store.Ensure(cx, 0).Objects
		s.setText(kat, cx, 0, objs[len(objs)-1].ID, 0, freq)
	}
	put(0, "market", 40)
	put(50, "market", 40)
	put(90, "other", 40)
	// a computer by the far radio
	s.place(kat, 50, 0, Object{Kind: KindComputer, X: 60, Y: 40, Z: 40, SX: 4, SY: 4, SZ: 4})
	objs := s.store.Ensure(50, 0).Objects
	s.setText(kat, 50, 0, objs[len(objs)-1].ID, 1, "while true do sleep(1) end")
	vm := s.comps[objKey{50, 0, objs[len(objs)-1].ID}].(*LuaVM)
	for _, p := range []*player{kat, bob, cat} {
		p.x, p.y, p.z = 12, 10, 10
	}
	bob.cx, cat.cx = 50, 90
	heard(kat)
	heard(bob)
	heard(cat)
	if out := as(kat, "/radio"); !strings.Contains(out, "radios here: market") {
		t.Fatal(out)
	}
	out := as(kat, "/radio anyone selling wood?")
	if !strings.Contains(out, "[radio market]") || !strings.Contains(out, "kat#ababab: anyone selling wood?") {
		t.Fatalf("the speaker heard %q", out)
	}
	if got := heard(bob); !strings.Contains(got, "kat#ababab: anyone selling wood?") {
		t.Fatalf("bob, far away by a radio, heard %q", got)
	}
	if got := heard(cat); got != "" {
		t.Fatalf("cat, on another frequency, heard %q", got)
	}
	if text, from, ok := vm.next(); !ok || from != "radio:market" || text != "kat#ababab: anyone selling wood?" {
		t.Fatalf("the computer heard %q from %q", text, from)
	}
	// one line a second
	s.command(kat, "/radio one")
	heard(kat)
	s.command(kat, "/radio two")
	if out := heard(kat); !strings.Contains(out, "one line a second") {
		t.Fatalf("no rate limit: %q", out)
	}
	// a muted player cannot use it to talk
	s.rankCmd([]string{"set", "bob", "muted"}, nil)
	if out := as(bob, "/radio psst"); strings.Contains(out, "psst") || strings.Contains(heard(kat), "psst") {
		t.Fatal("a muted player spoke on the radio")
	}
	// two radios in earshot: the frequency has to be named
	put(0, "other", 60)
	heard(kat)
	if out := as(kat, "/radio hello"); !strings.Contains(out, "several radios here") {
		t.Fatal(out)
	}
	if out := as(kat, "/radio other hello there"); !strings.Contains(out, "[radio other]") || !strings.Contains(out, "kat#ababab: hello there") || !strings.Contains(heard(cat), "hello there") {
		t.Fatalf("naming the frequency: %q", out)
	}
}

func TestVendor(t *testing.T) {
	s, kat, bob, _, as := threePlayers(t)
	s.ecoJoin(kat)
	s.ecoJoin(bob)
	bal := func(p *player) int64 { return s.acct(p.fp, p.nick).Balance }
	if price, label, kind, arg := vendSpec("40\nPlans for my tower\nbuild Tower"); price != 40 || label != "Plans for my tower" || kind != "build" || arg != "tower" {
		t.Fatalf("vendSpec: %d %q %q %q", price, label, kind, arg)
	}
	if _, _, kind, arg := vendSpec("5\n\nletter the code is 4471"); kind != "letter" || arg != "the code is 4471" {
		t.Fatalf("vendSpec letter: %q %q", kind, arg)
	}
	for _, bad := range []string{"40", "40\nx", "40\nx\nsword", "40\nx\nbuild", "40\nx\nletter   ", "40\nx\nbuild ../../etc"} {
		if _, _, kind, _ := vendSpec(bad); kind != "" {
			t.Fatalf("vendSpec(%q) sells %q", bad, kind)
		}
	}
	s.place(kat, 0, 0, Object{Kind: KindVendor, X: 40, Y: 40, Z: 40, SX: 2, SY: 3, SZ: 2})
	id := s.store.Ensure(0, 0).Objects[0].ID
	use := func(p *player) string {
		heard(p)
		s.use(p, 0, 0, id)
		return heard(p)
	}
	twice := func(p *player) string {
		use(p)
		if a := s.eco.asking[p.fp]; a != nil {
			a.made = time.Now().Add(-2 * tillConfirm)
		}
		return use(p)
	}
	if out := use(bob); !strings.Contains(out, "sells nothing yet") {
		t.Fatal(out)
	}
	// a letter
	heard(kat)
	s.setText(kat, 0, 0, id, 0, "15\nThe vault code\nletter the code is 4471")
	if out := heard(kat); !strings.Contains(out, "asks 15 credits, pays you, and gives the buyer: letter the code is 4471") {
		t.Fatalf("setting up: %q", out)
	}
	k0 := bal(kat)
	if out := use(bob); !strings.Contains(out, "this vendor (run by kat#ababab) asks 15 credits: The vault code") || strings.Contains(out, "4471") || bal(bob) != 100 {
		t.Fatalf("first press: %q", out)
	}
	as(bob, "/decline")
	out := twice(bob)
	if !strings.Contains(out, "paid 15 credits") || !strings.Contains(out, "hands you a letter") || !strings.Contains(out, "the code is 4471") || bal(bob) != 85 || bal(kat) != k0+15 {
		t.Fatalf("buying a letter: %q (bob %d)", out, bal(bob))
	}
	if out := as(bob, "/mail"); !strings.Contains(out, "the code is 4471") || !strings.Contains(out, "kat#ababab") {
		t.Fatalf("the letter is not in the mailbox: %q", out)
	}
	if out := heard(kat); !strings.Contains(out, "+15 credits from bob#0b0b0b at your vendor: The vault code") {
		t.Fatalf("kat was told %q", out)
	}
	// the keeper's own press costs nothing and gives nothing away
	if out := use(kat); !strings.Contains(out, "your own vendor") || bal(kat) != k0+15 {
		t.Fatal(out)
	}
	// changed between ask and yes: nothing paid
	use(bob)
	s.setText(kat, 0, 0, id, 0, "15\nThe vault code\nletter nothing, ha")
	s.eco.asking[bob.fp].made = time.Now().Add(-2 * tillConfirm)
	if out := use(bob); !strings.Contains(out, "has changed since it asked") || bal(bob) != 85 {
		t.Fatalf("a swapped letter was sold: %q", out)
	}

	// a build: only its author can sell it, and the buyer then owns it
	heard(kat)
	s.setText(kat, 0, 0, id, 0, "30\nMy tower\nbuild tower")
	if out := heard(kat); !strings.Contains(out, "no shared build called 'tower'") {
		t.Fatalf("a missing build: %q", out)
	}
	if out := use(bob); !strings.Contains(out, "not set up right") || bal(bob) != 85 {
		t.Fatal(out)
	}
	bp := `{"teravoid_blueprint":1,"objects":[{"kind":0,"x":0,"y":0,"z":0,"sx":1,"sy":1,"sz":1}]}`
	if out := s.buildShare(bob, "tower", []byte(bp)); !strings.Contains(out, "shared 'tower'") {
		t.Fatal(out)
	}
	heard(kat)
	s.setText(kat, 0, 0, id, 0, "30\nMy tower\nbuild tower ")
	if out := heard(kat); !strings.Contains(out, "only the player who shared 'tower' can sell it") {
		t.Fatalf("selling someone else's build: %q", out)
	}
	if out := use(bob); !strings.Contains(out, "not set up right") {
		t.Fatal(out)
	}
	kat.lastBuild = time.Time{}
	if out := s.buildShare(kat, "hall", []byte(bp)); !strings.Contains(out, "shared 'hall'") {
		t.Fatal(out)
	}
	as(kat, "/builds price hall 500") // dearer in the library than at the vendor
	s.setText(kat, 0, 0, id, 0, "30\n\nbuild hall")
	if s.bought("hall", bob.fp) {
		t.Fatal("owned before buying")
	}
	heard(bob)
	s.buildFetch(bob, "hall")
	if out := heard(bob); !strings.Contains(out, "costs 500 credits") {
		t.Fatalf("not locked: %q", out)
	}
	out = twice(bob)
	if !strings.Contains(out, "paid 30 credits") || !strings.Contains(out, "the build 'hall' is yours") || bal(bob) != 55 || !s.bought("hall", bob.fp) {
		t.Fatalf("buying a build: %q (bob %d)", out, bal(bob))
	}
	// pressing again does not charge twice
	if out := use(bob); !strings.Contains(out, "you already own the build 'hall'") || bal(bob) != 55 || s.eco.asking[bob.fp] != nil {
		t.Fatalf("bought twice: %q", out)
	}
	checkLedger(t, s)
}

func TestServerGates(t *testing.T) {
	for in, want := range map[string]string{"//play.example.org": "play.example.org", "//203.0.113.5:4790/": "203.0.113.5:4790", "//[::1]:4790": "[::1]:4790",
		"//": "", "//bad host": "", "//-x": "", "//a/b": "", "//" + strings.Repeat("a", 90): "", "//x;rm": ""} {
		if addr, far := gateServer(in); !far || addr != want {
			t.Fatalf("gateServer(%q) = %q, %v", in, addr, far)
		}
	}
	if _, far := gateServer("home"); far {
		t.Fatal("an ordinary gate name is taken for a server")
	}
	s, kat, _, _, _ := threePlayers(t)
	s.place(kat, 0, 0, Object{Kind: KindGate, X: 40, Y: 40, Z: 40, SX: 12, SY: 16, SZ: 2})
	id := s.store.Ensure(0, 0).Objects[0].ID
	s.setText(kat, 0, 0, id, 0, "out>//Play.Example.org:4790")
	drain := func() [][]byte {
		var all [][]byte
		for {
			select {
			case m := <-kat.out:
				all = append(all, m)
			default:
				return all
			}
		}
	}
	drain()
	s.use(kat, 0, 0, id)
	found := ""
	for _, m := range drain() {
		if len(m) > 5 && m[4] == MsgGoto {
			r := &rbuf{b: m[5:]}
			found = r.str()
		}
	}
	if found != "play.example.org:4790" || kat.cx != 0 {
		t.Fatalf("the gate offered %q", found)
	}
	s.setText(kat, 0, 0, id, 0, "out>//not a host")
	heard(kat)
	s.use(kat, 0, 0, id)
	if out := heard(kat); !strings.Contains(out, "address is not one") {
		t.Fatalf("a bad address: %q", out)
	}
}

func TestMapMarkers(t *testing.T) {
	s, kat, bob, cat, as := threePlayers(t)
	s.ecoJoin(kat)
	s.ecoJoin(bob)
	s.claims = append(s.claims, claim{Cx: 10, Cz: 10, R: 1, Owner: kat.fp, Name: "kat's farm"}, claim{Cx: 30, Cz: 0, R: 1, Owner: bob.fp, Trusted: map[string]string{kat.fp: "kat"}},
		claim{Cx: 60, Cz: 0, R: 1, Owner: cat.fp, Name: "private"})
	as(kat, "/friend add bob")
	as(bob, "/friend add kat")
	as(kat, "/party invite cat")
	as(cat, "/party join")
	bob.cx, bob.cz, cat.cx = 5, 6, -9
	as(bob, "/job post 20 dig a well")
	bob.lastJob = time.Time{}
	as(bob, "/job post 30 fix the roof")
	kat.lastJob = time.Time{}
	as(kat, "/job take 2")
	kat.found = map[string]uint8{}
	if lm, ok := s.placeLandmark(3, 4); ok {
		kat.found[lm.id] = lm.kind
	}
	kat.found["spire"] = 1
	for len(kat.out) > 0 {
		<-kat.out
	}
	kat.lastMap = time.Time{}
	s.sendMap(kat)
	var marks []string
	for len(kat.out) > 0 {
		m := <-kat.out
		if m[4] != MsgMap {
			continue
		}
		r := &rbuf{b: m[5:]}
		for n := int(r.u16()); n > 0; n-- {
			kind, cx, cz := r.u8(), r.i64(), r.i64()
			r.f32()
			r.f32()
			marks = append(marks, itoa(int(kind))+":"+itoa64(cx)+","+itoa64(cz)+":"+r.str())
		}
		if r.bad {
			t.Fatal("the map message is malformed")
		}
	}
	all := strings.Join(marks, " | ")
	for _, want := range []string{"0:0,0:spawn", "1:10,10:kat's farm", "2:30,0:a plot you can build in", "5:5,6:bob", "6:-9,0:cat", "4:5,6:job #1, 20 credits: dig a well",
		"7:5,6:your job #2: fix the roof", "The Decade Spire"} {
		if !strings.Contains(all, want) {
			t.Fatalf("missing %q in: %s", want, all)
		}
	}
	if strings.Contains(all, "private") {
		t.Fatal("someone else's plot is on the map")
	}
	// not more than once a second
	s.sendMap(kat)
	if len(kat.out) != 0 {
		t.Fatal("the map can be asked for without limit")
	}
}

func itoa64(n int64) string {
	if n < 0 {
		return "-" + itoa(int(-n))
	}
	return itoa(int(n))
}
