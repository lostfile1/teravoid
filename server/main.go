// TeraVoid server. Standard library only, single binary, one data folder.
package main

import (
	"bufio"
	"encoding/hex"
	"flag"
	"fmt"
	"log"
	"math"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	viewRange     = 12 // chunks: how far movement, edits and screens are relayed
	chunkReqRange = 16
	chunkBurst    = 400
	chunkPerSec   = 200
	actBurst      = 40 // edits/places/uses token bucket
	actPerSec     = 30
	outQueue      = 1024
	cacheMax      = 8192
	maxComputers  = 256
	maxAvatar     = 24 * 1024 * 1024
	avatarChunk   = 60 * 1024
)

type objKey struct {
	cx, cz int64
	id     uint32
}

type timerDev struct {
	ch     uint16
	period time.Duration
	next   time.Time
}

type gateLoc struct {
	Cx, Cz  int64
	ID      uint32
	X, Y, Z float32
}

type claim struct {
	Cx, Cz, R int64
	Owner     string
	Name      string
	Trusted   map[string]string // key fingerprint -> name of each player allowed to build here
	Paid      int64             `json:",omitempty"` // what the plot cost; half comes back when it is given up
}

func (c *claim) covers(cx, cz int64) bool { return near(cx, c.Cx, c.R) && near(cz, c.Cz, c.R) }
func (c *claim) allows(p *player) bool {
	_, trusted := c.Trusted[p.fp]
	return c.Owner == p.fp || trusted
}

type savedPlayer struct {
	Nick    string
	Cx, Cz  int64
	X, Y, Z float32
	AvKind  uint8
	AvHash  string
	// achievements (when each was earned), landmarks found (and their kind),
	// pieces placed, and the state of the long journey
	Ach         map[string]int64 `json:",omitempty"`
	Found       map[string]uint8 `json:",omitempty"`
	Placed      int              `json:",omitempty"`
	JourneyOK   bool             `json:",omitempty"`
	JourneyLeft time.Time
}

type player struct {
	id          uint32
	nick        string
	fp, tag     string
	lastDeny    time.Time
	ach         map[string]int64 // achievements earned
	found       map[string]uint8 // landmarks discovered
	placed      int              // pieces placed, ever
	lmNear      []landmark       // the landmarks around them, as last sent
	lmCell      [2]int64
	lmSent      bool
	journeyOK   bool      // travelling from the origin without a teleport
	journeyLeft time.Time // when they last were at the origin
	spireTold   bool
	lastMail    time.Time
	lastPay     time.Time
	lastJob     time.Time
	lastRadio   time.Time
	lastMap     time.Time
	ecoCx       int64 // where they were a minute ago: moving about is what earns the wage
	ecoCz       int64
	ecoX        float32
	ecoZ        float32
	lastBuild   time.Time
	buildName   string
	buildData   []byte
	pasteGroup  uint32
	pasteMap    map[uint16]uint16
	conn        net.Conn
	out         chan []byte
	done        chan struct{}
	once        sync.Once

	// guarded by server.mu
	cx, cz  int64
	x, y, z float32
	yaw     float32
	avKind  uint8
	avHash  [32]byte

	undo     []*undoRec
	emote    uint8
	lastMove time.Time

	// reader goroutine only
	tokens, acts     float64
	lastTok, lastAct time.Time
	lastChat         time.Time
	voiceTok         float64
	lastVoice        time.Time
	upKind           uint8
	upSize           uint32
	upHash           [32]byte
	upBuf            []byte
	avGets           chan struct{}
}

type server struct {
	seed    uint64
	dir     string
	started time.Time

	mu         sync.Mutex
	players    map[uint32]*player
	nextID     uint32
	store      *Store
	cache      map[[2]int64][]byte
	channels   map[uint16]float32
	chDirty    map[uint16]struct{}
	comps      map[objKey]Machine
	timers     map[objKey]*timerDev
	gates      map[string]gateLoc
	claims     []claim
	ranks      rankBook
	spawn      spawnPoint
	jr         journal
	builds     map[string]*buildMeta
	eco        economy
	jobs       jobBook
	friends    friendBook
	parties    []*party
	tillOn     map[objKey]tillRun         // tills holding their channel on, and until when
	radios     map[string]map[objKey]bool // frequency -> the radios tuned to it
	radioAt    map[objKey]string
	radioSpoke map[objKey]time.Time // when a radio last spoke to players
	owners     []string
	motd       string
	id         *identity
	idOnce     sync.Once
	acc        accessList // bans and the whitelist (access.json)
	refused    []someone  // turned away by the whitelist recently
	avatarsOn  bool
	mods       []Machine
	running    map[objKey]bool // computers to start again after a restart
	runDirty   bool
	names      map[string]Machine // network names computers gave themselves
	displays   map[objKey]string  // display piece -> computer name it shows
	lastSave   time.Time
	sensors    map[objKey]sensor
	cameras    map[objKey]*camera
	speakers   map[string]objKey // speaker name -> the piece
	claimSize  int64
	claimMax   int
	modData    map[string]map[string]string
	allowTP    bool
	voice      bool
	listWho    bool
	name       string
	chSave     bool   // logic channels changed since they were last written
	nextCh     uint16 // the channel the next new wire gets (wires.json)
	logic      map[objKey]*logicGate
	wildOn     bool
	wild       map[[2]int64]*wildChunk // animals, by the chunk they live in
	wildH      map[[2]int64]wildHeights
	lures      map[objKey]*lure
	lmCache    map[[2]int64]lmCached // where each cell's landmark stands (worked out once)
	weather    weather
	backupHrs  float64
	backupMax  int
	lastBack   time.Time
}

func (p *player) close() { p.once.Do(func() { p.conn.Close() }) }

// send never blocks: a client that can't keep up is disconnected instead of
// letting its queue grow without bound.
func (p *player) send(b []byte) {
	select {
	case p.out <- b:
	default:
		p.close()
	}
}

// sendWait is for bulk transfers (avatars): it waits for room in the queue.
func (p *player) sendWait(b []byte) bool {
	select {
	case p.out <- b:
		return true
	case <-p.done:
		return false
	case <-time.After(30 * time.Second):
		return false
	}
}

func near(a, b, r int64) bool {
	d := a - b
	return d >= -r && d <= r
}

// ---- helpers that expect s.mu to be held ----

func (s *server) eachNear(cx, cz int64, f func(*player)) {
	for _, o := range s.players {
		if near(o.cx, cx, viewRange) && near(o.cz, cz, viewRange) {
			f(o)
		}
	}
}

func chatMsg(from, text string) []byte { return chatMsgPrefix(from, text, "", 0, 0, 0) }

func chatMsgPrefix(from, text, prefix string, r, g, b uint8) []byte {
	m := newMsg(MsgChatOut)
	m.str(from)
	m.str(text)
	m.str(prefix)
	m.u8(r)
	m.u8(g)
	m.u8(b)
	return m.done()
}

func (s *server) tell(p *player, text string) { p.send(chatMsg("*", text)) }

func (s *server) broadcast(b []byte) {
	for _, o := range s.players {
		o.send(b)
	}
}

func (s *server) setChannel(ch uint16, v float32) {
	if ch == 0 || s.channels[ch] == v { // channel 0 means "not wired to anything"
		return
	}
	if v == 0 {
		delete(s.channels, ch)
	} else {
		s.channels[ch] = v
	}
	s.chDirty[ch] = struct{}{}
	s.chSave = true
}

func (s *server) savePlayer(p *player) {
	sp := savedPlayer{Nick: p.nick, Cx: p.cx, Cz: p.cz, X: p.x, Y: p.y, Z: p.z, AvKind: p.avKind,
		Ach: p.ach, Found: p.found, Placed: p.placed, JourneyOK: p.journeyOK, JourneyLeft: p.journeyLeft}
	if p.avKind != 0 {
		sp.AvHash = hex.EncodeToString(p.avHash[:])
	}
	saveJSON(filepath.Join(s.dir, "players", p.fp+".json"), sp)
}

func (s *server) saveAll() {
	for _, p := range s.players {
		s.savePlayer(p)
	}
	s.saveRunning()
	if s.chSave { // lamps, doors and gates come back exactly as they were
		s.chSave = false
		saveJSON(filepath.Join(s.dir, "channels.json"), s.channels)
		saveJSON(filepath.Join(s.dir, "moddata.json"), s.modData)
	}
	s.jFlush(true)
	s.ecoSave()
	s.saveFriends()
	s.store.Flush()
	s.lastSave = time.Now()
}

// ---- scripting hosts ----

type compHost struct {
	s         *server
	key       objKey
	payStart  time.Time // payouts are counted by the minute
	pays      int
	lastSay   time.Time
	lastBeep  time.Time
	lastTune  time.Time
	lastRadio time.Time
}

func (h *compHost) In(ch int) float64 {
	if ch < 0 || ch > 0xFFFF {
		return 0
	}
	h.s.mu.Lock()
	defer h.s.mu.Unlock()
	return float64(h.s.channels[uint16(ch)])
}
func (h *compHost) Out(ch int, v float64) {
	if ch < 0 || ch > 0xFFFF || v != v {
		return
	}
	h.s.mu.Lock()
	h.s.setChannel(uint16(ch), float32(v))
	h.s.mu.Unlock()
}
func (h *compHost) Say(text string) {
	if time.Since(h.lastSay) < time.Second {
		return
	}
	h.lastSay = time.Now()
	b := chatMsg("[computer]", cleanText(text, 200, false))
	h.s.mu.Lock()
	h.s.eachNear(h.key.cx, h.key.cz, func(o *player) { o.send(b) })
	h.s.mu.Unlock()
}
func (h *compHost) Now() float64 { return time.Since(h.s.started).Seconds() }
func (h *compHost) Print(string) {}

// around reports the players near this computer: how many within 48 m and
// the distance to the closest one (-1 when there is none within 1 km).
func (h *compHost) around() (count int, nearest float64) {
	nearest = -1
	h.s.mu.Lock()
	defer h.s.mu.Unlock()
	cd, i := h.s.findObj(h.key.cx, h.key.cz, h.key.id)
	if cd == nil {
		return
	}
	o := &cd.Objects[i]
	for _, p := range h.s.players {
		if !near(p.cx, h.key.cx, 16) || !near(p.cz, h.key.cz, 16) {
			continue
		}
		dx := float64(p.cx-h.key.cx)*ChunkSize + float64(p.x) - float64(o.X)/4
		dz := float64(p.cz-h.key.cz)*ChunkSize + float64(p.z) - float64(o.Z)/4
		dy := float64(p.y) - float64(o.Y)/4
		d := math.Sqrt(dx*dx + dy*dy + dz*dz)
		if d <= 48 {
			count++
		}
		if nearest < 0 || d < nearest {
			nearest = d
		}
	}
	return
}
func (h *compHost) SetName(vm Machine, name string) bool {
	h.s.mu.Lock()
	defer h.s.mu.Unlock()
	if other := h.s.names[name]; other != nil && other != vm && !other.Done() {
		return false
	}
	for n, v := range h.s.names { // one name per computer; forget finished ones
		if v == vm || v.Done() {
			delete(h.s.names, n)
		}
	}
	h.s.names[name] = vm
	return true
}
func (h *compHost) Send(from, to, msg string) {
	h.s.mu.Lock()
	vm := h.s.names[to]
	h.s.mu.Unlock()
	if vm != nil && !vm.Done() {
		vm.Deliver(from, msg)
	}
}
func (h *compHost) Players() float64 { n, _ := h.around(); return float64(n) }
func (h *compHost) Nearest() float64 { _, d := h.around(); return d }

func (h *compHost) Store(key, value string) bool {
	if len(value) > vmMsgMax {
		value = value[:vmMsgMax]
	}
	h.s.mu.Lock()
	defer h.s.mu.Unlock()
	cd, i := h.s.findObj(h.key.cx, h.key.cz, h.key.id)
	if cd == nil {
		return false
	}
	o := &cd.Objects[i]
	if _, have := o.Data[key]; !have && len(o.Data) >= 64 {
		return false
	}
	if o.Data == nil {
		o.Data = map[string]string{}
	}
	o.Data[key] = value
	h.s.store.Ensure(h.key.cx, h.key.cz) // marks it for saving
	return true
}
func (h *compHost) Load(key string) string {
	h.s.mu.Lock()
	defer h.s.mu.Unlock()
	if cd, i := h.s.findObj(h.key.cx, h.key.cz, h.key.id); cd != nil {
		return cd.Objects[i].Data[key]
	}
	return ""
}
func (h *compHost) Ports() []uint16 {
	h.s.mu.Lock()
	defer h.s.mu.Unlock()
	if cd, i := h.s.findObj(h.key.cx, h.key.cz, h.key.id); cd != nil {
		return append([]uint16(nil), cd.Objects[i].Ports...)
	}
	return nil
}

// Wired says what is on each channel wired to this computer: the first
// switch, lamp, door and so on found with that channel within reach.
func (h *compHost) Wired() []WiredPort {
	h.s.mu.Lock()
	defer h.s.mu.Unlock()
	cd, i := h.s.findObj(h.key.cx, h.key.cz, h.key.id)
	if cd == nil {
		return nil
	}
	ports := cd.Objects[i].Ports
	out := make([]WiredPort, len(ports))
	for n, ch := range ports {
		out[n] = WiredPort{Ch: ch, Kind: "wire"}
	}
	left := len(out)
	for dz := int64(-3); dz <= 3 && left > 0; dz++ {
		for dx := int64(-3); dx <= 3 && left > 0; dx++ {
			near := h.s.store.Get(h.key.cx+dx, h.key.cz+dz)
			if near == nil {
				continue
			}
			for j := range near.Objects {
				o := &near.Objects[j]
				if o.Ch == 0 || !(usesChannel(o.Kind) || isLogic(o.Kind)) {
					continue
				}
				for n := range out {
					if out[n].Ch == o.Ch && out[n].Kind == "wire" {
						out[n].Kind = pieceName(o)
						left--
					}
				}
			}
		}
	}
	return out
}

func (h *compHost) Animals() (int, float64, string) {
	h.s.mu.Lock()
	defer h.s.mu.Unlock()
	n, d, kind := h.s.animalsNear(h.key)
	return n, d, animalNames[kind]
}
func (h *compHost) Weather() float64 { return h.s.weatherLevel() }

func (s *server) weatherLevel() float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.weather.level
}

func (h *compHost) Lure() {
	h.s.mu.Lock()
	h.s.lureFrom(h.key, time.Now())
	h.s.mu.Unlock()
}
func (h *compHost) Scare() {
	h.s.mu.Lock()
	h.s.scareFrom(h.key)
	h.s.mu.Unlock()
}

// Module finds a disk within diskReach metres of the computer whose first
// line names the module, and returns its Lua source.
func (h *compHost) Module(name string) (string, bool) {
	h.s.mu.Lock()
	defer h.s.mu.Unlock()
	cd, i := h.s.findObj(h.key.cx, h.key.cz, h.key.id)
	if cd == nil {
		return "", false
	}
	me := &cd.Objects[i]
	for dz := int64(-1); dz <= 1; dz++ {
		for dx := int64(-1); dx <= 1; dx++ {
			c := h.s.store.Get(h.key.cx+dx, h.key.cz+dz)
			if c == nil {
				continue
			}
			for j := range c.Objects {
				o := &c.Objects[j]
				if o.Kind != KindDisk || diskName(o.Text) != name {
					continue
				}
				ddx := float64(o.X-me.X)/4 + float64(dx)*ChunkSize
				ddz := float64(o.Z-me.Z)/4 + float64(dz)*ChunkSize
				ddy := float64(o.Y-me.Y) / 4
				if ddx*ddx+ddy*ddy+ddz*ddz <= diskReach*diskReach {
					return o.Text, true
				}
			}
		}
	}
	return "", false
}
func (h *compHost) Beep(freq, seconds float64) {
	if time.Since(h.lastBeep) < 40*time.Millisecond || !(freq >= 40 && freq <= 5000) || !(seconds > 0) {
		return
	}
	h.lastBeep = time.Now()
	m := newMsg(MsgBeep)
	m.i64(h.key.cx)
	m.i64(h.key.cz)
	m.u32(h.key.id)
	m.u16(uint16(freq))
	m.u16(uint16(math.Min(seconds, 2) * 1000))
	b := m.done()
	h.s.mu.Lock()
	h.s.eachNear(h.key.cx, h.key.cz, func(o *player) { o.send(b) })
	h.s.mu.Unlock()
}

func (h *compHost) Tune(speaker, notes string) {
	if time.Since(h.lastTune) < 500*time.Millisecond || speaker == "" {
		return
	}
	h.lastTune = time.Now()
	if len(notes) > 400 {
		notes = notes[:400]
	}
	h.s.mu.Lock()
	defer h.s.mu.Unlock()
	k, ok := h.s.speakers[speaker]
	if !ok {
		return
	}
	m := newMsg(MsgTune)
	m.i64(k.cx)
	m.i64(k.cz)
	m.u32(k.id)
	m.str(cleanText(notes, 400, false))
	b := m.done()
	h.s.eachNear(k.cx, k.cz, func(o *player) { o.send(b) })
}

type modHost struct {
	compHost
	name string
}

func (h *modHost) Say(text string) {
	if time.Since(h.lastSay) < time.Second {
		return
	}
	h.lastSay = time.Now()
	b := chatMsg("["+h.name+"]", cleanText(text, 200, false))
	h.s.mu.Lock()
	h.s.broadcast(b)
	h.s.mu.Unlock()
}
func (h *modHost) Print(line string)           { log.Printf("mod %s: %s", h.name, line) }
func (h *modHost) Nearest() float64            { return -1 }
func (h *modHost) Beep(float64, float64)       {}
func (h *modHost) Ports() []uint16             { return nil }
func (h *modHost) Radio(string, string) string { return "mods have no radio" }
func (h *modHost) Radios() []string            { return nil }
func (h *modHost) Wired() []WiredPort          { return nil }
func (h *modHost) Charge(string, int64, string) (uint32, string) {
	return 0, "mods do not handle money"
}
func (h *modHost) ChargeState(uint32) int              { return 2 }
func (h *modHost) Payout(string, int64, string) string { return "mods do not handle money" }
func (h *modHost) Balance() int64                      { return 0 }
func (h *modHost) Currency() string                    { return "" }
func (h *modHost) Closest() string                     { return "" }
func (h *modHost) Module(string) (string, bool)        { return "", false }
func (h *modHost) Animals() (int, float64, string)     { return 0, -1, "" }
func (h *modHost) Lure()                               {}
func (h *modHost) Weather() float64                    { return h.s.weatherLevel() }
func (h *modHost) Scare()                              {}
func (h *modHost) Store(key, value string) bool {
	h.s.mu.Lock()
	defer h.s.mu.Unlock()
	d := h.s.modData[h.name]
	if _, have := d[key]; !have && len(d) >= 64 {
		return false
	}
	if d == nil {
		d = map[string]string{}
		h.s.modData[h.name] = d
	}
	d[key] = value
	h.s.chSave = true
	return true
}
func (h *modHost) Load(key string) string {
	h.s.mu.Lock()
	defer h.s.mu.Unlock()
	return h.s.modData[h.name][key]
}
func (h *modHost) Players() float64 {
	h.s.mu.Lock()
	defer h.s.mu.Unlock()
	return float64(len(h.s.players))
}

func (s *server) loadMods(dir string) {
	files, _ := filepath.Glob(filepath.Join(dir, "*.lua"))
	if old, _ := filepath.Glob(filepath.Join(dir, "*.vs")); len(old) > 0 {
		log.Printf("%d .vs mod(s) in %s were not loaded: mods are written in Lua now (.lua)", len(old), dir)
	}
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		name := strings.TrimSuffix(filepath.Base(f), ".lua")
		text := string(src)
		vm, err := NewMachine(text, &modHost{compHost{s: s}, name})
		if err != nil {
			log.Printf("mod %s not loaded: %v", name, err)
			continue
		}
		vm.Start()
		s.mods = append(s.mods, vm)
		log.Printf("mod %s loaded", name)
	}
}

// ---- background tick ----

func (s *server) tickLoop() {
	t := time.NewTicker(time.Second / ticksPerSecond)
	n := 0
	for range t.C {
		n++
		func() {
			defer func() {
				if r := recover(); r != nil {
					log.Printf("tick recovered: %v", r)
				}
			}()
			s.mu.Lock()
			defer s.mu.Unlock()
			now := time.Now()
			defer func() { s.weather.noteTick(time.Since(now)) }()
			if n%20 == 7 {
				s.weatherTick(now)
			}
			if n%20 == 11 {
				s.jFlush(false) // the journal reaches its file within a second
			}
			if n%(20*60) == 17 {
				s.ecoMinute()
			}
			if n%(20*30) == 19 {
				s.ecoSave()
				s.saveFriends()
			}
			if n%(20*3600) == 13 {
				s.jPrune()
			}
			for _, vm := range s.mods {
				vm.Grant()
			}
			for k, vm := range s.comps {
				vm.Grant()
				if n%2 == 0 || vm.Done() { // screens refresh ten times a second
					text, gfx, dirty := vm.Screen()
					done := vm.Done()
					if dirty || done {
						b := screenMsg(k, !done, text, gfx, vm.Cols())
						s.eachNear(k.cx, k.cz, func(o *player) { o.send(b) })
						if name := vm.Name(); name != "" { // mirror onto displays showing this computer
							for dk, dn := range s.displays {
								if dn == name {
									db := screenMsg(dk, !done, text, gfx, vm.Cols())
									s.eachNear(dk.cx, dk.cz, func(o *player) { o.send(db) })
								}
							}
						}
					}
					if done {
						delete(s.comps, k)
						delete(s.running, k)
						s.runDirty = true
					}
				}
			}
			if n%4 == 0 {
				s.checkSensors()
			}
			s.tickLogic(now)
			s.tillTick(now)
			if n%20 == 3 {
				s.exploreTick(now)
			}
			if s.wildOn {
				if n%20 == 1 {
					s.refreshWild(now)
				}
				if n%2 == 0 {
					s.tickWild(0.1, now)
				}
				if n%4 == 0 {
					s.sendWild()
				}
			}
			for _, td := range s.timers {
				if now.After(td.next) {
					td.next = now.Add(td.period)
					if s.channels[td.ch] != 0 {
						s.setChannel(td.ch, 0)
					} else {
						s.setChannel(td.ch, 1)
					}
				}
			}
			if n%2 == 0 && len(s.chDirty) > 0 {
				m := newMsg(MsgChannels)
				m.u16(uint16(min(len(s.chDirty), 0xFFFF)))
				i := 0
				for ch := range s.chDirty {
					if i++; i > 0xFFFF {
						break
					}
					m.u16(ch)
					m.f32(s.channels[ch])
					delete(s.chDirty, ch)
				}
				s.broadcast(m.done())
			}
			if n%(5*ticksPerSecond) == 0 && s.runDirty {
				s.saveRunning()
			}
			if n%(30*ticksPerSecond) == 0 {
				s.saveAll()
			}
			if s.backupHrs > 0 && time.Since(s.nextBackFrom()).Hours() >= s.backupHrs {
				s.backup()
			}
			if n%(3600*ticksPerSecond) == 0 {
				log.Print("status: ", s.status())
			}
			if n%(60*ticksPerSecond) == 0 {
				s.store.Unload(10*time.Minute, func(rk [2]int64, r *region) bool {
					for k := range s.timers {
						if k.cx>>4 == rk[0] && k.cz>>4 == rk[1] {
							return true
						}
					}
					for k := range s.comps {
						if k.cx>>4 == rk[0] && k.cz>>4 == rk[1] {
							return true
						}
					}
					return false
				})
				if len(s.cache) > cacheMax/2 {
					s.cache = map[[2]int64][]byte{}
				}
			}
		}()
	}
}

func (s *server) saveRunning() {
	s.runDirty = false
	list := make([][3]int64, 0, len(s.running))
	for k := range s.running {
		list = append(list, [3]int64{k.cx, k.cz, int64(k.id)})
	}
	saveJSON(filepath.Join(s.dir, "running.json"), list)
}

// resumeComputers starts every computer that was running when the server
// last stopped, so a restart or power cut doesn't leave the world switched off.
func (s *server) resumeComputers() {
	var list [][3]int64
	loadJSON(filepath.Join(s.dir, "running.json"), &list)
	n := 0
	for _, e := range list {
		k := objKey{e[0], e[1], uint32(e[2])}
		cd, i := s.findObj(k.cx, k.cz, k.id)
		if cd == nil || cd.Objects[i].Kind != KindComputer || len(s.comps) >= maxComputers {
			continue
		}
		vm, err := NewMachine(cd.Objects[i].Text, &compHost{s: s, key: k})
		if err != nil {
			continue
		}
		s.comps[k] = vm
		s.running[k] = true
		vm.Start()
		n++
		for dz := int64(-1); dz <= 1; dz++ { // so the radios around it are known again
			for dx := int64(-1); dx <= 1; dx++ {
				s.store.Get(k.cx+dx, k.cz+dz)
			}
		}
	}
	if n > 0 {
		log.Printf("restarted %d computer(s)", n)
	}
}

func screenMsg(k objKey, running bool, text string, gfx []GLine, cols int) []byte {
	m := newMsg(MsgScreen)
	m.i64(k.cx)
	m.i64(k.cz)
	m.u32(k.id)
	if running {
		m.u8(1)
	} else {
		m.u8(0)
	}
	m.u8(uint8(cols))
	m.str(text)
	m.u16(uint16(len(gfx)))
	for _, g := range gfx {
		m.u8(g.X1)
		m.u8(g.Y1)
		m.u8(g.X2)
		m.u8(g.Y2)
		m.u8(g.Color)
	}
	return m.done()
}

// ---- health and backups ----

// nextBackFrom is the moment the backup interval is counted from: the last
// backup, or server start if there hasn't been one yet.
func (s *server) nextBackFrom() time.Time {
	if s.lastBack.IsZero() {
		return s.started
	}
	return s.lastBack
}

func dirSize(root string) (total int64) {
	filepath.Walk(root, func(_ string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			total += info.Size()
		}
		return nil
	})
	return
}

// status is a one-line health report for someone checking on a server that
// has been left running. Expects s.mu held.
func (s *server) status() string {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	world := dirSize(s.dir) - dirSize(filepath.Join(s.dir, "backups"))
	back := "never"
	if !s.lastBack.IsZero() {
		back = time.Since(s.lastBack).Round(time.Minute).String() + " ago"
	}
	return fmt.Sprintf("up %s | %d players | %d computers running (Lua holding %.1f MB) | memory %.1f MB | world on disk %.2f MB (backups %.2f MB) | %d regions loaded | saved %s ago | last backup %s",
		time.Since(s.started).Round(time.Second), len(s.players), len(s.comps), float64(luaPool.Load())/1e6, float64(m.Sys)/1e6,
		float64(world)/1e6, float64(dirSize(filepath.Join(s.dir, "backups")))/1e6, len(s.store.regions),
		time.Since(s.lastSave).Round(time.Second), back)
}

// backup copies the saved world into backups/<date>/ and prunes old copies.
// Avatar files never change once written, so they are hard-linked instead of
// copied and cost no extra disk space. Expects s.mu held.
func (s *server) backup() {
	s.lastBack = time.Now()
	s.saveAll()
	dst := filepath.Join(s.dir, "backups", time.Now().Format("2006-01-02_150405"))
	n := 0
	err := filepath.Walk(s.dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(s.dir, path)
		if rel == "backups" {
			return filepath.SkipDir
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if strings.HasSuffix(path, ".tmp") {
			return nil
		}
		if strings.HasPrefix(rel, "avatars"+string(filepath.Separator)) && os.Link(path, target) == nil {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		n++
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		log.Printf("backup failed: %v", err)
		return
	}
	old, _ := filepath.Glob(filepath.Join(s.dir, "backups", "20*"))
	sort.Strings(old)
	for len(old) > s.backupMax {
		os.RemoveAll(old[0])
		old = old[1:]
	}
	log.Printf("backup written to %s (%d files, keeping the newest %d)", dst, n, s.backupMax)
}

// ---- operator console (stdin) ----

func (s *server) console() {
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 0 {
			continue
		}
		arg := strings.TrimSpace(strings.TrimPrefix(sc.Text(), f[0]))
		s.mu.Lock()
		byID := func() *player {
			id, _ := strconv.Atoi(arg)
			return s.players[uint32(id)]
		}
		switch f[0] {
		case "list":
			for _, p := range s.players {
				fmt.Printf("  %d  %s#%s  chunk %d,%d  rank=%s\n", p.id, p.nick, p.tag, p.cx, p.cz, s.rankName(p.fp))
			}
			fmt.Printf("%d online, %d computers running\n", len(s.players), len(s.comps))
		case "say":
			s.broadcast(chatMsg("[server]", cleanText(arg, 256, false)))
		case "kick":
			if p := byID(); p != nil {
				p.close()
			}
		case "admin", "unadmin": // short for: rank set <id> admin, and back to the usual rank
			to := "admin"
			if f[0] == "unadmin" {
				to = s.book().Default
			}
			for _, l := range s.rankCmd([]string{"set", arg, to}, nil) {
				fmt.Println(l)
			}
		case "money":
			for _, l := range s.moneyAdmin(strings.Fields(arg), nil) {
				fmt.Println(l)
			}
		case "rollback":
			s.rollbackCmd(strings.Fields(arg), nil, func(line string) { fmt.Println(line) })
		case "setspawn":
			fmt.Println(s.spawnConsole(strings.Fields(arg)))
		case "spawn":
			fmt.Println(s.spawnReport())
		case "rank", "ranks":
			for _, l := range s.rankCmd(strings.Fields(arg), nil) {
				fmt.Println(l)
			}
		case "clearavatar":
			if p := byID(); p != nil {
				s.setAvatar(p, 0, [32]byte{})
			}
		case "avatars":
			s.avatarsOn = arg == "on"
			fmt.Println("custom avatars on:", s.avatarsOn, "(applies to players as they join)")
		case "save":
			s.saveAll()
			fmt.Println("saved")
		case "status":
			fmt.Println(s.status())
		case "backup":
			s.backup()
		case "stop":
			s.saveAll()
			os.Exit(0)
		default:
			if f[0] == "weather" {
				fmt.Println(s.weatherCommand(f[1:]))
				break
			}
			if lines, ok := s.accessCmd(f[0], f[1:], "the server terminal"); ok {
				for _, l := range lines {
					fmt.Println(l)
				}
				break
			}
			fmt.Println("commands: status, list, say <text>, kick <id>, admin <id>, unadmin <id>, rank (rank help), money give|take|set <name#tag> <amount>, rollback <name#tag> <30m|6h|2d>, spawn, setspawn <chunk x> <chunk z> | reset, clearavatar <id>, avatars on|off, save, backup, stop")
			fmt.Println("          ban <who> [reason], banip <who> [reason], unban <who>, bans, whitelist on|off|add <who>|remove <who>|list")
			fmt.Println("          <who> is a player id from list, or name#tag")
			fmt.Println("          weather, weather <0-100> (hold it there, to see what it looks like), weather auto")
		}
		s.mu.Unlock()
	}
}

func main() {
	began := time.Now()
	addr := flag.String("addr", ":7777", "listen address")
	seed := flag.Uint64("seed", 87, "world seed (only used when creating a new world)")
	dir := flag.String("data", "data", "folder for the saved world")
	avatars := flag.Bool("avatars", true, "allow custom avatars")
	name := flag.String("name", "A TeraVoid server", "name shown in players' server lists")
	backupHrs := flag.Float64("backup-hours", 24, "hours between automatic backups (0 = never)")
	backupKeep := flag.Int("backup-keep", 7, "how many backups to keep")
	journalDays := flag.Int("journal-days", 30, "days of the change journal to keep, for /inspect and /rollback (0 = keep it all)")
	claimSize := flag.Int("claim-size", 2, "largest plot a player may claim, in chunks out from the middle (2 = 5 x 5 chunks)")
	claimMax := flag.Int("claim-max", 3, "how many plots one player may claim")
	ecoOn := flag.Bool("economy", true, "money: players earn it by playing and spend it on plots, shared builds and at each other's computers")
	ecoName := flag.String("currency", "credits", "what the money is called")
	ecoStart := flag.Int64("start-money", 100, "money a new player begins with")
	ecoWage := flag.Int64("wage", 10, "money earned for every 10 minutes of play (moving about, not standing still)")
	ecoAch := flag.Int64("reward-achievement", 25, "money for earning an achievement")
	ecoLm := flag.Int64("reward-landmark", 50, "money for finding a landmark")
	ecoPlot := flag.Int64("plot-price", 10, "what a plot costs, per chunk it covers (/claim 1 covers 9 chunks); half comes back on /unclaim")
	allowTP := flag.Bool("tp", true, "let every player use /tp (admins always can)")
	voice := flag.Bool("voice", true, "relay voice chat between nearby players")
	listWho := flag.Bool("list-players", true, "tell server lists who is online (for friends lists)")
	announce := flag.String("announce", "", "comma-separated directory servers to list this server on")
	public := flag.String("public-address", "", "address players use to reach this server, for directories (host:port)")
	directory := flag.Bool("directory", false, "run as a server directory instead of a game server")
	wildlife := flag.Bool("wildlife", true, "birds, fish and critters around players")
	weatherOn := flag.Bool("weather", true, "weather that follows the server's load")
	whitelist := flag.Bool("whitelist", false, "start invite-only: only whitelisted players and admins may join (same as typing: whitelist on)")
	luaSteps := flag.Int("lua-steps", luaStepsPerTick, "Lua instructions a computer may run per tick (20 ticks a second)")
	luaMem := flag.Int("lua-mem", int(luaMemLimit>>20), "megabytes of memory one Lua program may hold")
	luaTotal := flag.Int("lua-total-mem", int(luaPoolLimit>>20), "megabytes of memory all Lua programs together may hold")
	owner := flag.String("owner", "", "keys of the players who are always admins, separated by commas: at least the first 16 characters of each (a player types /key in the game to see theirs). For servers run without a terminal")
	motd := flag.String("motd", "", "one line every player is told on joining (for more lines, write them in motd.txt in the data folder)")
	flag.Parse()
	confSet, confProblems := loadConf(flag.CommandLine, *dir)
	if len(confSet) > 0 {
		log.Printf("settings from %s: %s", filepath.Join(*dir, "server.conf"), strings.Join(confSet, ", "))
	}
	for _, problem := range confProblems {
		log.Printf("server.conf: %s", problem)
	}
	if *luaSteps >= 100 {
		luaStepsPerTick = *luaSteps
	}
	if *luaMem >= 1 {
		luaMemLimit = int64(*luaMem) << 20
	}
	if *luaTotal >= 1 {
		luaPoolLimit = int64(*luaTotal) << 20
	}
	if *directory {
		runDirectory(*addr)
		return
	}

	for _, d := range []string{"players", "avatars", "mods"} {
		os.MkdirAll(filepath.Join(*dir, d), 0o755)
	}
	world := struct{ Seed uint64 }{*seed}
	if !loadJSON(filepath.Join(*dir, "world.json"), &world) {
		saveJSON(filepath.Join(*dir, "world.json"), world)
	}

	s := &server{
		seed: world.Seed, dir: *dir, started: time.Now(), avatarsOn: *avatars,
		players: map[uint32]*player{}, cache: map[[2]int64][]byte{},
		channels: map[uint16]float32{}, chDirty: map[uint16]struct{}{},
		tillOn: map[objKey]tillRun{}, radios: map[string]map[objKey]bool{}, radioAt: map[objKey]string{}, radioSpoke: map[objKey]time.Time{},
		comps: map[objKey]Machine{}, timers: map[objKey]*timerDev{},
		gates: map[string]gateLoc{}, logic: map[objKey]*logicGate{}, wildOn: *wildlife, weather: weather{on: *weatherOn, forced: -1}, wild: map[[2]int64]*wildChunk{}, wildH: map[[2]int64]wildHeights{}, lures: map[objKey]*lure{}, running: map[objKey]bool{}, names: map[string]Machine{}, displays: map[objKey]string{},
		lastSave: time.Now(), sensors: map[objKey]sensor{}, cameras: map[objKey]*camera{}, speakers: map[string]objKey{},
		claimSize: int64(max(0, *claimSize)), claimMax: max(0, *claimMax), modData: map[string]map[string]string{},
		allowTP: *allowTP, voice: *voice, listWho: *listWho, name: cleanText(*name, 48, false), backupHrs: *backupHrs, backupMax: max(1, *backupKeep),
	}
	s.store = NewStore(*dir)
	s.store.onLoad = s.chunkLoaded
	loadJSON(filepath.Join(*dir, "gates.json"), &s.gates)
	loadJSON(filepath.Join(*dir, "claims.json"), &s.claims)
	s.book() // ranks and who has them
	money := cleanText(*ecoName, 16, false)
	if money == "" {
		money = "credits"
	}
	s.eco = economy{on: *ecoOn, currency: money, start: max(0, *ecoStart), wage: max(0, *ecoWage), achReward: max(0, *ecoAch), lmReward: max(0, *ecoLm), plotPrice: max(0, *ecoPlot)}
	s.ecoReady()
	s.motd = *motd
	var ownerProblems []string
	s.owners, ownerProblems = parseOwners(*owner)
	for _, problem := range ownerProblems {
		log.Print(problem)
	}
	if len(s.owners) > 0 {
		log.Printf("%d owner key(s) set: those players are admins as soon as they join", len(s.owners))
	}
	s.jr.keepDays = *journalDays
	s.jPrune()
	loadJSON(filepath.Join(*dir, "access.json"), &s.acc)
	if s.acc.Bans == nil {
		s.acc.Bans = map[string]banEntry{}
	}
	if s.acc.Allowed == nil {
		s.acc.Allowed = map[string]string{}
	}
	if *whitelist {
		s.acc.Whitelist = true
	}
	loadJSON(filepath.Join(*dir, "channels.json"), &s.channels)
	s.tillsReset()
	loadJSON(filepath.Join(*dir, "wires.json"), &s.nextCh)
	loadJSON(filepath.Join(*dir, "moddata.json"), &s.modData)
	s.loadMods(filepath.Join(*dir, "mods"))
	s.resumeComputers()

	log.Printf("connections are encrypted. This server's identity: %s (clients remember it; keep data/identity.pem safe and backed up)", shortMark(s.secure().mark))
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("TeraVoid server listening on %s (seed %d, data in %q). Ready in %s", ln.Addr(), s.seed, *dir, time.Since(began).Round(time.Millisecond))

	go s.tickLoop()
	go s.console()
	if *announce != "" && *public != "" {
		go announceLoop(strings.Split(*announce, ","), *public)
	} else if *announce != "" {
		log.Print("-announce needs -public-address (the host:port players should connect to)")
	}
	go func() {
		c := make(chan os.Signal, 1)
		signal.Notify(c, os.Interrupt, syscall.SIGTERM)
		<-c
		log.Print("saving and shutting down")
		s.mu.Lock()
		s.saveAll()
		os.Exit(0)
	}()

	for {
		conn, err := ln.Accept()
		if err != nil {
			log.Print("accept: ", err)
			time.Sleep(100 * time.Millisecond)
			continue
		}
		go s.handle(conn)
	}
}
