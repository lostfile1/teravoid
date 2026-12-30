package main

import (
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type testHost struct {
	mu   sync.Mutex
	ch   map[int]float64
	said []string
}

func (h *testHost) set(c int, v float64) {
	h.mu.Lock()
	h.ch[c] = v
	h.mu.Unlock()
}

func (h *testHost) In(c int) float64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.ch[c]
}
func (h *testHost) Out(c int, v float64)              { h.set(c, v) }
func (h *testHost) Say(t string)                      { h.said = append(h.said, t) }
func (h *testHost) Now() float64                      { return 0 }
func (h *testHost) Print(string)                      {}
func (h *testHost) Players() float64                  { return 2 }
func (h *testHost) Nearest() float64                  { return 5 }
func (h *testHost) SetName(vm Machine, n string) bool { return n != "taken" }
func (h *testHost) Store(k, v string) bool            { h.said = append(h.said, "store:"+k+"="+v); return true }
func (h *testHost) Load(k string) string              { return "L" + k }
func (h *testHost) Beep(f, sec float64)               { h.set(999, f+sec) }
func (h *testHost) Tune(sp, notes string)             { h.said = append(h.said, "tune:"+sp+"="+notes) }
func (h *testHost) Radios() []string                  { return []string{"market", "42"} }
func (h *testHost) Radio(freq, msg string) string {
	if freq == "nowhere" {
		return "no radio here is tuned to nowhere"
	}
	h.said = append(h.said, "radio:"+freq+"="+msg)
	return ""
}
func (h *testHost) Ports() []uint16    { return []uint16{1000, 7} }
func (h *testHost) Wired() []WiredPort { return []WiredPort{{1000, "switch"}, {7, "lamp"}} }

// money, as a test double: charges are answered by channel 9000 (1 pays, 2 refuses)
func (h *testHost) Charge(who string, amount int64, what string) (uint32, string) {
	if who == "nobody#000000" {
		return 0, "nobody called " + who + " is close enough"
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.said = append(h.said, fmt.Sprintf("charge %s %d %s", who, amount, what))
	h.ch[9000] = 0 // each request starts unanswered
	return 7, ""
}
func (h *testHost) ChargeState(id uint32) int { return int(h.In(9000)) }
func (h *testHost) Payout(who string, amount int64, what string) string {
	if amount > 500 {
		return "not enough money"
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.said = append(h.said, fmt.Sprintf("payout %s %d %s", who, amount, what))
	return ""
}
func (h *testHost) Balance() int64                  { return 1234 }
func (h *testHost) Currency() string                { return "credits" }
func (h *testHost) Closest() string                 { return "kat#ababab" }
func (h *testHost) Animals() (int, float64, string) { return 3, 4.5, "critter" }
func (h *testHost) Lure()                           { h.said = append(h.said, "lure") }
func (h *testHost) Weather() float64                { return 0.5 }
func (h *testHost) Scare()                          { h.said = append(h.said, "scare") }
func (h *testHost) Module(name string) (string, bool) {
	src, ok := map[string]string{
		"lib":  "-- module: lib\nlocal M = {loads = (loads or 0) + 1}\nloads = M.loads\nfunction M.double(x) return x * 2 end\nreturn M",
		"bad":  "-- module: bad\nlocal x = = 1",
		"a":    "-- module: a\nreturn require('b')",
		"b":    "-- module: b\nreturn require('a')",
		"side": "-- module: side\nshared = 5",
		"boom": "-- module: boom\nerror('kaput')",
		"spin": "-- module: spin\nwhile true do end",
	}[name]
	return src, ok
}
func (h *testHost) Send(from, to, msg string) { h.said = append(h.said, from+">"+to+":"+msg) }

// runLua starts a program and grants it ticks (much faster than the real
// 20 a second) until it ends or max has passed.
func runLua(t *testing.T, src string, max time.Duration) (*LuaVM, *testHost, string) {
	t.Helper()
	h := &testHost{ch: map[int]float64{}}
	vm, err := CompileLua(src, h)
	if err != nil {
		t.Fatalf("compile: %v\n%s", err, src)
	}
	vm.Start()
	deadline := time.Now().Add(max)
	for !vm.Done() && time.Now().Before(deadline) {
		vm.Grant()
		time.Sleep(200 * time.Microsecond)
	}
	scr, _, _ := vm.Screen()
	return vm, h, scr
}

// flat undoes the screen's 40-column wrapping.
func flat(scr string) string { return strings.ReplaceAll(scr, "\n", "") }

func mustKill(t *testing.T, vm *LuaVM) {
	t.Helper()
	vm.Kill()
	select {
	case <-vm.done:
	case <-time.After(2 * time.Second):
		t.Fatal("kill did not stop the program")
	}
}

// expect runs a program that must finish and print exactly want.
func expect(t *testing.T, src, want string) {
	t.Helper()
	vm, _, scr := runLua(t, src, 5*time.Second)
	if !vm.Done() {
		mustKill(t, vm)
		t.Fatalf("did not finish:\n%s", src)
	}
	if scr != want {
		t.Fatalf("program:\n%s\ngot  %q\nwant %q", src, scr, want)
	}
}

func TestLuaBasics(t *testing.T) {
	expect(t, `print("hi", 1+2, #"abc")`, "hi 3 3")
	expect(t, `local t = {} for i = 1, 10 do t[#t+1] = i * i end print(table.concat(t, ","))`, "1,4,9,16,25,36,49,64,81,100")
	expect(t, `local function fib(n) if n < 2 then return n end return fib(n-1) + fib(n-2) end print(fib(20))`, "6765")
	expect(t, `print(string.format("%5.2f|%d|%s", 3.14159, 42, "x"))`, " 3.14|42|x")
	expect(t, `print(pcall(error, "boom", 0))`, "false boom")
	expect(t, `print(type(loadstring), loadstring("return 6*7")())`, "function 42")
	expect(t, `local s = setmetatable({}, {__index = function(_, k) return k .. "!" end}) print(s.hey)`, "hey!")
	expect(t, `print(math.floor(3.7), math.max(1, 9, 4), math.random(5, 5))`, "3 9 5")
	expect(t, `math.randomseed(7) local a = math.random(1000) math.randomseed(7) print(a == math.random(1000))`, "true")
	expect(t, `print(select("#", unpack({1, 2, 3})))`, "3")
	expect(t, `print(("x"):rep(3), ("abc"):upper(), ("abc"):sub(2), ("abc"):byte(1))`, "xxx ABC bc 97")
	expect(t, `local t = {5, 2, 9, 1} table.sort(t) table.insert(t, 1, 0) print(table.concat(t, " "), table.remove(t))`, "0 1 2 5 9 9")
	expect(t, `local t = {} t[1e9] = "far" print(t[1e9], #t)`, "far 0")
	expect(t, `print("a") stop() print("b")`, "a")
	expect(t, `local p = ports() print(#p, p[1], p[2])`, "2 1000 7")
	expect(t, `lure() scare() print(creatures(), creature())`, "3 4.5 critter")
	expect(t, `print(weather())`, "0.5 stormy")
}

// Bigger screens, more colours, shapes, stroke text and the keyboard.
func TestLuaScreens(t *testing.T) {
	gfx := func(src string) (*LuaVM, []GLine, string) {
		vm, _, scr := runLua(t, src, 5*time.Second)
		_, g, _ := vm.Screen()
		return vm, g, scr
	}
	// colours: the eight piece colours, or any of 64 by parts or by hex
	_, g, _ := gfx(`color(3) line(0,0,1,1) color(255, 0, 0) line(0,0,1,1) color("#00ff00") line(0,0,1,1) color("#00f") line(0,0,1,1) color(255,255,255) line(0,0,1,1) color(0,0,0) line(0,0,1,1)`)
	want := []uint8{3, 64 + 3<<4, 64 + 3<<2, 64 + 3, 127, 64}
	for i, w := range want {
		if g[i].Color != w {
			t.Fatalf("colour %d is %d, want %d", i, g[i].Color, w)
		}
	}
	if _, _, scr := gfx(`color("#nope")`); !strings.Contains(flat(scr), "#rrggbb") {
		t.Fatalf("bad hex colour: %q", scr)
	}
	// shapes
	if _, g, _ := gfx(`rect(10, 20, 30, 40)`); len(g) != 4 || g[0] != (GLine{26, 51, 102, 51, 0}) || g[2] != (GLine{102, 153, 26, 153, 0}) {
		t.Fatalf("rect: %v", g)
	}
	if _, g, _ := gfx(`circle(50, 50, 20) circle(50, 50, 2)`); len(g) != 24 || g[0].X1 != g[15].X2 || g[0].Y1 != g[15].Y2 {
		t.Fatalf("circle: %d strokes", len(g))
	}
	// stroke text: every glyph in the table draws inside its cell, and text() says where it ended
	for r, glyph := range strokeFont {
		for _, s := range strokeText(string(r)) {
			for _, v := range []float64{s[0], s[2]} {
				if v < 0 || v > 4 {
					t.Fatalf("glyph %q (%s) leaves its cell sideways", r, glyph)
				}
			}
			for _, v := range []float64{s[1], s[3]} {
				if v < 0 || v > 6 {
					t.Fatalf("glyph %q (%s) leaves its cell up or down", r, glyph)
				}
			}
		}
		if len(strokeText(string(r))) == 0 {
			t.Fatalf("glyph %q draws nothing", r)
		}
	}
	if len(strokeText("ab")) != len(strokeText("AB")) || len(strokeText("  ")) != 0 || len(strokeText("\u00e9")) != 4 {
		t.Fatal("lower case, spaces or unknown letters")
	}
	vm, g, scr := gfx(`local x = text(10, 10, "HI 42", 12) print(x)`)
	if len(g) != len(strokeText("HI 42")) || scr != "41" {
		t.Fatalf("text: %d strokes, ended at %q", len(g), scr)
	}
	_ = vm
	// more strokes than before, and the oldest go first when it is full
	if _, g, _ := gfx(`for i = 1, 700 do line(0, i % 100, 100, i % 100) end`); len(g) != vmMaxLines || vmMaxLines < 500 {
		t.Fatalf("%d strokes kept", len(g))
	}
	// a bigger text screen
	vm, _, scr = gfx(`screen(60, 20) for i = 1, 25 do print(("x"):rep(70) .. i) end`)
	lines := strings.Split(scr, "\n")
	if vm.Cols() != 60 || len(lines) != 20 || len(lines[0]) > 60 {
		t.Fatalf("screen(60, 20): %d columns, %d lines, first is %d long", vm.Cols(), len(lines), len(lines[0]))
	}
	if vm, _, _ := gfx(`screen(500, 1)`); vm.Cols() != vmMaxCols {
		t.Fatal("screen size not limited")
	}
	if vm, _, _ := gfx(`print("x")`); vm.Cols() != 40 {
		t.Fatal("the usual screen is 40 wide")
	}

	// keyboard
	h := &testHost{ch: map[int]float64{}}
	k, err := CompileLua(`while true do
  local name, who = key()
  if name then print(name, who, keydown("left"), keydown("up")) end
  if name == "q" then break end
  sleep(0.01)
end`, h)
	if err != nil {
		t.Fatal(err)
	}
	k.Start()
	k.Key("kat#abc", "left", true)
	k.Key("kat#abc", "up", true)
	k.Key("kat#abc", "up", false)
	k.Key("bob#def", "space", true)
	k.ReleaseKeys("kat#abc")
	k.Key("kat#abc", "q", true)
	for i := 0; i < 2000 && !k.Done(); i++ {
		k.Grant()
		time.Sleep(200 * time.Microsecond)
	}
	out, _, _ := k.Screen()
	if !k.Done() || !strings.HasPrefix(out, "left kat#abc ") || !strings.Contains(out, "space bob#def false false") || !strings.HasSuffix(out, "q kat#abc false false") {
		mustKill(t, k)
		t.Fatalf("keyboard: %q", out)
	}
	// held keys: down until let go, and never more than the queue holds
	k2, _ := CompileLua(`sleep(100)`, h)
	k2.Key("a", "left", true)
	if !k2.isDown("left") {
		t.Fatal("key not down")
	}
	k2.Key("a", "left", false)
	if k2.isDown("left") {
		t.Fatal("key still down")
	}
	for i := 0; i < 500; i++ {
		k2.Key("a", fmt.Sprint("k", i), true)
	}
	if len(k2.keyQ) != vmKeyQMax || len(k2.keysDown) > 32 {
		t.Fatalf("keyboard buffers: %d queued, %d down", len(k2.keyQ), len(k2.keysDown))
	}
	k2.L.Close()
}

// The standard library a Lua programmer expects is there.
func TestLuaStandard(t *testing.T) {
	expect(t, `local co = coroutine.create(function(a) local b = coroutine.yield(a + 1) return b * 2 end)
print(coroutine.resume(co, 1)) print(coroutine.resume(co, 10)) print(coroutine.status(co), coroutine.resume(co))`,
		"true 2\ntrue 20\ndead false can not resume a dead thread")
	expect(t, `local gen = coroutine.wrap(function() for i = 1, 3 do coroutine.yield(i) end end)
local s = 0 for v in gen do s = s + v end print(s)`, "6")
	expect(t, `local f = coroutine.wrap(function() error("oops", 0) end) print(pcall(f))`, "false oops")
	expect(t, `local co = coroutine.wrap(function() sleep(0.01) coroutine.yield("slept") end) print(co())`, "slept")
	expect(t, `print(type(os.time()), type(os.clock()), os.date("%Y", 86400 * 400), os.difftime(5, 2))`, "number number 1971 3")
	expect(t, `print(load("return 1 + 1")()) local parts = {"return ", "40 ", "+ 2"} local i = 0
print(load(function() i = i + 1 return parts[i] end)())`, "2\n42")
	expect(t, `print(type(collectgarbage("count")), collectgarbage())`, "number 0")
	expect(t, `io.write("a", 1, "b\nc") io.write("d\n") io.write("tail")`, "a1b\ncd\ntail")
	expect(t, `print(type(debug.traceback()), select("#", string.byte("abc", 1, -1)))`, "string 3")
	expect(t, `for i = 1, 3 do if i == 2 then goto skip end io.write(i, " ") ::skip:: end print()`, "1 3 ")
	expect(t, `local t = setmetatable({}, {__call = function(self, x) return x * 2 end, __index = function(_, k) return k end})
print(t(21), t.name, rawget(t, "name"), next({}), tostring(nil), tonumber("0x10"), math.pi > 3)`, "42 name nil nil nil 16 true")
}

// require() loads modules from disks (the test host's Module).
func TestLuaRequire(t *testing.T) {
	expect(t, `local lib = require("lib") print(lib.double(21), require("lib") == lib, loads, package.loaded.lib == lib)`, "42 true 1 true")
	expect(t, `print(require("side"), shared)`, "true 5")
	expect(t, `require("lib") package.loaded.lib = nil require("lib") require("lib") print(loads)`, "2")
	for src, want := range map[string]string{
		`require("nope")`: "module 'nope' not found",
		`require("bad")`:  "in module 'bad': line 2",
		`require("a")`:    "in a loop",
		`require("boom")`: "kaput",
		`print(pcall(require, "boom")) print(type(require("lib")))`: "table",
	} {
		vm, _, scr := runLua(t, src, 5*time.Second)
		if !vm.Done() || !strings.Contains(flat(scr), want) {
			mustKill(t, vm)
			t.Fatalf("%s\nscreen %q, wanted %q", src, scr, want)
		}
	}
	// a module that never returns is budgeted and killable like anything else
	vm, _, _ := runLua(t, `require("spin")`, 100*time.Millisecond)
	if vm.Done() {
		t.Fatal("endless module ended")
	}
	mustKill(t, vm)
}

// Loops that the stock interpreter miscompiled (see internal/lua/README.md).
func TestLuaLoopFixes(t *testing.T) {
	expect(t, `local n = 0 for i = 1, 3 do for k in pairs({1, 2}) do break end n = n + 1 end print(n)`, "3")
	expect(t, `local n = 0 for i = 1, 3 do for k in pairs({1, 2}) do n = n + 1 break end end print(n)`, "3")
	expect(t, `local function f() return "ab" end local n = 0 for c in (f() .. "c"):gmatch(".") do n = n + 1 end print(n)`, "3")
	expect(t, `local s, n = "ab", 0 for c in (s:upper() .. s):gmatch(".") do n = n + 1 end print(n)`, "4")
	expect(t, `local n = 0 for line in (("a\nb"):upper() .. "\n"):gmatch("(.-)\n") do n = n + #line end print(n)`, "2")
	expect(t, `local t = {} for i = 1, 3 do for w in (("r"):rep(6) .. #t):gmatch("r") do t[#t + 1] = w break end end print(#t)`, "3")
	expect(t, `local n = 0 for i, v in ipairs({10, 20, 30}) do if v == 20 then break end n = n + v end print(n)`, "10")
	expect(t, `local n = 0 for k, v in pairs({a = 1, b = 2}) do n = n + v end print(n)`, "3")
}

func TestLuaPatterns(t *testing.T) {
	for _, c := range [][2]string{
		{`print(string.find("hello world", "wor"))`, "7 9"},
		{`print(string.find("hello world", "o", 6))`, "8 8"},
		{`print(string.find("a.b", ".", 1, true))`, "2 2"},
		{`print(string.find("hello", "l+"))`, "3 4"},
		{`print(string.find("hello", "xyz"))`, "nil"},
		{`print(string.find("key = value", "(%w+)%s*=%s*(%w+)"))`, "1 11 key value"},
		{`print(string.match("2026-12-20", "(%d+)-(%d+)-(%d+)"))`, "2026 12 20"},
		{`print(string.match("  trim me  ", "^%s*(.-)%s*$"))`, "trim me"},
		{`print(string.match("hello", "()ll()"))`, "3 5"},
		{`print(string.match("x = (a (b) c) y", "%b()"))`, "(a (b) c)"},
		{`print(string.match("THE (quick) fox", "%f[%a]%a+%f[%A]"))`, "THE"},
		{`print(string.match("abcabc", "(abc)%1"))`, "abc"},
		{`print(string.match("hello", "^h.l?l?o$"))`, "hello"},
		{`print(string.match("[tag]", "%[(.-)%]"))`, "tag"},
		{`print(string.match("a1b22c333", "%a%d+", -4))`, "c333"},
		{`print(string.match("price: 42", "[^%d]+"))`, "price: "},
		{`print(string.match("x-y_z", "[%w_-]+"))`, "x-y_z"},
		{`print(string.match("AbC", "%u%l%u"))`, "AbC"},
		{`print(string.match("abc", "b*"))`, ""},
		{`print(string.gsub("hello world", "o", "0"))`, "hell0 w0rld 2"},
		{`print(string.gsub("hello world", "(%w+)", "<%1>"))`, "<hello> <world> 2"},
		{`print(string.gsub("hello", "", "-"))`, "-h-e-l-l-o- 6"},
		{`print(string.gsub("abc", "%w", "%0%0"))`, "aabbcc 3"},
		{`print(string.gsub("hello world", "%w+", string.upper, 1))`, "HELLO world 1"},
		{`print(string.gsub("$name is $age", "%$(%w+)", {name = "kat", age = 3}))`, "kat is 3 2"},
		{`print(string.gsub("abc", "b", function() return nil end))`, "abc 1"},
		{`print(string.gsub("  x  ", "^%s+", ""))`, "x   1"},
		{`print(string.gsub("50%", "%%", " percent"))`, "50 percent 1"},
		{`local n = 0 for w in string.gmatch("one two  three", "%a+") do n = n + #w end print(n)`, "11"},
		{`local t = {} for k, v in string.gmatch("a=1, b=2", "(%w+)=(%w+)") do t[#t+1] = k .. v end print(table.concat(t))`, "a1b2"},
		{`local n = 0 for _ in ("abc"):gmatch("") do n = n + 1 end print(n)`, "4"},
		{`print(select(2, pcall(string.find, "x", "[a")):sub(-13))`, "(missing ']')"},
		{`print(select(2, pcall(string.find, "x", "%")):sub(-15))`, "(ends with '%')"},
		{`print(select(2, pcall(string.gsub, "x", "x", "%2")):sub(-13))`, "capture index"},
		{`print(select(2, pcall(string.find, "x", "(x")):sub(-18))`, "unfinished capture"},
	} {
		expect(t, c[0], c[1])
	}
}

func TestLuaHost(t *testing.T) {
	vm, h, scr := runLua(t, `
out(3, 7)
out(4, true)
print(signal(3) + signal(4), players(), near(), time())
say("hello")
name("alpha")
send("beta", "ping")
store("score", 12)
print(fetch("score"), waiting(), recv())
beep(440, 0.5)
tune("spk", "c d e")
color(2) line(0, 0, 100, 50) 
sleep(0.05)
print("end")`, 5*time.Second)
	if !vm.Done() || scr != "8 2 5 0\nLscore 0 nil\nend" {
		t.Fatalf("screen %q", scr)
	}
	want := "hello|alpha>beta:ping|store:score=12|tune:spk=c d e"
	if got := strings.Join(h.said, "|"); got != want {
		t.Fatalf("host saw %q", got)
	}
	if vm.Name() != "alpha" || h.ch[999] != 440.5 {
		t.Fatalf("name %q beep %v", vm.Name(), h.ch[999])
	}
	if _, g, _ := vm.Screen(); len(g) != 1 || g[0] != (GLine{0, 0, 255, 127, 2}) {
		t.Fatalf("gfx %v", g)
	}

	// messages: recv() with a wait returns as soon as one arrives
	hh := &testHost{ch: map[int]float64{}}
	m, err := CompileLua(`local msg, from = recv(30) print(msg, from) print(recv())`, hh)
	if err != nil {
		t.Fatal(err)
	}
	m.Start()
	for i := 0; i < 20; i++ {
		m.Grant()
		time.Sleep(time.Millisecond)
	}
	if m.Done() {
		t.Fatal("recv(30) did not wait")
	}
	m.Deliver("beta", "pong")
	for i := 0; i < 200 && !m.Done(); i++ {
		m.Grant()
		time.Sleep(time.Millisecond)
	}
	if scr, _, _ := m.Screen(); scr != "pong beta\nnil" {
		t.Fatalf("screen %q", scr)
	}
}

func TestLuaSandbox(t *testing.T) {
	expect(t, `print(dofile, loadfile, module, newproxy, package.path, package.loadlib) print(io.open, io.read, io.popen, io.lines)`,
		"nil nil nil nil nil nil\nnil nil nil nil")
	expect(t, `print(os.exit, os.execute, os.getenv, os.remove, os.rename, os.tmpname, os.setenv, os.setlocale)`,
		"nil nil nil nil nil nil nil nil")
	expect(t, `print(debug.getlocal, debug.setlocal, debug.setupvalue, debug.getupvalue, debug.setmetatable, debug.setfenv)`,
		"nil nil nil nil nil nil")
	// One program changing the string library must not change another's.
	expect(t, `string.upper = function() return "hacked" end getmetatable("").__index.len = nil print(("a"):upper())`, "hacked")
	expect(t, `print(("a"):upper(), ("abc"):len())`, "A 3")
	_, _, scr := runLua(t, `local x = nil + 1`, time.Second)
	if !strings.Contains(scr, "line 1") || !strings.Contains(flat(scr), "between nil and number") {
		t.Fatalf("error text %q", scr)
	}
	if _, err := CompileLua("print('a'\nprint(", &testHost{}); err == nil || !strings.Contains(err.Error(), "line") {
		t.Fatalf("syntax error text: %v", err)
	}
}

// Each of these must end in an ordinary error the program could catch,
// quickly, without the server noticing.
func TestLuaRefusals(t *testing.T) {
	for _, c := range [][2]string{
		{`local s = "x" while true do s = s .. s end`, "string too long"},
		{`print(("x"):rep(1e9))`, "string too long"},
		{`print(("x"):rep(70000))`, "string too long"},
		{`local s = ("x"):rep(60000) print(#string.format("%s%s", s, s))`, "string too long"},
		{`print(string.format("%99999999d", 1))`, "at most 99"},
		{`print(string.format("%*d", 99999999, 1))`, "at most 99"},
		{`local t = {} for i = 1, 100 do t[i] = ("x"):rep(1000) end print(#table.concat(t))`, "string too long"},
		{`print(#string.gsub(("x"):rep(1000), "x", ("y"):rep(1000)))`, "too long"},
		{`local t = {} t[50000000] = 1`, "too far past the end"},
		{`local t = {} rawset(t, 50000000, 1)`, "too far past the end"},
		{`local t = {} table.insert(t, 50000000, 1)`, "too far past the end"},
		{`print(unpack({}, 1, 1e8))`, "overflow"},
		{`local function f() return 1 + f() end f()`, "overflow"},
		{`local t = setmetatable({}, {__index = function(t, k) return t[k] end}) print(t.x)`, "overflow"},
		{`local t = {} setmetatable(t, {__index = t}) print(t.x)`, "too many recursions"},
		{`local t = setmetatable({}, {__tostring = function(s) return tostring(s) end}) print(t)`, "overflow"},
		{`string.find(("a"):rep(60) .. "b", ("a-"):rep(30) .. "c")`, "took too long"},
		{`string.find(("a"):rep(5000), "(a*)*b")`, "too"},
		{`string.match(("("):rep(5000), ("%("):rep(5000) .. "x")`, "too"},
		{`string.gsub(("a"):rep(3000), ("a?"):rep(100) .. ("a"):rep(100) .. "b", "")`, "too"},
		{`loadstring(("x"):rep(20000))`, "at most"},
		{`name(("n"):rep(50))`, "1 to 24"},
		{`store("k", ("v"):rep(5000))`, "at most"},
	} {
		start := time.Now()
		vm, _, scr := runLua(t, c[0], 20*time.Second)
		if !vm.Done() {
			mustKill(t, vm)
			t.Fatalf("still running: %s", c[0])
		}
		if !strings.Contains(flat(scr), c[1]) {
			t.Fatalf("%s\nscreen %q, wanted %q", c[0], scr, c[1])
		}
		if d := time.Since(start); d > 10*time.Second {
			t.Fatalf("%s took %v", c[0], d)
		}
	}
	// ... and catching the error leaves the program running normally.
	expect(t, `local ok = pcall(function() local s = "x" while true do s = s .. s end end) print(ok, 1 + 1)`, "false 2")
}

// Source that nests very deeply must not overflow the interpreter's own stack.
func TestLuaDeepSource(t *testing.T) {
	for _, src := range []string{
		"x = " + strings.Repeat("(", 4000) + "1" + strings.Repeat(")", 4000),
		"x = " + strings.Repeat("{", 4000) + strings.Repeat("}", 4000),
		strings.Repeat("do ", 1100) + strings.Repeat("end ", 1100),
		"x = " + strings.Repeat("-", 8000) + "1",
		"x = 1" + strings.Repeat(" .. 1", 1600),
		"x = " + strings.Repeat("f(", 2700) + strings.Repeat(")", 2700),
	} {
		if len(src) > vmMaxSource+16 {
			t.Fatalf("test source too long (%d)", len(src))
		}
		if vm, err := CompileLua(src, &testHost{ch: map[int]float64{}}); err == nil {
			vm.Start()
			for i := 0; i < 2000 && !vm.Done(); i++ {
				vm.Grant()
				time.Sleep(100 * time.Microsecond)
			}
			mustKill(t, vm)
		}
	}
	expect(t, `local f = loadstring("x = " .. ("("):rep(7000) .. "1" .. (")"):rep(7000)) f() print(x)`, "1")
}

func heapMB() float64 {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return float64(m.HeapAlloc) / (1 << 20)
}

// Programs that try to eat memory are stopped, and the server's memory
// stays near the limit while they try.
func TestLuaMemoryBombs(t *testing.T) {
	for _, src := range []string{
		`local t = {} local i = 0 while true do i = i + 1 t[i] = i end`,
		`local t = {} while true do t[#t + 1] = ("x"):rep(60000) .. #t end`,
		`local t = {} while true do t[#t + 1] = {} end`,
		`local t = {} while true do local n = #t t[n + 1] = function() return n end end`,
		`local t = {} local i = 0 while true do i = i + 1 t["k" .. i] = i end`,
		`local t = {} while true do t = {t, t} end`,
		`local t = {} while true do pcall(function() while true do t[#t + 1] = ("y"):rep(50000) .. #t end end) end`,
		`local s = ("z"):rep(60000) local t = {} while true do t[#t + 1] = s:sub(1, 59000 + #t % 1000) end`,
		`local t = {} local i = 0 while true do i = i + 60000 t[i] = 1 end`,
		`local t = {} while true do local co = coroutine.create(function() coroutine.yield() end) coroutine.resume(co) t[#t + 1] = co end`,
		`local t = {} while true do t[#t + 1] = coroutine.wrap(function() local big = ("c"):rep(60000) .. #t coroutine.yield() end) t[#t]() end`,
		`local function deeper() coroutine.wrap(deeper)() end deeper()`,
		`local t = {} while true do t[#t + 1] = (("g"):rep(60000) .. #t):gmatch(".") end`,
	} {
		runtime.GC()
		before := heapMB()
		var peak atomic.Int64
		stop := make(chan struct{})
		go func() {
			for {
				select {
				case <-stop:
					return
				case <-time.After(2 * time.Millisecond):
					if h := int64(heapMB()); h > peak.Load() {
						peak.Store(h)
					}
				}
			}
		}()
		vm, _, scr := runLua(t, src, 60*time.Second)
		close(stop)
		if !vm.Done() {
			mustKill(t, vm)
			t.Fatalf("not stopped: %s", src)
		}
		if !strings.Contains(scr, "out of memory") && !strings.Contains(flat(scr), "overflow") {
			t.Fatalf("%s\nscreen %q", src, scr)
		}
		grew := float64(peak.Load()) - before
		t.Logf("heap grew %3.0f MB at most: %s", grew, src)
		if grew > 40 {
			t.Fatalf("heap grew %.0f MB (limit is %d MB): %s", grew, luaMemLimit>>20, src)
		}
	}
	if luaPool.Load() != 0 {
		t.Fatalf("pool not returned: %d", luaPool.Load())
	}
}

// Keeping one character of a big string must not keep the big string.
func TestLuaNoPinning(t *testing.T) {
	for _, src := range []string{
		`local t = {} while true do t[#t + 1] = (("p"):rep(60000) .. #t):sub(1, 1) end`,
		`local t = {} while true do t[#t + 1] = (("q"):rep(60000) .. #t):match("^.") end`,
		`local t = {} while true do for w in (("r"):rep(60000) .. #t):gmatch("r") do t[#t + 1] = w break end end`,
	} {
		runtime.GC()
		before := heapMB()
		vm, _, scr := runLua(t, src, 2*time.Second)
		if vm.Done() {
			t.Fatalf("ended (%q): %s", scr, src)
		}
		grew := heapMB() - before
		mustKill(t, vm)
		if grew > 20 {
			t.Fatalf("heap grew %.0f MB: %s", grew, src)
		}
	}
}

// Endless loops only ever get their budget, and can always be stopped.
func TestLuaBudgetAndKill(t *testing.T) {
	h := &testHost{ch: map[int]float64{}}
	vm, err := CompileLua(`local i = 0 while true do i = i + 1 out(1, i) end`, h)
	if err != nil {
		t.Fatal(err)
	}
	vm.Start()
	time.Sleep(50 * time.Millisecond) // no grants: only the first budget may be spent
	mustKill(t, vm)
	if n := h.ch[1]; n < 100 || n > float64(luaStepsPerTick) {
		t.Fatalf("ran %v loops on one budget of %d", n, luaStepsPerTick)
	}

	for _, src := range []string{
		`while true do end`,
		`while true do pcall(function() while true do end end) end`,
		`local function f() return pcall(f) end while true do f() end`,
		`while true do pcall(sleep, 1000) end`,
		`while true do pcall(recv, 1000) end`,
		`while true do print(("x"):rep(1000)) say("spam") end`,
		`local t = {} for i = 1, 30000 do t[i] = i end while true do table.insert(t, 1, 0) table.remove(t, 1) end`,
		`local t = {} for i = 1, 30000 do t[i] = -i end while true do table.sort(t) end`,
		`local s = ("a"):rep(60000) while true do local _ = s .. "b" == s .. "c" end`,
		`local s = ("ab"):rep(30000) while true do s:find("b+a+c") end`,
		`while true do xpcall(function() error("x") end, function() while true do end end) end`,
		`coroutine.wrap(function() while true do end end)()`,
		`local co = coroutine.create(function() while true do pcall(function() while true do end end) end end) coroutine.resume(co)`,
		`while true do coroutine.wrap(function() coroutine.yield() end)() end`,
		`local co = coroutine.wrap(function() while true do sleep(1000) end end) co()`,
		`sleep(1000)`,
	} {
		vm, _, scr := runLua(t, src, 150*time.Millisecond)
		if vm.Done() {
			t.Fatalf("ended by itself (%q): %s", scr, src)
		}
		mustKill(t, vm)
	}
}

// Many hostile programs at once: the rest of the server keeps its pace.
func TestLuaManyAtOnce(t *testing.T) {
	var vms []*LuaVM
	srcs := []string{
		`while true do end`,
		`local t = {} for i = 1, 20000 do t[i] = i end while true do table.insert(t, 1, 0) table.remove(t, 1) end`,
		`local s = ("a"):rep(60000) while true do local _ = (s .. "b"):find("a+c") end`,
		`local t = {} while true do t[#t + 1] = ("x"):rep(1000) if #t > 2000 then t = {} end end`,
	}
	for i := 0; i < 64; i++ {
		vm, err := CompileLua(srcs[i%len(srcs)], &testHost{ch: map[int]float64{}})
		if err != nil {
			t.Fatal(err)
		}
		vm.Start()
		vms = append(vms, vm)
	}
	worst := time.Duration(0)
	next := time.Now()
	for tick := 0; tick < 40; tick++ { // two seconds of real ticks
		next = next.Add(50 * time.Millisecond)
		for _, vm := range vms {
			vm.Grant()
		}
		time.Sleep(time.Until(next))
		if late := time.Since(next); late > worst {
			worst = late
		}
	}
	t.Logf("64 hostile programs: worst tick was %v late, heap %.0f MB", worst, heapMB())
	for _, vm := range vms {
		vm.Kill()
	}
	for _, vm := range vms {
		mustKill(t, vm)
	}
	if worst > 40*time.Millisecond {
		t.Fatalf("ticks fell behind by %v", worst)
	}
}

func TestLuaOnly(t *testing.T) {
	h := &testHost{ch: map[int]float64{}}
	if _, err := NewMachine("local x = = 1", h); err == nil || !strings.Contains(err.Error(), "line 1") {
		t.Errorf("syntax error text: %v", err)
	}
	m, err := NewMachine("print('hi')", h)
	if err != nil {
		t.Fatal(err)
	}
	m.Kill()
}

// Errors say what a person needs to fix them.
func TestLuaErrorHints(t *testing.T) {
	run := map[string][]string{
		"sya('hello')":                                       {"line 1", "nothing called 'sya'", "did you mean say?"},
		"local x = 1\nprnt(x)":                               {"line 2", "nothing called 'prnt'", "did you mean print?"},
		"slep(1)":                                            {"did you mean sleep?"},
		"zzzzqqqq(1)":                                        {"nothing called 'zzzzqqqq'", "check its spelling"},
		"string.uper('x')":                                   {"string has no function called 'uper'", "did you mean string.upper?"},
		"math.flor(2.5)":                                     {"did you mean math.floor?"},
		"local t = {}\nt.go()":                               {"line 2", "used like a function but is not one"},
		"local t = nil\nprint(t.x)":                          {"line 2", "before the dot or [ ] has no value"},
		"print(config.name)":                                 {"'config' has no value"},
		"local sw = ports()[9]\nprint(signal(sw))":           {"line 2", "is the wire there?"},
		"out(port('piston'), 1)":                             {"is the wire there?"},
		"local total = 5\nprint(totl + 1)":                   {"line 2", "'totl' has no value", "did you mean total?"},
		"print(1 + nothing_here)":                            {"'nothing_here' has no value"},
		"local a\nprint(a + 1)":                              {"cannot add something that has no value"},
		"local a\nprint('n: ' .. a)":                         {"cannot join with .. something that has no value"},
		"if scor < 3 then end":                               {"'scor' has no value"},
		"local function f() return f() + 1 end f()":          {"keeps calling itself"},
		"error('my own error')":                              {"line 1: my own error"},
		"error({code = 1})":                                  {"raised an error with a table"},
		"sleep('soon')":                                      {"number expected, got string"},
		"-- sya is fine in a comment\nprint('sya(') prnt(1)": {"nothing called 'prnt'"},
	}
	for src, want := range run {
		_, _, scr := runLua(t, src, 2*time.Second)
		got := flat(scr)
		if !strings.Contains(got, "! ") {
			t.Errorf("%q: no error: %q", src, got)
		}
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("%q\n   says %q\n   lacks %q", src, got, w)
			}
		}
	}
	// a name the program gives a value to itself is never called a misspelling
	_, _, scr := runLua(t, "local t = {}\nfunction helper() return nil end\nprint(helper().x)", 2*time.Second)
	if got := flat(scr); strings.Contains(got, "has no value -") || !strings.Contains(got, "line 3") {
		t.Errorf("own names: %q", got)
	}

	compile := map[string][]string{
		"while true do\n  print(1)\n":                         {"line 1", "this 'while' is never closed", "'end' is missing"},
		"function f()\n  if x then\n    print(1)\n  end\n":    {"line 1", "this 'function' is never closed"},
		"for i = 1, 3 do\n  if i > 1 then\n    print(i)\nend": {"line 1", "this 'for' is never closed"},
		"repeat\n  print(1)\n":                                {"line 1", "this 'repeat' is never closed", "'until' is missing"},
		"if a then\n while b do\n  print(1)\n":                {"line 2", "this 'while' is never closed", "and 1 more before it"},
		"print('unfinished\nprint(2)":                         {"line 1", "missing its closing quote mark"},
		"print(1)\nprint(\"two)\nprint(3)":                    {"line 2", "missing its closing quote mark"},
		"if x = 1 then end":                                   {"line 1", "to compare two things write =="},
		"while n = 0 do end":                                  {"write =="},
		"print(1)\nend":                                       {"line 2", "closes nothing"},
		"if x then\n  print(1)\nend\nend\nprint(2)":           {"line 4", "closes nothing"},
		"x = 1 +": {"line 1", "stops in the middle of something"},
		"x = = 2": {"line 1, column 5 near '='"},
		"-- while in a comment\nlocal s = 'if then'\nfor i = 1, 2 do print(i)": {"line 3", "this 'for' is never closed"},
		"local s = [[\n while do if\n]]\nwhile true do":                        {"line 4", "this 'while' is never closed"},
	}
	for src, want := range compile {
		_, err := CompileLua(src, &testHost{ch: map[int]float64{}})
		if err == nil {
			t.Errorf("%q compiled", src)
			continue
		}
		for _, w := range want {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("%q\n   says %q\n   lacks %q", src, err.Error(), w)
			}
		}
	}
	// the block walker itself
	for src, want := range map[string]int{
		"if a then b() end":                      0,
		"while x do for i=1,2 do end end":        0,
		"repeat f() until x":                     0,
		"do local a end":                         0,
		"function f() return function() end end": 0,
		"for k in pairs(t) do if k then end end": 0,
		"local s = 'end end end' -- end":         0,
		"if a then":                              1,
		"while a do if b then":                   2,
		"function f() for i=1,2 do repeat":       3,
	} {
		open, extra := luaBlocks(src)
		if len(open) != want || extra != 0 {
			t.Errorf("luaBlocks(%q) = %d open, extra %d", src, len(open), extra)
		}
	}
	if d := editDistance("slep", "sleep"); d != 1 {
		t.Fatal("edit distance", d)
	}
	if d := editDistance("pritn", "print"); d != 1 {
		t.Fatal("swapped letters", d)
	}
}

// wait(), event(), port(), wired() and dump().
func TestLuaWaitAndEvents(t *testing.T) {
	start := func(src string) (*LuaVM, *testHost) {
		h := &testHost{ch: map[int]float64{}}
		vm, err := CompileLua(src, h)
		if err != nil {
			t.Fatalf("compile: %v", err)
		}
		vm.Start()
		return vm, h
	}
	ticks := func(vm *LuaVM, n int) {
		for i := 0; i < n && !vm.Done(); i++ {
			vm.Grant()
			time.Sleep(300 * time.Microsecond)
		}
	}
	screen := func(vm *LuaVM) string { s, _, _ := vm.Screen(); return s }
	finish := func(vm *LuaVM) string {
		for i := 0; i < 20000 && !vm.Done(); i++ {
			vm.Grant()
			time.Sleep(100 * time.Microsecond)
		}
		if !vm.Done() {
			mustKill(t, vm)
			t.Fatalf("still running: %q", screen(vm))
		}
		return screen(vm)
	}

	// wait(channel): nothing until the channel changes, then its new value
	vm, h := start(`print("a") local v = wait(1000) print("b", v) v = wait(1000) print("c", v)`)
	ticks(vm, 50)
	if got := screen(vm); got != "a" {
		t.Fatalf("wait returned early: %q", got)
	}
	h.set(1000, 1)
	ticks(vm, 50)
	if got := screen(vm); got != "a\nb 1" {
		t.Fatalf("after the first change: %q", got)
	}
	h.set(1000, 0)
	if got := finish(vm); got != "a\nb 1\nc 0" {
		t.Fatalf("after the second change: %q", got)
	}
	// a time limit gives nil; other channels do not wake it
	vm, h = start(`print(wait(1000, 0.2)) print(wait(1000, 0)) print("end")`)
	h.set(7, 5)
	if got := finish(vm); got != "nil\nnil\nend" {
		t.Fatalf("wait with a limit: %q", got)
	}
	// wait(): anything wired, and it says which
	vm, h = start(`local ch, v = wait() print(ch, v) ch, v = wait(nil, 5) print(ch, v)`)
	ticks(vm, 30)
	h.set(7, 3)
	ticks(vm, 60)
	h.set(1000, 1)
	if got := finish(vm); got != "7 3\n1000 1" {
		t.Fatalf("wait(): %q", got)
	}
	// a program in wait() can still be stopped
	vm, _ = start(`wait(1000)`)
	ticks(vm, 20)
	mustKill(t, vm)

	// event(): signals, messages and keys through one door, nothing lost between calls
	vm, h = start(`
local log = {}
while #log < 5 do
  local what, a, b = event(5)
  log[#log + 1] = tostring(what) .. ":" .. tostring(a) .. ":" .. tostring(b)
  if what == "signal" then sleep(0.3) end   -- busy for a while: things happen meanwhile
end
print(table.concat(log, " "))
print(event(0.1))`)
	ticks(vm, 30)
	h.set(1000, 1)
	ticks(vm, 20) // the program is now in its sleep
	vm.Deliver("radio", "ping")
	vm.Key("kat#abc", "space", true)
	h.set(7, 2)
	h.set(1000, 0) // and this one flips while nobody is looking
	got := finish(vm)
	for _, want := range []string{"signal:1000:1", "key:space:kat#abc", "message:ping:radio", "signal:7:2", "signal:1000:0"} {
		if !strings.Contains(flat(got), want) {
			t.Fatalf("event() missed %s: %q", want, got)
		}
	}
	if !strings.HasSuffix(got, "nil") {
		t.Fatalf("event() with nothing to report: %q", got)
	}

	// what is wired, and finding a thing by its kind
	_, _, scr := runLua(t, `
local w = wired()
print(#w, w[1].channel, w[1].kind, w[2].channel, w[2].kind)
print(port("switch"), port("lamp"), port("LAMP"), port("door"), port("lamp", 2), port(""))`, 2*time.Second)
	if scr != "2 1000 switch 7 lamp\n1000 7 7 nil nil 1000" {
		t.Fatalf("wired and port: %q", scr)
	}

	// dump(): tables as text
	_, _, scr = runLua(t, `
print(dump({1, 2, "three"}))
print(dump({name = "kat", pos = {x = 1, y = 2}, [10] = true}))
print(dump(5), dump("hi"), dump(nil), dump(true))
local loop = {} loop.me = loop print(dump(loop))
local deep = {{{{{1}}}}} print(dump(deep))
local big = {} for i = 1, 500 do big[i] = i end print(#dump(big) < 400)
print(dump({["two words"] = 1}))`, 2*time.Second)
	for _, want := range []string{`{1, 2, "three"}`, `{[10] = true, name = "kat", pos = {x = 1, y = 2}}`, `5 "hi" nil true`, `{me = {...itself...}}`, `{{{{{...}}}}}`, "true", `{["two words"] = 1}`} {
		if !strings.Contains(flat(scr), flat(want)) {
			t.Fatalf("dump lacks %s:\n%s", want, scr)
		}
	}
}
