package main

// Lua text patterns (string.find, match, gmatch, gsub) with a step counter.
// The matcher that comes with the interpreter can be made to run for a very
// long time by a hostile pattern, so the server uses this one instead: it
// follows the reference Lua 5.1 matcher and stops after a fixed amount of work.

import (
	"strings"

	lua "teravoid/server/internal/lua"
)

const (
	patMaxCaptures = 32
	patMaxDepth    = 200
	patMaxSteps    = 2_000_000 // per call; about a hundredth of a second
	capUnfinished  = -1
	capPosition    = -2
)

type patError string

type patState struct {
	src, pat string
	level    int
	capture  [patMaxCaptures]struct{ init, len int }
	steps    int
	depth    int
}

func (ms *patState) fail(msg string) { panic(patError(msg)) }

func (ms *patState) step() {
	ms.steps++
	if ms.steps > patMaxSteps {
		ms.fail("pattern took too long on this text (try a simpler pattern or shorter text)")
	}
}

func classMatch(c byte, cl byte) bool {
	var res bool
	switch cl | 0x20 {
	case 'a':
		res = c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
	case 'c':
		res = c < 32 || c == 127
	case 'd':
		res = c >= '0' && c <= '9'
	case 'l':
		res = c >= 'a' && c <= 'z'
	case 'p':
		res = c >= 33 && c <= 47 || c >= 58 && c <= 64 || c >= 91 && c <= 96 || c >= 123 && c <= 126
	case 's':
		res = c == ' ' || c >= 9 && c <= 13
	case 'u':
		res = c >= 'A' && c <= 'Z'
	case 'w':
		res = c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
	case 'x':
		res = c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
	case 'z':
		res = c == 0
	default:
		return cl == c
	}
	if cl >= 'A' && cl <= 'Z' {
		return !res
	}
	return res
}

// classEnd returns the index just past the single-character class at p.
func (ms *patState) classEnd(p int) int {
	pat := ms.pat
	c := pat[p]
	p++
	if c == '%' {
		if p >= len(pat) {
			ms.fail("malformed pattern (ends with '%')")
		}
		return p + 1
	}
	if c == '[' {
		if p < len(pat) && pat[p] == '^' {
			p++
		}
		for {
			if p >= len(pat) {
				ms.fail("malformed pattern (missing ']')")
			}
			c = pat[p]
			p++
			if c == '%' && p < len(pat) {
				p++
			}
			if p < len(pat) && pat[p] == ']' {
				break
			}
		}
		return p + 1
	}
	return p
}

func (ms *patState) setMatch(c byte, p, ec int) bool {
	pat := ms.pat
	sig := true
	if pat[p+1] == '^' {
		sig = false
		p++
	}
	for p++; p < ec; p++ {
		if pat[p] == '%' {
			p++
			if classMatch(c, pat[p]) {
				return sig
			}
		} else if p+2 < ec && pat[p+1] == '-' {
			p += 2
			if pat[p-2] <= c && c <= pat[p] {
				return sig
			}
		} else if pat[p] == c {
			return sig
		}
	}
	return !sig
}

func (ms *patState) single(c byte, p, ep int) bool {
	switch ms.pat[p] {
	case '.':
		return true
	case '%':
		return classMatch(c, ms.pat[p+1])
	case '[':
		return ms.setMatch(c, p, ep-1)
	}
	return ms.pat[p] == c
}

func (ms *patState) balance(s, p int) int {
	if p+1 >= len(ms.pat) {
		ms.fail("unbalanced pattern (missing arguments to '%b')")
	}
	if s >= len(ms.src) || ms.src[s] != ms.pat[p] {
		return -1
	}
	b, e := ms.pat[p], ms.pat[p+1]
	cont := 1
	for i := s + 1; i < len(ms.src); i++ {
		ms.step()
		c := ms.src[i]
		if c == e {
			cont--
			if cont == 0 {
				return i + 1
			}
		} else if c == b {
			cont++
		}
	}
	return -1
}

func (ms *patState) maxExpand(s, p, ep int) int {
	i := 0
	for s+i < len(ms.src) && ms.single(ms.src[s+i], p, ep) {
		ms.step()
		i++
	}
	for i >= 0 {
		if r := ms.match(s+i, ep+1); r != -1 {
			return r
		}
		i--
	}
	return -1
}

func (ms *patState) minExpand(s, p, ep int) int {
	for {
		if r := ms.match(s, ep+1); r != -1 {
			return r
		}
		if s < len(ms.src) && ms.single(ms.src[s], p, ep) {
			ms.step()
			s++
		} else {
			return -1
		}
	}
}

func (ms *patState) startCapture(s, p, what int) int {
	if ms.level >= patMaxCaptures {
		ms.fail("too many captures")
	}
	ms.capture[ms.level].init = s
	ms.capture[ms.level].len = what
	ms.level++
	r := ms.match(s, p)
	if r == -1 {
		ms.level--
	}
	return r
}

func (ms *patState) endCapture(s, p int) int {
	l := -1
	for i := ms.level - 1; i >= 0; i-- {
		if ms.capture[i].len == capUnfinished {
			l = i
			break
		}
	}
	if l < 0 {
		ms.fail("invalid pattern capture")
	}
	ms.capture[l].len = s - ms.capture[l].init
	r := ms.match(s, p)
	if r == -1 {
		ms.capture[l].len = capUnfinished
	}
	return r
}

func (ms *patState) backref(s int, c byte) int {
	l := int(c) - '1'
	if l < 0 || l >= ms.level || ms.capture[l].len == capUnfinished {
		ms.fail("invalid capture index")
	}
	if ms.capture[l].len < 0 {
		return -1
	}
	want := ms.src[ms.capture[l].init : ms.capture[l].init+ms.capture[l].len]
	if len(ms.src)-s >= len(want) && ms.src[s:s+len(want)] == want {
		return s + len(want)
	}
	return -1
}

// match tries the pattern from p against the text from s and returns where
// the match ends, or -1.
func (ms *patState) match(s, p int) int {
	ms.depth++
	if ms.depth > patMaxDepth {
		ms.fail("pattern too complex")
	}
	defer func() { ms.depth-- }()
	pat := ms.pat
	for {
		ms.step()
		if p >= len(pat) {
			return s
		}
		switch pat[p] {
		case '(':
			if p+1 < len(pat) && pat[p+1] == ')' {
				return ms.startCapture(s, p+2, capPosition)
			}
			return ms.startCapture(s, p+1, capUnfinished)
		case ')':
			return ms.endCapture(s, p+1)
		case '%':
			if p+1 < len(pat) {
				switch n := pat[p+1]; {
				case n == 'b':
					s = ms.balance(s, p+2)
					if s == -1 {
						return -1
					}
					p += 4
					continue
				case n == 'f':
					p += 2
					if p >= len(pat) || pat[p] != '[' {
						ms.fail("missing '[' after '%f' in pattern")
					}
					ep := ms.classEnd(p)
					var prev, cur byte
					if s > 0 {
						prev = ms.src[s-1]
					}
					if s < len(ms.src) {
						cur = ms.src[s]
					}
					if !ms.setMatch(prev, p, ep-1) && ms.setMatch(cur, p, ep-1) {
						p = ep
						continue
					}
					return -1
				case n >= '0' && n <= '9':
					s = ms.backref(s, n)
					if s == -1 {
						return -1
					}
					p += 2
					continue
				}
			}
		case '$':
			if p+1 == len(pat) {
				if s == len(ms.src) {
					return s
				}
				return -1
			}
		}
		ep := ms.classEnd(p)
		m := s < len(ms.src) && ms.single(ms.src[s], p, ep)
		var q byte
		if ep < len(pat) {
			q = pat[ep]
		}
		switch q {
		case '?':
			if m {
				if r := ms.match(s+1, ep+1); r != -1 {
					return r
				}
			}
			p = ep + 1
		case '*':
			return ms.maxExpand(s, p, ep)
		case '+':
			if m {
				return ms.maxExpand(s+1, p, ep)
			}
			return -1
		case '-':
			return ms.minExpand(s, p, ep)
		default:
			if !m {
				return -1
			}
			s++
			p = ep
		}
	}
}

// one returns capture i of a match that ran from s to e.
func (ms *patState) one(i, s, e int) lua.LValue {
	if i >= ms.level {
		if i == 0 {
			return lua.LString(strings.Clone(ms.src[s:e]))
		}
		ms.fail("invalid capture index")
	}
	l := ms.capture[i].len
	if l == capUnfinished {
		ms.fail("unfinished capture")
	}
	if l == capPosition {
		return lua.LNumber(ms.capture[i].init + 1)
	}
	// A copy, so that keeping a small capture does not keep the whole text alive.
	return lua.LString(strings.Clone(ms.src[ms.capture[i].init : ms.capture[i].init+l]))
}

// push puts the captures on the stack (the whole match if there are none
// and whole is set) and returns how many there were.
func (ms *patState) push(L *lua.LState, s, e int, whole bool) int {
	n := ms.level
	if n == 0 && whole {
		n = 1
	}
	for i := 0; i < n; i++ {
		L.Push(ms.one(i, s, e))
	}
	return n
}

// patGuard runs fn, turns matcher failures into Lua errors and reports the
// work done to charge.
func patGuard(L *lua.LState, ms *patState, charge func(steps int), fn func() int) (n int) {
	defer func() {
		charge(ms.steps)
		if r := recover(); r != nil {
			if e, ok := r.(patError); ok {
				L.RaiseError("%s", string(e))
			}
			panic(r)
		}
	}()
	return fn()
}

func patInit(L *lua.LState, arg int, length int) int {
	init := L.OptInt(arg, 1)
	if init < 0 {
		init = length + init + 1
		if init < 1 {
			init = 1
		}
	} else if init == 0 {
		init = 1
	}
	return init - 1
}

func patFind(L *lua.LState, find bool, charge func(int)) int {
	src := L.CheckString(1)
	pat := L.CheckString(2)
	init := patInit(L, 3, len(src))
	if init > len(src) {
		if find {
			L.Push(lua.LNil)
			return 1
		}
		init = len(src)
	}
	if find && (L.ToBool(4) || !strings.ContainsAny(pat, "^$*+?.([%-")) {
		charge(len(src) - init)
		if i := strings.Index(src[init:], pat); i >= 0 {
			L.Push(lua.LNumber(init + i + 1))
			L.Push(lua.LNumber(init + i + len(pat)))
			return 2
		}
		L.Push(lua.LNil)
		return 1
	}
	ms := &patState{src: src, pat: pat}
	return patGuard(L, ms, charge, func() int {
		p := 0
		anchor := len(pat) > 0 && pat[0] == '^'
		if anchor {
			p = 1
		}
		for s := init; ; s++ {
			ms.level = 0
			if e := ms.match(s, p); e != -1 {
				if find {
					L.Push(lua.LNumber(s + 1))
					L.Push(lua.LNumber(e))
					return 2 + ms.push(L, -1, -1, false)
				}
				return ms.push(L, s, e, true)
			}
			if anchor || s >= len(src) {
				break
			}
		}
		L.Push(lua.LNil)
		return 1
	})
}

func patGmatch(L *lua.LState, charge func(int)) int {
	// The text, the pattern and the position are kept as the iterator's
	// upvalues, not in Go variables, so the memory meter can see them.
	L.Push(L.NewClosure(func(L *lua.LState) int {
		src := string(L.Get(lua.UpvalueIndex(1)).(lua.LString))
		pat := string(L.Get(lua.UpvalueIndex(2)).(lua.LString))
		pos := int(L.Get(lua.UpvalueIndex(3)).(lua.LNumber))
		ms := &patState{src: src, pat: pat}
		return patGuard(L, ms, charge, func() int {
			for s := pos; s <= len(src); s++ {
				ms.level = 0
				if e := ms.match(s, 0); e != -1 {
					pos = e
					if e == s {
						pos++
					}
					L.Replace(lua.UpvalueIndex(3), lua.LNumber(pos))
					return ms.push(L, s, e, true)
				}
			}
			L.Replace(lua.UpvalueIndex(3), lua.LNumber(len(src)+1))
			L.Push(lua.LNil)
			return 1
		})
	}, lua.LString(L.CheckString(1)), lua.LString(L.CheckString(2)), lua.LNumber(0)))
	return 1
}

func patGsub(L *lua.LState, maxLen int, charge func(int)) int {
	src := L.CheckString(1)
	pat := L.CheckString(2)
	repl := L.CheckAny(3)
	switch repl.Type() {
	case lua.LTString, lua.LTNumber, lua.LTTable, lua.LTFunction:
	default:
		L.ArgError(3, "string/function/table expected")
	}
	maxN := L.OptInt(4, len(src)+1)
	ms := &patState{src: src, pat: pat}
	var out strings.Builder
	add := func(piece string) {
		if out.Len()+len(piece) > maxLen {
			ms.fail("the result is too long")
		}
		out.WriteString(piece)
	}
	n := 0
	patGuard(L, ms, charge, func() int {
		p := 0
		anchor := len(pat) > 0 && pat[0] == '^'
		if anchor {
			p = 1
		}
		s := 0
		for n < maxN {
			ms.level = 0
			e := ms.match(s, p)
			if e != -1 {
				n++
				whole := src[s:e]
				var val lua.LValue
				switch r := repl.(type) {
				case *lua.LFunction:
					L.Push(r)
					k := ms.push(L, s, e, true)
					L.Call(k, 1)
					val = L.Get(-1)
					L.Pop(1)
				case *lua.LTable:
					val = L.GetTable(r, ms.one(0, s, e))
				default:
					text := lua.LVAsString(repl)
					var b strings.Builder
					for i := 0; i < len(text); i++ {
						c := text[i]
						if c != '%' {
							b.WriteByte(c)
							continue
						}
						i++
						if i >= len(text) {
							ms.fail("invalid use of '%' in replacement string")
						}
						switch d := text[i]; {
						case d == '0':
							b.WriteString(whole)
						case d >= '1' && d <= '9':
							b.WriteString(lua.LVAsString(ms.one(int(d-'1'), s, e)))
						default:
							b.WriteByte(d)
						}
						if b.Len() > maxLen {
							ms.fail("the result is too long")
						}
					}
					val = lua.LString(b.String())
				}
				switch val.Type() {
				case lua.LTNil:
					add(whole)
				case lua.LTBool:
					if val == lua.LFalse {
						add(whole)
					} else {
						ms.fail("invalid replacement value (a boolean)")
					}
				case lua.LTString, lua.LTNumber:
					add(lua.LVAsString(val))
				default:
					ms.fail("invalid replacement value (a " + val.Type().String() + ")")
				}
			}
			if e != -1 && e > s {
				s = e
			} else if s < len(src) {
				add(src[s : s+1])
				s++
			} else {
				break
			}
			if anchor {
				break
			}
		}
		if s < len(src) {
			add(src[s:])
		}
		return 0
	})
	charge(out.Len() / 4)
	L.Push(lua.LString(out.String()))
	L.Push(lua.LNumber(n))
	return 2
}
