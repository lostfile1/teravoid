package main

// The economy: one currency per server, kept in data/economy.json.
//
// Money comes from playing (a wage for time spent actually moving about),
// from achievements and landmarks, and from other players. It is spent on
// land plots, on shared builds their authors put a price on, and at
// whatever players build: a computer can ask a player for money
// (charge) and pay money out (payout), which is all a shop, a toll door or
// an arcade machine needs.
//
// Two rules keep it safe:
//   - nothing takes a player's money without that player typing /accept;
//   - a computer handles the money of whoever last wrote its program, so
//     editing someone's shop only ever lets you spend your own.

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	ecoRecent      = 12                // lines of history kept per player
	ecoNotes       = 10                // things to tell a player who was away
	ecoPayAfter    = 30                // minutes played before /pay works, so throwaway keys cannot feed a main one
	ecoPayEvery    = 2 * time.Second   // between /pay from one player
	ecoWageEvery   = 10                // minutes of play per wage
	ecoAskSeconds  = 30                // how long a request for money stays open
	ecoAskAgain    = 20 * time.Second  // after a refusal, before the same payee may ask that player again
	ecoAskReach    = 32.0              // metres: a computer deals only with players this close
	ecoMaxAmount   = 1_000_000_000_000 // no single payment, and no balance, beyond this
	ecoPayoutsPer  = 30                // payouts one computer may make a minute
	ecoBank        = ""                // the "account" money is made in and vanishes into
	ecoTopLines    = 10
	ecoLedgerNames = 24
)

type account struct {
	Name    string   `json:"name"`
	Balance int64    `json:"balance"`
	Minutes int      `json:"minutes,omitempty"` // of play, moving about
	Recent  []string `json:"recent,omitempty"`
	Notes   []string `json:"notes,omitempty"`
}

// ask is a computer's request for a player's money, waiting for /accept.
type ask struct {
	id       uint32
	player   string // key of the player asked
	payee    string // key of whoever gets the money
	amount   int64
	what     string
	from     string // the computer's name, for messages
	expires  time.Time
	state    int // 0 waiting, 1 paid, 2 refused or timed out
	selfTest bool
	till     *objKey   // asked by a till, not a computer: paying switches its wire on
	made     time.Time // when a till asked
	text     string    // what the till or vendor said when it asked
}

type economy struct {
	on        bool
	currency  string
	start     int64 // a new player's first money
	wage      int64 // per ecoWageEvery minutes of play
	achReward int64
	lmReward  int64
	plotPrice int64 // per chunk of a plot

	loaded   bool
	dirty    bool
	Accounts map[string]*account `json:"accounts"`
	Bought   map[string][]string `json:"bought,omitempty"` // shared build -> keys of its buyers

	asks    map[uint32]*ask
	asking  map[string]*ask      // by the player asked
	refused map[string]time.Time // payee+player -> when they last said no
	nextAsk uint32
}

func (s *server) ecoPath() string { return filepath.Join(s.dir, "economy.json") }

// ecoReady loads the economy the first time and says whether it is on.
func (s *server) ecoReady() bool {
	e := &s.eco
	if !e.loaded {
		e.loaded = true
		if e.currency == "" { // not set up by main (tests): the usual settings
			e.on, e.currency, e.start, e.wage, e.achReward, e.lmReward, e.plotPrice = true, "credits", 100, 10, 25, 50, 10
		}
		loadJSON(s.ecoPath(), e)
		if e.Accounts == nil {
			e.Accounts = map[string]*account{}
		}
		if e.Bought == nil {
			e.Bought = map[string][]string{}
		}
		e.asks, e.asking, e.refused = map[uint32]*ask{}, map[string]*ask{}, map[string]time.Time{}
	}
	return e.on
}

func (s *server) ecoSave() {
	if s.eco.loaded && s.eco.dirty {
		s.eco.dirty = false
		saveJSON(s.ecoPath(), &s.eco)
	}
}

// money writes an amount with the currency's name: "1,250 credits".
func (s *server) money(n int64) string {
	neg := n < 0
	if neg {
		n = -n
	}
	digits := strconv.FormatInt(n, 10)
	for i := len(digits) - 3; i > 0; i -= 3 {
		digits = digits[:i] + "," + digits[i:]
	}
	if neg {
		digits = "-" + digits
	}
	name := s.eco.currency
	if n == 1 && len(name) > 1 && strings.HasSuffix(name, "s") { // 1 credit, 2 credits
		name = name[:len(name)-1]
	}
	return digits + " " + name
}

// acct is a player's account, opened with the starting money the first time.
func (s *server) acct(fp, name string) *account {
	s.ecoReady()
	a := s.eco.Accounts[fp]
	if a == nil {
		a = &account{Name: name, Balance: s.eco.start}
		if strings.HasPrefix(fp, "@") { // not a player: a place money waits, like the job board
			a.Balance = 0
		}
		s.eco.Accounts[fp] = a
		s.eco.dirty = true
		if a.Balance > 0 {
			s.ledger(ecoBank, fp, s.eco.start, "starting money")
		}
	}
	if name != "" && a.Name != name {
		a.Name, s.eco.dirty = name, true
	}
	return a
}

func (a *account) remember(line string) {
	a.Recent = append(a.Recent, time.Now().Format("Jan 2 15:04")+"  "+line)
	if len(a.Recent) > ecoRecent {
		a.Recent = a.Recent[len(a.Recent)-ecoRecent:]
	}
}

// ledger appends a line to today's file in data/ledger/: every movement of money, for the record.
func (s *server) ledger(from, to string, amount int64, why string) {
	dir := filepath.Join(s.dir, "ledger")
	os.MkdirAll(dir, 0o755)
	f, err := os.OpenFile(filepath.Join(dir, time.Now().UTC().Format("2006-01-02")+".jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	who := func(fp string) string {
		if fp == ecoBank {
			return "bank"
		}
		return fp
	}
	line, _ := json.Marshal(map[string]any{"t": time.Now().Unix(), "from": who(from), "to": who(to), "amount": amount, "why": why})
	f.Write(append(line, '\n'))
}

func (s *server) label(fp string) string {
	if fp == ecoBank {
		return "the bank"
	}
	if fp == jobEscrow {
		return "the job board"
	}
	if a := s.eco.Accounts[fp]; a != nil && a.Name != "" {
		return a.Name + "#" + fp[:6]
	}
	return "#" + fp[:min(6, len(fp))]
}

// transfer moves money. From the bank it is made; to the bank it is gone.
// It returns "" or why it could not be done.
func (s *server) transfer(from, to string, amount int64, why string) string {
	if !s.ecoReady() {
		return "this server has no economy"
	}
	if amount <= 0 || amount > ecoMaxAmount {
		return "that is not an amount of money"
	}
	why = cleanText(why, 80, false)
	var src, dst *account
	if from != ecoBank {
		if src = s.acct(from, ""); src.Balance < amount {
			return fmt.Sprintf("not enough money: that is %s, and there is %s", s.money(amount), s.money(src.Balance))
		}
	}
	if to != ecoBank {
		if dst = s.acct(to, ""); dst.Balance > ecoMaxAmount-amount {
			return "that account is full"
		}
	}
	tail := ""
	if why != "" {
		tail = ": " + why
	}
	if src != nil {
		src.Balance -= amount
		src.remember(fmt.Sprintf("-%s to %s%s", s.money(amount), s.label(to), tail))
	}
	if dst != nil {
		dst.Balance += amount
		dst.remember(fmt.Sprintf("+%s from %s%s", s.money(amount), s.label(from), tail))
	}
	s.eco.dirty = true
	s.ledger(from, to, amount, why)
	for _, p := range s.players {
		if p.fp == from || p.fp == to {
			p.send(s.moneyMsg(p))
		}
	}
	return ""
}

// moneyMsg tells a client its player's balance, for the corner of the screen.
func (s *server) moneyMsg(p *player) []byte {
	m := newMsg(MsgMoney)
	on := s.ecoReady()
	m.u8(map[bool]uint8{true: 1}[on])
	var balance int64
	if on {
		balance = s.acct(p.fp, p.nick).Balance
	}
	m.i64(balance)
	m.str(s.eco.currency)
	return m.done()
}

func (s *server) online(fp string) *player {
	for _, p := range s.players {
		if p.fp == fp {
			return p
		}
	}
	return nil
}

// note tells a player something about their money: now if they are here, otherwise when they next join.
func (s *server) note(fp, line string) {
	if p := s.online(fp); p != nil {
		s.tell(p, line)
		return
	}
	a := s.acct(fp, "")
	if len(a.Notes) < ecoNotes {
		a.Notes = append(a.Notes, line)
		s.eco.dirty = true
	}
}

// ecoJoin opens a joining player's account and passes on what happened while they were away.
func (s *server) ecoJoin(p *player) {
	if !s.ecoReady() {
		p.send(s.moneyMsg(p))
		return
	}
	a := s.acct(p.fp, p.nick)
	p.send(s.moneyMsg(p))
	for _, n := range a.Notes {
		s.tell(p, n)
	}
	if len(a.Notes) > 0 {
		a.Notes, s.eco.dirty = nil, true
	}
	p.ecoCx, p.ecoCz, p.ecoX, p.ecoZ = p.cx, p.cz, p.x, p.z
}

// ecoLeave settles what a leaving player was being asked: unanswered, and
// not held against them as a refusal.
func (s *server) ecoLeave(p *player) {
	if !s.eco.loaded {
		return
	}
	if a := s.eco.asking[p.fp]; a != nil && a.state == 0 {
		a.state = 2
		delete(s.eco.asking, p.fp)
	}
}

// earn gives a player money from the bank.
func (s *server) earn(p *player, amount int64, why string) {
	if amount > 0 && s.ecoReady() {
		s.acct(p.fp, p.nick)
		s.transfer(ecoBank, p.fp, amount, why)
	}
}

// ecoMinute runs once a minute: players who moved since last time have played a minute.
func (s *server) ecoMinute() {
	if !s.ecoReady() {
		return
	}
	for _, p := range s.players {
		moved := p.cx != p.ecoCx || p.cz != p.ecoCz || math.Abs(float64(p.x-p.ecoX)) > 1 || math.Abs(float64(p.z-p.ecoZ)) > 1
		p.ecoCx, p.ecoCz, p.ecoX, p.ecoZ = p.cx, p.cz, p.x, p.z
		if !moved {
			continue
		}
		a := s.acct(p.fp, p.nick)
		a.Minutes++
		s.eco.dirty = true
		if s.eco.wage > 0 && a.Minutes%ecoWageEvery == 0 {
			s.transfer(ecoBank, p.fp, s.eco.wage, "for playing")
		}
	}
	s.jobsTick()
	now := time.Now()
	for id, a := range s.eco.asks { // requests nobody answered
		if a.state == 0 && now.After(a.expires) {
			s.closeAsk(a, 2)
		}
		if a.state != 0 && now.After(a.expires.Add(time.Minute)) {
			delete(s.eco.asks, id)
		}
	}
	for k, t := range s.eco.refused {
		if now.Sub(t) > ecoAskAgain {
			delete(s.eco.refused, k)
		}
	}
}

func parseAmount(text string) (int64, bool) {
	n, err := strconv.ParseInt(strings.ReplaceAll(text, ",", ""), 10, 64)
	return n, err == nil && n > 0 && n <= ecoMaxAmount
}

// plotCost is what a plot of a given size costs here.
func (s *server) plotCost(r int64) int64 {
	if !s.ecoReady() {
		return 0
	}
	side := 2*r + 1
	return s.eco.plotPrice * side * side
}

// moneyCommand is /money (and /balance), /pay, /accept and /decline.
func (s *server) moneyCommand(p *player, f []string, text string) {
	if !s.ecoReady() {
		s.tell(p, "this server has no economy")
		return
	}
	me := s.acct(p.fp, p.nick)
	switch f[0] {
	case "/accept", "/decline":
		a := s.eco.asking[p.fp]
		if a == nil || a.state != 0 || time.Now().After(a.expires) {
			s.tell(p, "nothing is asking you for money right now")
			return
		}
		if f[0] == "/decline" {
			s.closeAsk(a, 2)
			s.tell(p, "refused. Nothing was paid")
			return
		}
		s.acceptAsk(p, a)
		return
	case "/pay":
		if len(f) < 3 {
			s.tell(p, "usage: /pay <name#tag> <amount> [what for]")
			return
		}
		if me.Minutes < ecoPayAfter && !s.can(p, "money") {
			s.tell(p, fmt.Sprintf("you can pay others once you have played here for %d minutes (%d so far)", ecoPayAfter, me.Minutes))
			return
		}
		if time.Since(p.lastPay) < ecoPayEvery {
			s.tell(p, "one payment every couple of seconds, please")
			return
		}
		w, problem := s.find(f[1])
		if problem != "" {
			s.tell(p, problem)
			return
		}
		if w.fp == p.fp {
			s.tell(p, "that is you")
			return
		}
		amount, ok := parseAmount(f[2])
		if !ok {
			s.tell(p, "how much? write a whole number, like /pay "+f[1]+" 25")
			return
		}
		s.acct(w.fp, w.nick)
		if problem := s.transfer(p.fp, w.fp, amount, strings.Join(f[3:], " ")); problem != "" {
			s.tell(p, problem)
			return
		}
		p.lastPay = time.Now()
		s.tell(p, fmt.Sprintf("paid %s to %s. You have %s", s.money(amount), s.label(w.fp), s.money(me.Balance)))
		what := cleanText(strings.Join(f[3:], " "), 80, false)
		if what != "" {
			what = ": " + what
		}
		s.note(w.fp, fmt.Sprintf("%s#%s paid you %s%s", p.nick, p.tag, s.money(amount), what))
		return
	}
	// /money
	sub := ""
	if len(f) > 1 {
		sub = f[1]
	}
	switch sub {
	case "":
		s.tell(p, fmt.Sprintf("you have %s.   /pay <name#tag> <amount> pays someone; /money log shows your last payments; /money top the richest", s.money(me.Balance)))
		next := ecoWageEvery - me.Minutes%ecoWageEvery
		if s.eco.wage > 0 {
			s.tell(p, fmt.Sprintf("earning: %s for every %d minutes of play (next in %d), %s for an achievement, %s for finding a landmark", s.money(s.eco.wage), ecoWageEvery, next, s.money(s.eco.achReward), s.money(s.eco.lmReward)))
		}
	case "log", "history":
		if len(me.Recent) == 0 {
			s.tell(p, "no payments yet")
		}
		for i := len(me.Recent) - 1; i >= 0; i-- {
			s.tell(p, "  "+me.Recent[i])
		}
	case "top", "rich":
		type row struct {
			name string
			n    int64
		}
		var rows []row
		var total int64
		for fp, a := range s.eco.Accounts {
			total += a.Balance
			if !strings.HasPrefix(fp, "@") { // the job board holds money but is not a player
				rows = append(rows, row{s.label(fp), a.Balance})
			}
		}
		sort.Slice(rows, func(i, j int) bool {
			return rows[i].n > rows[j].n || (rows[i].n == rows[j].n && rows[i].name < rows[j].name)
		})
		s.tell(p, fmt.Sprintf("%d accounts hold %s between them. The richest:", len(rows), s.money(total)))
		for i, r := range rows {
			if i >= ecoTopLines {
				break
			}
			s.tell(p, fmt.Sprintf("  %2d. %s  %s", i+1, r.name, s.money(r.n)))
		}
	case "give", "take", "set":
		for _, l := range s.moneyAdmin(f[1:], p) {
			s.tell(p, l)
		}
	default:
		s.tell(p, "usage: /money, /money log, /money top   (admins: /money give|take|set <name#tag> <amount>)")
	}
}

// moneyAdmin is /money give|take|set, from a player with the permission or (by == nil) the console.
func (s *server) moneyAdmin(args []string, by *player) []string {
	if !s.ecoReady() {
		return []string{"this server has no economy"}
	}
	if by != nil && !s.can(by, "money") {
		return []string{"your rank (" + s.rankName(by.fp) + ") may not hand out or take money"}
	}
	if len(args) < 3 {
		return []string{"usage: money give|take|set <name#tag> <amount>"}
	}
	w, problem := s.find(args[1])
	if problem != "" {
		return []string{problem}
	}
	amount, err := strconv.ParseInt(strings.ReplaceAll(args[2], ",", ""), 10, 64)
	if err != nil || amount < 0 || amount > ecoMaxAmount {
		return []string{"that is not an amount of money"}
	}
	a := s.acct(w.fp, w.nick)
	who := "the console"
	if by != nil {
		who = by.nick + "#" + by.tag
	}
	change := amount
	switch args[0] {
	case "take":
		change = -min(amount, a.Balance)
	case "set":
		change = amount - a.Balance
	}
	switch {
	case change > 0:
		problem = s.transfer(ecoBank, w.fp, change, "from "+who)
	case change < 0:
		problem = s.transfer(w.fp, ecoBank, -change, "taken by "+who)
	}
	if problem != "" {
		return []string{problem}
	}
	return []string{fmt.Sprintf("%s now has %s", s.label(w.fp), s.money(a.Balance))}
}

// ---- computers and money ----

// coder is whose money a computer handles: whoever last wrote its program.
func coder(o *Object) string {
	if o.Coder != "" {
		return o.Coder
	}
	return o.Owner
}

// acceptAsk is the player saying yes to a request for money.
func (s *server) acceptAsk(p *player, a *ask) {
	if a.selfTest {
		s.closeAsk(a, 1)
		s.tell(p, "accepted. It is your own computer, so no money moved")
		return
	}
	thing := "computer " + a.from
	if a.till != nil {
		thing = strings.TrimPrefix(a.from, "a ")
		if !s.counterStill(a) { // moved, unwired, repriced or handed over since it asked
			a.state = 2
			delete(s.eco.asking, a.player)
			s.tell(p, "that "+thing+" has changed since it asked. Nothing was paid; press E on it again")
			return
		}
	}
	why := a.what
	if a.till != nil { // so the ledger says where the money changed hands
		why = strings.TrimSpace("at " + a.from + ": " + a.what)
	}
	if problem := s.transfer(p.fp, a.payee, a.amount, why); problem != "" {
		s.closeAsk(a, 2)
		s.tell(p, problem)
		return
	}
	s.closeAsk(a, 1)
	s.tell(p, fmt.Sprintf("paid %s to %s. You have %s", s.money(a.amount), s.label(a.payee), s.money(s.acct(p.fp, p.nick).Balance)))
	s.note(a.payee, strings.TrimSuffix(fmt.Sprintf("+%s from %s at your %s: %s", s.money(a.amount), p.nick+"#"+p.tag, thing, a.what), ": "))
	if a.till != nil {
		s.counterPaid(p, a)
	}
}

// closeAsk settles a request for money.
func (s *server) closeAsk(a *ask, state int) {
	a.state = state
	if s.eco.asking[a.player] == a {
		delete(s.eco.asking, a.player)
	}
	if state == 2 {
		s.eco.refused[a.payee+a.player] = time.Now()
	}
}

// reach finds an online player by name#tag who is close to a piece.
func (s *server) reach(key objKey, who string) (*player, *Object) {
	cd, i := s.findObj(key.cx, key.cz, key.id)
	if cd == nil {
		return nil, nil
	}
	o := &cd.Objects[i]
	who = strings.TrimSpace(who)
	for _, p := range s.players {
		if p.nick+"#"+p.tag != who || !near(p.cx, key.cx, 2) || !near(p.cz, key.cz, 2) {
			continue
		}
		dx := float64(p.cx-key.cx)*ChunkSize + float64(p.x) - float64(o.X)/4
		dz := float64(p.cz-key.cz)*ChunkSize + float64(p.z) - float64(o.Z)/4
		dy := float64(p.y) - float64(o.Y)/4
		if math.Sqrt(dx*dx+dy*dy+dz*dz) <= ecoAskReach {
			return p, o
		}
	}
	return nil, o
}

// Charge asks a nearby player to pay this computer's programmer. It returns
// the request's number, or why it could not be made. The player decides.
func (h *compHost) Charge(who string, amount int64, what string) (uint32, string) {
	s := h.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.ecoReady() {
		return 0, "this server has no economy"
	}
	if amount <= 0 || amount > ecoMaxAmount {
		return 0, "that is not an amount of money"
	}
	p, o := s.reach(h.key, who)
	if o == nil {
		return 0, "the computer is gone"
	}
	if p == nil {
		return 0, "nobody called " + who + " is close enough"
	}
	payee := coder(o)
	if payee == "" {
		return 0, "this computer has no owner to pay"
	}
	if s.eco.asking[p.fp] != nil && s.eco.asking[p.fp].state == 0 && time.Now().Before(s.eco.asking[p.fp].expires) {
		return 0, "they are deciding about another payment"
	}
	if t, ok := s.eco.refused[payee+p.fp]; ok && time.Since(t) < ecoAskAgain {
		return 0, "they said no a moment ago"
	}
	what = cleanText(what, 80, false)
	name := "a computer"
	if vm := s.comps[h.key]; vm != nil && vm.Name() != "" {
		name = "'" + vm.Name() + "'"
	}
	s.eco.nextAsk++
	a := &ask{id: s.eco.nextAsk, player: p.fp, payee: payee, amount: amount, what: what, from: name,
		expires: time.Now().Add(ecoAskSeconds * time.Second), selfTest: payee == p.fp}
	s.eco.asks[a.id], s.eco.asking[p.fp] = a, a
	line := fmt.Sprintf("%s (run by %s) asks you for %s", name, s.label(payee), s.money(amount))
	if what != "" {
		line += ": " + what
	}
	s.toast(p, 4, s.money(amount)+"?", line+".  /accept or /decline")
	s.tell(p, line+".   Type /accept to pay or /decline to refuse. You have "+s.money(s.acct(p.fp, p.nick).Balance))
	return a.id, ""
}

// ChargeState: 0 still waiting, 1 paid, 2 refused, timed out or unknown.
func (h *compHost) ChargeState(id uint32) int {
	s := h.s
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.eco.asks[id]
	if a == nil {
		return 2
	}
	if a.state == 0 && time.Now().After(a.expires) {
		s.closeAsk(a, 2)
	}
	return a.state
}

// Payout pays a nearby player from this computer's programmer. "" or why not.
func (h *compHost) Payout(who string, amount int64, what string) string {
	s := h.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.ecoReady() {
		return "this server has no economy"
	}
	if amount <= 0 || amount > ecoMaxAmount {
		return "that is not an amount of money"
	}
	if time.Since(h.payStart) > time.Minute {
		h.payStart, h.pays = time.Now(), 0
	}
	if h.pays >= ecoPayoutsPer {
		return "too many payouts this minute"
	}
	p, o := s.reach(h.key, who)
	if o == nil {
		return "the computer is gone"
	}
	if p == nil {
		return "nobody called " + who + " is close enough"
	}
	payer := coder(o)
	if payer == p.fp {
		h.pays++
		s.tell(p, fmt.Sprintf("your computer would pay you %s here (it is yours, so no money moved)", s.money(amount)))
		return ""
	}
	if problem := s.transfer(payer, p.fp, amount, what); problem != "" {
		return problem
	}
	h.pays++
	what = cleanText(what, 80, false)
	if what != "" {
		what = ": " + what
	}
	s.tell(p, fmt.Sprintf("+%s from %s%s", s.money(amount), s.label(payer), what))
	return ""
}

// Balance is the money of whoever programmed this computer.
func (h *compHost) Balance() int64 {
	s := h.s
	s.mu.Lock()
	defer s.mu.Unlock()
	cd, i := s.findObj(h.key.cx, h.key.cz, h.key.id)
	if cd == nil || !s.ecoReady() {
		return 0
	}
	fp := coder(&cd.Objects[i])
	if a := s.eco.Accounts[fp]; a != nil {
		return a.Balance
	}
	return 0
}

func (h *compHost) Currency() string {
	h.s.mu.Lock()
	defer h.s.mu.Unlock()
	h.s.ecoReady()
	return h.s.eco.currency
}

// Closest is the name#tag of the player nearest this computer, within reach, or "".
func (h *compHost) Closest() string {
	s := h.s
	s.mu.Lock()
	defer s.mu.Unlock()
	cd, i := s.findObj(h.key.cx, h.key.cz, h.key.id)
	if cd == nil {
		return ""
	}
	o := &cd.Objects[i]
	best, bestD := "", ecoAskReach
	for _, p := range s.players {
		if !near(p.cx, h.key.cx, 2) || !near(p.cz, h.key.cz, 2) {
			continue
		}
		dx := float64(p.cx-h.key.cx)*ChunkSize + float64(p.x) - float64(o.X)/4
		dz := float64(p.cz-h.key.cz)*ChunkSize + float64(p.z) - float64(o.Z)/4
		dy := float64(p.y) - float64(o.Y)/4
		if d := math.Sqrt(dx*dx + dy*dy + dz*dz); d <= bestD {
			best, bestD = p.nick+"#"+p.tag, d
		}
	}
	return best
}
