package main

// Friends, parties, and the markers on the map.
//
// Friends are kept by the server (data/friends.json) and both sides have to
// agree. A party is a group for one sitting: it has its own chat (/p), its
// members see each other on the map, and /trust party lets them all build in
// a plot. Nobody is moved anywhere without saying yes.

import (
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	friendMax     = 100
	friendAskMax  = 20 // requests waiting for one player's answer
	visitSeconds  = 60
	partyMax      = 16
	partyInvite   = 2 * time.Minute
	mapMaxMarkers = 400
)

type friendRec struct {
	Name    string            `json:",omitempty"`
	Friends map[string]string `json:",omitempty"` // key -> name
	Asked   map[string]string `json:",omitempty"` // who is waiting for this player's answer
}

type friendBook struct {
	Players map[string]*friendRec
	loaded  bool
	dirty   bool
	visits  map[string]visit // the player who would be visited -> who asked
}

type visit struct {
	from  string
	until time.Time
}

type party struct {
	leader  string
	members map[string]bool
	invited map[string]time.Time
}

func (s *server) friendsPath() string { return filepath.Join(s.dir, "friends.json") }

func (s *server) friendBook() *friendBook {
	b := &s.friends
	if !b.loaded {
		b.loaded = true
		loadJSON(s.friendsPath(), b)
		if b.Players == nil {
			b.Players = map[string]*friendRec{}
		}
		b.visits = map[string]visit{}
	}
	return b
}

func (s *server) saveFriends() {
	if s.friends.loaded && s.friends.dirty {
		s.friends.dirty = false
		saveJSON(s.friendsPath(), &s.friends)
	}
}

func (b *friendBook) rec(fp, name string) *friendRec {
	r := b.Players[fp]
	if r == nil {
		r = &friendRec{}
		b.Players[fp] = r
	}
	if name != "" {
		r.Name = name
	}
	if r.Friends == nil {
		r.Friends = map[string]string{}
	}
	if r.Asked == nil {
		r.Asked = map[string]string{}
	}
	return r
}

func (s *server) areFriends(a, b string) bool {
	r := s.friendBook().Players[a]
	if r == nil {
		return false
	}
	_, ok := r.Friends[b]
	return ok
}

// tellFriend reaches a player now if they are here, and otherwise not at all:
// friend news is not worth a letter.
func (s *server) tellHere(fp, line string) {
	if o := s.online(fp); o != nil {
		s.tell(o, line)
	}
}

// friendsJoin tells a joining player's friends, and the player who is waiting for an answer.
func (s *server) friendsJoin(p *player) {
	b := s.friendBook()
	r := b.Players[p.fp]
	if r == nil {
		return
	}
	me := p.nick + "#" + p.tag
	var here []string
	for fp := range r.Friends {
		if o := s.online(fp); o != nil && o != p {
			s.tell(o, "your friend "+me+" is here")
			here = append(here, o.nick)
		}
	}
	sort.Strings(here)
	if len(here) > 0 {
		s.tell(p, "friends here: "+strings.Join(here, ", "))
	}
	if n := len(r.Asked); n > 0 {
		var names []string
		for _, name := range r.Asked {
			names = append(names, name)
		}
		sort.Strings(names)
		s.tell(p, fmt.Sprintf("%d waiting to be your friend: %s.   /friend accept <name> or /friend decline <name>", n, strings.Join(names, ", ")))
	}
}

// socialLeave tidies up after a player who left.
func (s *server) socialLeave(p *player) {
	if s.friends.loaded {
		delete(s.friends.visits, p.fp)
		if r := s.friends.Players[p.fp]; r != nil {
			for fp := range r.Friends {
				s.tellHere(fp, "your friend "+p.nick+"#"+p.tag+" left")
			}
		}
	}
	s.partyLeave(p, "left the server and")
}

// pick finds who a friend command names: someone online, else one of the
// names on the given lists, else any player the server has seen.
func (s *server) pickFriend(sel string, lists ...map[string]string) (fp, name, problem string) {
	if o := s.playerNamed(sel); o != nil {
		return o.fp, o.nick, ""
	}
	want, tag, _ := strings.Cut(strings.ToLower(sel), "#")
	for _, list := range lists {
		for fp, n := range list {
			if strings.ToLower(n) == want && (tag == "" || strings.HasPrefix(fp, tag)) {
				return fp, n, ""
			}
		}
	}
	w, problem := s.find(sel)
	return w.fp, w.nick, problem
}

// friendCommand is /friends and /friend.
func (s *server) friendCommand(p *player, f []string) {
	b := s.friendBook()
	me := b.rec(p.fp, p.nick)
	sub, who := "", ""
	if len(f) > 1 {
		sub = strings.ToLower(f[1])
	}
	if len(f) > 2 {
		who = f[2]
	}
	if f[0] == "/friends" || sub == "" || sub == "list" {
		if len(me.Friends) == 0 && len(me.Asked) == 0 {
			s.tell(p, "no friends yet.   /friend add <name> asks someone; they answer with /friend accept")
			return
		}
		var on, off []string
		for fp, name := range me.Friends {
			if o := s.online(fp); o != nil {
				on = append(on, fmt.Sprintf("%s#%s (chunk %d, %d)", o.nick, o.tag, o.cx, o.cz))
			} else {
				off = append(off, name+"#"+fp[:6])
			}
		}
		sort.Strings(on)
		sort.Strings(off)
		if len(on) > 0 {
			s.tell(p, "friends here: "+strings.Join(on, ", ")+".   /friend go <name> asks to join one")
		}
		if len(off) > 0 {
			s.tell(p, "away: "+strings.Join(off, ", "))
		}
		for fp, name := range me.Asked {
			s.tell(p, fmt.Sprintf("%s#%s wants to be your friend: /friend accept %s or /friend decline %s", name, fp[:6], name, name))
		}
		return
	}
	usage := "/friend add <name>, accept <name>, decline <name>, remove <name>, go <name> (ask to join them), let <name> (let them join you).   /friends lists yours"
	if who == "" {
		s.tell(p, usage)
		return
	}
	switch sub {
	case "add", "accept":
		fp, name, problem := s.pickFriend(who, me.Asked)
		switch {
		case problem != "":
			s.tell(p, problem)
		case fp == p.fp:
			s.tell(p, "that is you")
		case s.areFriends(p.fp, fp):
			s.tell(p, name+" is your friend already")
		case len(me.Friends) >= friendMax:
			s.tell(p, "your friend list is full")
		case me.Asked[fp] != "": // they asked first: this is the yes
			them := b.rec(fp, "")
			if len(them.Friends) >= friendMax {
				s.tell(p, name+"'s friend list is full")
				return
			}
			delete(me.Asked, fp)
			delete(them.Asked, p.fp)
			me.Friends[fp], them.Friends[p.fp] = name, p.nick
			b.dirty = true
			s.tell(p, "you and "+name+" are friends now.   /friends lists yours; they show on your map (M)")
			s.tellHere(fp, p.nick+"#"+p.tag+" is your friend now")
		case sub == "accept":
			s.tell(p, name+" has not asked to be your friend (/friend add "+name+" asks them)")
		default:
			them := b.rec(fp, "")
			if _, asked := them.Asked[p.fp]; asked {
				s.tell(p, "you have asked "+name+" already; they have not answered yet")
				return
			}
			if len(them.Asked) >= friendAskMax {
				s.tell(p, name+" has too many requests waiting; try later")
				return
			}
			them.Asked[p.fp] = p.nick
			b.dirty = true
			s.tell(p, "asked "+name+" to be your friend. They will see it when they are here")
			s.tellHere(fp, fmt.Sprintf("%s#%s wants to be your friend: /friend accept %s or /friend decline %s", p.nick, p.tag, p.nick, p.nick))
		}
	case "decline":
		fp, name, problem := s.pickFriend(who, me.Asked)
		if problem != "" || me.Asked[fp] == "" {
			s.tell(p, who+" has not asked to be your friend")
			return
		}
		delete(me.Asked, fp)
		b.dirty = true
		s.tell(p, "declined "+name) // the other side is not told
	case "remove", "delete", "unfriend":
		fp, name, problem := s.pickFriend(who, me.Friends)
		if problem != "" || !s.areFriends(p.fp, fp) {
			s.tell(p, who+" is not on your friend list")
			return
		}
		delete(me.Friends, fp)
		delete(b.rec(fp, "").Friends, p.fp)
		b.dirty = true
		s.tell(p, name+" is no longer your friend") // the other side is not told
	case "go", "visit", "join":
		o := s.playerNamed(who)
		switch {
		case o == nil || !s.areFriends(p.fp, o.fp):
			s.tell(p, who+" is not a friend of yours who is here (/friends)")
		case (!s.allowTP && !s.can(p, "*")) || !s.allowed(p, "tp"):
			s.tell(p, fmt.Sprintf("teleporting is not allowed here; %s is at chunk %d, %d", o.nick, o.cx, o.cz))
		default:
			b.visits[o.fp] = visit{p.fp, time.Now().Add(visitSeconds * time.Second)}
			s.tell(p, "asked "+o.nick+" whether you may join them")
			s.toast(o, 2, p.nick+" wants to join you", "/friend let "+p.nick+" brings them to you")
			s.tell(o, fmt.Sprintf("your friend %s#%s wants to join you: /friend let %s brings them here (ignore this to say no)", p.nick, p.tag, p.nick))
		}
	case "let", "allow", "yes":
		v, ok := b.visits[p.fp]
		o := s.online(v.from)
		if !ok || o == nil || time.Now().After(v.until) || !strings.EqualFold(o.nick, strings.Split(who, "#")[0]) && o.tag != who {
			s.tell(p, who+" has not asked to join you in the last minute")
			return
		}
		delete(b.visits, p.fp)
		s.moveTo(o, p.cx, p.cz, p.x, p.y+0.5, p.z, 1)
		s.tell(o, "you are with "+p.nick+" now")
		s.tell(p, o.nick+" has joined you")
	default:
		s.tell(p, usage)
	}
}

// ---------- parties ----------

func (s *server) partyOf(fp string) *party {
	for _, pt := range s.parties {
		if pt.members[fp] {
			return pt
		}
	}
	return nil
}

func (s *server) partyTell(pt *party, line string) {
	for fp := range pt.members {
		s.tellHere(fp, line)
	}
}

// partyLeave takes a player out of their party; a party of one is no party.
func (s *server) partyLeave(p *player, how string) {
	for _, pt := range s.parties {
		delete(pt.invited, p.fp)
	}
	pt := s.partyOf(p.fp)
	if pt == nil {
		return
	}
	delete(pt.members, p.fp)
	s.partyTell(pt, p.nick+" "+how+" the party")
	if pt.leader == p.fp {
		pt.leader = ""
		for fp := range pt.members { // the longest name-sorted member leads: any steady choice will do
			if o := s.online(fp); o != nil && (pt.leader == "" || fp < pt.leader) {
				pt.leader = fp
			}
		}
		if o := s.online(pt.leader); o != nil && len(pt.members) > 1 {
			s.partyTell(pt, o.nick+" leads the party now")
		}
	}
	if len(pt.members) < 2 {
		s.partyTell(pt, "the party is over")
		for i, x := range s.parties {
			if x == pt {
				s.parties = append(s.parties[:i], s.parties[i+1:]...)
				break
			}
		}
	}
}

// partyCommand is /party and /p.
func (s *server) partyCommand(p *player, f []string, text string) {
	pt := s.partyOf(p.fp)
	if f[0] == "/p" {
		body := cleanText(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), f[0])), 300, false)
		switch {
		case pt == nil:
			s.tell(p, "you are not in a party (/party invite <name> starts one)")
		case body == "":
			s.tell(p, "/p <text> talks to your party")
		case s.allowed(p, "chat"):
			line := chatMsg("[party] "+p.nick+"#"+p.tag, body)
			for fp := range pt.members {
				if o := s.online(fp); o != nil {
					o.send(line)
				}
			}
		}
		return
	}
	sub, who := "", ""
	if len(f) > 1 {
		sub = strings.ToLower(f[1])
	}
	if len(f) > 2 {
		who = f[2]
	}
	switch sub {
	case "", "list":
		if pt == nil {
			s.tell(p, "you are not in a party.   /party invite <name> starts one; /p <text> talks to it; /trust party lets it build in your plot")
			return
		}
		var names []string
		for fp := range pt.members {
			if o := s.online(fp); o != nil {
				n := fmt.Sprintf("%s#%s (chunk %d, %d)", o.nick, o.tag, o.cx, o.cz)
				if fp == pt.leader {
					n += " leads"
				}
				names = append(names, n)
			}
		}
		sort.Strings(names)
		s.tell(p, "your party: "+strings.Join(names, ", ")+".   /p <text> talks to it; /party leave")
	case "invite", "add":
		o := s.playerNamed(who)
		switch {
		case o == nil:
			s.tell(p, "nobody called "+who+" is here")
		case o == p:
			s.tell(p, "that is you")
		case pt != nil && pt.leader != p.fp:
			s.tell(p, "only the party's leader invites")
		case s.partyOf(o.fp) != nil:
			s.tell(p, o.nick+" is in a party already")
		case pt != nil && len(pt.members) >= partyMax:
			s.tell(p, "the party is full")
		default:
			if pt == nil {
				pt = &party{leader: p.fp, members: map[string]bool{p.fp: true}, invited: map[string]time.Time{}}
				s.parties = append(s.parties, pt)
			}
			if time.Since(pt.invited[o.fp]) < 10*time.Second {
				s.tell(p, "you have just invited "+o.nick)
				return
			}
			pt.invited[o.fp] = time.Now()
			s.tell(p, "invited "+o.nick+" to your party")
			s.toast(o, 2, "Party invitation", p.nick+" invites you: /party join "+p.nick)
			s.tell(o, fmt.Sprintf("%s#%s invites you to their party: /party join %s", p.nick, p.tag, p.nick))
		}
	case "join", "accept":
		var found *party
		for _, x := range s.parties {
			if at, ok := x.invited[p.fp]; ok && time.Since(at) < partyInvite {
				if l := s.online(x.leader); who == "" || (l != nil && (strings.EqualFold(l.nick, who) || l.tag == who)) {
					found = x
				}
			}
		}
		switch {
		case found == nil:
			s.tell(p, "you have no invitation to a party")
		case pt != nil:
			s.tell(p, "leave your party first: /party leave")
		case len(found.members) >= partyMax:
			s.tell(p, "that party is full")
		default:
			delete(found.invited, p.fp)
			found.members[p.fp] = true
			s.partyTell(found, p.nick+"#"+p.tag+" joined the party.   /p <text> talks to it; its members show on the map (M)")
		}
	case "leave", "quit":
		if pt == nil {
			s.tell(p, "you are not in a party")
			return
		}
		s.tell(p, "you left the party")
		s.partyLeave(p, "left")
	case "kick", "remove":
		o := s.playerNamed(who)
		switch {
		case pt == nil || pt.leader != p.fp:
			s.tell(p, "only a party's leader can do that")
		case o == nil || o == p || !pt.members[o.fp]:
			s.tell(p, who+" is not in your party")
		default:
			s.tell(o, "you were taken out of the party")
			s.partyLeave(o, "was taken out of")
		}
	default:
		s.tell(p, "/party invite <name>, join <name>, leave, kick <name>.   /party lists it; /p <text> talks to it; /trust party lets it build in your plot")
	}
}

// ---------- the map ----------

// sendMap answers a game's request for the markers on its map: the spawn,
// the player's plots, landmarks they found, open jobs, friends and party.
func (s *server) sendMap(p *player) {
	if time.Since(p.lastMap) < time.Second {
		return
	}
	p.lastMap = time.Now()
	type mark struct {
		kind   uint8
		cx, cz int64
		x, z   float32
		label  string
	}
	var marks []mark
	add := func(kind uint8, cx, cz int64, x, z float32, label string) {
		if len(marks) < mapMaxMarkers {
			marks = append(marks, mark{kind, cx, cz, x, z, label})
		}
	}
	cx, cz, x, _, z := s.spawnAt()
	add(0, cx, cz, x, z, "spawn")
	for i := range s.claims {
		c := &s.claims[i]
		name := c.Name
		if c.Owner == p.fp {
			if name == "" {
				name = "your plot"
			}
			add(1, c.Cx, c.Cz, ChunkSize/2, ChunkSize/2, name)
		} else if _, ok := c.Trusted[p.fp]; ok {
			if name == "" {
				name = "a plot you can build in"
			}
			add(2, c.Cx, c.Cz, ChunkSize/2, ChunkSize/2, name)
		}
	}
	seen := map[string]bool{}
	if pt := s.partyOf(p.fp); pt != nil {
		for fp := range pt.members {
			if o := s.online(fp); o != nil && o != p {
				seen[fp] = true
				add(6, o.cx, o.cz, o.x, o.z, o.nick)
			}
		}
	}
	if r := s.friendBook().Players[p.fp]; r != nil {
		for fp := range r.Friends {
			if o := s.online(fp); o != nil && !seen[fp] {
				add(5, o.cx, o.cz, o.x, o.z, o.nick)
			}
		}
	}
	if s.ecoReady() {
		for _, j := range s.jobBoard().Jobs {
			switch {
			case j.Worker == p.fp:
				add(7, j.Cx, j.Cz, j.X, j.Z, fmt.Sprintf("your job #%d: %s", j.ID, j.Text))
			case j.State == jobStateOpen:
				add(4, j.Cx, j.Cz, j.X, j.Z, fmt.Sprintf("job #%d, %s: %s", j.ID, s.money(j.Reward), j.Text))
			}
		}
	}
	ids := make([]string, 0, len(p.found))
	for id := range p.found {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		var lm landmark
		ok := false
		if a, b, cut := strings.Cut(id, ","); cut {
			cellX, e1 := strconv.ParseInt(a, 10, 64)
			cellZ, e2 := strconv.ParseInt(b, 10, 64)
			if e1 == nil && e2 == nil {
				lm, ok = s.placeLandmark(cellX, cellZ)
			}
		} else if id == "spire" {
			lm, ok = landmark{cx: spireCx, cz: spireCz, x: 32, z: 32, name: "The Decade Spire"}, true
		}
		if ok {
			add(3, lm.cx, lm.cz, lm.x, lm.z, lm.name)
		}
	}
	m := newMsg(MsgMap)
	m.u16(uint16(len(marks)))
	for _, k := range marks {
		m.u8(k.kind)
		m.i64(k.cx)
		m.i64(k.cz)
		m.f32(k.x)
		m.f32(k.z)
		m.str(k.label)
	}
	p.send(m.done())
}
