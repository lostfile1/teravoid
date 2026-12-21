package lua

// This file is TeraVoid's, not part of GopherLua. It adds what the game
// server needs to run players' programs safely, without changing any of the
// original files: a charge for big strings and sparse lists, and a way to
// measure how much memory a program is holding.

import (
	"sync"
	"unsafe"
)

// Guard is implemented by the context given to LState.SetContext.
type Guard interface {
	// Charge is told about memory the program is about to allocate. It may
	// stop the program by panicking through L.RaiseError.
	Charge(L *LState, bytes int)
	// MaxString is the longest string a program may build, in bytes.
	MaxString() int
	// MaxGap is how far past the end of a list a program may write.
	MaxGap() int
}

var guardOnce sync.Once

// InstallGuard must be called once before any guarded state runs.
func InstallGuard() {
	guardOnce.Do(func() {
		concat := jumpTable[OP_CONCAT]
		jumpTable[OP_CONCAT] = func(L *LState, inst uint32, baseframe *callFrame) int {
			if g, ok := L.ctx.(Guard); ok {
				lbase := L.currentFrame.LocalBase
				b := lbase + int(inst&0x1ff)
				c := lbase + int(inst>>9)&0x1ff
				total := 0
				for i := b; i <= c; i++ {
					if s, ok := L.reg.Get(i).(LString); ok {
						total += len(s)
					} else {
						total += 32
					}
				}
				if total > g.MaxString() {
					L.RaiseError("string too long (the limit is %d bytes)", g.MaxString())
				}
				g.Charge(L, total)
			}
			return concat(L, inst, baseframe)
		}
		settable := jumpTable[OP_SETTABLE]
		jumpTable[OP_SETTABLE] = func(L *LState, inst uint32, baseframe *callFrame) int {
			if g, ok := L.ctx.(Guard); ok {
				lbase := L.currentFrame.LocalBase
				if tb, ok := L.reg.Get(lbase + int(inst>>18)&0xff).(*LTable); ok {
					if k, ok := L.rkValue(int(inst & 0x1ff)).(LNumber); ok {
						CheckGap(L, g, tb, k)
					}
				}
			}
			return settable(L, inst, baseframe)
		}
	})
}

// CheckGap charges for (or refuses) a write that would make a list jump far
// past its end: GopherLua fills such a gap with empty slots straight away.
func CheckGap(L *LState, g Guard, tb *LTable, k LNumber) {
	if !isArrayKey(k) {
		return
	}
	gap := int(k) - 1 - len(tb.array)
	if gap <= 0 {
		return
	}
	if mt, ok := tb.Metatable.(*LTable); ok && mt.RawGetString("__newindex") != LNil {
		return // the write goes to the metamethod instead
	}
	if gap > g.MaxGap() {
		L.RaiseError("index %d is too far past the end of the list (at most %d beyond it; fill lists in order, or use a text key)", int(k), g.MaxGap())
	}
	g.Charge(L, gap*16)
}

// MemEstimate walks everything the state can still reach and returns a
// rough size in bytes and the number of things visited.
func MemEstimate(L *LState) (bytes int64, nodes int) {
	seen := map[unsafe.Pointer]struct{}{}
	var todo []LValue
	var protos []*FunctionProto
	mark := func(p unsafe.Pointer) bool {
		if _, ok := seen[p]; ok {
			return false
		}
		seen[p] = struct{}{}
		return true
	}
	add := func(v LValue) {
		nodes++
		switch x := v.(type) {
		case LString:
			if len(x) < 24 {
				bytes += int64(len(x))
			} else if mark(unsafe.Pointer(unsafe.StringData(string(x)))) {
				bytes += int64(len(x))
			}
		case *LTable:
			if x != nil && mark(unsafe.Pointer(x)) {
				todo = append(todo, x)
			}
		case *LFunction:
			if x != nil && mark(unsafe.Pointer(x)) {
				todo = append(todo, x)
			}
		case *LState: // a coroutine
			if x != nil && mark(unsafe.Pointer(x)) {
				todo = append(todo, x)
			}
		}
	}
	add(L)
	if L.G.CurrentThread != nil {
		add(L.G.CurrentThread)
	}
	add(L.G.Global)
	add(L.G.Registry)
	for _, mt := range L.G.builtinMts {
		add(mt)
	}
	for len(todo) > 0 {
		v := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		switch x := v.(type) {
		case *LTable:
			bytes += 120 + int64(cap(x.array))*16 + int64(cap(x.keys))*16 +
				int64(len(x.dict))*56 + int64(len(x.strdict))*56 + int64(len(x.k2i))*48
			if x.Metatable != nil {
				add(x.Metatable)
			}
			for _, e := range x.array {
				if e != nil && e != LNil {
					add(e)
				}
			}
			nodes += len(x.array)
			for k, e := range x.dict {
				add(k)
				add(e)
			}
			for k, e := range x.strdict {
				bytes += int64(len(k))
				add(e)
			}
		case *LState:
			// its stack of values, and room for its call frames
			bytes += 2048 + int64(cap(x.reg.array))*16
			for i := 0; i < x.reg.top && i < len(x.reg.array); i++ {
				if e := x.reg.array[i]; e != nil {
					add(e)
				}
			}
			if x.Env != nil {
				add(x.Env)
			}
		case *LFunction:
			bytes += 96 + int64(len(x.Upvalues))*64
			if x.Env != nil {
				add(x.Env)
			}
			for _, uv := range x.Upvalues {
				if uv != nil && uv.closed && uv.value != nil {
					add(uv.value)
				}
			}
			if x.Proto != nil && mark(unsafe.Pointer(x.Proto)) {
				protos = append(protos, x.Proto)
			}
		}
		for len(protos) > 0 {
			p := protos[len(protos)-1]
			protos = protos[:len(protos)-1]
			bytes += 256 + int64(len(p.Code))*16
			for _, c := range p.Constants {
				add(c)
			}
			for _, sub := range p.FunctionPrototypes {
				if sub != nil && mark(unsafe.Pointer(sub)) {
					protos = append(protos, sub)
				}
			}
		}
	}
	return bytes, nodes
}

// ArraySize is the length of the table's list part, empty slots included.
func (tb *LTable) ArraySize() int { return len(tb.array) }
