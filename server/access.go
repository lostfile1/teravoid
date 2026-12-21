package main

// Who may join: bans (by key, and optionally by address) and an optional
// whitelist. Kept in access.json; changed from the server terminal or by
// admins in chat.

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type banEntry struct {
	Nick   string
	IP     string // set when the address is banned too
	Reason string
	When   time.Time
}

type accessList struct {
	Bans      map[string]banEntry // by key fingerprint
	Whitelist bool                // when on, only Allowed (and admins) may join
	Allowed   map[string]string   // fingerprint -> name
}

// someone is a person the access commands can point at.
type someone struct {
	fp, nick, ip string
}

func (s *server) saveAccess() { saveJSON(filepath.Join(s.dir, "access.json"), s.acc) }

// playerHost is the address a player is connected from ("" if unknown).
func playerHost(p *player) string {
	if p.conn == nil {
		return ""
	}
	return hostOf(p.conn.RemoteAddr())
}

func hostOf(addr net.Addr) string {
	h, _, err := net.SplitHostPort(addr.String())
	if err != nil {
		return addr.String()
	}
	return h
}

// admit says why a player may not join, or "" if they may. Call with s.mu held.
func (s *server) admit(fp, nick, ip string) string {
	if b, ok := s.acc.Bans[fp]; ok && !s.isAdmin(fp) {
		if b.Reason != "" {
			return "you are banned from this server: " + b.Reason
		}
		return "you are banned from this server"
	}
	if !s.isAdmin(fp) {
		for _, b := range s.acc.Bans {
			if b.IP != "" && b.IP == ip {
				return "you are banned from this server"
			}
		}
	}
	if s.acc.Whitelist && !s.isAdmin(fp) {
		if _, ok := s.acc.Allowed[fp]; !ok {
			s.noteRefused(someone{fp, nick, ip})
			return "this server is invite-only. Ask its admin to add " + nick + "#" + fp[:6]
		}
	}
	return ""
}

// noteRefused remembers who was turned away, so an admin can add them by name.
func (s *server) noteRefused(w someone) {
	for i, r := range s.refused {
		if r.fp == w.fp {
			s.refused = append(s.refused[:i], s.refused[i+1:]...)
			break
		}
	}
	s.refused = append(s.refused, w)
	if len(s.refused) > 32 {
		s.refused = s.refused[1:]
	}
}

// find resolves a player id, "name#tag", a bare name, or the start of a key
// fingerprint to a person: someone online, turned away recently, on a list,
// or who has played here before.
func (s *server) find(sel string) (someone, string) {
	sel = strings.TrimSpace(sel)
	if sel == "" {
		return someone{}, "say who: a player id (see list), name#tag, or the start of their key"
	}
	if id, err := strconv.Atoi(sel); err == nil && id > 0 {
		if p := s.players[uint32(id)]; p != nil {
			return someone{p.fp, p.nick, playerHost(p)}, ""
		}
	}
	name, tag, _ := strings.Cut(strings.ToLower(sel), "#")
	var found []someone
	add := func(w someone) {
		for _, f := range found {
			if f.fp == w.fp {
				return
			}
		}
		found = append(found, w)
	}
	match := func(fp, nick string) bool {
		if tag != "" {
			return strings.HasPrefix(fp, tag) && (name == "" || strings.ToLower(nick) == name)
		}
		return strings.ToLower(nick) == name || (len(name) >= 6 && strings.HasPrefix(fp, name))
	}
	for _, p := range s.players {
		if match(p.fp, p.nick) {
			add(someone{p.fp, p.nick, playerHost(p)})
		}
	}
	for _, r := range s.refused {
		if match(r.fp, r.nick) {
			add(r)
		}
	}
	for fp, b := range s.acc.Bans {
		if match(fp, b.Nick) {
			add(someone{fp, b.Nick, b.IP})
		}
	}
	for fp, nick := range s.acc.Allowed {
		if match(fp, nick) {
			add(someone{fp, nick, ""})
		}
	}
	if len(found) == 0 { // someone who has played here before
		pattern := "*.json"
		if tag != "" {
			pattern = tag + "*.json"
		}
		files, _ := filepath.Glob(filepath.Join(s.dir, "players", pattern))
		for _, f := range files {
			if len(files) > 2000 && pattern == "*.json" {
				break // too many to search by name; use name#tag
			}
			var sp savedPlayer
			fp := strings.TrimSuffix(filepath.Base(f), ".json")
			if loadJSON(f, &sp) && match(fp, sp.Nick) {
				add(someone{fp, sp.Nick, ""})
			}
		}
	}
	switch len(found) {
	case 0:
		return someone{}, "nobody found called '" + sel + "' (use a player id from list, or name#tag)"
	case 1:
		return found[0], ""
	}
	names := make([]string, len(found))
	for i, f := range found {
		names[i] = f.nick + "#" + f.fp[:6]
	}
	sort.Strings(names)
	return someone{}, "more than one match, say which: " + strings.Join(names, ", ")
}

// accessCmd runs ban, banip, unban, bans and whitelist. It returns the lines
// to show, and whether the command was one of these. Call with s.mu held.
func (s *server) accessCmd(cmd string, args []string, by string) ([]string, bool) {
	one := func(format string, a ...any) ([]string, bool) { return []string{fmt.Sprintf(format, a...)}, true }
	switch cmd {
	case "ban", "banip":
		if len(args) == 0 {
			return one("usage: %s <player id | name#tag> [reason]", cmd)
		}
		w, problem := s.find(args[0])
		if problem != "" {
			return one("%s", problem)
		}
		if s.isAdmin(w.fp) {
			return one("%s is an admin; change their rank first", w.nick)
		}
		b := banEntry{Nick: w.nick, Reason: cleanText(strings.Join(args[1:], " "), 120, false), When: time.Now()}
		if cmd == "banip" {
			if w.ip == "" {
				return one("%s is not online, so their address is not known; use ban", w.nick)
			}
			b.IP = w.ip
		}
		s.acc.Bans[w.fp] = b
		delete(s.acc.Allowed, w.fp)
		s.saveAccess()
		for _, p := range s.players {
			if p.fp == w.fp || (b.IP != "" && playerHost(p) == b.IP && !s.isAdmin(p.fp)) {
				s.tell(p, "you have been banned from this server")
				p.close()
			}
		}
		fmt.Fprintf(os.Stderr, "%s banned %s#%s\n", by, w.nick, w.fp[:6])
		if b.IP != "" {
			return one("banned %s#%s and their address", w.nick, w.fp[:6])
		}
		return one("banned %s#%s", w.nick, w.fp[:6])
	case "unban":
		if len(args) == 0 {
			return one("usage: unban <name#tag>")
		}
		w, problem := s.find(args[0])
		if problem != "" {
			return one("%s", problem)
		}
		if _, ok := s.acc.Bans[w.fp]; !ok {
			return one("%s#%s is not banned", w.nick, w.fp[:6])
		}
		delete(s.acc.Bans, w.fp)
		s.saveAccess()
		return one("%s#%s may join again", w.nick, w.fp[:6])
	case "bans":
		if len(s.acc.Bans) == 0 {
			return one("nobody is banned")
		}
		var out []string
		for fp, b := range s.acc.Bans {
			line := fmt.Sprintf("%s#%s  since %s", b.Nick, fp[:6], b.When.Format("2006-01-02"))
			if b.IP != "" {
				line += "  (address too)"
			}
			if b.Reason != "" {
				line += "  " + b.Reason
			}
			out = append(out, line)
		}
		sort.Strings(out)
		return out, true
	case "whitelist":
		sub := ""
		if len(args) > 0 {
			sub = args[0]
		}
		switch sub {
		case "on", "off":
			s.acc.Whitelist = sub == "on"
			if s.acc.Whitelist { // nobody already here is locked out by surprise
				for _, p := range s.players {
					s.acc.Allowed[p.fp] = p.nick
				}
			}
			s.saveAccess()
			if s.acc.Whitelist {
				return one("whitelist on: only listed players and admins may join (%d listed; everyone online now was added)", len(s.acc.Allowed))
			}
			return one("whitelist off: anyone who is not banned may join")
		case "add", "remove":
			if len(args) < 2 {
				return one("usage: whitelist %s <player id | name#tag>", sub)
			}
			w, problem := s.find(args[1])
			if problem != "" {
				return one("%s", problem)
			}
			if sub == "add" {
				if _, banned := s.acc.Bans[w.fp]; banned {
					return one("%s#%s is banned; unban them first", w.nick, w.fp[:6])
				}
				s.acc.Allowed[w.fp] = w.nick
				s.saveAccess()
				return one("%s#%s may join", w.nick, w.fp[:6])
			}
			delete(s.acc.Allowed, w.fp)
			s.saveAccess()
			return one("%s#%s is off the whitelist", w.nick, w.fp[:6])
		case "list", "":
			state := "off"
			if s.acc.Whitelist {
				state = "on"
			}
			out := []string{fmt.Sprintf("whitelist is %s, %d listed   (whitelist on | off | add <who> | remove <who>)", state, len(s.acc.Allowed))}
			var names []string
			for fp, nick := range s.acc.Allowed {
				names = append(names, nick+"#"+fp[:6])
			}
			sort.Strings(names)
			if len(names) > 0 {
				out = append(out, strings.Join(names, ", "))
			}
			if len(s.refused) > 0 {
				var waiting []string
				for _, r := range s.refused {
					waiting = append(waiting, r.nick+"#"+r.fp[:6])
				}
				out = append(out, "turned away recently: "+strings.Join(waiting, ", "))
			}
			return out, true
		}
		return one("usage: whitelist on | off | add <who> | remove <who> | list")
	}
	return nil, false
}
