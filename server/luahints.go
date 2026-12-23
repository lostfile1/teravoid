package main

// Plainer error messages for Lua programs. The interpreter's own words are
// kept; what is added is the detail a person needs to fix the line: which
// name has no value, what was probably meant, which block is missing its end.

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"teravoid/server/internal/lua"
)

var (
	hintLine    = regexp.MustCompile(`^line (\d+)`)
	hintCall    = regexp.MustCompile(`([A-Za-z_][A-Za-z0-9_]*)((?:\s*[.:]\s*[A-Za-z_][A-Za-z0-9_]*)*)\s*[\(\{"']`)
	hintName    = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)
	hintBadArg  = regexp.MustCompile(`bad argument #(\d+) to (\w+) \((\w+) expected, got (\w+|no value)\)`)
	hintArith   = regexp.MustCompile(`cannot perform (\w+) operation between (\w+) and (\w+)`)
	hintAssign  = regexp.MustCompile(`^\s*(if|elseif|while|until)\b.*[^=~<>]=[^=]`)
	hintEOF     = regexp.MustCompile(`^program at EOF:\s*`)
	hintNear    = regexp.MustCompile(`^line (\d+), column \d+ near '([^']*)':`)
	luaKeywords = map[string]bool{"and": true, "break": true, "do": true, "else": true, "elseif": true, "end": true, "false": true,
		"for": true, "function": true, "goto": true, "if": true, "in": true, "local": true, "nil": true, "not": true, "or": true,
		"repeat": true, "return": true, "then": true, "true": true, "until": true, "while": true}
	hintOps = map[string]string{"add": "add", "sub": "subtract", "mul": "multiply", "div": "divide", "mod": "take the remainder of",
		"pow": "raise", "concat": "join with ..", "unm": "negate"}
)

// srcLine is line n of a program (1 is the first), with strings and comments blanked out.
func srcLine(src string, n int) string {
	lines := strings.Split(luaBlank(src), "\n")
	if n < 1 || n > len(lines) {
		return ""
	}
	return lines[n-1]
}

// isLocal: the program declares this name itself somewhere (a local, a
// parameter, a loop variable), so it is not a misspelt global.
func isLocal(blank, name string) bool {
	q := regexp.QuoteMeta(name)
	return regexp.MustCompile(`\blocal\s+(function\s+)?[^=\n]*\b`+q+`\b`).MatchString(blank) ||
		regexp.MustCompile(`\bfunction\b[^(\n]*\([^)\n]*\b`+q+`\b`).MatchString(blank) ||
		regexp.MustCompile(`\bfor\s+[^=\n]*\b`+q+`\b[^\n]*\b(in|=)`).MatchString(blank) ||
		regexp.MustCompile(`\bfunction\s+`+q+`\b`).MatchString(blank) || // or defines it as a global function
		regexp.MustCompile(`(^|[\n;,])\s*`+q+`\s*(,[^=\n]*)?=[^=]`).MatchString(blank) // or gives it a value
}

// closest is the name in a list most like a misspelt one, or "".
func closest(name string, among []string) string {
	best, bestD := "", 3
	if len(name) <= 3 {
		bestD = 2
	}
	for _, c := range among {
		if d := editDistance(strings.ToLower(name), strings.ToLower(c)); d < bestD || (d == bestD && best != "" && c < best) {
			best, bestD = c, d
		}
	}
	return best
}

func editDistance(a, b string) int {
	if d := len(a) - len(b); d > 3 || d < -3 {
		return 9
	}
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] { // two letters swapped
				cur[j] = min(cur[j], prev[j-1])
			}
		}
		prev = cur
	}
	return prev[len(b)]
}

func tableNames(t *lua.LTable, onlyFuncs bool) []string {
	var out []string
	t.ForEach(func(k, v lua.LValue) {
		if s, ok := k.(lua.LString); ok && (!onlyFuncs || v.Type() == lua.LTFunction) {
			out = append(out, string(s))
		}
	})
	sort.Strings(out)
	return out
}

// explain adds, to a run-time error, what a person needs to fix it.
func (vm *LuaVM) explain(msg string) string {
	m := hintLine.FindStringSubmatch(msg)
	if m == nil {
		switch {
		case strings.Contains(msg, "callstack overflow") || strings.Contains(msg, "stack overflow"):
			return msg + ": a function keeps calling itself and never stops"
		case strings.HasPrefix(msg, "table: "):
			return "the program raised an error with a table instead of a message"
		}
		return msg
	}
	n, _ := strconv.Atoi(m[1])
	line := srcLine(vm.src, n)
	blank := luaBlank(vm.src)
	globals := vm.L.G.Global
	// names on the line that are neither Lua words, nor declared by the program, nor known globals
	unknown := func() []string {
		var out []string
		seen := map[string]bool{}
		for _, loc := range hintName.FindAllStringIndex(line, -1) {
			name := line[loc[0]:loc[1]]
			if loc[0] > 0 && (line[loc[0]-1] == '.' || line[loc[0]-1] == ':') { // a field, not a variable
				continue
			}
			if luaKeywords[name] || seen[name] || isLocal(blank, name) || globals.RawGetString(name) != lua.LNil {
				continue
			}
			seen[name] = true
			out = append(out, name)
		}
		return out
	}
	// every name there is to mean: what Lua and the game provide, and the program's own
	known := func(not string) []string {
		names := tableNames(globals, false)
		seen := map[string]bool{not: true}
		for _, n := range names {
			seen[n] = true
		}
		for _, n := range hintName.FindAllString(blank, -1) {
			if !seen[n] && !luaKeywords[n] && isLocal(blank, n) {
				seen[n] = true
				names = append(names, n)
			}
		}
		return names
	}
	noValue := func(names []string) string {
		if len(names) != 1 {
			return ""
		}
		hint := fmt.Sprintf("'%s' has no value", names[0])
		if c := closest(names[0], known(names[0])); c != "" {
			hint += fmt.Sprintf(" - did you mean %s?", c)
		} else {
			hint += " - check its spelling, or give it a value first"
		}
		return hint
	}
	switch {
	case strings.Contains(msg, "attempt to call a non-function object"):
		for _, c := range hintCall.FindAllStringSubmatch(line, -1) {
			root, path := c[1], strings.FieldsFunc(c[2], func(r rune) bool { return r == '.' || r == ':' || r == ' ' || r == '\t' })
			if luaKeywords[root] || isLocal(blank, root) {
				continue
			}
			v := globals.RawGetString(root)
			if v == lua.LNil {
				hint := fmt.Sprintf("there is nothing called '%s'", root)
				if alt := closest(root, known(root)); alt != "" {
					hint += fmt.Sprintf(" - did you mean %s?", alt)
				} else {
					hint += " - check its spelling"
				}
				return msg + ": " + hint
			}
			if t, ok := v.(*lua.LTable); ok && len(path) == 1 && t.RawGetString(path[0]) == lua.LNil {
				hint := fmt.Sprintf("%s has no function called '%s'", root, path[0])
				if alt := closest(path[0], tableNames(t, true)); alt != "" {
					hint += fmt.Sprintf(" - did you mean %s.%s?", root, alt)
				}
				return msg + ": " + hint
			}
		}
		return msg + ": something on this line is used like a function but is not one - check the names"
	case strings.Contains(msg, "attempt to index a non-table object(nil)"):
		if h := noValue(unknown()); h != "" {
			return msg + ": " + h
		}
		return msg + ": the thing before the dot or [ ] has no value"
	case hintBadArg.MatchString(msg):
		b := hintBadArg.FindStringSubmatch(msg)
		if b[4] == "nil" || b[4] == "no value" {
			if h := noValue(unknown()); h != "" {
				return msg + ": " + h
			}
			switch b[2] {
			case "signal", "out", "wait":
				return msg + ": is the wire there? ports()[n] and port() give nil when nothing is wired"
			}
			return msg + ": a value passed to " + b[2] + "() is missing"
		}
	case hintArith.MatchString(msg):
		a := hintArith.FindStringSubmatch(msg)
		if op := hintOps[a[1]]; op != "" && (a[2] == "nil" || a[3] == "nil") {
			if h := noValue(unknown()); h != "" {
				return msg + ": " + h
			}
			return msg + ": cannot " + op + " something that has no value"
		}
	case strings.Contains(msg, "attempt to compare") && strings.Contains(msg, "nil"):
		if h := noValue(unknown()); h != "" {
			return msg + ": " + h
		}
		return msg + ": one side of the comparison has no value"
	}
	return msg
}

// luaBlank is a program with the contents of its strings and comments
// replaced by spaces, so words inside them are not mistaken for code.
// Line breaks stay where they are.
func luaBlank(src string) string {
	out := []byte(src)
	blank := func(from, to int) {
		for i := from; i < to && i < len(out); i++ {
			if out[i] != '\n' {
				out[i] = ' '
			}
		}
	}
	// long bracket starting at i ("[[" or "[==["): where it ends, or -1 if it is not one
	long := func(i int) int {
		j := i + 1
		for j < len(src) && src[j] == '=' {
			j++
		}
		if j >= len(src) || src[j] != '[' {
			return -1
		}
		end := strings.Index(src[j+1:], "]"+strings.Repeat("=", j-i-1)+"]")
		if end < 0 {
			return len(src)
		}
		return j + 1 + end + (j - i) + 1
	}
	for i := 0; i < len(src); {
		switch c := src[i]; {
		case c == '-' && i+1 < len(src) && src[i+1] == '-':
			end := -1
			if i+2 < len(src) && src[i+2] == '[' {
				end = long(i + 2)
			}
			if end < 0 {
				if end = strings.IndexByte(src[i:], '\n'); end < 0 {
					end = len(src)
				} else {
					end += i
				}
			}
			blank(i, end)
			i = end
		case c == '"' || c == '\'':
			j := i + 1
			for j < len(src) && src[j] != c && src[j] != '\n' {
				if src[j] == '\\' {
					j++
				}
				j++
			}
			blank(i+1, j)
			i = j + 1
		case c == '[' && long(i) >= 0:
			end := long(i)
			blank(i+1, end-1)
			i = end
		default:
			i++
		}
	}
	return string(out)
}

type openBlock struct {
	word string
	line int
	do   bool // a while or for still waiting for its "do"
}

// luaBlocks walks a program's blocks. It returns the blocks still open at
// the end, and the line of the first "end" or "until" that closes nothing (0 if none).
func luaBlocks(src string) (open []openBlock, extra int) {
	line := 1
	blank := luaBlank(src)
	for i := 0; i < len(blank); {
		c := blank[i]
		if c == '\n' {
			line++
		}
		if !(c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			i++
			continue
		}
		j := i
		for j < len(blank) && (blank[j] == '_' || blank[j] >= 'a' && blank[j] <= 'z' || blank[j] >= 'A' && blank[j] <= 'Z' || blank[j] >= '0' && blank[j] <= '9') {
			j++
		}
		word := blank[i:j]
		i = j
		switch word {
		case "function", "if", "repeat":
			open = append(open, openBlock{word: word, line: line})
		case "while", "for":
			open = append(open, openBlock{word: word, line: line, do: true})
		case "do":
			if n := len(open); n > 0 && open[n-1].do {
				open[n-1].do = false
			} else {
				open = append(open, openBlock{word: word, line: line})
			}
		case "end", "until":
			n := len(open)
			if n == 0 || (word == "until") != (open[n-1].word == "repeat") {
				if extra == 0 {
					extra = line
				}
				if n == 0 {
					continue
				}
			}
			open = open[:n-1]
		}
	}
	return open, extra
}

// syntaxHint makes a compile error say where and what, as far as can be told.
func syntaxHint(src, msg string) string {
	open, extra := luaBlocks(src)
	last := strings.Count(strings.TrimRight(src, "\n \t"), "\n") + 1
	if strings.Contains(msg, "unterminated string") || strings.Contains(msg, "unfinished string") {
		// the first line with an odd number of quote marks is where a string was left open
		for n, l := range strings.Split(src, "\n") {
			code := l
			if i := strings.Index(code, "--"); i >= 0 && strings.Count(code[:i], `"`)%2 == 0 && strings.Count(code[:i], `'`)%2 == 0 {
				code = code[:i]
			}
			if strings.Count(code, `"`)%2 == 1 || strings.Count(code, `'`)%2 == 1 {
				return fmt.Sprintf("line %d: a string is missing its closing quote mark", n+1)
			}
		}
		return fmt.Sprintf("line %d: a string is missing its closing quote mark", last)
	}
	if hintEOF.MatchString(msg) {
		rest := hintEOF.ReplaceAllString(msg, "")
		switch {
		case len(open) > 0:
			b := open[len(open)-1]
			closer := "end"
			if b.word == "repeat" {
				closer = "until"
			}
			more := ""
			if len(open) > 1 {
				more = fmt.Sprintf(" (and %d more before it)", len(open)-1)
			}
			return fmt.Sprintf("line %d: this '%s' is never closed: an '%s' is missing%s. Every function, if, for, while and do needs its own end", b.line, b.word, closer, more)
		}
		return fmt.Sprintf("line %d: the program stops in the middle of something: %s", last, rest)
	}
	if m := hintNear.FindStringSubmatch(msg); m != nil {
		n, _ := strconv.Atoi(m[1])
		line := srcLine(src, n)
		switch {
		case m[2] == "=" && hintAssign.MatchString(line):
			return msg + ": to compare two things write == (a single = gives a value)"
		case (m[2] == "end" || m[2] == "until") && extra == n:
			return msg + ": this '" + m[2] + "' closes nothing - there is one too many, or the block it belongs to was not opened"
		case extra != 0 && extra <= n:
			return msg + fmt.Sprintf(": the 'end' on line %d closes nothing - one too many?", extra)
		}
	}
	return msg
}
