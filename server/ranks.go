package main

// Ranks: every player has one. A rank says what its players may do (its
// permissions) and what is written before their names in chat (its prefix).
// Everything is kept in data/ranks.json and can be changed while the server
// runs, from its console or by players whose rank has the "rank" permission.

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	rankMaxPrefix = 16
	rankMaxRanks  = 32
)

// permList is every permission there is, in the order /perms shows them.
var permList = [][2]string{
	{"chat", "talk in chat"},
	{"voice", "talk by voice"},
	{"mail", "send letters with /mail"},
	{"use", "press switches and buttons, and type at terminals"},
	{"build", "place, change and remove pieces"},
	{"terrain", "shape the ground with the brush"},
	{"wire", "join things with wires and set channels"},
	{"program", "write and run programs on computers and disks"},
	{"avatar", "upload a custom avatar"},
	{"tp", "teleport with /tp"},
	{"claim", "claim plots with /claim"},
	{"kick", "/kick players"},
	{"clearavatar", "/clearavatar: take away someone's avatar"},
	{"ban", "/ban, /banip, /unban, /bans"},
	{"whitelist", "/whitelist"},
	{"claims", "build in and remove other people's plots, with no limit on their own"},
	{"inspect", "/inspect: see who changed what around them"},
	{"rollback", "/rollback: undo one player's changes"},
	{"money", "/money give, take and set: hand out and take away money"},
	{"motd", "/motd set and /rules set: change the welcome message and the rules"},
	{"builds", "delete other people's shared builds with /builds delete"},
	{"setspawn", "/setspawn: move the place where new players appear"},
	{"rank", "give ranks and change them with /rank (never beyond their own rank)"},
	{"*", "everything, including anything added later"},
}

func isPerm(name string) bool {
	for _, p := range permList {
		if p[0] == name {
			return true
		}
	}
	return false
}

type rank struct {
	Prefix string // shown as [Prefix] before the name; "" for none
	Color  string // "#rrggbb"; "" for the usual grey
	Perms  []string
	set    map[string]bool
}

func (r *rank) has(perm string) bool { return r.set["*"] || r.set[perm] }

type rankHolder struct {
	Rank string
	Name string // their nickname when the rank was given, for lists
}

type rankBook struct {
	Default string // the rank of everyone who has not been given another
	Ranks   map[string]*rank
	Players map[string]rankHolder // key fingerprint -> rank
}

var everyday = []string{"chat", "voice", "mail", "use", "build", "terrain", "wire", "program", "avatar", "tp", "claim"}

func defaultRanks() rankBook {
	with := func(more ...string) []string { return append(append([]string{}, everyday...), more...) }
	return rankBook{
		Default: "player",
		Ranks: map[string]*rank{
			"guest": {Prefix: "Guest", Color: "#8892b0", Perms: []string{"chat", "use", "tp"}},
			// no "program" either: a computer can speak in chat for its author
			"muted":  {Prefix: "Muted", Color: "#666c80", Perms: []string{"use", "build", "terrain", "wire", "avatar", "tp", "claim"}},
			"player": {Perms: with()},
			"mod":    {Prefix: "Mod", Color: "#00e5ff", Perms: with("kick", "clearavatar", "ban", "whitelist", "inspect", "rollback")},
			"admin":  {Prefix: "Admin", Color: "#ff2e97", Perms: []string{"*"}},
		},
		Players: map[string]rankHolder{},
	}
}

// index tidies a rank book after loading or changing it.
func (b *rankBook) index() {
	if len(b.Ranks) == 0 {
		*b = defaultRanks()
	}
	if b.Players == nil {
		b.Players = map[string]rankHolder{}
	}
	if b.Ranks[b.Default] == nil {
		if b.Ranks["player"] == nil {
			b.Ranks["player"] = &rank{Perms: append([]string{}, everyday...)}
		}
		b.Default = "player"
	}
	for _, r := range b.Ranks {
		r.set = map[string]bool{}
		kept := r.Perms[:0]
		for _, p := range r.Perms {
			if isPerm(p) && !r.set[p] {
				r.set[p] = true
				kept = append(kept, p)
			}
		}
		r.Perms = kept
		r.Prefix = cleanPrefix(r.Prefix)
		if _, _, _, ok := parseColour(r.Color); !ok {
			r.Color = ""
		}
	}
	for fp, h := range b.Players {
		if b.Ranks[h.Rank] == nil || h.Rank == b.Default {
			delete(b.Players, fp)
		}
	}
}

func cleanPrefix(s string) string {
	s = strings.NewReplacer("[", "", "]", "").Replace(cleanText(s, 64, false))
	if r := []rune(s); len(r) > rankMaxPrefix {
		s = string(r[:rankMaxPrefix])
	}
	return strings.TrimSpace(s)
}

func parseColour(s string) (r, g, b uint8, ok bool) {
	s = strings.TrimPrefix(s, "#")
	if len(s) == 3 {
		s = string([]byte{s[0], s[0], s[1], s[1], s[2], s[2]})
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil || len(s) != 6 {
		return 0x9a, 0xa7, 0xc7, false
	}
	return uint8(v >> 16), uint8(v >> 8), uint8(v), true
}

// book is the server's ranks, read from data/ranks.json the first time.
// Servers from before ranks had a list of admins; they become the admin rank.
func (s *server) book() *rankBook {
	if s.ranks.Ranks != nil {
		return &s.ranks
	}
	path := filepath.Join(s.dir, "ranks.json")
	fresh := !loadJSON(path, &s.ranks)
	if _, err := os.Stat(path); fresh && err == nil {
		// the file is there but cannot be read (a slip while editing it by
		// hand, say): keep it to one side instead of writing over it
		aside := filepath.Join(s.dir, "ranks.broken-"+time.Now().Format("20060102-150405")+".json")
		os.Rename(path, aside)
		log.Printf("ranks.json could not be read; starting with the usual ranks. The old file is kept as %s", aside)
		s.ranks = rankBook{}
	}
	s.ranks.index()
	var admins map[string]bool
	if fresh && loadJSON(filepath.Join(s.dir, "admins.json"), &admins) && s.ranks.Ranks["admin"] != nil {
		for fp, yes := range admins {
			if yes {
				s.ranks.Players[fp] = rankHolder{Rank: "admin"}
			}
		}
	}
	if fresh {
		s.saveRanks()
	}
	return &s.ranks
}

func (s *server) saveRanks() { saveJSON(filepath.Join(s.dir, "ranks.json"), &s.ranks) }

func (s *server) rankName(fp string) string {
	b := s.book()
	if h, ok := b.Players[fp]; ok && b.Ranks[h.Rank] != nil {
		return h.Rank
	}
	return b.Default
}

func (s *server) rankOf(fp string) *rank { return s.book().Ranks[s.rankName(fp)] }

// can says whether a player's rank lets them do something.
func (s *server) can(p *player, perm string) bool { return s.rankOf(p.fp).has(perm) }

func (s *server) isAdmin(fp string) bool { return s.rankOf(fp).has("*") }

// allowed is can, and tells the player when the answer is no (not more
// than once every couple of seconds).
func (s *server) allowed(p *player, perm string) bool {
	if s.can(p, perm) {
		return true
	}
	if time.Since(p.lastDeny) > 2*time.Second {
		p.lastDeny = time.Now()
		what := perm
		for _, pl := range permList {
			if pl[0] == perm {
				what = pl[1]
			}
		}
		s.tell(p, fmt.Sprintf("your rank (%s) may not: %s", s.rankName(p.fp), what))
	}
	return false
}

// within says whether everything a rank may do, this player may do too.
// Nobody can hand out, or act against, more than they have themselves.
// by == nil is the server's console, which may do anything.
func (s *server) within(r *rank, by *player) bool {
	if by == nil || s.can(by, "*") {
		return true
	}
	for _, p := range r.Perms {
		if !s.can(by, p) {
			return false
		}
	}
	return true
}

// outranks: this person may do things that player may not.
func (s *server) outranks(fp string, by *player) bool { return !s.within(s.rankOf(fp), by) }

// rankMsg tells clients what to write above a player's head.
func (s *server) rankMsg(p *player) []byte {
	r := s.rankOf(p.fp)
	cr, cg, cb, _ := parseColour(r.Color)
	m := newMsg(MsgRank)
	m.u32(p.id)
	m.str(r.Prefix)
	m.u8(cr)
	m.u8(cg)
	m.u8(cb)
	return m.done()
}

// chatFrom is a chat line from a player, with their rank's prefix.
func (s *server) chatFrom(p *player, text string) []byte {
	r := s.rankOf(p.fp)
	cr, cg, cb, _ := parseColour(r.Color)
	return chatMsgPrefix(p.nick+"#"+p.tag, text, r.Prefix, cr, cg, cb)
}

// ranksChanged saves the ranks and shows everyone the new prefixes.
func (s *server) ranksChanged() {
	s.book().index()
	s.saveRanks()
	for _, p := range s.players {
		s.broadcast(s.rankMsg(p))
	}
}

var rankNameOK = regexp.MustCompile(`^[a-z0-9_-]{1,16}$`)

// rankCmd is /rank in chat and "rank" on the console (by == nil).
func (s *server) rankCmd(args []string, by *player) []string {
	b := s.book()
	one := func(format string, a ...any) []string { return []string{fmt.Sprintf(format, a...)} }
	sub := ""
	if len(args) > 0 {
		sub = strings.ToLower(args[0])
	}
	arg := func(i int) string {
		if i < len(args) {
			return args[i]
		}
		return ""
	}
	describe := func(name string) string {
		r := b.Ranks[name]
		line := "  " + name
		if name == b.Default {
			line += " (everyone starts here)"
		}
		if r.Prefix != "" {
			line += "  [" + r.Prefix + "]"
		}
		if r.Color != "" {
			line += " " + r.Color
		}
		perms := strings.Join(r.Perms, " ")
		if perms == "" {
			perms = "nothing"
		}
		return line + "  may: " + perms
	}
	// looking is open to everyone
	switch sub {
	case "", "list":
		var out []string
		if by != nil {
			out = append(out, "your rank: "+s.rankName(by.fp))
		}
		names := make([]string, 0, len(b.Ranks))
		for n := range b.Ranks {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			out = append(out, describe(n))
			var who []string
			for fp, h := range b.Players {
				if h.Rank == n {
					name := h.Name
					if name == "" {
						name = "?"
					}
					who = append(who, name+"#"+fp[:6])
				}
			}
			sort.Strings(who)
			if len(who) > 12 {
				who = append(who[:12], fmt.Sprintf("and %d more", len(who)-12))
			}
			if len(who) > 0 {
				out = append(out, "      "+strings.Join(who, ", "))
			}
		}
		return append(out, "rank set <who> <rank> gives one; rank help shows the rest")
	case "perms":
		out := []string{"permissions a rank can have:"}
		for _, p := range permList {
			out = append(out, fmt.Sprintf("  %-12s %s", p[0], p[1]))
		}
		return out
	case "who":
		w, problem := s.find(arg(1))
		if problem != "" {
			return one("%s", problem)
		}
		return []string{fmt.Sprintf("%s#%s has the rank:", w.nick, w.fp[:6]), describe(s.rankName(w.fp))}
	case "help":
		return []string{
			"rank                         list the ranks and who has them",
			"rank who <who>               someone's rank",
			"rank set <who> <rank>        give a rank (who: player id, name#tag, or name)",
			"rank create <name> [prefix]  a new rank, starting with the usual permissions",
			"rank delete <name>           remove a rank; its players go back to the usual one",
			"rank prefix <name> <text>    what chat shows before the name (none for nothing)",
			"rank color <name> <#rrggbb>  the prefix's colour",
			"rank allow <name> <perm>     let the rank do something (rank perms lists them)",
			"rank deny <name> <perm>      stop it",
			"rank default <name>          the rank new players get",
		}
	}
	if by != nil && !s.can(by, "rank") {
		return one("your rank (%s) may not change ranks", s.rankName(by.fp))
	}
	// everything below changes a rank; it must be one the changer does not exceed
	rankArg := func(i int) (*rank, string, []string) {
		name := strings.ToLower(arg(i))
		r := b.Ranks[name]
		if r == nil {
			return nil, "", one("there is no rank called %q (rank lists them)", arg(i))
		}
		if !s.within(r, by) {
			return nil, "", one("the rank %s may do more than yours, so you cannot change or give it", name)
		}
		return r, name, nil
	}
	switch sub {
	case "set", "give":
		if len(args) < 3 {
			return one("usage: rank set <player id | name#tag> <rank>")
		}
		w, problem := s.find(arg(1))
		if problem != "" {
			return one("%s", problem)
		}
		_, name, bad := rankArg(2)
		if bad != nil {
			return bad
		}
		if s.outranks(w.fp, by) {
			return one("%s's rank (%s) may do more than yours, so you cannot change it", w.nick, s.rankName(w.fp))
		}
		if name == b.Default {
			delete(b.Players, w.fp)
		} else {
			b.Players[w.fp] = rankHolder{Rank: name, Name: w.nick}
		}
		s.ranksChanged()
		for _, p := range s.players {
			if p.fp == w.fp {
				s.tell(p, "your rank is now "+name)
			}
		}
		return one("%s#%s now has the rank %s", w.nick, w.fp[:6], name)
	case "create", "new":
		name := strings.ToLower(arg(1))
		if !rankNameOK.MatchString(name) {
			return one("usage: rank create <name> [prefix]   (the name: up to 16 of a-z, 0-9, - and _)")
		}
		if b.Ranks[name] != nil {
			return one("there is already a rank called %s", name)
		}
		if len(b.Ranks) >= rankMaxRanks {
			return one("there are already %d ranks; delete one first", rankMaxRanks)
		}
		base := b.Ranks[b.Default]
		if !s.within(base, by) {
			base = &rank{}
		}
		b.Ranks[name] = &rank{Prefix: cleanPrefix(strings.Join(args[2:], " ")), Perms: append([]string{}, base.Perms...)}
		s.ranksChanged()
		return []string{"created:", describe(name)}
	case "delete", "remove":
		_, name, bad := rankArg(1)
		if bad != nil {
			return bad
		}
		if name == b.Default {
			return one("%s is the rank everyone starts with; choose another with rank default first", name)
		}
		n := 0
		for fp, h := range b.Players {
			if h.Rank == name {
				delete(b.Players, fp)
				n++
			}
		}
		delete(b.Ranks, name)
		s.ranksChanged()
		return one("deleted the rank %s; %d players went back to %s", name, n, b.Default)
	case "prefix":
		r, name, bad := rankArg(1)
		if bad != nil {
			return bad
		}
		text := strings.Join(args[2:], " ")
		if len(args) < 3 {
			return one("usage: rank prefix <rank> <text>   (none for no prefix)")
		}
		if strings.EqualFold(text, "none") {
			text = ""
		}
		r.Prefix = cleanPrefix(text)
		s.ranksChanged()
		return []string{describe(name)}
	case "color", "colour":
		r, name, bad := rankArg(1)
		if bad != nil {
			return bad
		}
		c := strings.ToLower(arg(2))
		if c == "none" {
			c = ""
		} else if _, _, _, ok := parseColour(c); !ok || !strings.HasPrefix(c, "#") {
			return one("usage: rank color <rank> <#rrggbb>   (none for the usual grey)")
		}
		r.Color = c
		s.ranksChanged()
		return []string{describe(name)}
	case "allow", "deny":
		r, name, bad := rankArg(1)
		if bad != nil {
			return bad
		}
		perm := strings.ToLower(arg(2))
		if !isPerm(perm) {
			return one("there is no permission called %q (rank perms lists them)", arg(2))
		}
		if by != nil && !s.can(by, perm) {
			return one("your own rank may not do that, so you cannot change it for others")
		}
		kept := []string{}
		for _, p := range r.Perms {
			if p != perm {
				kept = append(kept, p)
			}
		}
		if sub == "allow" {
			kept = append(kept, perm)
		}
		r.Perms = kept
		s.ranksChanged()
		return []string{describe(name)}
	case "default":
		_, name, bad := rankArg(1)
		if bad != nil {
			return bad
		}
		if by != nil && !s.can(by, "*") {
			return one("only a rank that may do everything can choose the starting rank")
		}
		b.Default = name
		s.ranksChanged()
		return one("new players, and everyone without another rank, are now: %s", name)
	}
	return one("unknown: rank %s   (rank help lists what there is)", sub)
}
