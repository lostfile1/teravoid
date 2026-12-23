package main

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// worldState is everything a player could have changed in some chunks, as text
// (pieces without their ids, which change when a piece is put back).
func worldState(s *server, chunks [][2]int64) string {
	var b strings.Builder
	for _, k := range chunks {
		cd := s.store.Ensure(k[0], k[1])
		var objs []string
		for _, o := range cd.Objects {
			objs = append(objs, fmt.Sprintf("%d@%d,%d,%d rot%d %dx%dx%d c%d ch%d ports%v owner:%s text:%q", o.Kind, o.X, o.Y, o.Z, o.Rot, o.SX, o.SY, o.SZ, o.Color, o.Ch, o.Ports, o.Owner[:4], o.Text))
		}
		sort.Strings(objs)
		h := cd.Heights
		if h == nil {
			h = GenChunk(s.seed, k[0], k[1])
		}
		fmt.Fprintf(&b, "chunk %v\n%s\nheights %v\nplants %v\n", k, strings.Join(objs, "\n"), h, cd.NoPlants)
	}
	return b.String()
}

func TestJournalRollback(t *testing.T) {
	s, kat := newTestServer(t)
	s.jr.inline = true
	bob := &player{id: 2, nick: "bob", fp: strings.Repeat("0b", 32), tag: "0b0b0b", out: make(chan []byte, 1<<16), done: make(chan struct{})}
	dan := &player{id: 3, nick: "dan", fp: strings.Repeat("0d", 32), tag: "0d0d0d", out: make(chan []byte, 1<<16), done: make(chan struct{})}
	s.players[2], s.players[3] = bob, dan
	s.rankCmd([]string{"set", "kat", "admin"}, nil)
	s.rankCmd([]string{"set", "dan", "mod"}, nil)
	as := func(p *player, line string) string {
		heard(p)
		p.lastDeny = time.Time{}
		s.command(p, line)
		return heard(p)
	}
	box := func(x, z int16, text string, kind uint8) Object {
		return Object{Kind: kind, X: x, Y: 40, Z: z, SX: 4, SY: 4, SZ: 4, Color: 2, Text: text}
	}
	idOf := func(text string) uint32 {
		for _, o := range s.store.Ensure(0, 0).Objects {
			if o.Text == text {
				return o.ID
			}
		}
		t.Fatalf("no piece with text %q", text)
		return 0
	}
	newUndo := func(p *player) { // the next action starts a new undo step
		if n := len(p.undo); n > 0 {
			p.undo[n-1].at = time.Time{}
		}
	}
	chunks := [][2]int64{{0, 0}, {-1, 0}, {0, -1}, {-1, -1}, {1, 0}}

	// kat builds a little town: pieces, a sign, a computer, a switch wired to a lamp, and a smoothed hill
	s.place(kat, 0, 0, box(20, 20, "", KindBox))
	s.place(kat, 0, 0, box(40, 20, "welcome to town", KindSign))
	s.place(kat, 0, 0, box(60, 20, "print('town clock')", KindComputer))
	s.place(kat, 0, 0, box(80, 20, "sw", KindSign))
	s.place(kat, 0, 0, Object{Kind: KindSwitch, X: 100, Y: 40, Z: 20, SX: 2, SY: 2, SZ: 2})
	s.place(kat, 0, 0, Object{Kind: KindLamp, X: 120, Y: 40, Z: 20, SX: 2, SY: 2, SZ: 2})
	objs := s.store.Ensure(0, 0).Objects
	s.wire(kat, 0, 0, objs[4].ID, 0, 0, objs[5].ID)
	s.brush(kat, 0, 0, 30, 30, 1, 8, 1)
	s.brush(kat, 0, 0, 30, 30, 5, 8, 1) // and clears some plants
	s.jFlush(true)
	before := worldState(s, chunks)
	if s.store.Ensure(0, 0).Objects[4].Ch == 0 {
		t.Fatal("the wire did nothing")
	}

	// bob wrecks it, every way there is
	s.remove(bob, 0, 0, objs[0].ID)                                  // removes a box
	s.setText(bob, 0, 0, idOf("welcome to town"), 0, "bob was here") // defaces the sign
	s.setText(bob, 0, 0, idOf("print('town clock')"), 0, "while true do end")
	s.setText(bob, 0, 0, idOf("bob was here"), 0, "bob was here twice") // changes it again
	s.remove(bob, 0, 0, idOf("bob was here twice"))                     // then removes what he changed
	s.setCh(bob, 0, 0, objs[5].ID, 0)                                   // cuts the lamp's wire
	for i := int16(0); i < 6; i++ {
		s.place(bob, 0, 0, box(10+i*30, 200, "junk", KindBox)) // litters
	}
	s.remove(bob, 0, 0, idOf("sw"))
	newUndo(bob)
	s.remove(bob, 0, 0, idOf("junk")) // removes one of his own...
	s.undo(bob)                       // ...and undoes that
	for i := 0; i < 30; i++ {
		s.brush(bob, 0, 0, 2, 2, 2, 12, 2) // digs a pit across four chunks, over kat's hill too
	}
	s.brush(bob, 0, 0, 30, 30, 2, 10, 3)
	newUndo(bob)
	s.brush(bob, 0, 0, 50, 50, 1, 6, 4)  // a spike...
	s.undo(bob)                          // ...undone
	s.brush(bob, 0, 0, 30, 30, 6, 8, 1)  // regrows what kat cleared
	s.brush(bob, 0, 0, 10, 50, 5, 12, 1) // and clears elsewhere
	wrecked := worldState(s, chunks)
	if wrecked == before {
		t.Fatal("bob changed nothing")
	}
	// meanwhile kat builds something new, which must survive, and repairs a bit of ground by hand
	s.place(kat, 0, 0, box(200, 100, "kat's new statue", KindSign))

	// ground changes are gathered: 32 strokes become a handful of lines, not 32 x points
	s.jFlush(true)
	all := jRead(s.jr.dir, s.jDays(), time.Now().Add(-time.Hour), func(e *jEntry) bool { return true })
	ground := 0
	for _, e := range all {
		if e.Fp == bob.fp && e.Act == "ground" {
			ground++
		}
	}
	if ground < 4 || ground > 8 {
		t.Fatalf("%d ground entries for bob", ground)
	}

	// who may: players neither inspect nor roll back; a mod cannot roll back an admin
	if out := as(bob, "/rollback kat 1h"); !strings.Contains(out, "may not") {
		t.Fatalf("a player rolled back: %s", out)
	}
	if out := as(bob, "/inspect"); !strings.Contains(out, "may not") {
		t.Fatalf("a player inspected: %s", out)
	}
	if out := as(dan, "/rollback kat 1h"); !strings.Contains(out, "more than yours") {
		t.Fatalf("a mod rolled back an admin: %s", out)
	}
	for _, bad := range []string{"/rollback", "/rollback bob", "/rollback bob soon", "/rollback bob 0h", "/rollback bob 2h far", "/rollback nobody 2h"} {
		if out := as(kat, bad); strings.Contains(out, "done:") || worldState(s, chunks) == before {
			t.Fatalf("%s: %s", bad, out)
		}
	}

	// /inspect, standing by the sign bob defaced
	kat.cx, kat.cz, kat.x, kat.z = 0, 0, 10, 5
	out := as(kat, "/inspect 4")
	for _, want := range []string{"bob#0b0b0b removed a sign", "bob#0b0b0b changed a sign (its text or program)", "kat#ababab placed a sign", "newest first"} {
		if !strings.Contains(out, want) {
			t.Fatalf("/inspect lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "junk") || strings.Contains(out, "placed a lamp") {
		t.Fatalf("/inspect shows things that are not near:\n%s", out)
	}
	kat.x, kat.z = 2, 2
	if out = as(kat, "/inspect 3"); !strings.Contains(out, "bob#0b0b0b shaped the ground") {
		t.Fatalf("/inspect at the pit:\n%s", out)
	}
	kat.cx, kat.cz = 500, 500
	if out = as(kat, "/inspect"); !strings.Contains(out, "nothing was changed") {
		t.Fatalf("/inspect far away:\n%s", out)
	}
	kat.cx, kat.cz = 0, 0

	// the rollback: everything bob did is gone, and kat's new statue is still there
	out = as(dan, "/rollback bob 1h") // a mod may roll back a player
	if !strings.Contains(out, "done:") || !strings.Contains(out, "put back") || !strings.Contains(out, "ground") {
		t.Fatalf("rollback said: %s", out)
	}
	after := worldState(s, chunks)
	statue := `owner:abab text:"kat's new statue"`
	if !strings.Contains(after, statue) {
		t.Fatal("the rollback removed someone else's later work")
	}
	var kept []string
	for _, l := range strings.Split(after, "\n") {
		if !strings.Contains(l, statue) {
			kept = append(kept, l)
		}
	}
	if got := strings.Join(kept, "\n"); got != before {
		a, b := strings.Split(got, "\n"), strings.Split(before, "\n")
		for i := range b {
			if i >= len(a) || a[i] != b[i] {
				x := ""
				if i < len(a) {
					x = a[i]
				}
				if len(x) > 300 {
					x = x[:300]
				}
				y := b[i]
				if len(y) > 300 {
					y = y[:300]
				}
				t.Fatalf("after the rollback, line %d differs:\n got %s\nwant %s", i, x, y)
			}
		}
		t.Fatalf("after the rollback the world has %d lines, want %d", len(a), len(b))
	}
	// the wire works again: the lamp is back on the switch's channel
	if o := s.store.Ensure(0, 0).Objects; func() bool {
		var sw, lamp uint16
		for _, x := range o {
			if x.Kind == KindSwitch {
				sw = x.Ch
			}
			if x.Kind == KindLamp {
				lamp = x.Ch
			}
		}
		return sw == 0 || sw != lamp
	}() {
		t.Fatal("the lamp is not wired to the switch after the rollback")
	}
	// doing it again changes nothing: no doubled pieces
	as(dan, "/rollback bob 1h")
	if worldState(s, chunks) != after {
		t.Fatal("running the rollback twice changed the world again")
	}

	// the rollback is itself in the journal, under the one who ran it, and can be reversed
	mine := jRead(s.jr.dir, s.jDays(), time.Now().Add(-time.Hour), func(e *jEntry) bool { return e.Fp == dan.fp })
	if len(mine) < 10 {
		t.Fatalf("only %d journal entries for the rollback", len(mine))
	}
	for _, e := range mine {
		if e.Note != "rollback of bob#0b0b0b" {
			t.Fatalf("entry without its note: %+v", e)
		}
	}
	if out = as(kat, "/rollback dan 10m"); !strings.Contains(out, "done:") {
		t.Fatal(out)
	}
	back := worldState(s, chunks)
	kept = kept[:0]
	for _, l := range strings.Split(back, "\n") {
		if !strings.Contains(l, statue) {
			kept = append(kept, l)
		}
	}
	if strings.Join(kept, "\n") != wrecked {
		t.Fatal("reversing the rollback did not bring back the state before it")
	}
	// and forward once more, from the console this time, only bob's
	lines := []string{}
	s.rollbackCmd([]string{"bob#0b0b0b", "1h"}, nil, func(l string) { lines = append(lines, l) })
	if !strings.Contains(strings.Join(lines, "\n"), "done:") || !strings.Contains(strings.Join(lines, "\n"), "rollback console 10m") {
		t.Fatalf("console rollback: %v", lines)
	}
	kept = kept[:0]
	for _, l := range strings.Split(worldState(s, chunks), "\n") {
		if !strings.Contains(l, statue) {
			kept = append(kept, l)
		}
	}
	if strings.Join(kept, "\n") != before {
		t.Fatal("the console's rollback did not restore the town")
	}

	// "near" only reaches a few chunks from where you stand
	s.place(bob, 40, 40, box(20, 20, "far junk", KindBox))
	s.place(bob, 1, 0, box(20, 20, "near junk", KindBox))
	out = as(kat, "/rollback bob 1h near")
	if len(s.store.Ensure(40, 40).Objects) != 1 || len(s.store.Ensure(1, 0).Objects) != 0 {
		t.Fatalf("near: %s", out)
	}

	// the journal outlives a restart...
	s.jFlush(true)
	s2 := &server{dir: s.dir}
	s2.jReady()
	if n := len(jRead(s2.jr.dir, s2.jDays(), time.Now().Add(-time.Hour), func(e *jEntry) bool { return e.Fp == bob.fp })); n < 20 {
		t.Fatalf("after a restart the journal has %d entries for bob", n)
	}
	// ...a damaged line in it is skipped, not fatal...
	f, _ := os.OpenFile(filepath.Join(s.jr.dir, s.jDays()[0]+".jsonl"), os.O_APPEND|os.O_WRONLY, 0o644)
	f.WriteString("{this is not json\n")
	f.Close()
	if out = as(kat, "/inspect 4"); !strings.Contains(out, "newest first") {
		t.Fatalf("/inspect after a damaged line: %s", out)
	}
	// ...and old days are thrown away when asked
	os.WriteFile(filepath.Join(s.jr.dir, "2001-01-01.jsonl"), []byte("{}\n"), 0o644)
	s.jr.keepDays = 0
	s.jPrune()
	if len(s.jDays()) != 2 {
		t.Fatal("keeping everything threw something away")
	}
	s.jr.keepDays = 30
	s.jPrune()
	if d := s.jDays(); len(d) != 1 || d[0] == "2001-01-01" {
		t.Fatalf("after pruning: %v", d)
	}

	for in, want := range map[string]time.Duration{"30m": 30 * time.Minute, "6h": 6 * time.Hour, "2d": 48 * time.Hour, "1.5h": 90 * time.Minute} {
		if got, ok := parseSpan(in); !ok || got != want {
			t.Fatalf("parseSpan(%q) = %v", in, got)
		}
	}
	for _, in := range []string{"", "h", "6", "-2h", "0d", "6w", "abc", "NaNh"} {
		if _, ok := parseSpan(in); ok {
			t.Fatalf("parseSpan(%q) was accepted", in)
		}
	}
}

// Ground changes reach the file only once the player pauses.
func TestJournalGathersGround(t *testing.T) {
	s, kat := newTestServer(t)
	count := func() int {
		return len(jRead(s.jr.dir, s.jDays(), time.Now().Add(-time.Hour), func(e *jEntry) bool { return true }))
	}
	s.brush(kat, 5, 5, 30, 30, 1, 6, 1)
	s.jFlush(false)
	if count() != 0 {
		t.Fatal("ground written while the player is still at it")
	}
	for _, g := range s.jr.ground {
		g.last = time.Now().Add(-journalGroundIdle - time.Second)
	}
	s.jFlush(false)
	if count() != 1 || len(s.jr.ground) != 0 {
		t.Fatalf("%d entries after a pause", count())
	}
	// someone who never stops is still written every so often
	s.brush(kat, 5, 5, 30, 30, 1, 6, 1)
	for _, g := range s.jr.ground {
		g.first = time.Now().Add(-journalGroundMax - time.Second)
	}
	s.jFlush(false)
	if count() != 2 {
		t.Fatalf("%d entries after long work", count())
	}
}

func TestEncryption(t *testing.T) {
	s, _ := newTestServer(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip("cannot listen here:", err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go s.handle(c)
		}
	}()
	frame := func(t byte, body ...byte) []byte {
		out := binary.LittleEndian.AppendUint32(nil, uint32(1+len(body)))
		return append(append(out, t), body...)
	}
	read := func(r io.Reader) (byte, []byte) {
		hdr := make([]byte, 4)
		if _, err := io.ReadFull(r, hdr); err != nil {
			return 0, nil
		}
		body := make([]byte, binary.LittleEndian.Uint32(hdr))
		io.ReadFull(r, body)
		return body[0], body[1:]
	}
	dial := func() net.Conn {
		c, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		c.SetDeadline(time.Now().Add(10 * time.Second))
		return c
	}

	// a hello in the clear is refused
	c := dial()
	hello := frame(MsgHello, append([]byte{ProtoVersion, 0, 3, 0, 'k', 'a', 't', 1, 0}, 'x')...)
	c.Write(hello)
	if typ, body := read(c); typ != MsgError || !strings.Contains(string(body), "encrypted") {
		t.Fatalf("a plain hello got %x %q", typ, body)
	}
	c.Close()

	// a server-list ping is still answered in the clear (it is public information)
	c = dial()
	c.Write(frame(MsgPing))
	if typ, _ := read(c); typ != MsgPong {
		t.Fatalf("a plain ping got %x", typ)
	}
	c.Close()

	// the real thing: ask for encryption, get the certificate, and it is the one TLS then proves
	c = dial()
	c.Write(frame(MsgSecure))
	typ, body := read(c)
	if typ != MsgCert {
		t.Fatalf("MsgSecure got %x", typ)
	}
	certPEM := body[2:]
	block, _ := pem.Decode(certPEM)
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if time.Until(cert.NotAfter) < 90*365*24*time.Hour || cert.DNSNames[0] != identityName {
		t.Fatalf("certificate: until %v, names %v", cert.NotAfter, cert.DNSNames)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	tc := tls.Client(c, &tls.Config{RootCAs: pool, ServerName: identityName})
	if err := tc.Handshake(); err != nil {
		t.Fatal("handshake with the server's own certificate:", err)
	}
	if v := tc.ConnectionState().Version; v < tls.VersionTLS12 {
		t.Fatalf("TLS version %x", v)
	}
	if !s.secure().cfg.SessionTicketsDisabled {
		t.Fatal("session tickets must stay off: Godot's TLS drops the connection when one arrives")
	}
	tc.Write(frame(MsgPing)) // anything valid: here, a ping inside the encrypted connection
	br := bufio.NewReader(tc)
	if typ, _ := read(br); typ != MsgPong {
		t.Fatalf("inside TLS a ping got %x", typ)
	}
	tc.Close()

	// someone holding a different certificate is not believed
	other, _ := newIdentity()
	ob, _ := pem.Decode(other)
	oc, _ := x509.ParseCertificate(ob.Bytes)
	wrong := x509.NewCertPool()
	wrong.AddCert(oc)
	c = dial()
	c.Write(frame(MsgSecure))
	read(c)
	if err := tls.Client(c, &tls.Config{RootCAs: wrong, ServerName: identityName}).Handshake(); err == nil {
		t.Fatal("the handshake passed against the wrong identity")
	}
	c.Close()

	// the identity is the same every time the server starts, and private
	again, err := loadIdentity(filepath.Join(s.dir, "identity.pem"))
	if err != nil || again.mark != s.secure().mark || len(again.mark) != 64 {
		t.Fatal("the identity changed between starts")
	}
	if st, _ := os.Stat(filepath.Join(s.dir, "identity.pem")); st.Mode().Perm() != 0o600 {
		t.Fatalf("identity.pem can be read by others: %v", st.Mode())
	}
	if got := shortMark("0123456789abcdef0123"); got != "0123 4567 89ab cdef" {
		t.Fatal(got)
	}
	// a damaged identity file is an error with advice, never a silent new identity
	bad := filepath.Join(t.TempDir(), "identity.pem")
	os.WriteFile(bad, []byte("not a key"), 0o600)
	if _, err := loadIdentity(bad); err == nil || !strings.Contains(err.Error(), "backup") {
		t.Fatalf("damaged identity: %v", err)
	}
	if data, _ := os.ReadFile(bad); string(data) != "not a key" {
		t.Fatal("the damaged identity file was written over")
	}
}
