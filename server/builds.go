package main

// The build library: blueprints players share with everyone on the server.
// A player uploads one with /bp share <name>; anyone fetches it with
// /bp get <name>; /builds lists them. Each is a file in data/builds/.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	buildMaxBytes   = 400 << 10 // one shared build, as text
	buildMaxPieces  = 4000
	buildsMax       = 300 // on one server
	buildsPerPlayer = 20
	buildEvery      = 5 * time.Second // between uploads from one player
	buildListLines  = 30
)

var buildNameOK = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

type buildMeta struct {
	Name     string            `json:"name"`
	Author   string            `json:"author"`
	AuthorFp string            `json:"author_key"`
	When     int64             `json:"shared"`
	Price    int64             `json:"price,omitempty"` // what the author asks for it; 0 = free
	Version  int               `json:"teravoid_blueprint"`
	Objects  []json.RawMessage `json:"objects,omitempty"`
	pieces   int
}

func (s *server) buildPath(name string) string {
	return filepath.Join(s.dir, "builds", name+".tvbp")
}

// buildIndex is what is in the library, read from its folder the first time.
func (s *server) buildIndex() map[string]*buildMeta {
	if s.builds != nil {
		return s.builds
	}
	s.builds = map[string]*buildMeta{}
	files, _ := filepath.Glob(filepath.Join(s.dir, "builds", "*.tvbp"))
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil || len(data) > buildMaxBytes+4096 {
			continue
		}
		var m buildMeta
		name := strings.TrimSuffix(filepath.Base(f), ".tvbp")
		if json.Unmarshal(data, &m) != nil || !buildNameOK.MatchString(name) || len(m.Objects) == 0 {
			continue
		}
		m.Name, m.pieces, m.Objects = name, len(m.Objects), nil
		s.builds[name] = &m
	}
	return s.builds
}

// buildName makes a name fit for a file: lower case, letters, digits, - and _.
func buildName(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	name = strings.NewReplacer(" ", "_", ".", "_").Replace(name)
	if !buildNameOK.MatchString(name) {
		return ""
	}
	return name
}

// buildPart takes one piece of an upload; when the last arrives the build is checked and kept.
func (s *server) buildPart(p *player, name string, total, offset uint32, part []byte) {
	if !s.allowed(p, "build") {
		return
	}
	if offset == 0 {
		if time.Since(p.lastBuild) < buildEvery {
			s.tell(p, "one shared build every few seconds, please")
			p.buildName = ""
			return
		}
		if total == 0 || total > buildMaxBytes {
			s.tell(p, fmt.Sprintf("that build is too big to share: %d KB at most", buildMaxBytes>>10))
			p.buildName = ""
			return
		}
		p.buildName, p.buildData = name, make([]byte, 0, total)
	}
	if p.buildName == "" || name != p.buildName || int(offset) != len(p.buildData) || len(p.buildData)+len(part) > int(total) {
		p.buildName, p.buildData = "", nil
		return
	}
	p.buildData = append(p.buildData, part...)
	if len(p.buildData) < int(total) {
		return
	}
	data := p.buildData
	p.buildName, p.buildData = "", nil
	p.lastBuild = time.Now()
	s.tell(p, s.buildShare(p, name, data))
}

// buildShare checks an uploaded blueprint and puts it in the library.
func (s *server) buildShare(p *player, rawName string, data []byte) string {
	name := buildName(rawName)
	if name == "" {
		return "a shared build's name can have up to 32 letters, digits, - and _"
	}
	var in buildMeta
	if json.Unmarshal(data, &in) != nil || len(in.Objects) == 0 {
		return "that is not a blueprint"
	}
	if len(in.Objects) > buildMaxPieces {
		return fmt.Sprintf("that build has %d pieces; a shared build can have %d", len(in.Objects), buildMaxPieces)
	}
	for _, o := range in.Objects { // every piece must at least be a JSON object
		var piece map[string]any
		if json.Unmarshal(o, &piece) != nil {
			return "that is not a blueprint"
		}
	}
	idx := s.buildIndex()
	mine := 0
	for _, m := range idx {
		if m.AuthorFp == p.fp && m.Name != name {
			mine++
		}
	}
	switch old := idx[name]; {
	case old != nil && old.AuthorFp != p.fp:
		return fmt.Sprintf("someone else (%s) already shared a build called '%s': pick another name", old.Author, name)
	case old == nil && len(idx) >= buildsMax:
		return "this server's build library is full"
	case old == nil && mine >= buildsPerPlayer:
		return fmt.Sprintf("you already share %d builds here; delete one first with /builds delete <name>", mine)
	}
	out := buildMeta{Name: name, Author: p.nick + "#" + p.tag, AuthorFp: p.fp, When: time.Now().Unix(), Version: 1, Objects: in.Objects}
	if old := idx[name]; old != nil {
		out.Price = old.Price // sharing a new version keeps its price
	}
	text, err := json.Marshal(out)
	if err != nil {
		return "that build could not be saved"
	}
	os.MkdirAll(filepath.Join(s.dir, "builds"), 0o755)
	if err := os.WriteFile(s.buildPath(name), text, 0o644); err != nil {
		return "that build could not be saved"
	}
	out.pieces, out.Objects = len(in.Objects), nil
	idx[name] = &out
	return fmt.Sprintf("shared '%s' (%d pieces). Anyone here can get it with:  /bp get %s", name, out.pieces, name)
}

// buildFetch sends a shared build to a player.
func (s *server) buildFetch(p *player, rawName string) {
	name := buildName(rawName)
	m := s.buildIndex()[name]
	if name == "" || m == nil {
		s.tell(p, fmt.Sprintf("there is no shared build called '%s' here (/builds lists them)", rawName))
		return
	}
	if m.Price > 0 && s.ecoReady() && m.AuthorFp != p.fp && !s.bought(name, p.fp) {
		s.tell(p, fmt.Sprintf("'%s' by %s costs %s (you have %s). To buy it:  /builds buy %s", name, m.Author, s.money(m.Price), s.money(s.acct(p.fp, p.nick).Balance), name))
		return
	}
	data, err := os.ReadFile(s.buildPath(name))
	if err != nil || len(data) > buildMaxBytes+4096 {
		s.tell(p, "that build could not be read")
		return
	}
	w := newMsg(MsgBuildData)
	w.str(name)
	w.str(m.Author)
	w.u32(uint32(len(data)))
	w.b = append(w.b, data...)
	p.send(w.done())
}

// bought: this player has paid for this shared build.
func (s *server) bought(name, fp string) bool {
	s.ecoReady()
	for _, b := range s.eco.Bought[name] {
		if b == fp {
			return true
		}
	}
	return false
}

// buildsCommand is /builds: the list, /builds delete <name>, /builds price <name> <amount>, /builds buy <name>.
func (s *server) buildsCommand(p *player, f []string) {
	idx := s.buildIndex()
	if len(f) >= 3 && f[1] == "price" {
		name := buildName(f[2])
		m := idx[name]
		switch {
		case !s.ecoReady():
			s.tell(p, "this server has no economy")
		case m == nil:
			s.tell(p, fmt.Sprintf("there is no shared build called '%s'", f[2]))
		case m.AuthorFp != p.fp:
			s.tell(p, "only its author, "+m.Author+", can put a price on that build")
		case len(f) < 4:
			s.tell(p, "usage: /builds price <name> <amount>   (0 makes it free)")
		default:
			price, err := strconv.ParseInt(strings.ReplaceAll(f[3], ",", ""), 10, 64)
			if err != nil || price < 0 || price > 1_000_000 {
				s.tell(p, "a price is a whole number from 0 to 1,000,000")
				return
			}
			// the price lives in the build's file, so read it whole, change it, write it back
			var whole buildMeta
			data, rerr := os.ReadFile(s.buildPath(name))
			if rerr != nil || json.Unmarshal(data, &whole) != nil {
				s.tell(p, "that build could not be read")
				return
			}
			whole.Price = price
			text, _ := json.Marshal(whole)
			if os.WriteFile(s.buildPath(name), text, 0o644) != nil {
				s.tell(p, "the price could not be saved")
				return
			}
			m.Price = price
			if price == 0 {
				s.tell(p, "'"+name+"' is now free")
			} else {
				s.tell(p, fmt.Sprintf("'%s' now costs %s. Buyers pay once; the money comes to you", name, s.money(price)))
			}
		}
		return
	}
	if len(f) >= 3 && f[1] == "buy" {
		name := buildName(f[2])
		m := idx[name]
		switch {
		case m == nil:
			s.tell(p, fmt.Sprintf("there is no shared build called '%s' (/builds lists them)", f[2]))
		case m.Price == 0 || !s.ecoReady() || m.AuthorFp == p.fp || s.bought(name, p.fp):
			s.buildFetch(p, name) // free, yours, or already paid for
		default:
			s.acct(m.AuthorFp, "")
			if problem := s.transfer(p.fp, m.AuthorFp, m.Price, "the build '"+name+"'"); problem != "" {
				s.tell(p, problem)
				return
			}
			s.eco.Bought[name] = append(s.eco.Bought[name], p.fp)
			s.eco.dirty = true
			s.note(m.AuthorFp, fmt.Sprintf("%s#%s bought your build '%s' for %s", p.nick, p.tag, name, s.money(m.Price)))
			s.tell(p, fmt.Sprintf("bought '%s' for %s. It is yours to fetch again any time", name, s.money(m.Price)))
			s.buildFetch(p, name)
		}
		return
	}
	if len(f) >= 3 && (f[1] == "delete" || f[1] == "remove") {
		name := buildName(f[2])
		m := idx[name]
		switch {
		case m == nil:
			s.tell(p, fmt.Sprintf("there is no shared build called '%s'", f[2]))
		case m.AuthorFp != p.fp && !s.can(p, "builds"):
			s.tell(p, "only "+m.Author+" or an admin can delete that build")
		default:
			os.Remove(s.buildPath(name))
			delete(idx, name)
			if s.ecoReady() && len(s.eco.Bought[name]) > 0 {
				delete(s.eco.Bought, name)
				s.eco.dirty = true
			}
			s.tell(p, "deleted the shared build '"+name+"'")
		}
		return
	}
	if len(idx) == 0 {
		s.tell(p, "nobody has shared a build here yet.   /bp save <name> saves one of yours, /bp share <name> shares it")
		return
	}
	list := make([]*buildMeta, 0, len(idx))
	for _, m := range idx {
		list = append(list, m)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].When > list[j].When })
	s.tell(p, fmt.Sprintf("%d shared builds, newest first.   /bp get <name> fetches one, /bp paste <name> then builds it where you stand", len(list)))
	for i, m := range list {
		if i >= buildListLines {
			s.tell(p, fmt.Sprintf("  ...and %d more", len(list)-i))
			break
		}
		price := ""
		if m.Price > 0 && s.ecoReady() {
			price = ", " + s.money(m.Price)
			if m.AuthorFp == p.fp {
				price += " (yours)"
			} else if s.bought(m.Name, p.fp) {
				price += " (bought)"
			}
		}
		s.tell(p, fmt.Sprintf("  %s   %d pieces, by %s, %s%s", m.Name, m.pieces, m.Author, ago(time.Unix(m.When, 0)), price))
	}
}

// pasteChannel gives the pieces of one paste their own wire channels: every
// wire-tool channel in the blueprint becomes a fresh one, the same fresh one
// each time it appears, so the copy works on its own and does not share
// wires with the build it was copied from. Channels a player chose by hand
// (below the wire tool's range) are left alone: those are meant to be shared.
func (s *server) pasteChannel(p *player, group uint32, ch uint16) uint16 {
	if group == 0 || ch < firstWireCh {
		return ch
	}
	if p.pasteGroup != group || p.pasteMap == nil {
		p.pasteGroup, p.pasteMap = group, map[uint16]uint16{}
	}
	if to, ok := p.pasteMap[ch]; ok {
		return to
	}
	if len(p.pasteMap) >= 1024 {
		return 0
	}
	to := s.freshChannel()
	p.pasteMap[ch] = to
	return to
}
