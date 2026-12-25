package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// bankBalance adds up the ledger: every balance must be explained by it.
func ledgerTotals(t *testing.T, s *server) map[string]int64 {
	t.Helper()
	sums := map[string]int64{}
	files, _ := filepath.Glob(filepath.Join(s.dir, "ledger", "*.jsonl"))
	for _, f := range files {
		fh, _ := os.Open(f)
		sc := bufio.NewScanner(fh)
		for sc.Scan() {
			var e struct {
				From, To string
				Amount   int64
			}
			if json.Unmarshal(sc.Bytes(), &e) != nil {
				t.Fatalf("bad ledger line: %s", sc.Text())
			}
			sums[e.From] -= e.Amount
			sums[e.To] += e.Amount
		}
		fh.Close()
	}
	return sums
}

func checkLedger(t *testing.T, s *server) {
	t.Helper()
	sums := ledgerTotals(t, s)
	for fp, a := range s.eco.Accounts {
		if sums[fp] != a.Balance {
			t.Fatalf("%s has %d but the ledger says %d", s.label(fp), a.Balance, sums[fp])
		}
		if a.Balance < 0 {
			t.Fatalf("%s is below zero: %d", s.label(fp), a.Balance)
		}
	}
}

func TestEconomy(t *testing.T) {
	s, kat := newTestServer(t)
	mk := func(id uint32, nick, hex string) *player {
		p := &player{id: id, nick: nick, fp: strings.Repeat(hex, 32), tag: strings.Repeat(hex, 3), out: make(chan []byte, 1<<14), done: make(chan struct{})}
		s.players[id] = p
		return p
	}
	bob, cat := mk(2, "bob", "0b"), mk(3, "cat", "0c")
	s.claimSize, s.claimMax = 4, 5
	as := func(p *player, line string) string {
		heard(p)
		p.lastDeny, p.lastPay = time.Time{}, time.Time{}
		s.command(p, line)
		return heard(p)
	}
	bal := func(p *player) int64 { return s.acct(p.fp, p.nick).Balance }

	// everyone starts with the same; the screen is told
	for _, p := range []*player{kat, bob, cat} {
		s.ecoJoin(p)
	}
	if bal(kat) != 100 || bal(bob) != 100 {
		t.Fatalf("starting money: %d %d", bal(kat), bal(bob))
	}
	msg := s.moneyMsg(kat)
	r := &rbuf{b: msg[5:]}
	if msg[4] != MsgMoney || r.u8() != 1 || r.i64() != 100 || r.str() != "credits" {
		t.Fatal("the money message is wrong")
	}
	if out := as(kat, "/money"); !strings.Contains(out, "you have 100 credits") || !strings.Contains(out, "10 credits for every 10 minutes") {
		t.Fatalf("/money: %s", out)
	}
	if got := s.money(1234567); got != "1,234,567 credits" {
		t.Fatal(got)
	}
	if s.money(1) != "1 credit" || s.money(0) != "0 credits" || s.money(-1250) != "-1,250 credits" {
		t.Fatal(s.money(1), s.money(0), s.money(-1250))
	}

	// paying: not straight away (throwaway keys must not feed a main one)
	if out := as(bob, "/pay kat 50"); !strings.Contains(out, "once you have played here for 30 minutes") || bal(kat) != 100 {
		t.Fatalf("a new player paid: %s", out)
	}
	// the wage: a minute counts only if you moved
	for i := 0; i < 30; i++ {
		bob.x += 3 // bob walks
		s.ecoMinute()
	}
	if a := s.acct(bob.fp, ""); a.Minutes != 30 || a.Balance != 130 {
		t.Fatalf("bob after 30 minutes walking: %d minutes, %d", a.Minutes, a.Balance)
	}
	if a := s.acct(kat.fp, ""); a.Minutes != 0 || a.Balance != 100 {
		t.Fatalf("kat stood still and has %d minutes, %d", a.Minutes, a.Balance)
	}
	// now bob can pay
	if out := as(bob, "/pay kat 50 for the lift"); !strings.Contains(out, "paid 50 credits to kat#ababab. You have 80 credits") {
		t.Fatalf("/pay: %s", out)
	}
	if out := heard(kat); !strings.Contains(out, "bob#0b0b0b paid you 50 credits: for the lift") || bal(kat) != 150 {
		t.Fatalf("kat was told %q and has %d", out, bal(kat))
	}
	for line, want := range map[string]string{
		"/pay kat 500":                  "not enough money",
		"/pay kat 0":                    "how much",
		"/pay kat -5":                   "how much",
		"/pay kat lots":                 "how much",
		"/pay kat 1.5":                  "how much",
		"/pay bob 5":                    "that is you",
		"/pay nobody 5":                 "nobody found",
		"/pay kat":                      "usage",
		"/pay kat 99999999999999999999": "how much",
	} {
		before := bal(bob) + bal(kat)
		if out := as(bob, line); !strings.Contains(out, want) || bal(bob)+bal(kat) != before {
			t.Fatalf("%s: %q", line, out)
		}
	}
	bob.lastPay = time.Time{}
	s.command(bob, "/pay kat 1")
	heard(bob)
	s.command(bob, "/pay kat 1")
	if out := heard(bob); !strings.Contains(out, "every couple of seconds") {
		t.Fatalf("no rate limit: %q", out)
	}
	as(bob, "/pay kat 1,0") // commas are allowed in amounts: this is 10
	if bal(bob) != 69 || bal(kat) != 161 {
		t.Fatalf("after the small payments: bob %d kat %d", bal(bob), bal(kat))
	}
	// someone offline is paid too, and told when they come back
	saveJSON(s.dir+"/players/"+strings.Repeat("0e", 32)+".json", savedPlayer{Nick: "eve"})
	if out := as(bob, "/pay eve 9 welcome"); !strings.Contains(out, "paid 9 credits to eve#0e0e0e") {
		t.Fatal(out)
	}
	eve := mk(5, "eve", "0e")
	s.ecoJoin(eve)
	if out := heard(eve); !strings.Contains(out, "bob#0b0b0b paid you 9 credits: welcome") || bal(eve) != 109 {
		t.Fatalf("eve on joining: %q, %d", out, bal(eve))
	}
	s.ecoJoin(eve)
	if out := heard(eve); strings.Contains(out, "paid you") {
		t.Fatal("eve was told twice")
	}
	if out := as(bob, "/money log"); !strings.Contains(out, "-9 credits to eve#0e0e0e: welcome") || !strings.Contains(out, "+10 credits from the bank: for playing") {
		t.Fatalf("/money log: %s", out)
	}
	if out := as(bob, "/money top"); !strings.Contains(out, "1. kat#ababab  161 credits") {
		t.Fatalf("/money top: %s", out)
	}

	// achievements pay
	before := bal(cat)
	s.award(cat, "builder")
	s.award(cat, "builder") // once only
	if bal(cat) != before+25 {
		t.Fatalf("achievement paid %d", bal(cat)-before)
	}

	// plots cost money: 9 chunks at 10 each; half back on giving it up
	kat.cx, kat.cz = 100, 100
	if out := as(kat, "/claim 1"); !strings.Contains(out, "It cost 90 credits") || bal(kat) != 161-90+25 { // +25: the landowner achievement
		t.Fatalf("claim: %q (has %d)", out, bal(kat))
	}
	kat.cx = 200
	if out := as(kat, "/claim 2"); !strings.Contains(out, "costs 250 credits") || !strings.Contains(out, "not enough money") || len(s.claims) != 1 {
		t.Fatalf("a plot too dear: %s", out)
	}
	kat.cx = 100
	had := bal(kat)
	if out := as(kat, "/unclaim"); !strings.Contains(out, "removed 1 plot") || bal(kat) != had+45 {
		t.Fatalf("unclaim: %s (has %d, had %d)", out, bal(kat), had)
	}
	// an admin's plot is free, and admins hand out money
	s.rankCmd([]string{"set", "kat", "admin"}, nil)
	had = bal(kat)
	if as(kat, "/claim 3"); bal(kat) != had || len(s.claims) != 1 {
		t.Fatalf("an admin paid for a plot: %d -> %d", had, bal(kat))
	}
	if out := as(bob, "/money give bob 1000000"); !strings.Contains(out, "may not hand out") || bal(bob) > 100 {
		t.Fatalf("a player made money: %s", out)
	}
	if out := as(kat, "/money give bob 1,000"); !strings.Contains(out, "bob#0b0b0b now has") || !strings.Contains(heard(bob), "") {
		t.Fatal(out)
	}
	had = bal(bob)
	as(kat, "/money take bob 50")
	if bal(bob) != had-50 {
		t.Fatal("take")
	}
	as(kat, "/money take bob 99999999") // never below nothing
	if bal(bob) != 0 {
		t.Fatalf("take all left %d", bal(bob))
	}
	as(kat, "/money set bob 300")
	if out := strings.Join(s.moneyAdmin([]string{"give", "cat", "200"}, nil), ""); bal(bob) != 300 || !strings.Contains(out, "cat#0c0c0c now has") {
		t.Fatalf("set and console give: bob %d, %s", bal(bob), out)
	}
	checkLedger(t, s)

	// shared builds with a price
	blueprint := []byte(`{"teravoid_blueprint":1,"objects":[{"kind":1,"dx":0,"dy":0,"dz":0,"rot":0,"sx":2,"sy":2,"sz":2,"color":1,"ch":0,"text":""}]}`)
	cat.lastBuild = time.Time{}
	s.buildPart(cat, "tower", uint32(len(blueprint)), 0, blueprint)
	heard(cat)
	if out := as(bob, "/builds price tower 40"); !strings.Contains(out, "only its author") {
		t.Fatal(out)
	}
	if out := as(cat, "/builds price tower 40"); !strings.Contains(out, "now costs 40 credits") {
		t.Fatal(out)
	}
	for _, bad := range []string{"/builds price tower -1", "/builds price tower lots", "/builds price tower 99999999", "/builds price tower"} {
		if out := as(cat, bad); strings.Contains(out, "now costs") || s.buildIndex()["tower"].Price != 40 {
			t.Fatalf("%s: %s", bad, out)
		}
	}
	if out := as(bob, "/builds"); !strings.Contains(out, "tower   1 pieces, by cat#0c0c0c") || !strings.Contains(out, ", 40 credits") {
		t.Fatalf("/builds: %s", out)
	}
	gotBuild := func(p *player) bool {
		got := false
		for len(p.out) > 0 {
			if b := <-p.out; b[4] == MsgBuildData {
				got = true
			}
		}
		return got
	}
	gotBuild(bob)
	s.buildFetch(bob, "tower") // /bp get, without paying
	if gotBuild(bob) || bal(bob) != 300 {
		t.Fatal("a priced build was handed over for nothing")
	}
	catHad := bal(cat)
	s.command(bob, "/builds buy tower")
	if !gotBuild(bob) || bal(bob) != 260 || bal(cat) != catHad+40 {
		t.Fatalf("buying: bob %d, cat %d (had %d)", bal(bob), bal(cat), catHad)
	}
	s.command(bob, "/builds buy tower") // again: already his
	s.buildFetch(bob, "tower")
	if bal(bob) != 260 || bal(cat) != catHad+40 {
		t.Fatal("charged twice for the same build")
	}
	gotBuild(cat)
	s.buildFetch(cat, "tower") // the author never pays
	if !gotBuild(cat) || bal(cat) != catHad+40 {
		t.Fatal("the author could not fetch their own build")
	}
	as(kat, "/money set eve 5")
	if out := as(eve, "/builds buy tower"); !strings.Contains(out, "not enough money") || gotBuild(eve) {
		t.Fatalf("eve bought with 5 credits: %s", out)
	}
	// a new version keeps its price and its buyers
	cat.lastBuild = time.Time{}
	s.buildPart(cat, "tower", uint32(len(blueprint)), 0, blueprint)
	if s.buildIndex()["tower"].Price != 40 || !s.bought("tower", bob.fp) {
		t.Fatal("a new version lost its price or buyers")
	}
	// all of this is still there after a restart
	s.ecoSave()
	s2 := &server{dir: s.dir, players: map[uint32]*player{}}
	if s2.acct(bob.fp, "").Balance != 260 || !s2.bought("tower", bob.fp) || s2.buildIndex()["tower"].Price != 40 {
		t.Fatal("the economy was not saved")
	}
	as(cat, "/builds price tower 0")
	gotBuild(eve)
	if s.buildFetch(eve, "tower"); !gotBuild(eve) {
		t.Fatal("a build made free still costs")
	}
	checkLedger(t, s)
}

// Computers handle money: charge asks and waits for /accept; payout pays.
func TestEconomyComputers(t *testing.T) {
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
	// kat's shop: a computer she placed and programmed; bob stands next to it
	s.place(kat, 0, 0, Object{Kind: KindComputer, X: 40, Y: 40, Z: 40, SX: 4, SY: 4, SZ: 4})
	id := s.store.Ensure(0, 0).Objects[0].ID
	s.setText(kat, 0, 0, id, 0, "sleep(1)")
	h := &compHost{s: s, key: objKey{0, 0, id}}
	kat.cx, kat.cz, kat.x, kat.y, kat.z = 0, 0, 12, 10, 12
	bob.cx, bob.cz, bob.x, bob.y, bob.z = 0, 0, 14, 10, 10
	heard(bob)

	if h.Closest() != "bob#0b0b0b" && h.Closest() != "kat#ababab" {
		t.Fatalf("who(): %q", h.Closest())
	}
	k0 := bal(kat) // what kat has once her shop is set up (placing things earns achievements)
	if h.Balance() != k0 || h.Currency() != "credits" {
		t.Fatalf("balance() %d currency() %q", h.Balance(), h.Currency())
	}
	// nothing moves until the player says yes
	ask, problem := h.Charge("bob#0b0b0b", 25, "one ticket")
	if problem != "" || h.ChargeState(ask) != 0 || bal(bob) != 100 {
		t.Fatalf("charge: %q", problem)
	}
	if out := heard(bob); !strings.Contains(out, "asks you for 25 credits: one ticket") || !strings.Contains(out, "/accept") || !strings.Contains(out, "run by kat#ababab") {
		t.Fatalf("what bob saw: %q", out)
	}
	// while he decides, nothing else may ask him
	if _, problem := h.Charge("bob#0b0b0b", 5, ""); !strings.Contains(problem, "deciding") {
		t.Fatalf("a second request: %q", problem)
	}
	if out := as(bob, "/accept"); !strings.Contains(out, "paid 25 credits to kat#ababab. You have 75 credits") {
		t.Fatalf("/accept: %s", out)
	}
	if h.ChargeState(ask) != 1 || bal(bob) != 75 || bal(kat) != k0+25 {
		t.Fatalf("after accepting: state %d, bob %d, kat %d", h.ChargeState(ask), bal(bob), bal(kat))
	}
	if out := as(bob, "/accept"); !strings.Contains(out, "nothing is asking") || bal(bob) != 75 {
		t.Fatal("accepting twice paid twice")
	}
	// refusing: nothing is paid, and the shop may not nag
	ask, _ = h.Charge("bob#0b0b0b", 60, "")
	if out := as(bob, "/decline"); !strings.Contains(out, "Nothing was paid") || h.ChargeState(ask) != 2 || bal(bob) != 75 {
		t.Fatalf("/decline: %s", out)
	}
	if _, problem := h.Charge("bob#0b0b0b", 60, ""); !strings.Contains(problem, "said no") {
		t.Fatalf("asked again straight after a no: %q", problem)
	}
	s.eco.refused = map[string]time.Time{}
	// more than he has: accepting fails, nothing moves
	ask, _ = h.Charge("bob#0b0b0b", 500, "")
	if out := as(bob, "/accept"); !strings.Contains(out, "not enough money") || h.ChargeState(ask) != 2 || bal(bob) != 75 {
		t.Fatalf("accepting more than he has: %s", out)
	}
	s.eco.refused = map[string]time.Time{}
	// no answer in time
	ask, _ = h.Charge("bob#0b0b0b", 5, "")
	s.eco.asks[ask].expires = time.Now().Add(-time.Second)
	if h.ChargeState(ask) != 2 {
		t.Fatal("an unanswered request did not run out")
	}
	if out := as(bob, "/accept"); !strings.Contains(out, "nothing is asking") || bal(bob) != 75 {
		t.Fatal("accepted after time ran out")
	}
	s.eco.refused = map[string]time.Time{}
	// leaving in the middle of deciding ends the request, and is not held against them
	ask, _ = h.Charge("bob#0b0b0b", 5, "")
	s.ecoLeave(bob)
	if h.ChargeState(ask) != 2 || len(s.eco.refused) != 0 || bal(bob) != 75 {
		t.Fatal("a request outlived the player leaving")
	}
	if ask, problem = h.Charge("bob#0b0b0b", 5, ""); problem != "" {
		t.Fatalf("after coming back: %q", problem)
	}
	s.closeAsk(s.eco.asks[ask], 2)
	s.eco.refused = map[string]time.Time{}
	// who can be asked: only someone here, by their full name
	for who, want := range map[string]string{"bob": "close enough", "nobody#123456": "close enough", "bob#0b0b0c": "close enough"} {
		if _, problem := h.Charge(who, 5, ""); !strings.Contains(problem, want) {
			t.Fatalf("charge(%q): %q", who, problem)
		}
	}
	bob.cx = 3 // chunks away
	if _, problem := h.Charge("bob#0b0b0b", 5, ""); !strings.Contains(problem, "close enough") {
		t.Fatalf("charged someone far away: %q", problem)
	}
	bob.cx = 0
	for _, amount := range []int64{0, -5, ecoMaxAmount + 1} {
		if _, problem := h.Charge("bob#0b0b0b", amount, ""); !strings.Contains(problem, "not an amount") {
			t.Fatalf("charge of %d: %q", amount, problem)
		}
		if problem := h.Payout("bob#0b0b0b", amount, ""); !strings.Contains(problem, "not an amount") {
			t.Fatalf("payout of %d: %q", amount, problem)
		}
	}

	// payouts come from the programmer's own money
	if problem := h.Payout("bob#0b0b0b", 30, "you won"); problem != "" || bal(bob) != 105 || bal(kat) != k0-5 {
		t.Fatalf("payout: %q, bob %d, kat %d", problem, bal(bob), bal(kat))
	}
	if out := heard(bob); !strings.Contains(out, "+30 credits from kat#ababab: you won") {
		t.Fatalf("bob was told %q", out)
	}
	if problem := h.Payout("bob#0b0b0b", 5000, ""); !strings.Contains(problem, "not enough money") || bal(kat) != k0-5 {
		t.Fatalf("a payout beyond the owner's money: %q", problem)
	}
	// the owner testing her own machine: it answers, and no money moves
	ask, problem = h.Charge("kat#ababab", 10, "")
	if problem != "" {
		t.Fatal(problem)
	}
	if out := as(kat, "/accept"); !strings.Contains(out, "no money moved") || h.ChargeState(ask) != 1 || bal(kat) != k0-5 {
		t.Fatalf("self test: %s", out)
	}
	if problem := h.Payout("kat#ababab", 10, ""); problem != "" || bal(kat) != k0-5 {
		t.Fatal("paying yourself changed your money")
	}
	// a machine cannot be made to rain money: so many payouts a minute
	as(bob, "/pay kat 1") // (bob has not played 30 minutes: refused, harmless)
	s.transfer(ecoBank, kat.fp, 1000, "test")
	h2 := &compHost{s: s, key: objKey{0, 0, id}}
	paid := 0
	for i := 0; i < ecoPayoutsPer+20; i++ {
		if h2.Payout("bob#0b0b0b", 1, "") == "" {
			paid++
		}
	}
	if paid != ecoPayoutsPer {
		t.Fatalf("%d payouts in a minute", paid)
	}

	// THE RULE: a computer handles the money of whoever wrote its program.
	// bob rewrites kat's shop to pay himself: now it is his money it handles, not hers.
	katHad, bobHad := bal(kat), bal(bob)
	s.setText(bob, 0, 0, id, 0, "payout(who(), 999999)")
	if c := coder(&s.store.Ensure(0, 0).Objects[0]); c != bob.fp {
		t.Fatalf("the programmer is %s", s.label(c))
	}
	h3 := &compHost{s: s, key: objKey{0, 0, id}}
	if problem := h3.Payout("bob#0b0b0b", 500, ""); problem != "" || bal(kat) != katHad || bal(bob) != bobHad {
		t.Fatalf("bob drained kat by editing her program: %q, kat %d -> %d", problem, katHad, bal(kat))
	}
	if problem := h3.Payout("kat#ababab", 20, ""); problem != "" || bal(kat) != katHad+20 || bal(bob) != bobHad-20 {
		t.Fatal("after bob's edit, payouts should come from bob")
	}
	// running a program does not change whose it is; saving the same text does not either
	s.setText(bob, 0, 0, id, 0, "sleep(100)")
	s.setText(kat, 0, 0, id, 1, "sleep(100)")
	if c := coder(&s.store.Ensure(0, 0).Objects[0]); c != bob.fp {
		t.Fatal("running someone's program made it yours")
	}
	if vm := s.comps[objKey{0, 0, id}]; vm != nil {
		vm.Kill()
	}
	checkLedger(t, s)

	// with the economy off nothing costs or pays
	off, pat := newTestServer(t)
	off.eco = economy{on: false, currency: "credits", plotPrice: 10}
	off.claimSize, off.claimMax = 4, 5
	if out := func() string { heard(pat); off.command(pat, "/money"); return heard(pat) }(); !strings.Contains(out, "no economy") {
		t.Fatal(out)
	}
	if off.plotCost(3) != 0 || off.transfer(ecoBank, pat.fp, 5, "") == "" {
		t.Fatal("money moved with the economy off")
	}
	off.command(pat, "/claim 1")
	if len(off.claims) != 1 {
		t.Fatal("with no economy a plot should be free")
	}
	hoff := &compHost{s: off, key: objKey{0, 0, 1}}
	if _, problem := hoff.Charge("pat#000000", 5, ""); !strings.Contains(problem, "no economy") {
		t.Fatal(problem)
	}
}

// The Lua side of money.
func TestLuaMoney(t *testing.T) {
	h := &testHost{ch: map[int]float64{}}
	vm, err := CompileLua(`
print(who(), balance(), currency())
print(payout(who(), 50, "prize"))
print(payout(who(), 5000))
print(charge("nobody#000000", 5))
local ok, why = charge(who(), 25, "a ticket")
print(ok, why)
ok, why = charge(who(), 25)
print(ok, why)`, h)
	if err != nil {
		t.Fatal(err)
	}
	vm.Start()
	step := func(n int) {
		for i := 0; i < n && !vm.Done(); i++ {
			vm.Grant()
			time.Sleep(200 * time.Microsecond)
		}
	}
	step(100) // waiting in the first charge
	scr, _, _ := vm.Screen()
	if !strings.HasSuffix(flat(scr), "false nobody called nobody#000000 is close enough") {
		t.Fatalf("before any answer: %q", scr)
	}
	h.set(9000, 1) // they accept
	step(200)      // the program has moved on to its second request
	h.set(9000, 2) // which they refuse
	step(3000)
	if !vm.Done() {
		mustKill(t, vm)
		t.Fatal("still waiting")
	}
	scr, _, _ = vm.Screen()
	want := "kat#ababab 1234 credits\ntrue\nfalse not enough money\nfalse nobody called nobody#000000 is close enough\ntrue nil\nfalse they did not pay"
	if flat(scr) != flat(want) {
		t.Fatalf("screen:\n%q\nwant:\n%q", flat(scr), flat(want))
	}
	if got := fmt.Sprint(h.said); !strings.Contains(got, "payout kat#ababab 50 prize") || !strings.Contains(got, "charge kat#ababab 25 a ticket") {
		t.Fatalf("the host saw: %s", got)
	}
	// a program waiting for a payment can still be stopped
	h2 := &testHost{ch: map[int]float64{}}
	vm2, _ := CompileLua(`charge(who(), 5)`, h2)
	vm2.Start()
	for i := 0; i < 50; i++ {
		vm2.Grant()
		time.Sleep(200 * time.Microsecond)
	}
	mustKill(t, vm2)
}
