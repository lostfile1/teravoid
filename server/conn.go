package main

import (
	"bufio"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/hex"
	"encoding/pem"
	"io"
	"log"
	"math"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const authPrefix = "teravoid-auth-v1:"

const maxSpeed = 350.0 // metres per second; fast flight is 300

// cleanText drops control and unprintable characters. Programs keep their
// newlines and tabs.
func cleanText(s string, maxBytes int, multiline bool) string {
	if !utf8.ValidString(s) {
		return ""
	}
	var sb strings.Builder
	for _, r := range s {
		keep := unicode.IsPrint(r) || (multiline && (r == '\n' || r == '\t'))
		if !keep {
			continue
		}
		if sb.Len()+utf8.RuneLen(r) > maxBytes {
			break
		}
		sb.WriteRune(r)
	}
	if multiline {
		return sb.String()
	}
	return strings.TrimSpace(sb.String())
}

func finite(v ...float32) bool {
	for _, f := range v {
		if math.IsNaN(float64(f)) || math.IsInf(float64(f), 0) {
			return false
		}
	}
	return true
}

func clamp(v, lo, hi float32) float32 {
	return float32(math.Max(float64(lo), math.Min(float64(hi), float64(v))))
}

func bucket(tokens *float64, last *time.Time, burst, perSec float64) bool {
	now := time.Now()
	*tokens = math.Min(burst, *tokens+now.Sub(*last).Seconds()*perSec)
	*last = now
	if *tokens < 1 {
		return false
	}
	*tokens--
	return true
}

func (s *server) avatarPath(hash [32]byte) string {
	return filepath.Join(s.dir, "avatars", hex.EncodeToString(hash[:]))
}

func (s *server) handle(conn net.Conn) {
	defer conn.Close()
	defer func() {
		if r := recover(); r != nil {
			log.Printf("connection %s recovered: %v", conn.RemoteAddr(), r)
		}
	}()
	if tc, ok := conn.(*net.TCPConn); ok {
		tc.SetNoDelay(true)
	}
	br := bufio.NewReaderSize(conn, 8192)
	hdr := make([]byte, 4)
	buf := make([]byte, MaxClientFrame)

	readFrame := func() (byte, *rbuf, bool) {
		conn.SetReadDeadline(time.Now().Add(30 * time.Second))
		if _, err := io.ReadFull(br, hdr); err != nil {
			return 0, nil, false
		}
		n := binary.LittleEndian.Uint32(hdr)
		if n < 1 || n > MaxClientFrame {
			return 0, nil, false
		}
		if _, err := io.ReadFull(br, buf[:n]); err != nil {
			return 0, nil, false
		}
		return buf[0], &rbuf{b: buf[1:n]}, true
	}
	fail := func(reason string) {
		m := newMsg(MsgError)
		m.str(reason)
		conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		conn.Write(m.done())
	}

	// --- encryption first: everything after this travels inside TLS ---
	t, r, ok := readFrame()
	encrypted := false
	if ok && t == MsgSecure {
		id := s.secure()
		cm := newMsg(MsgCert)
		cm.str(id.pem)
		conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if _, err := conn.Write(cm.done()); err != nil {
			return
		}
		tc := tls.Server(readFirst{conn, br}, id.cfg)
		tc.SetDeadline(time.Now().Add(15 * time.Second))
		if err := tc.Handshake(); err != nil {
			return
		}
		tc.SetDeadline(time.Time{})
		conn, br, encrypted = tc, bufio.NewReaderSize(tc, 8192), true
		t, r, ok = readFrame()
	}

	// --- handshake: prove ownership of a key ---
	if ok && t == MsgPing { // a server-list query: answer and hang up
		s.mu.Lock()
		m := newMsg(MsgPong)
		m.u16(ProtoVersion)
		m.str(s.name)
		m.u16(uint16(min(len(s.players), 0xFFFF)))
		if s.listWho { // lets a friends list show who is here; turn off with -list-players=false
			m.u16(uint16(min(len(s.players), 100)))
			i := 0
			for _, o := range s.players {
				if i++; i > 100 {
					break
				}
				m.str(o.nick)
				m.str(o.fp)
			}
		} else {
			m.u16(0)
		}
		s.mu.Unlock()
		conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		conn.Write(m.done())
		return
	}
	if !ok || t != MsgHello {
		return
	}
	if !encrypted {
		fail("this server only accepts encrypted connections: update your client")
		return
	}
	ver := r.u16()
	nick := cleanText(r.str(), 24, false)
	pemText := r.str()
	if r.bad {
		return
	}
	if ver != ProtoVersion {
		fail("protocol version mismatch: update your client or server")
		return
	}
	block, _ := pem.Decode([]byte(pemText))
	if block == nil {
		fail("bad public key")
		return
	}
	anyKey, err := x509.ParsePKIXPublicKey(block.Bytes)
	pub, isRSA := anyKey.(*rsa.PublicKey)
	if err != nil || !isRSA || pub.N.BitLen() < 2048 || pub.N.BitLen() > 4096 {
		fail("bad public key")
		return
	}
	challenge := make([]byte, 32)
	rand.Read(challenge)
	cm := newMsg(MsgChallenge)
	cm.raw(challenge)
	conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if _, err := conn.Write(cm.done()); err != nil {
		return
	}
	t, r, ok = readFrame()
	if !ok || t != MsgAuth {
		return
	}
	sig := []byte(r.str())
	digest := sha256.Sum256(append([]byte(authPrefix), challenge...))
	if r.bad || rsa.VerifyPKCS1v15(pub, crypto.SHA256, digest[:], sig) != nil {
		fail("key check failed")
		return
	}
	fpSum := sha256.Sum256(block.Bytes)
	fp := hex.EncodeToString(fpSum[:])
	if nick == "" {
		nick = "player"
	}
	s.mu.Lock()
	refusal := s.admit(fp, nick, hostOf(conn.RemoteAddr()))
	s.mu.Unlock()
	if refusal != "" {
		log.Printf("refused %s#%s from %s: %s", nick, fp[:6], conn.RemoteAddr(), refusal)
		fail(refusal)
		return
	}

	p := &player{
		nick: nick, fp: fp, tag: fp[:6], conn: conn,
		out: make(chan []byte, outQueue), done: make(chan struct{}),
		x: ChunkSize / 2, z: ChunkSize / 2,
		tokens: chunkBurst, lastTok: time.Now(), acts: actBurst, lastAct: time.Now(),
		avGets: make(chan struct{}, 2),
	}
	s.mu.Lock()
	p.cx, p.cz, p.x, p.y, p.z = s.spawnAt() // new players begin at the spawn point
	s.mu.Unlock()
	var sp savedPlayer
	if loadJSON(filepath.Join(s.dir, "players", fp+".json"), &sp) && validChunk(sp.Cx, sp.Cz) && finite(sp.X, sp.Y, sp.Z) {
		p.cx, p.cz, p.x, p.y, p.z = sp.Cx, sp.Cz, sp.X, sp.Y, sp.Z
		p.ach, p.found, p.placed = sp.Ach, sp.Found, sp.Placed
		p.journeyOK, p.journeyLeft = sp.JourneyOK, sp.JourneyLeft
		if h, err := hex.DecodeString(sp.AvHash); err == nil && len(h) == 32 && sp.AvKind >= 1 && sp.AvKind <= 3 {
			p.avKind = sp.AvKind
			copy(p.avHash[:], h)
		}
	}

	s.mu.Lock()
	for _, o := range s.players { // one session per key
		if o.fp == fp {
			o.close()
		}
	}
	s.nextID++
	p.id = s.nextID
	w := newMsg(MsgWelcome)
	w.u32(p.id)
	w.str(p.tag)
	w.i64(p.cx)
	w.i64(p.cz)
	w.f32(p.x)
	w.f32(p.y)
	w.f32(p.z)
	w.u8(map[bool]uint8{true: 1}[s.can(p, "*")])
	w.u8(map[bool]uint8{true: 1}[s.avatarsOn])
	w.u64(s.seed)
	p.send(w.done())
	p.send(weatherMsg(s.weather.sent))
	s.crownOwner(p)
	s.ecoJoin(p)
	s.friendsJoin(p)
	for _, line := range s.welcome() {
		s.tell(p, line)
	}
	s.mailNotice(p)
	joinMsg := func(o *player) []byte {
		m := newMsg(MsgJoin)
		m.u32(o.id)
		m.str(o.nick)
		m.str(o.tag)
		if s.avatarsOn {
			m.u8(o.avKind)
		} else {
			m.u8(0)
		}
		m.raw(o.avHash[:])
		m.str(o.fp)
		return m.done()
	}
	jb := joinMsg(p)
	for _, o := range s.players {
		p.send(joinMsg(o))
		p.send(s.rankMsg(o))
		o.send(jb)
	}
	if len(s.channels) > 0 {
		m := newMsg(MsgChannels)
		m.u16(uint16(min(len(s.channels), 0xFFFF)))
		i := 0
		for ch, v := range s.channels {
			if i++; i > 0xFFFF {
				break
			}
			m.u16(ch)
			m.f32(v)
		}
		p.send(m.done())
	}
	s.players[p.id] = p
	s.broadcast(s.rankMsg(p)) // everyone, the newcomer included, learns their rank
	count := len(s.players)
	s.mu.Unlock()
	log.Printf("join  %s#%s (id %d) from %s (%d online)", p.nick, p.tag, p.id, conn.RemoteAddr(), count)

	// --- writer ---
	go func() {
		defer p.close()
		bw := bufio.NewWriterSize(conn, 32768)
		for {
			select {
			case b := <-p.out:
				conn.SetWriteDeadline(time.Now().Add(15 * time.Second))
				if _, err := bw.Write(b); err != nil {
					return
				}
				if len(p.out) == 0 {
					if err := bw.Flush(); err != nil {
						return
					}
				}
			case <-p.done:
				return
			}
		}
	}()

	defer func() {
		close(p.done)
		s.mu.Lock()
		if s.players[p.id] == p {
			delete(s.players, p.id)
			s.savePlayer(p)
			s.ecoLeave(p)
			s.socialLeave(p)
			for _, vm := range s.comps { // nobody is holding a key down for them any more
				vm.ReleaseKeys(p.nick + "#" + p.tag)
			}
			m := newMsg(MsgLeave)
			m.u32(p.id)
			s.broadcast(m.done())
		}
		count := len(s.players)
		s.mu.Unlock()
		log.Printf("leave %s#%s (%d online)", p.nick, p.tag, count)
	}()

	// --- main read loop ---
	for {
		t, r, ok := readFrame()
		if !ok {
			return
		}
		switch t {
		case MsgMove:
			cx, cz := r.i64(), r.i64()
			x, y, z, yaw := r.f32(), r.f32(), r.f32(), r.f32()
			emote := r.u8()
			if r.bad || !validChunk(cx, cz) || !finite(x, y, z, yaw) {
				return
			}
			x = clamp(x, 0, ChunkSize-0.001)
			z = clamp(z, 0, ChunkSize-0.001)
			y = clamp(y, -4096, 16384)
			// Nobody moves faster than fast flight. A bigger jump than that is
			// refused and the client is put back (real teleports go through
			// /tp and gates, which the server performs itself).
			s.mu.Lock()
			now := time.Now()
			dt := math.Min(now.Sub(p.lastMove).Seconds(), 2)
			dx := float64(cx-p.cx)*ChunkSize + float64(x-p.x)
			dz := float64(cz-p.cz)*ChunkSize + float64(z-p.z)
			tooFar := !p.lastMove.IsZero() && math.Hypot(dx, dz) > maxSpeed*dt+25
			if p.lastMove.IsZero() && math.Hypot(dx, dz) > 64 {
				s.breakJourney(p, cx, cz) // began somewhere other than where they left off
			}
			if tooFar {
				s.moveTo(p, p.cx, p.cz, p.x, p.y, p.z, 2)
			}
			p.lastMove = now
			s.mu.Unlock()
			if tooFar {
				continue
			}
			m := newMsg(MsgState)
			m.u32(p.id)
			m.i64(cx)
			m.i64(cz)
			m.f32(x)
			m.f32(y)
			m.f32(z)
			m.f32(yaw)
			m.u8(emote)
			b := m.done()
			s.mu.Lock()
			p.cx, p.cz, p.x, p.y, p.z, p.yaw, p.emote = cx, cz, x, y, z, yaw, emote
			s.eachNear(cx, cz, func(o *player) {
				if o != p {
					o.send(b)
				}
			})
			s.mu.Unlock()

		case MsgChunkReq:
			cx, cz := r.i64(), r.i64()
			if r.bad {
				return
			}
			if !bucket(&p.tokens, &p.lastTok, chunkBurst, chunkPerSec) || !validChunk(cx, cz) {
				continue // dropped; the client retries
			}
			s.mu.Lock()
			if near(cx, p.cx, chunkReqRange) && near(cz, p.cz, chunkReqRange) {
				p.send(s.chunkFrame(cx, cz))
				for k, vm := range s.comps { // screens of computers already running here
					if k.cx == cx && k.cz == cz {
						text, gfx, _ := vm.Screen()
						vm.MarkDirty() // we only peeked; the regular broadcast must still see the change
						p.send(screenMsg(k, true, text, gfx, vm.Cols()))
					}
				}
				for dk := range s.displays {
					if dk.cx == cx && dk.cz == cz {
						s.showOnDisplay(dk, p)
					}
				}
			}
			s.mu.Unlock()

		case MsgChat:
			text := cleanText(r.str(), 256, false)
			if r.bad {
				return
			}
			now := time.Now()
			if text == "" || now.Sub(p.lastChat) < 250*time.Millisecond {
				continue
			}
			p.lastChat = now
			s.mu.Lock()
			if strings.HasPrefix(text, "/") {
				s.command(p, text)
			} else if s.allowed(p, "chat") {
				s.broadcast(s.chatFrom(p, text))
				log.Printf("chat  %s#%s: %s", p.nick, p.tag, text)
			}
			s.mu.Unlock()

		case MsgEdit:
			cx, cz := r.i64(), r.i64()
			x, z := r.f32(), r.f32()
			mode := r.u8()
			radius, strength := r.f32(), r.f32()
			if r.bad || !validChunk(cx, cz) || !finite(x, z, radius, strength) {
				return
			}
			if !bucket(&p.acts, &p.lastAct, actBurst, actPerSec) {
				continue
			}
			s.mu.Lock()
			if !near(cx, p.cx, 3) || !near(cz, p.cz, 3) || !s.allowed(p, "terrain") {
			} else if !s.canBuild(p, cx, cz) {
				s.tell(p, "this area is protected")
			} else {
				s.brush(p, cx, cz, clamp(x, 0, ChunkSize), clamp(z, 0, ChunkSize), mode, float64(radius), float64(strength))
			}
			s.mu.Unlock()

		case MsgSetCh, MsgWire:
			cx, cz, id := r.i64(), r.i64(), r.u32()
			var ch uint16
			var cx2, cz2 int64
			var id2 uint32
			if t == MsgSetCh {
				ch = r.u16()
			} else {
				cx2, cz2, id2 = r.i64(), r.i64(), r.u32()
			}
			if r.bad || !validChunk(cx, cz) || !validChunk(cx2, cz2) {
				return
			}
			if !bucket(&p.acts, &p.lastAct, actBurst, actPerSec) {
				continue
			}
			s.mu.Lock()
			if near(cx, p.cx, 3) && near(cz, p.cz, 3) && s.allowed(p, "wire") {
				if t == MsgSetCh {
					s.setCh(p, cx, cz, id, ch)
				} else if near(cx2, p.cx, 3) && near(cz2, p.cz, 3) {
					s.wire(p, cx, cz, id, cx2, cz2, id2)
				}
			}
			s.mu.Unlock()

		case MsgBuildPut:
			name := r.str()
			total, offset := r.u32(), r.u32()
			part := append([]byte(nil), r.b...)
			if r.bad || !bucket(&p.acts, &p.lastAct, actBurst, actPerSec) {
				continue
			}
			s.mu.Lock()
			s.buildPart(p, name, total, offset, part)
			s.mu.Unlock()

		case MsgMapAsk:
			s.mu.Lock()
			s.sendMap(p)
			s.mu.Unlock()

		case MsgBuildGet:
			name := r.str()
			if r.bad || !bucket(&p.acts, &p.lastAct, actBurst, actPerSec) {
				continue
			}
			s.mu.Lock()
			s.buildFetch(p, name)
			s.mu.Unlock()

		case MsgPlace, MsgRemove, MsgUse, MsgSetText:
			cx, cz := r.i64(), r.i64()
			var o Object
			var id uint32
			var action uint8
			var text string
			var group uint32
			switch t {
			case MsgPlace:
				o = r.obj()
				if len(r.b) >= 5 { // pasted from a blueprint: its paste group and the piece's wired ports
					group = r.u32()
					for n := int(r.u8()); n > 0 && len(o.Ports) < 16 && len(r.b) >= 2; n-- {
						o.Ports = append(o.Ports, r.u16())
					}
				}
			case MsgSetText:
				id, action, text = r.u32(), r.u8(), r.str()
			default:
				id = r.u32()
			}
			if r.bad || !validChunk(cx, cz) {
				return
			}
			if !bucket(&p.acts, &p.lastAct, actBurst, actPerSec) {
				continue
			}
			s.mu.Lock()
			if near(cx, p.cx, 3) && near(cz, p.cz, 3) {
				switch t {
				case MsgPlace:
					if s.allowed(p, "build") {
						if (o.Kind == KindComputer || o.Kind == KindDisk) && !s.can(p, "program") {
							o.Text = "" // a rank that may not program cannot bring a program along with the piece
						}
						if o.Kind != KindComputer && !isLogic(o.Kind) {
							o.Ports = nil // only computers and logic gates have ports
						}
						o.Ch = s.pasteChannel(p, group, o.Ch)
						for i := range o.Ports {
							o.Ports[i] = s.pasteChannel(p, group, o.Ports[i])
						}
						s.place(p, cx, cz, o)
					}
				case MsgRemove:
					if s.allowed(p, "build") {
						s.remove(p, cx, cz, id)
					}
				case MsgUse:
					if s.allowed(p, "use") {
						s.use(p, cx, cz, id)
					}
				case MsgSetText:
					need := "build" // programs need their own permission; signs and settings are building
					if cd, i := s.findObj(cx, cz, id); cd != nil && (cd.Objects[i].Kind == KindComputer || cd.Objects[i].Kind == KindDisk) {
						need = "program"
					}
					if s.allowed(p, need) {
						s.setText(p, cx, cz, id, action, text)
					}
				}
			}
			s.mu.Unlock()

		case MsgInput:
			cx, cz, id, text := r.i64(), r.i64(), r.u32(), r.str()
			if r.bad || !validChunk(cx, cz) {
				return
			}
			if !bucket(&p.acts, &p.lastAct, actBurst, actPerSec) {
				continue
			}
			s.mu.Lock()
			if near(cx, p.cx, 3) && near(cz, p.cz, 3) && s.allowed(p, "use") {
				s.input(p, cx, cz, id, text)
			}
			s.mu.Unlock()

		case MsgVoice:
			data := r.take(int(r.u16()))
			if r.bad || len(data) > 2000 {
				return
			}
			if !bucket(&p.voiceTok, &p.lastVoice, 60, 40) {
				continue
			}
			m := newMsg(MsgVoiceOut)
			m.u32(p.id)
			m.u16(uint16(len(data)))
			m.raw(data)
			b := m.done()
			s.mu.Lock()
			if s.voice && s.allowed(p, "voice") {
				for _, o := range s.players { // only people close enough to hear
					if o != p && near(o.cx, p.cx, 2) && near(o.cz, p.cz, 2) {
						o.send(b)
					}
				}
			}
			s.mu.Unlock()

		case MsgUndo:
			if !bucket(&p.acts, &p.lastAct, actBurst, actPerSec) {
				continue
			}
			s.mu.Lock()
			s.undo(p)
			s.mu.Unlock()

		case MsgMapReq:
			if !bucket(&p.acts, &p.lastAct, actBurst, actPerSec) {
				continue
			}
			s.mu.Lock()
			m := newMsg(MsgMapData)
			m.u16(uint16(min(len(s.gates), 500)))
			i := 0
			for name, g := range s.gates {
				if i++; i > 500 {
					break
				}
				m.str(name)
				m.i64(g.Cx)
				m.i64(g.Cz)
			}
			p.send(m.done())
			s.mu.Unlock()

		case MsgAvatarBegin:
			kind, size := r.u8(), r.u32()
			var hash [32]byte
			copy(hash[:], r.take(32))
			if r.bad || kind < 1 || kind > 3 || size == 0 || size > maxAvatar {
				return
			}
			p.upBuf = nil
			need := newMsg(MsgAvatarNeed)
			s.mu.Lock()
			on := s.avatarsOn
			may := s.allowed(p, "avatar")
			s.mu.Unlock()
			if !may {
				continue
			}
			if !on {
				p.send(chatMsg("*", "custom avatars are turned off on this server"))
				continue
			}
			if _, err := os.Stat(s.avatarPath(hash)); err == nil {
				need.u8(0)
				s.mu.Lock()
				s.setAvatar(p, kind, hash)
				s.mu.Unlock()
			} else {
				need.u8(1)
				p.upKind, p.upSize, p.upHash = kind, size, hash
				p.upBuf = make([]byte, 0, size)
			}
			p.send(need.done())

		case MsgAvatarData:
			data := r.take(int(r.u32()))
			if r.bad || p.upBuf == nil || len(p.upBuf)+len(data) > int(p.upSize) {
				return
			}
			p.upBuf = append(p.upBuf, data...)
			if len(p.upBuf) == int(p.upSize) {
				if sha256.Sum256(p.upBuf) != p.upHash {
					return
				}
				if err := writeAtomic(s.avatarPath(p.upHash), p.upBuf); err != nil {
					log.Printf("saving avatar failed: %v", err)
				} else {
					s.mu.Lock()
					s.setAvatar(p, p.upKind, p.upHash)
					s.mu.Unlock()
				}
				p.upBuf = nil
			}

		case MsgAvatarGet:
			var hash [32]byte
			copy(hash[:], r.take(32))
			if r.bad {
				return
			}
			s.mu.Lock()
			kind := uint8(0)
			for _, o := range s.players {
				if o.avHash == hash && o.avKind != 0 {
					kind = o.avKind
				}
			}
			on := s.avatarsOn
			s.mu.Unlock()
			if kind == 0 || !on {
				continue
			}
			select {
			case p.avGets <- struct{}{}:
				go s.streamAvatar(p, hash, kind)
			default: // already sending two; the client asks again later
			}

		case MsgAvatarClear:
			s.mu.Lock()
			s.setAvatar(p, 0, [32]byte{})
			s.mu.Unlock()

		default:
			return // unknown message: drop the connection
		}
	}
}

func (s *server) streamAvatar(p *player, hash [32]byte, kind uint8) {
	defer func() { <-p.avGets }()
	data, err := os.ReadFile(s.avatarPath(hash))
	if err != nil || len(data) > maxAvatar {
		return
	}
	for off := 0; off < len(data); off += avatarChunk {
		end := min(off+avatarChunk, len(data))
		m := newMsg(MsgAvatarFile)
		m.raw(hash[:])
		m.u8(kind)
		m.u32(uint32(len(data)))
		m.u32(uint32(off))
		m.u32(uint32(end - off))
		m.raw(data[off:end])
		if !p.sendWait(m.done()) {
			return
		}
	}
}
