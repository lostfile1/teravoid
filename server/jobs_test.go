package main

import (
	"strings"
	"testing"
	"time"
)

func TestJobBoard(t *testing.T) {
	s, kat := newTestServer(t)
	mk := func(id uint32, nick, hex string) *player {
		p := &player{id: id, nick: nick, fp: strings.Repeat(hex, 32), tag: strings.Repeat(hex, 3), out: make(chan []byte, 1<<14), done: make(chan struct{})}
		s.players[id] = p
		return p
	}
	bob, cat := mk(2, "bob", "0b"), mk(3, "cat", "0c")
	s.allowTP = true
	as := func(p *player, line string) string {
		heard(p)
		p.lastDeny, p.lastJob = time.Time{}, time.Time{}
		s.command(p, line)
		return heard(p)
	}
	bal := func(p *player) int64 { return s.acct(p.fp, p.nick).Balance }
	held := func() int64 {
		if a := s.eco.Accounts[jobEscrow]; a != nil {
			return a.Balance
		}
		return 0
	}
	for _, p := range []*player{kat, bob, cat} {
		s.ecoJoin(p)
	}
	s.transfer(ecoBank, kat.fp, 900, "test") // kat has 1000

	if out := as(bob, "/jobs"); !strings.Contains(out, "no open jobs") {
		t.Fatal(out)
	}
	// posting: the reward leaves the poster at once and waits on the board
	kat.cx, kat.cz, kat.x, kat.y, kat.z = 12, -3, 20, 30, 40
	out := as(kat, "/job post 200   build a bridge over this river  ")
	if !strings.Contains(out, "posted job #1") || !strings.Contains(out, "200 credits is held") || bal(kat) != 800 || held() != 200 {
		t.Fatalf("post: %s (kat %d, held %d)", out, bal(kat), held())
	}
	if out := heard(bob); !strings.Contains(out, "kat#ababab posted a job for 200 credits: build a bridge over this river") {
		t.Fatalf("others were told: %q", out)
	}
	if out := as(bob, "/jobs"); !strings.Contains(out, "#1  200 credits  build a bridge over this river  - by kat#ababab, at chunk 12, -3") {
		t.Fatalf("/jobs: %s", out)
	}
	for line, want := range map[string]string{
		"/job post 5000 a palace": "not enough money",
		"/job post 0 nothing":     "whole number",
		"/job post lots a thing":  "whole number",
		"/job post 50":            "usage",
		"/job post 50    ":        "usage",
		"/job take 99":            "no job 99",
		"/job take 1":             "your own job",
		"/job done 1":             "not working on",
		"/job pay 1":              "nobody has taken",
		"/job reject 1":           "not been reported",
		"/job frobnicate 1":       "/jobs lists",
		"/job":                    "/job post <reward>",
	} {
		before := bal(kat) + held()
		if out := as(kat, line); !strings.Contains(out, want) || bal(kat)+held() != before || len(s.jobBoard().Jobs) != 1 {
			t.Fatalf("%s: %q", line, out)
		}
	}
	// only the poster may approve or cancel
	for _, line := range []string{"/job pay 1", "/job cancel 1", "/job reject 1"} {
		if out := as(cat, line); !strings.Contains(out, "only kat#ababab") || held() != 200 {
			t.Fatalf("%s by a stranger: %s", line, out)
		}
	}

	// bob takes it, goes there, works, reports
	if out := as(bob, "/job 1"); !strings.Contains(out, "/job take 1") {
		t.Fatal(out)
	}
	if out := as(bob, "/job take 1"); !strings.Contains(out, "job #1 is yours") || !strings.Contains(heard(kat), "bob#0b0b0b took your job #1") {
		t.Fatalf("take: %s", out)
	}
	if out := as(cat, "/job take 1"); !strings.Contains(out, "already taken by bob#0b0b0b") {
		t.Fatal(out)
	}
	if out := as(cat, "/jobs"); !strings.Contains(out, "no open jobs") {
		t.Fatal("a taken job is still listed as open")
	}
	as(bob, "/job go 1")
	if bob.cx != 12 || bob.cz != -3 || bob.y != 30 {
		t.Fatalf("/job go went to %d, %d", bob.cx, bob.cz)
	}
	// while bob works, kat may still cancel (nothing has been handed in)... but does not
	if out := as(bob, "/job done 1"); !strings.Contains(out, "reported job #1 as finished") {
		t.Fatal(out)
	}
	if out := heard(kat); !strings.Contains(out, "bob#0b0b0b says your job #1") || !strings.Contains(out, "/job pay 1") {
		t.Fatalf("kat was told %q", out)
	}
	// once work is handed in, the poster cannot cancel and keep it for nothing
	if out := as(kat, "/job cancel 1"); !strings.Contains(out, "cannot simply be cancelled") || held() != 200 {
		t.Fatalf("cancel after the work was handed in: %s", out)
	}
	// not good enough yet: back to bob, with a reason
	if out := as(kat, "/job reject 1 the railing is missing"); !strings.Contains(out, "sent job #1 back") {
		t.Fatal(out)
	}
	if out := heard(bob); !strings.Contains(out, "is not happy with job #1") || !strings.Contains(out, "the railing is missing") {
		t.Fatalf("bob was told %q", out)
	}
	if out := as(kat, "/job cancel 1"); !strings.Contains(out, "cannot simply be cancelled") {
		t.Fatal("rejecting, then cancelling, would cheat the worker")
	}
	as(bob, "/job done 1")
	if out := as(kat, "/jobs mine"); !strings.Contains(out, "bob#0b0b0b says it is finished") {
		t.Fatalf("/jobs mine: %s", out)
	}
	bobHad := bal(bob)
	if out := as(kat, "/job pay 1"); !strings.Contains(out, "job #1 approved: 200 credits went to bob#0b0b0b") {
		t.Fatalf("pay: %s", out)
	}
	if bal(bob) != bobHad+200 || bal(kat) != 800 || held() != 0 || len(s.jobBoard().Jobs) != 0 {
		t.Fatalf("after paying: bob %d (had %d), kat %d, held %d", bal(bob), bobHad, bal(kat), held())
	}
	if out := heard(bob); !strings.Contains(out, "job #1 (build a bridge over this river) is approved: 200 credits is yours") {
		t.Fatalf("bob was told %q", out)
	}
	if out := as(kat, "/job pay 1"); !strings.Contains(out, "no job 1") || bal(bob) != bobHad+200 {
		t.Fatal("paid twice")
	}

	// cancelling an open job returns the reward; so does cancelling while a worker has not handed anything in
	as(kat, "/job post 50 plant some trees")
	if out := as(kat, "/job cancel 2"); !strings.Contains(out, "cancelled") || bal(kat) != 800 || held() != 0 {
		t.Fatalf("cancel: %s (kat %d)", out, bal(kat))
	}
	as(kat, "/job post 60 dig a pond")
	as(cat, "/job take 3")
	heard(cat)
	if out := as(kat, "/job cancel 3"); !strings.Contains(out, "cancelled") || bal(kat) != 800 || !strings.Contains(heard(cat), "job #3 (dig a pond) was cancelled by kat#ababab") {
		t.Fatalf("cancel a taken job: %s", out)
	}
	// a worker who gives up puts the job back on the board
	as(kat, "/job post 70 light the path")
	as(cat, "/job take 4")
	as(cat, "/job done 4")
	if out := as(cat, "/job drop 4"); !strings.Contains(out, "open again") {
		t.Fatal(out)
	}
	if j := s.jobByID("4"); j.State != jobStateOpen || j.Worker != "" || held() != 70 {
		t.Fatalf("after dropping: %+v", j)
	}
	if out := as(bob, "/jobs"); !strings.Contains(out, "#4  70 credits  light the path") {
		t.Fatal("a dropped job is not listed")
	}

	// a poster who goes quiet: three days after "done" the worker is paid anyway
	as(bob, "/job take 4")
	as(bob, "/job done 4")
	bobHad = bal(bob)
	s.jobsTick()
	if bal(bob) != bobHad {
		t.Fatal("paid before three days passed")
	}
	s.jobByID("4").Done = time.Now().Add(-jobAutoPay - time.Hour).Unix()
	heard(kat)
	s.jobsTick()
	if bal(bob) != bobHad+70 || held() != 0 || !strings.Contains(heard(kat), "was paid to bob#0b0b0b: three days passed") {
		t.Fatalf("auto pay: bob %d (had %d), held %d", bal(bob), bobHad, held())
	}
	// a job nobody takes is withdrawn after two weeks, and refunded
	as(kat, "/job post 90 guard the gate")
	s.jobByID("5").Posted = time.Now().Add(-jobOpenFor - time.Hour).Unix()
	katHad := bal(kat)
	s.jobsTick()
	if bal(kat) != katHad+90 || len(s.jobBoard().Jobs) != 0 {
		t.Fatalf("an old job was not withdrawn: kat %d (had %d)", bal(kat), katHad)
	}

	// limits: so many posted, so many taken, not too fast
	for i := 0; i < jobMaxPosted+2; i++ {
		as(kat, "/job post 10 small job")
	}
	if n := len(s.jobBoard().Jobs); n != jobMaxPosted {
		t.Fatalf("kat has %d jobs on the board", n)
	}
	for i := 6; i < 6+jobMaxPosted; i++ {
		as(bob, "/job take "+itoa(i))
	}
	mine := 0
	for _, j := range s.jobBoard().Jobs {
		if j.Worker == bob.fp {
			mine++
		}
	}
	if mine != jobMaxTaken {
		t.Fatalf("bob is working on %d jobs", mine)
	}
	kat.lastJob = time.Time{}
	as(kat, "/job cancel 10")
	s.command(kat, "/job post 10 one")
	heard(kat)
	s.command(kat, "/job cancel 11")
	s.command(kat, "/job post 10 two")
	if out := heard(kat); !strings.Contains(out, "every few seconds") {
		t.Fatalf("no rate limit: %q", out)
	}
	// an admin settles a disagreement either way
	s.rankCmd([]string{"set", "cat", "admin"}, nil)
	as(bob, "/job done 6")
	bobHad = bal(bob)
	if out := as(cat, "/job pay 6"); !strings.Contains(out, "approved") || bal(bob) != bobHad+10 {
		t.Fatalf("admin pay: %s", out)
	}
	as(bob, "/job done 7")
	katHad = bal(kat)
	if out := as(cat, "/job cancel 7"); !strings.Contains(out, "went back to its poster") || bal(kat) != katHad+10 {
		t.Fatalf("admin cancel: %s", out)
	}

	// the board is not a player: it is not in the rich list, and it survives a restart
	if out := as(kat, "/money top"); strings.Contains(out, "job board") || strings.Contains(out, "@jobs") {
		t.Fatalf("the board is in the rich list: %s", out)
	}
	open := len(s.jobBoard().Jobs)
	s.ecoSave()
	s2 := &server{dir: s.dir, players: map[uint32]*player{}}
	if len(s2.jobBoard().Jobs) != open || s2.jobBoard().Next != s.jobBoard().Next {
		t.Fatal("jobs were not saved")
	}
	// money never appears or vanishes: what the board holds is exactly the open rewards
	var owed int64
	for _, j := range s.jobBoard().Jobs {
		owed += j.Reward
	}
	if held() != owed {
		t.Fatalf("the board holds %d but owes %d", held(), owed)
	}
	checkLedger(t, s)

	// without an economy there is no board
	off, pat := newTestServer(t)
	off.eco = economy{on: false, currency: "credits"}
	heard(pat)
	off.command(pat, "/jobs")
	if out := heard(pat); !strings.Contains(out, "needs the economy") {
		t.Fatal(out)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	out := ""
	for ; n > 0; n /= 10 {
		out = string(rune('0'+n%10)) + out
	}
	return out
}
