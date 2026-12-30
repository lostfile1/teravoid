package main

// What every program on an in-world computer (or a server mod) has, apart
// from the language itself: a small screen, a network name, an inbox, and
// the Host through which it touches the world. The language is Lua; see
// luavm.go.

import (
	"math"
	"strings"
	"sync"
)

const (
	vmMaxStr       = 1024 // longest line printed, said or stored
	vmScreenLines  = 12
	vmScreenCols   = 40
	vmMaxSource    = 16384 // longest program, in bytes
	ticksPerSecond = 20
)

// WiredPort is one thing wired to a computer.
type WiredPort struct {
	Ch   uint16
	Kind string // "switch", "lamp", "door", ...; "wire" when nothing is on the channel
}

type Host interface {
	In(ch int) float64
	Out(ch int, v float64)
	Say(text string)
	Now() float64
	Print(line string)                    // called in addition to the screen (used by mods)
	Players() float64                     // players within 48 m of the computer (mods: everyone online)
	Nearest() float64                     // metres to the nearest player, or -1 if nobody is around
	SetName(vm Machine, name string) bool // claim a network name; false if another running computer has it
	Send(from, to, msg string)            // deliver a message to the computer with that name
	Store(key, value string) bool         // keep a value that survives restarts; false when full
	Load(key string) string
	Beep(freq, seconds float64)
	Tune(speaker, notes string)    // play notes on the speaker piece with that name
	Radio(freq, msg string) string // broadcast on a radio in reach ("" = the nearest one's frequency); "" or why not
	Radios() []string              // the frequencies of the radios in reach, nearest first
	Ports() []uint16               // the channels wired to this computer, in the order they were wired
	Wired() []WiredPort            // the same channels, each with what kind of thing is on it
	// money: a computer handles the money of whoever last wrote its program
	Charge(who string, amount int64, what string) (id uint32, problem string) // ask a nearby player to pay
	ChargeState(id uint32) int                                                // 0 waiting, 1 paid, 2 refused
	Payout(who string, amount int64, what string) string                      // pay a nearby player; "" or why not
	Balance() int64
	Currency() string
	Closest() string                                    // name#tag of the nearest player within reach, or ""
	Module(name string) (string, bool)                  // the Lua source of a module on a disk nearby
	Animals() (count int, nearest float64, kind string) // wildlife within sensing range; nearest is -1 if none
	Weather() float64                                   // 0 calm .. 1 tempest: how hard the server is working
	Lure()                                              // draw land animals and fish towards the computer for a few seconds
	Scare()                                             // send them running
}

const (
	vmInboxMax = 32
	vmMsgMax   = 256
)

type vmMsg struct{ from, text string }

// GLine is one vector stroke on a computer's screen; coordinates are 0..255.
type GLine struct{ X1, Y1, X2, Y2, Color uint8 }

const vmMaxLines = 600 // strokes a screen keeps; drawing more drops the oldest

// Machine is a running program on a computer, whichever language it is in.
type Machine interface {
	Start()
	Kill()
	Done() bool
	Grant() // allow one more tick's worth of work
	Screen() (text string, gfx []GLine, changed bool)
	MarkDirty()
	Name() string
	Deliver(from, text string)
	Cols() int                       // how many characters wide its text screen is
	Key(who, name string, down bool) // a key pressed or let go at a terminal
	ReleaseKeys(who string)          // that player has left the keyboard
}

// console is what every running program has, in either language: a screen
// of text and vector strokes, a network name and an inbox.
type console struct {
	cols, rows int               // text screen size (0 = the usual 40 x 12)
	keyQ       []keyPress        // presses waiting for key()
	keysDown   map[string]string // key name -> who is holding it
	mu         sync.Mutex
	screen     []string
	gfx        []GLine
	color      uint8
	dirty      bool
	name       string
	inbox      []vmMsg
	from       string
}

// MarkDirty makes the next Screen() report a change (used after peeking).
func (vm *console) MarkDirty() {
	vm.mu.Lock()
	vm.dirty = true
	vm.mu.Unlock()
}

func (vm *console) clear() {
	vm.mu.Lock()
	vm.screen = nil
	vm.gfx = nil
	vm.dirty = true
	vm.mu.Unlock()
}

// stroke adds a vector line; coordinates are 0..100 across the screen.
func (vm *console) stroke(x1, y1, x2, y2 float64) {
	// a stroke wholly off one side of the screen is not kept
	if (x1 < 0 && x2 < 0) || (x1 > 100 && x2 > 100) || (y1 < 0 && y2 < 0) || (y1 > 100 && y2 > 100) {
		return
	}
	var c [4]uint8
	for i, v := range [4]float64{x1, y1, x2, y2} {
		v *= 2.55
		if !(v >= 0) {
			v = 0
		}
		c[i] = uint8(math.Min(255, math.Round(v)))
	}
	vm.mu.Lock()
	if len(vm.gfx) >= vmMaxLines {
		vm.gfx = vm.gfx[1:]
	}
	vm.gfx = append(vm.gfx, GLine{c[0], c[1], c[2], c[3], vm.color})
	vm.dirty = true
	vm.mu.Unlock()
}

// next takes the oldest message from the inbox.
func (vm *console) next() (text, from string, ok bool) {
	vm.mu.Lock()
	defer vm.mu.Unlock()
	if len(vm.inbox) == 0 {
		return "", "", false
	}
	m := vm.inbox[0]
	vm.inbox = vm.inbox[1:]
	vm.from = m.from
	return m.text, m.from, true
}

func (vm *console) waiting() int {
	vm.mu.Lock()
	defer vm.mu.Unlock()
	return len(vm.inbox)
}

// Name is the network name the program gave itself ("" if none).
func (vm *console) Name() string {
	vm.mu.Lock()
	defer vm.mu.Unlock()
	return vm.name
}

// Deliver queues a message for the program to read with recv(). When the
// inbox is full the oldest message is dropped.
func (vm *console) Deliver(from, text string) {
	if len(text) > vmMsgMax {
		text = text[:vmMsgMax]
	}
	vm.mu.Lock()
	if len(vm.inbox) >= vmInboxMax {
		vm.inbox = vm.inbox[1:]
	}
	vm.inbox = append(vm.inbox, vmMsg{from, text})
	vm.mu.Unlock()
}

func (vm *console) Screen() (string, []GLine, bool) {
	vm.mu.Lock()
	defer vm.mu.Unlock()
	d := vm.dirty
	vm.dirty = false
	return strings.Join(vm.screen, "\n"), append([]GLine(nil), vm.gfx...), d
}

func (vm *console) print(s string) {
	vm.mu.Lock()
	for _, line := range strings.Split(s, "\n") {
		r := []rune(line)
		for {
			n := len(r)
			if n > vm.width() {
				n = vm.width()
			}
			vm.screen = append(vm.screen, string(r[:n]))
			r = r[n:]
			if len(r) == 0 {
				break
			}
		}
	}
	if len(vm.screen) > vm.height() {
		vm.screen = vm.screen[len(vm.screen)-vm.height():]
	}
	vm.dirty = true
	vm.mu.Unlock()
}

// ---------- screen size and keyboard ----------

const (
	vmMaxCols = 80
	vmMaxRows = 30
	vmKeyQMax = 64
)

type keyPress struct{ name, who string }

func (vm *console) width() int {
	if vm.cols > 0 {
		return vm.cols
	}
	return vmScreenCols
}

func (vm *console) height() int {
	if vm.rows > 0 {
		return vm.rows
	}
	return vmScreenLines
}

// Cols is the width of the text screen, for whoever draws it.
func (vm *console) Cols() int {
	vm.mu.Lock()
	defer vm.mu.Unlock()
	return vm.width()
}

// resize changes the text screen's size and clears it.
func (vm *console) resize(cols, rows int) {
	vm.mu.Lock()
	vm.cols = min(max(cols, 20), vmMaxCols)
	vm.rows = min(max(rows, 4), vmMaxRows)
	vm.screen = nil
	vm.dirty = true
	vm.mu.Unlock()
}

// Key records a key going down or coming up at a terminal.
func (vm *console) Key(who, name string, down bool) {
	if name == "" || len(name) > 16 {
		return
	}
	vm.mu.Lock()
	defer vm.mu.Unlock()
	if vm.keysDown == nil {
		vm.keysDown = map[string]string{}
	}
	if !down {
		delete(vm.keysDown, name)
		return
	}
	if len(vm.keysDown) < 32 {
		vm.keysDown[name] = who
	}
	if len(vm.keyQ) >= vmKeyQMax {
		vm.keyQ = vm.keyQ[1:]
	}
	vm.keyQ = append(vm.keyQ, keyPress{name, who})
}

// ReleaseKeys lets go of everything one player was holding.
func (vm *console) ReleaseKeys(who string) {
	vm.mu.Lock()
	for name, holder := range vm.keysDown {
		if holder == who {
			delete(vm.keysDown, name)
		}
	}
	vm.mu.Unlock()
}

func (vm *console) nextKey() (keyPress, bool) {
	vm.mu.Lock()
	defer vm.mu.Unlock()
	if len(vm.keyQ) == 0 {
		return keyPress{}, false
	}
	k := vm.keyQ[0]
	vm.keyQ = vm.keyQ[1:]
	return k, true
}

func (vm *console) isDown(name string) bool {
	vm.mu.Lock()
	defer vm.mu.Unlock()
	_, down := vm.keysDown[name]
	return down
}
