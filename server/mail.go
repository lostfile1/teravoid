package main

// Mail: short messages that wait for players who are not online.
// Each player's letters are kept in data/mail/<their key>.json.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	mailMaxText   = 300
	mailMaxKept   = 50              // letters in one mailbox
	mailMaxUnread = 5               // unread letters one sender may have waiting in a mailbox
	mailEvery     = 3 * time.Second // between letters from one sender
)

type letter struct {
	From   string // name#tag
	FromFp string
	Text   string
	When   time.Time
	Read   bool
}

type mailbox struct {
	Letters []letter
	Blocked map[string]string `json:",omitempty"` // senders this player will not hear from: key -> name
}

func (s *server) mailPath(fp string) string { return filepath.Join(s.dir, "mail", fp+".json") }

func (s *server) loadMail(fp string) mailbox {
	var box mailbox
	loadJSON(s.mailPath(fp), &box)
	return box
}

func (s *server) saveMail(fp string, box mailbox) {
	os.MkdirAll(filepath.Join(s.dir, "mail"), 0o755)
	saveJSON(s.mailPath(fp), box)
}

func (box *mailbox) unread() int {
	n := 0
	for _, l := range box.Letters {
		if !l.Read {
			n++
		}
	}
	return n
}

func ago(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	}
	return fmt.Sprintf("%d days ago", int(d.Hours()/24))
}

// mailNotice tells someone who has just joined that letters are waiting.
func (s *server) mailNotice(p *player) {
	box := s.loadMail(p.fp)
	if n := box.unread(); n == 1 {
		s.tell(p, "you have 1 unread letter: /mail reads it")
	} else if n > 1 {
		s.tell(p, fmt.Sprintf("you have %d unread letters: /mail reads them", n))
	}
}

// mailCommand handles /mail in all its forms.
func (s *server) mailCommand(p *player, f []string, text string) {
	sub := ""
	if len(f) > 1 {
		sub = f[1]
	}
	switch {
	case sub == "": // read
		box := s.loadMail(p.fp)
		if len(box.Letters) == 0 {
			s.tell(p, "your mailbox is empty.   /mail <name#tag> <message> writes to someone, online or not")
			return
		}
		fresh := box.unread()
		s.tell(p, fmt.Sprintf("mailbox: %d letters, %d new   (/mail clear empties it, /mail block <who> stops someone writing)", len(box.Letters), fresh))
		for i := range box.Letters {
			l := &box.Letters[i]
			mark := "   "
			if !l.Read {
				mark = "NEW"
			}
			s.tell(p, fmt.Sprintf("%s %s, %s: %s", mark, l.From, ago(l.When), l.Text))
			l.Read = true
		}
		if fresh > 0 {
			s.saveMail(p.fp, box)
		}
	case sub == "clear":
		box := s.loadMail(p.fp)
		box.Letters = nil
		s.saveMail(p.fp, box)
		s.tell(p, "mailbox emptied")
	case sub == "block" || sub == "unblock":
		if len(f) < 3 {
			s.tell(p, "usage: /mail "+sub+" <name#tag>")
			return
		}
		w, problem := s.find(f[2])
		if problem != "" {
			s.tell(p, problem)
			return
		}
		box := s.loadMail(p.fp)
		if sub == "block" {
			if box.Blocked == nil {
				box.Blocked = map[string]string{}
			}
			if len(box.Blocked) >= 200 {
				s.tell(p, "your block list is full")
				return
			}
			box.Blocked[w.fp] = w.nick
			s.tell(p, fmt.Sprintf("%s#%s can no longer write to you", w.nick, w.fp[:6]))
		} else {
			delete(box.Blocked, w.fp)
			s.tell(p, fmt.Sprintf("%s#%s can write to you again", w.nick, w.fp[:6]))
		}
		s.saveMail(p.fp, box)
	default: // write
		if len(f) < 3 {
			s.tell(p, "usage: /mail <name#tag> <message>   (/mail on its own reads yours)")
			return
		}
		if !s.allowed(p, "mail") {
			return
		}
		if time.Since(p.lastMail) < mailEvery {
			s.tell(p, "one letter every few seconds, please")
			return
		}
		w, problem := s.find(f[1])
		if problem != "" {
			s.tell(p, problem)
			return
		}
		// everything after the name, as typed
		body := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), f[0]))
		body = strings.TrimSpace(strings.TrimPrefix(body, f[1]))
		body = cleanText(body, mailMaxText, false)
		if body == "" {
			s.tell(p, "the letter is empty")
			return
		}
		box := s.loadMail(w.fp)
		if _, blocked := box.Blocked[p.fp]; blocked {
			// say nothing more than this: the sender need not learn they were blocked
			s.tell(p, fmt.Sprintf("letter left for %s#%s", w.nick, w.fp[:6]))
			p.lastMail = time.Now()
			return
		}
		waiting := 0
		for _, l := range box.Letters {
			if l.FromFp == p.fp && !l.Read {
				waiting++
			}
		}
		if waiting >= mailMaxUnread && w.fp != p.fp {
			s.tell(p, fmt.Sprintf("%s has not read your last %d letters yet; wait until they do", w.nick, mailMaxUnread))
			return
		}
		box.Letters = append(box.Letters, letter{From: p.nick + "#" + p.tag, FromFp: p.fp, Text: body, When: time.Now()})
		for len(box.Letters) > mailMaxKept { // full: the oldest letter that has been read goes, else the oldest
			drop := 0
			for i, l := range box.Letters {
				if l.Read {
					drop = i
					break
				}
			}
			box.Letters = append(box.Letters[:drop], box.Letters[drop+1:]...)
		}
		s.saveMail(w.fp, box)
		p.lastMail = time.Now()
		s.tell(p, fmt.Sprintf("letter left for %s#%s", w.nick, w.fp[:6]))
		for _, o := range s.players { // if they are here, tell them now
			if o.fp == w.fp && o != p {
				s.toast(o, 3, "Mail from "+p.nick, body)
			}
		}
	}
}
