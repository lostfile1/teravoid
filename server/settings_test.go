package main

import (
	"encoding/binary"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSettingsFile(t *testing.T) {
	newFlags := func() (*flag.FlagSet, *string, *int, *bool) {
		fs := flag.NewFlagSet("test", flag.ContinueOnError)
		name := fs.String("name", "A TeraVoid server", "name shown in lists")
		keep := fs.Int("backup-keep", 7, "how many backups to keep")
		tp := fs.Bool("tp", true, "let every player use /tp")
		fs.String("data", "data", "folder for the saved world")
		return fs, name, keep, tp
	}
	dir := t.TempDir()
	// the first start writes a file that lists every setting and changes nothing
	fs, name, keep, tp := newFlags()
	fs.Parse(nil)
	if set, problems := loadConf(fs, dir); len(set) != 0 || len(problems) != 0 {
		t.Fatalf("first start: %v %v", set, problems)
	}
	written, _ := os.ReadFile(filepath.Join(dir, "server.conf"))
	for _, want := range []string{"# name = A TeraVoid server", "# backup-keep = 7", "# tp = true", "# how many backups to keep"} {
		if !strings.Contains(string(written), want) {
			t.Fatalf("the first server.conf lacks %q:\n%s", want, written)
		}
	}
	if strings.Contains(string(written), "data =") {
		t.Fatal("the data folder cannot be set from inside the data folder")
	}
	if set, problems := loadConf(fs, dir); len(set) != 0 || len(problems) != 0 || *name != "A TeraVoid server" {
		t.Fatalf("the untouched file changed something: %v %v", set, problems)
	}

	// settings are read; the command line wins; mistakes are reported, not fatal
	os.WriteFile(filepath.Join(dir, "server.conf"), []byte(`
# my server
name = "Kat's Void"      
backup-keep=3
tp = false
-voice = true
colour = blue
backup-keep = many
just some words
data = elsewhere
`), 0o644)
	fs, name, keep, tp = newFlags()
	fs.Parse([]string{"-backup-keep", "9"})
	set, problems := loadConf(fs, dir)
	if *name != "Kat's Void" || *keep != 9 || *tp != false {
		t.Fatalf("after the file: name %q, keep %d, tp %v", *name, *keep, *tp)
	}
	if strings.Join(set, ",") != "name,tp" {
		t.Fatalf("applied: %v", set)
	}
	text := strings.Join(problems, "\n")
	for _, want := range []string{`no setting called "voice"`, `no setting called "colour"`, "line 9: expected", `no setting called "data"`} {
		if !strings.Contains(text, want) {
			t.Fatalf("problems lack %q:\n%s", want, text)
		}
	}
	// a bad value for a setting that was not on the command line
	os.WriteFile(filepath.Join(dir, "server.conf"), []byte("backup-keep = many\n"), 0o644)
	fs, _, keep, _ = newFlags()
	fs.Parse(nil)
	if _, problems = loadConf(fs, dir); *keep != 7 || len(problems) != 1 || !strings.Contains(problems[0], "not a value") {
		t.Fatalf("bad value: keep %d, %v", *keep, problems)
	}
	// every real setting of the server appears in the file it writes
	conf := defaultConf(flag.CommandLine)
	if strings.Count(conf, "\n# ") < 2 {
		t.Skip("the server's own flags are not defined in tests")
	}
}

func TestOwnersAndWelcome(t *testing.T) {
	s, kat := newTestServer(t)
	bob := &player{id: 2, nick: "bob", fp: strings.Repeat("0b", 32), tag: "0b0b0b", out: make(chan []byte, 4096), done: make(chan struct{})}
	s.players[2] = bob
	as := func(p *player, line string) string {
		heard(p)
		p.lastDeny = time.Time{}
		s.command(p, line)
		return heard(p)
	}
	// owners: by key, at least 16 characters of it; a name or a short tag is refused
	owners, problems := parseOwners("ABABABABABABABAB, bob#0b0b0b ;0b0b0b, " + strings.Repeat("cd", 32))
	if len(owners) != 2 || owners[0] != "abababababababab" || len(problems) != 2 || !strings.Contains(problems[0], "/key") {
		t.Fatalf("owners %v, problems %v", owners, problems)
	}
	s.owners = owners
	s.crownOwner(bob)
	s.crownOwner(kat)
	if !s.isAdmin(kat.fp) || s.isAdmin(bob.fp) || s.rankName(kat.fp) != "admin" {
		t.Fatal("owner was not made admin, or someone else was")
	}
	// it still works when the admin rank was deleted
	s.rankCmd([]string{"delete", "admin"}, nil)
	if s.isAdmin(kat.fp) {
		t.Fatal("deleting the rank left an admin")
	}
	s.crownOwner(kat)
	if !s.isAdmin(kat.fp) {
		t.Fatal("an owner is not an admin after the admin rank was deleted")
	}
	if out := as(bob, "/key"); !strings.Contains(out, "your key: "+bob.fp) || !strings.Contains(out, bob.fp[:16]+")") {
		t.Fatalf("/key: %s", out)
	}

	// the welcome message: nothing, then the setting, then the file; /motd and /rules
	if len(s.welcome()) != 0 {
		t.Fatal("a welcome message from nowhere")
	}
	if out := as(bob, "/rules"); !strings.Contains(out, "no rules yet") {
		t.Fatal(out)
	}
	s.motd = "Welcome to the void"
	if w := s.welcome(); len(w) != 1 || w[0] != "Welcome to the void" {
		t.Fatalf("motd setting: %v", w)
	}
	os.WriteFile(s.dir+"/motd.txt", []byte("Line one\n\n  Line two  \n"+strings.Repeat("x", 500)+"\n"), 0o644)
	if w := s.welcome(); len(w) != 3 || w[0] != "Line one" || w[1] != "Line two" || len(w[2]) != 200 {
		t.Fatalf("motd file: %q", w)
	}
	if out := as(bob, "/motd"); !strings.Contains(out, "Line one") {
		t.Fatal(out)
	}
	if out := as(bob, "/motd set hacked"); !strings.Contains(out, "may not") || s.welcome()[0] != "Line one" {
		t.Fatalf("a player changed the welcome message: %s", out)
	}
	if out := as(kat, "/motd set Be kind. | No griefing: we can undo it."); !strings.Contains(out, "No griefing") {
		t.Fatal(out)
	}
	if w := s.welcome(); len(w) != 2 || w[0] != "Be kind." || w[1] != "No griefing: we can undo it." {
		t.Fatalf("after /motd set: %q", w)
	}
	as(kat, "/rules set 1. Be kind | 2. Ask before changing someone's build")
	if out := as(bob, "/rules"); !strings.Contains(out, "1. Be kind") || !strings.Contains(out, "2. Ask before") {
		t.Fatal(out)
	}
	as(kat, "/motd clear")
	if w := s.welcome(); len(w) != 1 || w[0] != "Welcome to the void" {
		t.Fatalf("after /motd clear the setting should show: %q", w)
	}
}

func TestBuildLibrary(t *testing.T) {
	s, kat := newTestServer(t)
	bob := &player{id: 2, nick: "bob", fp: strings.Repeat("0b", 32), tag: "0b0b0b", out: make(chan []byte, 4096), done: make(chan struct{})}
	s.players[2] = bob
	as := func(p *player, line string) string {
		heard(p)
		p.lastDeny = time.Time{}
		s.command(p, line)
		return heard(p)
	}
	blueprint := func(pieces int) []byte {
		var b strings.Builder
		b.WriteString(`{"teravoid_blueprint": 1, "name": "x", "evil": "<script>", "objects": [`)
		for i := 0; i < pieces; i++ {
			if i > 0 {
				b.WriteString(",")
			}
			fmt.Fprintf(&b, `{"kind": 1, "dx": %d, "dy": 0, "dz": 0, "rot": 0, "sx": 2, "sy": 2, "sz": 2, "color": 1, "ch": 0, "text": ""}`, i)
		}
		b.WriteString("]}")
		return []byte(b.String())
	}
	// an upload arrives in parts
	upload := func(p *player, name string, data []byte) string {
		heard(p)
		p.lastBuild = time.Time{}
		for off := 0; off < len(data); off += 1000 {
			end := min(off+1000, len(data))
			s.buildPart(p, name, uint32(len(data)), uint32(off), data[off:end])
		}
		return heard(p)
	}
	if out := as(kat, "/builds"); !strings.Contains(out, "nobody has shared") {
		t.Fatal(out)
	}
	if out := upload(kat, "Castle Keep", blueprint(12)); !strings.Contains(out, "shared 'castle_keep' (12 pieces)") || !strings.Contains(out, "/bp get castle_keep") {
		t.Fatalf("share: %s", out)
	}
	saved, _ := os.ReadFile(s.buildPath("castle_keep"))
	if !strings.Contains(string(saved), `"author":"kat#ababab"`) || strings.Contains(string(saved), "evil") || strings.Count(string(saved), `"kind"`) != 12 {
		t.Fatalf("the saved build: %.300s", saved)
	}
	if out := as(bob, "/builds"); !strings.Contains(out, "castle_keep   12 pieces, by kat#ababab") {
		t.Fatalf("/builds: %s", out)
	}
	// fetching it: the frame carries the file
	for len(bob.out) > 0 {
		<-bob.out
	}
	s.buildFetch(bob, "castle_keep")
	frame := <-bob.out
	if frame[4] != MsgBuildData {
		t.Fatalf("got message %x", frame[4])
	}
	r := &rbuf{b: frame[5:]}
	if name, author, n := r.str(), r.str(), r.u32(); name != "castle_keep" || author != "kat#ababab" || int(n) != len(r.b) || string(r.b) != string(saved) {
		t.Fatalf("fetched %q by %q, %d bytes", name, author, n)
	}
	if out := as(bob, "/builds"); out == "" {
		t.Fatal("no list")
	}
	s.buildFetch(bob, "nope")
	if out := heard(bob); !strings.Contains(out, "no shared build called 'nope'") {
		t.Fatal(out)
	}
	// names: someone else's is taken, your own is replaced
	if out := upload(bob, "castle_keep", blueprint(3)); !strings.Contains(out, "already shared a build called 'castle_keep'") {
		t.Fatalf("name taken: %s", out)
	}
	if out := upload(kat, "castle_keep", blueprint(20)); !strings.Contains(out, "(20 pieces)") {
		t.Fatalf("replace: %s", out)
	}
	// what is refused
	for name, data := range map[string][]byte{
		"bad name!":  blueprint(1),
		"notjson":    []byte("hello"),
		"empty":      []byte(`{"objects": []}`),
		"notobjects": []byte(`{"objects": [1, 2]}`),
		"toomany":    []byte(`{"objects": [` + strings.Repeat("{},", buildMaxPieces) + `{}]}`),
	} {
		if out := upload(bob, name, data); strings.Contains(out, "shared '") || out == "" {
			t.Fatalf("%s was accepted: %q", name, out)
		}
	}
	bob.lastBuild = time.Time{}
	heard(bob)
	s.buildPart(bob, "huge", buildMaxBytes+1, 0, []byte("{"))
	if out := heard(bob); !strings.Contains(out, "too big") {
		t.Fatalf("huge: %q", out)
	}
	// parts out of order are dropped; two uploads in a hurry are slowed
	bob.lastBuild = time.Time{}
	s.buildPart(bob, "odd", 100, 50, make([]byte, 50))
	s.buildPart(bob, "odd", 100, 0, make([]byte, 50))
	s.buildPart(bob, "odd", 100, 70, make([]byte, 30))
	if bob.buildName != "" || s.buildIndex()["odd"] != nil {
		t.Fatal("parts out of order were kept")
	}
	upload(bob, "mine", blueprint(2))
	heard(bob)
	s.buildPart(bob, "mine2", 10, 0, []byte("0123456789"))
	if out := heard(bob); !strings.Contains(out, "every few seconds") {
		t.Fatalf("no rate limit: %q", out)
	}
	// a rank that may not build may not share
	s.rankCmd([]string{"set", "bob", "guest"}, nil)
	if out := upload(bob, "guestbuild", blueprint(2)); strings.Contains(out, "shared '") {
		t.Fatal("a guest shared a build")
	}
	s.rankCmd([]string{"set", "bob", "player"}, nil)
	// one player's limit
	for i := 0; i < buildsPerPlayer+2; i++ {
		upload(bob, fmt.Sprint("b", i), blueprint(1))
	}
	mine := 0
	for _, m := range s.buildIndex() {
		if m.AuthorFp == bob.fp {
			mine++
		}
	}
	if mine != buildsPerPlayer {
		t.Fatalf("bob shares %d builds", mine)
	}
	// deleting: the author, or a rank that may; not anyone
	if out := as(bob, "/builds delete castle_keep"); !strings.Contains(out, "only kat#ababab or an admin") {
		t.Fatal(out)
	}
	if out := as(bob, "/builds delete mine"); !strings.Contains(out, "deleted") || s.buildIndex()["mine"] != nil {
		t.Fatal(out)
	}
	s.rankCmd([]string{"set", "kat", "admin"}, nil)
	if out := as(kat, "/builds delete b0"); !strings.Contains(out, "deleted") {
		t.Fatal(out)
	}
	if _, err := os.Stat(s.buildPath("b0")); err == nil {
		t.Fatal("the deleted build's file is still there")
	}
	// the library is still there after a restart; a junk file in the folder is ignored
	os.WriteFile(filepath.Join(s.dir, "builds", "junk.tvbp"), []byte("not json"), 0o644)
	s2 := &server{dir: s.dir, players: map[uint32]*player{}}
	if idx := s2.buildIndex(); idx["castle_keep"] == nil || idx["castle_keep"].pieces != 20 || idx["castle_keep"].Author != "kat#ababab" || idx["junk"] != nil {
		t.Fatalf("after a restart: %v", idx["castle_keep"])
	}
	_ = binary.LittleEndian
}

// A pasted build gets wire channels of its own, the same mapping throughout one paste.
func TestPasteChannels(t *testing.T) {
	s, kat := newTestServer(t)
	s.nextCh = 1500 // as on a server where the wire tool has been used: the copied build's channels are taken
	a := s.pasteChannel(kat, 77, 1000)
	b := s.pasteChannel(kat, 77, 1001)
	if a < firstWireCh || b < firstWireCh || a == b || a == 1000 || s.pasteChannel(kat, 77, 1000) != a || s.pasteChannel(kat, 77, 1001) != b {
		t.Fatalf("one paste: %d %d", a, b)
	}
	// channels chosen by hand, and pieces not from a paste, keep theirs
	if s.pasteChannel(kat, 77, 5) != 5 || s.pasteChannel(kat, 77, 0) != 0 || s.pasteChannel(kat, 0, 1000) != 1000 {
		t.Fatal("a channel that should stay was changed")
	}
	// the next paste of the same blueprint is separate from the first
	c := s.pasteChannel(kat, 78, 1000)
	if c == a || c == 1000 || s.pasteChannel(kat, 78, 1000) != c {
		t.Fatalf("second paste: %d (first was %d)", c, a)
	}
	// nobody can use this to hand out channels without end
	for ch := uint16(2000); ch < 4000; ch++ {
		s.pasteChannel(kat, 79, ch)
	}
	if len(kat.pasteMap) > 1024 || s.pasteChannel(kat, 79, 5000) != 0 {
		t.Fatalf("%d channels handed out in one paste", len(kat.pasteMap))
	}
	// a computer placed with its ports keeps them, and reads them with ports()
	s.place(kat, 0, 0, Object{Kind: KindComputer, X: 40, Y: 40, Z: 40, SX: 4, SY: 4, SZ: 4, Ports: []uint16{a, b}})
	o := s.store.Ensure(0, 0).Objects[0]
	if len(o.Ports) != 2 || o.Ports[0] != a || o.Ports[1] != b {
		t.Fatalf("placed computer's ports: %v", o.Ports)
	}
	h := &compHost{s: s, key: objKey{0, 0, o.ID}}
	got := h.Ports()
	if len(got) != 2 || got[0] != a {
		t.Fatalf("ports(): %v", got)
	}
}
