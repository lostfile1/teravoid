# Lua interpreter

This folder is a copy of GopherLua (https://github.com/yuin/gopher-lua), a
Lua 5.1 interpreter written in Go, by Yusuke Inuzuka, under the MIT licence
(see LICENSE). It is kept inside the project so the server still builds as a
single program with no downloads. The exact upstream commit is in
UPSTREAM_COMMIT.

Differences from upstream:

- The import path.
- `teravoid_guard.go` is our own addition (limits and a memory meter).
- Two small compiler fixes in `compile.go`, each marked "TeraVoid patch":
  1. `for x in (f() .. "a"):gmatch(".") do` was miscompiled (the loop's
     expressions are now compiled before its hidden variables are created).
  2. `for k in pairs(t) do break end` inside another loop ran off the end of
     the program (a zero-length jump is kept as a jump instead of a NOP).
  GopherLua's own test suite passes with both.
