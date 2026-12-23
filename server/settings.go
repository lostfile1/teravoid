package main

// Settings in a file. Every start-up option can be given on the command
// line (-name "My server") or written in data/server.conf (name = My
// server). The command line wins. The first start writes a server.conf
// that lists every setting, commented out, with what it does.

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// settings that only make sense on the command line
var confSkip = map[string]bool{"data": true}

// readConf reads "key = value" lines. '#' starts a comment; quotes around a value are optional.
func readConf(text string) (pairs [][2]string, problems []string) {
	for n, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			problems = append(problems, fmt.Sprintf("line %d: expected  setting = value", n+1))
			continue
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
			value = value[1 : len(value)-1]
		}
		pairs = append(pairs, [2]string{strings.TrimPrefix(key, "-"), value})
	}
	return
}

// applyConf sets, from the file, every option that was not given on the
// command line. It returns what it set and what it could not understand.
func applyConf(fs *flag.FlagSet, path string) (applied, problems []string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil
	}
	given := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
	pairs, problems := readConf(string(data))
	for _, kv := range pairs {
		switch f := fs.Lookup(kv[0]); {
		case f == nil || confSkip[kv[0]]:
			problems = append(problems, fmt.Sprintf("there is no setting called %q", kv[0]))
		case given[kv[0]]: // the command line wins
		default:
			was := f.Value.String()
			if err := fs.Set(kv[0], kv[1]); err != nil {
				fs.Set(kv[0], was) // a failed Set can leave the option emptied
				problems = append(problems, fmt.Sprintf("%s = %s: not a value this setting takes", kv[0], kv[1]))
			} else {
				applied = append(applied, kv[0])
			}
		}
	}
	return
}

// defaultConf is a server.conf listing every setting, switched off.
func defaultConf(fs *flag.FlagSet) string {
	var b strings.Builder
	b.WriteString("# TeraVoid server settings.\n#\n# Remove the # in front of a line to use it, then restart the server.\n" +
		"# Anything given on the command line (like -name \"My server\") wins over this file.\n")
	fs.VisitAll(func(f *flag.Flag) {
		if confSkip[f.Name] {
			return
		}
		fmt.Fprintf(&b, "\n# %s\n# %s = %s\n", f.Usage, f.Name, f.DefValue)
	})
	return b.String()
}

// loadConf applies data/server.conf, writing a first one if there is none.
func loadConf(fs *flag.FlagSet, dir string) (applied, problems []string) {
	path := filepath.Join(dir, "server.conf")
	if _, err := os.Stat(path); os.IsNotExist(err) {
		os.MkdirAll(dir, 0o755)
		os.WriteFile(path, []byte(defaultConf(fs)), 0o644)
		return nil, nil
	}
	return applyConf(fs, path)
}

// ---- owners: admins named in the settings, for servers with no terminal ----

var ownerKey = regexp.MustCompile(`^[0-9a-f]{16,64}$`)

// parseOwners reads the owner setting: the keys (or their first 16 or more
// characters) of the players who are always admins.
func parseOwners(text string) (owners, problems []string) {
	for _, o := range strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == ' ' || r == ';' }) {
		o = strings.ToLower(strings.TrimSpace(o))
		if ownerKey.MatchString(o) {
			owners = append(owners, o)
		} else {
			problems = append(problems, fmt.Sprintf("owner %q is not a player's key: use at least its first 16 characters (a player sees theirs by typing /key in the game)", o))
		}
	}
	return
}

func (s *server) isOwner(fp string) bool {
	for _, o := range s.owners {
		if strings.HasPrefix(fp, o) {
			return true
		}
	}
	return false
}

// crownOwner makes a joining owner an admin, if they are not one already.
func (s *server) crownOwner(p *player) {
	if !s.isOwner(p.fp) || s.isAdmin(p.fp) {
		return
	}
	b := s.book()
	name := ""
	for n, r := range b.Ranks { // any rank that may do everything; "admin" if it is there
		if r.has("*") && (name == "" || n == "admin") {
			name = n
		}
	}
	if name == "" {
		name = "admin"
		b.Ranks[name] = &rank{Prefix: "Admin", Color: "#ff2e97", Perms: []string{"*"}}
	}
	b.Players[p.fp] = rankHolder{Rank: name, Name: p.nick}
	s.ranksChanged()
}

// ---- the welcome message and the rules ----

const noticeMaxLines = 12

// notice reads data/motd.txt or data/rules.txt: a few lines of plain text.
func (s *server) notice(file string) []string {
	data, err := os.ReadFile(filepath.Join(s.dir, file))
	if err != nil {
		return nil
	}
	var out []string
	for _, l := range strings.Split(string(data), "\n") {
		if l = cleanText(l, 200, false); l != "" && len(out) < noticeMaxLines {
			out = append(out, l)
		}
	}
	return out
}

// welcome is what a player is told on joining.
func (s *server) welcome() []string {
	if lines := s.notice("motd.txt"); len(lines) > 0 {
		return lines
	}
	if s.motd != "" {
		return []string{cleanText(s.motd, 200, false)}
	}
	return nil
}

// noticeCommand is /motd and /rules: show it, or (with the permission) set it.
func (s *server) noticeCommand(p *player, f []string, text string) {
	file, what := "motd.txt", "welcome message"
	if f[0] == "/rules" {
		file, what = "rules.txt", "rules"
	}
	if len(f) > 1 && (f[1] == "set" || f[1] == "clear") {
		if !s.allowed(p, "motd") {
			return
		}
		body := ""
		if f[1] == "set" {
			body = strings.TrimSpace(text[strings.Index(text, "set")+3:])
			if body == "" {
				s.tell(p, "usage: "+f[0]+" set <text>   (a | starts a new line)")
				return
			}
		}
		lines := strings.Split(body, "|")
		for i := range lines {
			lines[i] = strings.TrimSpace(lines[i])
		}
		if err := os.WriteFile(filepath.Join(s.dir, file), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			s.tell(p, "could not save it")
			return
		}
		if body == "" {
			s.tell(p, "the "+what+" is now empty")
		} else {
			s.tell(p, "the "+what+" now reads:")
			for _, l := range s.notice(file) {
				s.tell(p, "  "+l)
			}
		}
		return
	}
	lines := s.notice(file)
	if f[0] == "/motd" {
		lines = s.welcome()
	}
	if len(lines) == 0 {
		s.tell(p, "this server has no "+what+" yet")
		return
	}
	for _, l := range lines {
		s.tell(p, l)
	}
}
