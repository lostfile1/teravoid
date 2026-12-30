package main

// Lua on in-world computers.
//
// Players may write anything they like; the limits below only stop a program
// from hurting the server it runs on:
//
//   - work:    a budget of instructions per tick, topped up every tick. A
//              program that uses it up simply waits for the next tick, so an
//              endless loop is slow, not fatal. Big strings, pattern matching
//              and memory checks are paid for from the same budget.
//   - time:    a slice of real time per tick as well, for single steps that
//              are expensive.
//   - memory:  what the program can still reach is measured as it runs; past
//              its limit the program is stopped with a message on its screen.
//   - strings: no single string longer than luaMaxString.
//   - reach:   the whole Lua 5.1 language and its standard library, minus
//              what touches the machine the server runs on: no files, no
//              processes, no environment, no network, no modules from disk.
//   - cores:   only so many programs run at the same instant, leaving a
//              processor core for the world itself.

import (
	"context"
	"fmt"
	"math"
	"math/bits"
	"math/rand"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	lua "teravoid/server/internal/lua"
)

// Tunable from the command line (see main).
var (
	luaStepsPerTick       = 8000
	luaMemLimit     int64 = 4 << 20   // bytes one program may hold
	luaPoolLimit    int64 = 256 << 20 // bytes all Lua programs together may hold
)

const (
	luaMaxString  = 64 << 10
	luaMaxGap     = 65536
	luaMaxSource  = 16 << 10             // loadstring
	luaSlice      = 4 * time.Millisecond // real time a program may run per tick
	luaWalkEvery  = 20000                // instructions (or their worth) between memory checks
	luaBytesPer   = 64                   // bytes of new string per instruction of budget
	luaCallDepth  = 200
	luaThreadCost = 32 << 10 // bytes charged for making a coroutine
	luaStackSlots = 32768
)

var (
	luaPool   atomic.Int64 // measured bytes held by all Lua programs
	luaSlots  chan struct{}
	luaSetup  sync.Once
	luaClosed = func() chan struct{} { c := make(chan struct{}); close(c); return c }()
)

func luaInit() {
	luaSetup.Do(func() {
		lua.InstallGuard()
		n := runtime.NumCPU() - 1
		if n < 1 {
			n = 1
		}
		luaSlots = make(chan struct{}, n)
	})
}

// LuaVM is one running Lua program.
type LuaVM struct {
	console
	src    string             // the program's text, for explaining errors
	seen   map[uint16]float64 // event(): the value each wired channel had last time
	host   Host
	fn     *lua.LFunction
	L      *lua.LState
	rng    *rand.Rand
	resume chan struct{}
	kill   chan struct{}
	done   chan struct{}
	once   sync.Once
	killed atomic.Bool

	// Only touched by the program's own goroutine:
	budget     int
	sinceWalk  int
	sliceStart time.Time
	held       int64 // bytes last measured
	hasSlot    bool
	dead       string // why the program was stopped for good ("" while alive)
	stopped    bool   // stop() was called: end quietly
	pending    string // text written with io.write that has no line end yet
}

// luaStop is raised to end a program; it cannot be caught for long because
// every following instruction raises it again.
const luaStopMsg = "stopped"

// CompileLua checks the program and returns a machine ready to Start.
func CompileLua(src string, host Host) (*LuaVM, error) {
	luaInit()
	L := lua.NewState(lua.Options{
		SkipOpenLibs:        true,
		CallStackSize:       luaCallDepth,
		RegistrySize:        1024,
		RegistryGrowStep:    1024,
		RegistryMaxSize:     luaStackSlots,
		MinimizeStackMemory: true,
	})
	fn, err := L.Load(strings.NewReader(src), "program")
	if err != nil {
		L.Close()
		return nil, fmt.Errorf("%s", syntaxHint(src, luaErrText(err)))
	}
	vm := &LuaVM{host: host, fn: fn, L: L, budget: luaStepsPerTick, src: src,
		rng:    rand.New(rand.NewSource(time.Now().UnixNano())),
		resume: make(chan struct{}, 1), kill: make(chan struct{}), done: make(chan struct{})}
	vm.open()
	L.SetContext(&luaGuard{vm})
	return vm, nil
}

// checkLua says whether a program can be read at all (its syntax), without running it.
func checkLua(src string) error {
	luaInit()
	L := lua.NewState(lua.Options{SkipOpenLibs: true})
	defer L.Close()
	if _, err := L.Load(strings.NewReader(src), "program"); err != nil {
		return fmt.Errorf("%s", syntaxHint(src, luaErrText(err)))
	}
	return nil
}

var luaWhere = regexp.MustCompile(`^(program|<string>):(\d+): `)
var luaSyntaxAt = regexp.MustCompile(`[\w.<>-]+ line:(\d+)`)
var luaColumn = regexp.MustCompile(`line (\d+)\(column:(\d+)\)`)

// luaErrText makes an interpreter error short enough for a 40-column screen.
func luaErrText(err error) string {
	msg := err.Error()
	if e, ok := err.(*lua.ApiError); ok {
		if e.Cause != nil {
			msg = e.Cause.Error()
		} else if e.Object != nil {
			msg = e.Object.String()
		}
	}
	msg = strings.TrimSpace(msg)
	if i := strings.Index(msg, "\nstack traceback"); i >= 0 {
		msg = msg[:i]
	}
	msg = luaSyntaxAt.ReplaceAllString(msg, "line $1")
	msg = luaWhere.ReplaceAllString(msg, "line $2: ")
	msg = luaColumn.ReplaceAllString(msg, "line $1, column $2")
	msg = strings.Join(strings.Fields(msg), " ")
	if len(msg) > 200 {
		msg = msg[:200]
	}
	return msg
}

// luaDump writes a value the way a person would want to read it: tables
// with their contents, a few levels deep.
func luaDump(b *strings.Builder, v lua.LValue, depth int, seen map[*lua.LTable]bool) {
	if b.Len() > 2000 {
		return
	}
	t, ok := v.(*lua.LTable)
	if !ok {
		if s, isStr := v.(lua.LString); isStr {
			b.WriteString(strconv.Quote(string(s)))
		} else {
			b.WriteString(v.String())
		}
		return
	}
	if seen[t] {
		b.WriteString("{...itself...}")
		return
	}
	if depth >= 4 {
		b.WriteString("{...}")
		return
	}
	seen[t] = true
	defer delete(seen, t)
	b.WriteString("{")
	n, count := 0, 0
	for n < 100000 && t.RawGetInt(n+1) != lua.LNil { // the list part: 1, 2, 3... with no gaps
		n++
	}
	sep := func() {
		if count > 0 {
			b.WriteString(", ")
		}
		count++
	}
	for i := 1; i <= n && count < 50; i++ {
		sep()
		luaDump(b, t.RawGetInt(i), depth+1, seen)
	}
	var keys []lua.LValue
	t.ForEach(func(k, _ lua.LValue) {
		if num, isNum := k.(lua.LNumber); isNum && float64(num) == math.Floor(float64(num)) && num >= 1 && int(num) <= n {
			return
		}
		keys = append(keys, k)
	})
	sort.Slice(keys, func(i, j int) bool { return keys[i].String() < keys[j].String() })
	for _, k := range keys {
		if count >= 50 || b.Len() > 2000 {
			b.WriteString(", ...")
			break
		}
		sep()
		if s, isStr := k.(lua.LString); isStr && hintName.MatchString(string(s)) && hintName.FindString(string(s)) == string(s) {
			b.WriteString(string(s))
		} else {
			b.WriteString("[")
			luaDump(b, k, depth+1, seen)
			b.WriteString("]")
		}
		b.WriteString(" = ")
		luaDump(b, t.RawGet(k), depth+1, seen)
	}
	b.WriteString("}")
}

func (vm *LuaVM) Start() {
	go func() {
		defer close(vm.done)
		defer func() {
			if r := recover(); r != nil {
				vm.print(fmt.Sprint("! crashed: ", r))
			}
			luaPool.Add(-vm.held)
			vm.release()
			vm.L.Close()
		}()
		if !vm.acquire() {
			return
		}
		vm.sliceStart = time.Now()
		vm.L.Push(vm.fn)
		err := vm.L.PCall(0, 0, nil)
		if vm.pending != "" && !vm.killed.Load() {
			vm.print(vm.pending)
		}
		switch {
		case vm.killed.Load() || vm.stopped:
		case vm.dead != "":
			vm.print("! " + vm.dead)
		case err != nil:
			vm.print("! " + vm.explain(luaErrText(err)))
		}
	}()
}

func (vm *LuaVM) Kill() {
	vm.once.Do(func() {
		vm.killed.Store(true)
		close(vm.kill)
	})
}

func (vm *LuaVM) Done() bool {
	select {
	case <-vm.done:
		return true
	default:
		return false
	}
}

func (vm *LuaVM) Grant() {
	select {
	case vm.resume <- struct{}{}:
	default:
	}
}

func (vm *LuaVM) acquire() bool {
	select {
	case luaSlots <- struct{}{}:
		vm.hasSlot = true
		return true
	case <-vm.kill:
		return false
	}
}

func (vm *LuaVM) release() {
	if vm.hasSlot {
		vm.hasSlot = false
		<-luaSlots
	}
}

// waitTick gives up the processor until the next tick. False means the
// program has been killed.
func (vm *LuaVM) waitTick() bool {
	vm.release()
	select {
	case <-vm.resume:
	case <-vm.kill:
		return false
	}
	if !vm.acquire() {
		return false
	}
	vm.sliceStart = time.Now()
	return true
}

// pause waits until the budget is positive again.
func (vm *LuaVM) pause() {
	luaBusy.Add(1) // a whole tick's budget used: this is what "busy" means to the weather
	for {
		if !vm.waitTick() {
			return
		}
		vm.budget += luaStepsPerTick
		if vm.budget > luaStepsPerTick {
			vm.budget = luaStepsPerTick
		}
		if vm.budget > 0 {
			return
		}
	}
}

// measure checks how much the program is holding and stops it if that is
// too much. The check itself is paid for from the budget.
func (vm *LuaVM) measure() {
	vm.sinceWalk = 0
	size, nodes := lua.MemEstimate(vm.L)
	vm.budget -= nodes / 2
	total := luaPool.Add(size - vm.held)
	vm.held = size
	switch {
	case size > luaMemLimit:
		vm.dead = fmt.Sprintf("out of memory: a program may hold %.0f MB", float64(luaMemLimit)/(1<<20))
	case total > luaPoolLimit && size > 1<<20:
		vm.dead = "stopped: this server's Lua memory is full"
	}
}

// luaGuard is the context the interpreter consults before every instruction.
type luaGuard struct{ vm *LuaVM }

func (g *luaGuard) Deadline() (time.Time, bool) { return time.Time{}, false }
func (g *luaGuard) Value(any) any               { return nil }
func (g *luaGuard) Err() error                  { return context.Canceled }
func (g *luaGuard) MaxString() int              { return luaMaxString }
func (g *luaGuard) MaxGap() int                 { return luaMaxGap }

func (g *luaGuard) Done() <-chan struct{} {
	vm := g.vm
	if vm.dead != "" || vm.stopped || vm.killed.Load() {
		return luaClosed
	}
	vm.budget--
	vm.sinceWalk++
	if vm.sinceWalk >= luaWalkEvery {
		vm.measure()
		if vm.dead != "" {
			return luaClosed
		}
	}
	if vm.budget <= 0 || (vm.budget&15 == 0 && time.Since(vm.sliceStart) > luaSlice) {
		vm.pause()
		if vm.killed.Load() {
			return luaClosed
		}
	}
	return nil
}

func (g *luaGuard) Charge(L *lua.LState, n int) { g.vm.charge(n) }

// charge takes the cost of n bytes of new data from the budget.
func (vm *LuaVM) charge(n int) {
	if n <= 0 {
		return
	}
	vm.budget -= n / luaBytesPer
	vm.sinceWalk += n / (luaBytesPer / 2)
}

// check ends the call if the program has been stopped.
func (vm *LuaVM) check(L *lua.LState) {
	if vm.dead != "" || vm.stopped || vm.killed.Load() {
		L.RaiseError(luaStopMsg)
	}
}

// ---------- the library ----------

func (vm *LuaVM) open() {
	L := vm.L
	for _, lib := range []struct {
		name string
		fn   lua.LGFunction
	}{{lua.BaseLibName, lua.OpenBase}, {lua.TabLibName, lua.OpenTable}, {lua.StringLibName, lua.OpenString}, {lua.MathLibName, lua.OpenMath},
		{lua.CoroutineLibName, lua.OpenCoroutine}, {lua.OsLibName, lua.OpenOs}, {lua.DebugLibName, lua.OpenDebug}} {
		L.Push(L.NewFunction(lib.fn))
		L.Push(lua.LString(lib.name))
		L.Call(1, 0)
	}
	// Nothing that reaches outside the program: no files, no processes, no
	// environment. What is left of os and debug only looks at the clock and
	// at the program itself.
	for _, name := range []string{"dofile", "loadfile", "module", "newproxy", "_printregs", "channel"} {
		L.SetGlobal(name, lua.LNil)
	}
	keep := func(lib string, names ...string) {
		t, ok := L.GetGlobal(lib).(*lua.LTable)
		if !ok {
			return
		}
		var drop []string
		t.ForEach(func(k, _ lua.LValue) {
			name := k.String()
			for _, n := range names {
				if n == name {
					return
				}
			}
			drop = append(drop, name)
		})
		for _, name := range drop {
			t.RawSetString(name, lua.LNil)
		}
	}
	keep("os", "time", "clock", "date", "difftime")
	keep("debug", "traceback", "getinfo")
	set := func(name string, fn lua.LGFunction) { L.SetGlobal(name, L.NewFunction(fn)) }

	// Coroutines: each one is a little Lua thread of its own, so it is given
	// the same guard and its memory is paid for when it is made.
	co := L.GetGlobal("coroutine").(*lua.LTable)
	create := co.RawGetString("create").(*lua.LFunction).GFunction
	resume := co.RawGetString("resume").(*lua.LFunction)
	guarded := func(L *lua.LState) int {
		vm.charge(luaThreadCost)
		n := create(L)
		if th, ok := L.Get(-1).(*lua.LState); ok {
			th.SetContext(&luaGuard{vm})
		}
		return n
	}
	co.RawSetString("create", L.NewFunction(guarded))
	co.RawSetString("wrap", L.NewFunction(func(L *lua.LState) int {
		guarded(L)
		th := L.Get(-1)
		L.Pop(1)
		// The thread is kept as the function's upvalue, not in a Go variable,
		// so that the memory meter can see what the coroutine is holding.
		L.Push(L.NewClosure(func(L *lua.LState) int {
			n := L.GetTop()
			L.Push(resume)
			L.Push(L.Get(lua.UpvalueIndex(1)))
			for i := 1; i <= n; i++ {
				L.Push(L.Get(i))
			}
			L.Call(n+1, lua.MultRet)
			if L.Get(n+1) != lua.LTrue {
				L.Error(L.Get(n+2), 0) // the message already says where it happened
			}
			return L.GetTop() - n - 1
		}, th))
		return 1
	}))

	// require loads a module from a disk standing near the computer. As in
	// ordinary Lua the result is kept in package.loaded, so a module runs once.
	loaded := L.NewTable()
	pkg := L.NewTable()
	pkg.RawSetString("loaded", loaded)
	L.SetGlobal("package", pkg)
	loading := map[string]bool{}
	set("require", func(L *lua.LState) int {
		name := L.CheckString(1)
		if v := loaded.RawGetString(name); v != lua.LNil {
			L.Push(v)
			return 1
		}
		if loading[name] {
			L.RaiseError("modules require each other in a loop ('%s')", name)
		}
		vm.charge(4096)
		src, ok := vm.host.Module(name)
		if !ok {
			L.RaiseError("module '%s' not found: put a disk that starts with   -- module: %s   within 16 m of this computer", name, name)
		}
		vm.charge(len(src) * 64)
		fn, err := L.Load(strings.NewReader(src), name)
		if err != nil {
			L.RaiseError("in module '%s': %s", name, luaErrText(err))
		}
		loading[name] = true
		defer delete(loading, name)
		L.Push(fn)
		L.Push(lua.LString(name))
		L.Call(1, 1)
		v := L.Get(-1)
		L.Pop(1)
		if v == lua.LNil {
			v = lua.LTrue
		}
		loaded.RawSetString(name, v)
		L.Push(v)
		return 1
	})

	set("collectgarbage", func(L *lua.LState) int {
		if L.OptString(1, "collect") == "count" {
			vm.measure()
			L.Push(lua.LNumber(float64(vm.held) / 1024))
		} else {
			L.Push(lua.LNumber(0)) // memory is looked after for the program
		}
		return 1
	})

	// io.write: like print, but the line only ends where the text says so.
	iot := L.NewTable()
	iot.RawSetString("write", L.NewFunction(func(L *lua.LState) int {
		for i := 1; i <= L.GetTop(); i++ {
			vm.pending += L.ToStringMeta(L.Get(i)).String()
		}
		if len(vm.pending) > vmMaxStr*4 {
			vm.pending = vm.pending[len(vm.pending)-vmMaxStr*4:]
		}
		for {
			i := strings.IndexByte(vm.pending, '\n')
			if i < 0 {
				break
			}
			vm.charge(i * 8)
			vm.print(vm.pending[:i])
			vm.host.Print(vm.pending[:i])
			vm.pending = vm.pending[i+1:]
		}
		return 0
	}))
	L.SetGlobal("io", iot)

	text := func(L *lua.LState, i int) string { return L.ToStringMeta(L.CheckAny(i)).String() }
	num := func(L *lua.LState, i int) float64 {
		if b, ok := L.Get(i).(lua.LBool); ok {
			if b {
				return 1
			}
			return 0
		}
		return float64(L.CheckNumber(i))
	}

	set("print", func(L *lua.LState) int {
		parts := make([]string, L.GetTop())
		for i := range parts {
			parts[i] = L.ToStringMeta(L.Get(i + 1)).String()
		}
		line := vm.pending + strings.Join(parts, " ") // finishes a line begun with io.write
		vm.pending = ""
		if len(line) > vmMaxStr {
			line = line[:vmMaxStr]
		}
		vm.charge(len(line) * 8)
		vm.print(line)
		vm.host.Print(line)
		return 0
	})
	set("cls", func(L *lua.LState) int { vm.clear(); return 0 })
	set("line", func(L *lua.LState) int {
		vm.stroke(num(L, 1), num(L, 2), num(L, 3), num(L, 4))
		return 0
	})
	// color(n) picks one of the eight piece colours; color(r, g, b) with
	// each from 0 to 255, or color("#ff8800"), picks any of 64 colours.
	set("color", func(L *lua.LState) int {
		var c uint8
		switch {
		case L.GetTop() >= 3:
			c = rgbColour(num(L, 1), num(L, 2), num(L, 3))
		case L.Get(1).Type() == lua.LTString && strings.HasPrefix(L.Get(1).String(), "#"):
			hex := strings.TrimPrefix(L.Get(1).String(), "#")
			if len(hex) == 3 {
				hex = string([]byte{hex[0], hex[0], hex[1], hex[1], hex[2], hex[2]})
			}
			v, err := strconv.ParseUint(hex, 16, 32)
			if err != nil || len(hex) != 6 {
				L.RaiseError("color: write a colour as \"#rrggbb\" or \"#rgb\"")
			}
			c = rgbColour(float64(v>>16&255), float64(v>>8&255), float64(v&255))
		default:
			c = uint8(int(num(L, 1)) & 7)
		}
		vm.mu.Lock()
		vm.color = c
		vm.mu.Unlock()
		return 0
	})
	// Shapes, made of the same strokes as line().
	set("rect", func(L *lua.LState) int {
		x, y, w, h := num(L, 1), num(L, 2), num(L, 3), num(L, 4)
		vm.stroke(x, y, x+w, y)
		vm.stroke(x+w, y, x+w, y+h)
		vm.stroke(x+w, y+h, x, y+h)
		vm.stroke(x, y+h, x, y)
		return 0
	})
	set("circle", func(L *lua.LState) int {
		x, y, r := num(L, 1), num(L, 2), num(L, 3)
		sides := 16
		if r < 4 {
			sides = 8
		}
		// screens are wider than they are tall: 0.78 keeps circles round
		px, py := x+r*0.78, y
		for i := 1; i <= sides; i++ {
			a := 2 * math.Pi * float64(i) / float64(sides)
			nx, ny := x+math.Cos(a)*r*0.78, y+math.Sin(a)*r
			vm.stroke(px, py, nx, ny)
			px, py = nx, ny
		}
		return 0
	})
	set("plot", func(L *lua.LState) int {
		x, y := num(L, 1), num(L, 2)
		vm.stroke(x-0.4, y, x+0.4, y)
		return 0
	})
	// text(x, y, words, size) writes with strokes anywhere on the screen:
	// x, y is the top left, size the height of a letter (6 if left out).
	// It returns the x where the next letter would go.
	set("text", func(L *lua.LState) int {
		x, y := num(L, 1), num(L, 2)
		words := text(L, 3)
		size := float64(L.OptNumber(4, 6))
		if !(size >= 1) {
			size = 1
		}
		if size > 60 {
			size = 60
		}
		unit := size / 6
		wide := unit * 0.62 // letters are narrower than they are tall
		strokes := strokeText(words)
		vm.charge(len(strokes) * 64)
		for _, s := range strokes {
			vm.stroke(x+s[0]*wide, y+s[1]*unit, x+s[2]*wide, y+s[3]*unit)
		}
		n := len([]rune(words))
		if n > fontMaxText {
			n = fontMaxText
		}
		L.Push(lua.LNumber(x + float64(n*5)*wide))
		return 1
	})
	// screen(columns, rows) changes how much text the screen holds
	// (20 to 80 columns, 4 to 30 rows; 40 by 12 to begin with) and clears it.
	set("screen", func(L *lua.LState) int {
		vm.resize(int(num(L, 1)), int(num(L, 2)))
		vm.mu.Lock()
		vm.gfx = nil
		vm.mu.Unlock()
		return 0
	})
	// Keyboard: someone sitting at a terminal joined to this computer.
	// key() is the next key pressed and who pressed it, or nil.
	// keydown("left") is whether that key is being held right now.
	set("key", func(L *lua.LState) int {
		if k, ok := vm.nextKey(); ok {
			L.Push(lua.LString(k.name))
			L.Push(lua.LString(k.who))
			return 2
		}
		L.Push(lua.LNil)
		return 1
	})
	set("keydown", func(L *lua.LState) int {
		L.Push(lua.LBool(vm.isDown(strings.ToLower(text(L, 1)))))
		return 1
	})
	set("out", func(L *lua.LState) int {
		vm.host.Out(int(num(L, 1)), num(L, 2))
		return 0
	})
	set("signal", func(L *lua.LState) int {
		L.Push(lua.LNumber(vm.host.In(int(num(L, 1)))))
		return 1
	})
	set("say", func(L *lua.LState) int {
		s := text(L, 1)
		if len(s) > vmMaxStr {
			s = s[:vmMaxStr]
		}
		vm.charge(2048)
		vm.host.Say(s)
		return 0
	})
	set("sleep", func(L *lua.LState) int {
		sec := float64(L.OptNumber(1, 0))
		if math.IsNaN(sec) || sec < 0 {
			sec = 0
		}
		if sec > 3600 {
			sec = 3600
		}
		n := int(math.Ceil(sec * ticksPerSecond))
		if n < 1 {
			n = 1
		}
		for ; n > 0; n-- {
			if !vm.waitTick() {
				break
			}
		}
		vm.check(L)
		vm.budget = luaStepsPerTick
		return 0
	})
	set("stop", func(L *lua.LState) int {
		vm.stopped = true
		L.RaiseError(luaStopMsg)
		return 0
	})
	set("time", func(L *lua.LState) int { L.Push(lua.LNumber(vm.host.Now())); return 1 })
	set("players", func(L *lua.LState) int { L.Push(lua.LNumber(vm.host.Players())); return 1 })
	set("near", func(L *lua.LState) int { L.Push(lua.LNumber(vm.host.Nearest())); return 1 })
	set("name", func(L *lua.LState) int {
		n := strings.ToLower(strings.TrimSpace(text(L, 1)))
		if n == "" || len(n) > 24 {
			L.RaiseError("a name must be 1 to 24 characters")
		}
		vm.charge(1024)
		if !vm.host.SetName(vm, n) {
			L.RaiseError("another running computer is already called '%s'", n)
		}
		vm.mu.Lock()
		vm.name = n
		vm.mu.Unlock()
		return 0
	})
	set("send", func(L *lua.LState) int {
		to := strings.ToLower(strings.TrimSpace(text(L, 1)))
		msg := text(L, 2)
		if len(msg) > vmMsgMax {
			msg = msg[:vmMsgMax]
		}
		vm.charge(1024)
		vm.host.Send(vm.Name(), to, msg)
		return 0
	})
	// recv() returns the next message and who sent it, or nil. recv(seconds)
	// waits up to that long for one to arrive.
	set("recv", func(L *lua.LState) int {
		wait := float64(L.OptNumber(1, 0))
		if !(wait > 0) {
			wait = 0
		}
		if wait > 3600 {
			wait = 3600
		}
		for n := int(math.Ceil(wait * ticksPerSecond)); ; n-- {
			if msg, from, ok := vm.next(); ok {
				L.Push(lua.LString(msg))
				L.Push(lua.LString(from))
				return 2
			}
			if n <= 0 {
				break
			}
			if !vm.waitTick() {
				vm.check(L)
			}
			vm.budget = luaStepsPerTick
		}
		L.Push(lua.LNil)
		return 1
	})
	set("waiting", func(L *lua.LState) int { L.Push(lua.LNumber(vm.waiting())); return 1 })
	set("store", func(L *lua.LState) int {
		k := text(L, 1)
		if k == "" || len(k) > 32 {
			L.RaiseError("a storage key must be 1 to 32 characters")
		}
		v := ""
		if L.Get(2) != lua.LNil {
			v = text(L, 2)
		}
		if len(v) > vmMaxStr {
			L.RaiseError("a stored value can be at most %d characters", vmMaxStr)
		}
		vm.charge(4096)
		if !vm.host.Store(k, v) {
			L.RaiseError("this computer's storage is full (64 keys)")
		}
		return 0
	})
	set("fetch", func(L *lua.LState) int {
		vm.charge(1024)
		if v := vm.host.Load(text(L, 1)); v != "" {
			L.Push(lua.LString(v))
		} else {
			L.Push(lua.LNil)
		}
		return 1
	})
	// ports() lists the channels wired to this computer, in the order the
	// wires were made, so a program need not know the numbers.
	// wired() lists what is wired to this computer, in order: each entry has
	// a channel and a kind ("switch", "lamp", "door", ...).
	// port("switch") is the channel of the first switch wired here, or nil;
	// port("lamp", 2) the second lamp.
	set("wired", func(L *lua.LState) int {
		vm.charge(4096)
		t := L.NewTable()
		for _, w := range vm.host.Wired() {
			e := L.NewTable()
			e.RawSetString("channel", lua.LNumber(w.Ch))
			e.RawSetString("kind", lua.LString(w.Kind))
			t.Append(e)
		}
		L.Push(t)
		return 1
	})
	set("port", func(L *lua.LState) int {
		vm.charge(4096)
		kind := strings.ToLower(strings.TrimSpace(text(L, 1)))
		nth := int(L.OptNumber(2, 1))
		for _, w := range vm.host.Wired() {
			if kind == "" || strings.Contains(strings.ToLower(w.Kind), kind) {
				if nth--; nth <= 0 {
					L.Push(lua.LNumber(w.Ch))
					return 1
				}
			}
		}
		L.Push(lua.LNil)
		return 1
	})
	// wait(channel) sleeps until that channel changes and gives its new value.
	// wait() sleeps until anything wired to this computer changes and gives
	// the channel and its new value. A second number is the longest to wait,
	// in seconds; when that passes the answer is nil.
	set("wait", func(L *lua.LState) int {
		var chans []int
		one := L.Get(1) != lua.LNil
		if one {
			chans = []int{int(num(L, 1))}
		} else {
			for _, ch := range vm.host.Ports() {
				chans = append(chans, int(ch))
			}
		}
		limit := float64(L.OptNumber(2, 3600))
		if !(limit > 0) {
			limit = 0
		}
		if limit > 3600 {
			limit = 3600
		}
		was := make([]float64, len(chans))
		for i, ch := range chans {
			was[i] = vm.host.In(ch)
		}
		for n := int(math.Ceil(limit * ticksPerSecond)); n > 0; n-- {
			if !vm.waitTick() {
				vm.check(L)
			}
			vm.budget = luaStepsPerTick
			for i, ch := range chans {
				if now := vm.host.In(ch); now != was[i] {
					if !one {
						L.Push(lua.LNumber(ch))
					}
					L.Push(lua.LNumber(now))
					if one {
						return 1
					}
					return 2
				}
			}
		}
		L.Push(lua.LNil)
		return 1
	})
	// event() sleeps until something happens and says what:
	//   "signal", channel, value   something wired here changed
	//   "message", text, from      a message arrived (what recv() gives)
	//   "key", name, who           a key was pressed at a terminal
	// A number is the longest to wait, in seconds; then the answer is nil.
	// Nothing is missed between calls: changes wait their turn.
	set("event", func(L *lua.LState) int {
		limit := float64(L.OptNumber(1, 3600))
		if !(limit > 0) {
			limit = 0
		}
		if limit > 3600 {
			limit = 3600
		}
		for n := int(math.Ceil(limit * ticksPerSecond)); ; n-- {
			if k, ok := vm.nextKey(); ok {
				L.Push(lua.LString("key"))
				L.Push(lua.LString(k.name))
				L.Push(lua.LString(k.who))
				return 3
			}
			if msg, from, ok := vm.next(); ok {
				L.Push(lua.LString("message"))
				L.Push(lua.LString(msg))
				L.Push(lua.LString(from))
				return 3
			}
			first := vm.seen == nil
			if first {
				vm.seen = map[uint16]float64{}
			}
			for _, ch := range vm.host.Ports() {
				now := vm.host.In(int(ch))
				was, known := vm.seen[ch]
				vm.seen[ch] = now
				if known && now != was {
					L.Push(lua.LString("signal"))
					L.Push(lua.LNumber(ch))
					L.Push(lua.LNumber(now))
					return 3
				}
			}
			if n <= 0 {
				break
			}
			if !vm.waitTick() {
				vm.check(L)
			}
			vm.budget = luaStepsPerTick
		}
		L.Push(lua.LNil)
		return 1
	})
	// ---- money ----
	// who() is the name#tag of the nearest player, if one is close; nil otherwise.
	set("who", func(L *lua.LState) int {
		if name := vm.host.Closest(); name != "" {
			L.Push(lua.LString(name))
		} else {
			L.Push(lua.LNil)
		}
		return 1
	})
	// charge(player, amount, what for) asks a nearby player to pay whoever
	// wrote this program. The player sees the request and types /accept or
	// /decline; this waits for their answer (up to half a minute) and gives
	// true if they paid, or false and why not.
	set("charge", func(L *lua.LState) int {
		id, problem := vm.host.Charge(text(L, 1), int64(num(L, 2)), L.OptString(3, ""))
		if problem != "" {
			L.Push(lua.LFalse)
			L.Push(lua.LString(problem))
			return 2
		}
		for n := (ecoAskSeconds + 5) * ticksPerSecond; n > 0; n-- {
			if !vm.waitTick() {
				vm.check(L)
			}
			vm.budget = luaStepsPerTick
			if n%4 != 0 { // look five times a second
				continue
			}
			switch vm.host.ChargeState(id) {
			case 1:
				L.Push(lua.LTrue)
				return 1
			case 2:
				L.Push(lua.LFalse)
				L.Push(lua.LString("they did not pay"))
				return 2
			}
		}
		L.Push(lua.LFalse)
		L.Push(lua.LString("they did not answer"))
		return 2
	})
	// payout(player, amount, what for) pays a nearby player from the money of
	// whoever wrote this program: true, or false and why not.
	set("payout", func(L *lua.LState) int {
		vm.charge(2048)
		if problem := vm.host.Payout(text(L, 1), int64(num(L, 2)), L.OptString(3, "")); problem != "" {
			L.Push(lua.LFalse)
			L.Push(lua.LString(problem))
			return 2
		}
		L.Push(lua.LTrue)
		return 1
	})
	// balance() is the money of whoever wrote this program; currency() what the money is called.
	set("balance", func(L *lua.LState) int {
		L.Push(lua.LNumber(vm.host.Balance()))
		return 1
	})
	set("currency", func(L *lua.LState) int {
		L.Push(lua.LString(vm.host.Currency()))
		return 1
	})
	// dump(value) is a value as readable text: tables show what is in them.
	set("dump", func(L *lua.LState) int {
		var b strings.Builder
		luaDump(&b, L.Get(1), 0, map[*lua.LTable]bool{})
		vm.charge(b.Len() * 2)
		L.Push(lua.LString(b.String()))
		return 1
	})
	set("ports", func(L *lua.LState) int {
		vm.charge(1024)
		t := L.NewTable()
		for _, ch := range vm.host.Ports() {
			t.Append(lua.LNumber(ch))
		}
		L.Push(t)
		return 1
	})
	// Wildlife. creatures() is how many animals are within 24 m; creature()
	// is the distance to the nearest one and what it is ("bird", "fish" or
	// "critter"), or nil. lure() draws critters and fish to the computer
	// for ten seconds; scare() sends them running.
	set("creatures", func(L *lua.LState) int {
		vm.charge(2048)
		n, _, _ := vm.host.Animals()
		L.Push(lua.LNumber(n))
		return 1
	})
	set("creature", func(L *lua.LState) int {
		vm.charge(2048)
		_, d, kind := vm.host.Animals()
		if d < 0 {
			L.Push(lua.LNil)
			return 1
		}
		L.Push(lua.LNumber(d))
		L.Push(lua.LString(kind))
		return 2
	})
	// weather() is how hard the server is working, 0 (calm) to 1 (tempest),
	// and the word for it: "calm", "breezy", "stormy" or "tempest".
	set("weather", func(L *lua.LState) int {
		vm.charge(1024)
		level := vm.host.Weather()
		L.Push(lua.LNumber(math.Round(level*100) / 100))
		L.Push(lua.LString(weatherName(level)))
		return 2
	})
	set("lure", func(L *lua.LState) int { vm.charge(2048); vm.host.Lure(); return 0 })
	set("scare", func(L *lua.LState) int { vm.charge(2048); vm.host.Scare(); return 0 })
	set("beep", func(L *lua.LState) int {
		vm.host.Beep(num(L, 1), float64(L.OptNumber(2, 0.15)))
		return 0
	})
	// radio(text) broadcasts on the nearest radio's frequency; radio(text, "name")
	// on that one. Every computer near a radio tuned to it gets the text from
	// recv() or event(), with "radio:name" as the sender. true, or false and why not.
	set("radio", func(L *lua.LState) int {
		vm.charge(2048)
		if problem := vm.host.Radio(L.OptString(2, ""), text(L, 1)); problem != "" {
			L.Push(lua.LFalse)
			L.Push(lua.LString(problem))
			return 2
		}
		L.Push(lua.LTrue)
		return 1
	})
	// radios() lists the frequencies in reach, nearest radio first.
	set("radios", func(L *lua.LState) int {
		vm.charge(2048)
		t := L.NewTable()
		for _, f := range vm.host.Radios() {
			t.Append(lua.LString(f))
		}
		L.Push(t)
		return 1
	})
	set("tune", func(L *lua.LState) int {
		vm.charge(1024)
		vm.host.Tune(strings.ToLower(strings.TrimSpace(text(L, 1))), text(L, 2))
		return 0
	})

	// Compiling more Lua at run time is fine, within a size.
	loadstring := func(L *lua.LState) int {
		src := L.CheckString(1)
		if len(src) > luaMaxSource {
			L.RaiseError("loadstring: at most %d bytes of source", luaMaxSource)
		}
		vm.charge(len(src) * 64)
		fn, err := L.Load(strings.NewReader(src), L.OptString(2, "<string>"))
		if err != nil {
			L.Push(lua.LNil)
			L.Push(lua.LString(luaErrText(err)))
			return 2
		}
		L.Push(fn)
		return 1
	}
	set("loadstring", loadstring)
	// load takes the source as text, or as a function that hands it over in pieces.
	set("load", func(L *lua.LState) int {
		if fn, ok := L.Get(1).(*lua.LFunction); ok {
			var src strings.Builder
			for {
				L.Push(fn)
				L.Call(0, 1)
				piece, ok := L.Get(-1).(lua.LString)
				L.Pop(1)
				if !ok || piece == "" {
					break
				}
				if src.Len()+len(piece) > luaMaxSource {
					L.RaiseError("load: at most %d bytes of source", luaMaxSource)
				}
				src.WriteString(string(piece))
			}
			name := L.OptString(2, "<string>")
			L.SetTop(0)
			L.Push(lua.LString(src.String()))
			L.Push(lua.LString(name))
		}
		return loadstring(L)
	})

	rawset := L.GetGlobal("rawset").(*lua.LFunction).GFunction
	set("rawset", func(L *lua.LState) int {
		if k, ok := L.Get(2).(lua.LNumber); ok {
			lua.CheckGap(L, &luaGuard{vm}, L.CheckTable(1), k)
		}
		return rawset(L)
	})

	// ----- string -----
	str := L.GetGlobal("string").(*lua.LTable)
	charged := func(fn lua.LGFunction) lua.LGFunction {
		return func(L *lua.LState) int {
			n := fn(L)
			for i := 1; i <= n; i++ {
				if s, ok := L.Get(-i).(lua.LString); ok {
					vm.charge(len(s))
				}
			}
			return n
		}
	}
	if f, ok := str.RawGetString("sub").(*lua.LFunction); ok {
		sub := f.GFunction
		// A copy, so that keeping a small piece does not keep the whole string alive.
		str.RawSetString("sub", L.NewFunction(func(L *lua.LState) int {
			n := sub(L)
			if piece, ok := L.Get(-1).(lua.LString); ok && n == 1 {
				L.Pop(1)
				L.Push(lua.LString(strings.Clone(string(piece))))
			}
			return n
		}))
	}
	for _, name := range []string{"sub", "upper", "lower", "reverse", "char", "byte", "len"} {
		if f, ok := str.RawGetString(name).(*lua.LFunction); ok {
			str.RawSetString(name, L.NewFunction(charged(f.GFunction)))
		}
	}
	steps := func(n int) { vm.charge(n * luaBytesPer / 8) } // eight matcher steps cost one instruction
	str.RawSetString("find", L.NewFunction(func(L *lua.LState) int { return patFind(L, true, steps) }))
	str.RawSetString("match", L.NewFunction(func(L *lua.LState) int { return patFind(L, false, steps) }))
	gmatch := L.NewFunction(func(L *lua.LState) int { return patGmatch(L, steps) })
	str.RawSetString("gmatch", gmatch)
	str.RawSetString("gfind", gmatch)
	str.RawSetString("gsub", L.NewFunction(func(L *lua.LState) int { return patGsub(L, luaMaxString, steps) }))
	str.RawSetString("rep", L.NewFunction(func(L *lua.LState) int {
		s := L.CheckString(1)
		n := L.CheckInt(2)
		if n <= 0 || s == "" {
			L.Push(lua.LString(""))
			return 1
		}
		if n > luaMaxString || len(s)*n > luaMaxString {
			L.RaiseError("string too long (the limit is %d bytes)", luaMaxString)
		}
		vm.charge(len(s) * n)
		L.Push(lua.LString(strings.Repeat(s, n)))
		return 1
	}))
	format := str.RawGetString("format").(*lua.LFunction).GFunction
	str.RawSetString("format", L.NewFunction(func(L *lua.LState) int {
		f := L.CheckString(1)
		if luaWideFormat.MatchString(f) {
			L.RaiseError("format: widths and precisions can be at most 99")
		}
		total := len(f)
		for i := 2; i <= L.GetTop(); i++ {
			if s, ok := L.Get(i).(lua.LString); ok {
				total += len(s)
			} else {
				total += 400
			}
		}
		if total > luaMaxString {
			L.RaiseError("string too long (the limit is %d bytes)", luaMaxString)
		}
		vm.charge(total)
		return format(L)
	}))

	// ----- table -----
	tab := L.GetGlobal("table").(*lua.LTable)
	concat := tab.RawGetString("concat").(*lua.LFunction).GFunction
	tab.RawSetString("concat", L.NewFunction(func(L *lua.LState) int {
		t := L.CheckTable(1)
		sep := L.OptString(2, "")
		i, j := L.OptInt(3, 1), L.OptInt(4, t.Len())
		if j-i > luaMaxString {
			L.RaiseError("string too long (the limit is %d bytes)", luaMaxString)
		}
		total := 0
		for k := i; k <= j; k++ {
			if s, ok := t.RawGetInt(k).(lua.LString); ok {
				total += len(s)
			} else {
				total += 32
			}
			total += len(sep)
			if total > luaMaxString {
				L.RaiseError("string too long (the limit is %d bytes)", luaMaxString)
			}
		}
		vm.charge(total)
		return concat(L)
	}))
	sort := tab.RawGetString("sort").(*lua.LFunction).GFunction
	tab.RawSetString("sort", L.NewFunction(func(L *lua.LState) int {
		n := L.CheckTable(1).ArraySize()
		vm.charge(n * bits.Len(uint(n)) * 8)
		return sort(L)
	}))
	insert := tab.RawGetString("insert").(*lua.LFunction).GFunction
	tab.RawSetString("insert", L.NewFunction(func(L *lua.LState) int {
		t := L.CheckTable(1)
		if L.GetTop() >= 3 {
			pos := L.CheckInt(2)
			lua.CheckGap(L, &luaGuard{vm}, t, lua.LNumber(pos))
			if size := t.ArraySize(); pos >= 1 && pos <= size {
				vm.charge((size - pos) * 16) // everything after it moves up
			}
		}
		return insert(L)
	}))
	remove := tab.RawGetString("remove").(*lua.LFunction).GFunction
	tab.RawSetString("remove", L.NewFunction(func(L *lua.LState) int {
		t := L.CheckTable(1)
		if L.GetTop() >= 2 {
			if size, pos := t.ArraySize(), L.CheckInt(2); pos >= 1 && pos <= size {
				vm.charge((size - pos) * 16)
			}
		}
		return remove(L)
	}))
	if f, ok := tab.RawGetString("maxn").(*lua.LFunction); ok {
		maxn := f.GFunction
		tab.RawSetString("maxn", L.NewFunction(func(L *lua.LState) int {
			vm.charge(L.CheckTable(1).ArraySize() * 8)
			return maxn(L)
		}))
	}

	// ----- math: random numbers of the program's own -----
	mt := L.GetGlobal("math").(*lua.LTable)
	mt.RawSetString("randomseed", L.NewFunction(func(L *lua.LState) int {
		vm.rng = rand.New(rand.NewSource(int64(L.CheckNumber(1))))
		return 0
	}))
	mt.RawSetString("random", L.NewFunction(func(L *lua.LState) int {
		switch L.GetTop() {
		case 0:
			L.Push(lua.LNumber(vm.rng.Float64()))
		case 1:
			hi := int64(L.CheckNumber(1))
			if hi < 1 {
				L.ArgError(1, "interval is empty")
			}
			L.Push(lua.LNumber(vm.rng.Int63n(hi) + 1))
		default:
			lo, hi := int64(L.CheckNumber(1)), int64(L.CheckNumber(2))
			if hi < lo || hi-lo < 0 || hi-lo == math.MaxInt64 {
				L.ArgError(2, "interval is empty")
			}
			L.Push(lua.LNumber(lo + vm.rng.Int63n(hi-lo+1)))
		}
		return 1
	}))
}

// rgbColour packs a colour into one byte: 64 + two bits each of red, green
// and blue (bytes below 64 are the eight piece colours).
func rgbColour(r, g, b float64) uint8 {
	two := func(v float64) uint8 {
		if !(v > 0) {
			return 0
		}
		return uint8(math.Min(3, math.Round(v/85)))
	}
	return 64 + two(r)<<4 + two(g)<<2 + two(b)
}

var luaWideFormat = regexp.MustCompile(`%[^a-zA-Z%]*(\d{3,}|\*)`)

// NewMachine compiles a program for a computer or a mod.
func NewMachine(src string, host Host) (Machine, error) {
	return CompileLua(src, host)
}
