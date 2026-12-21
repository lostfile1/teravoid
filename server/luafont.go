package main

// A small stroke font, so programs can write text anywhere on the screen
// with text(x, y, "..."). Each glyph sits on a grid 4 wide and 6 tall
// (0,0 top left, the baseline at y = 6). A glyph is a list of strokes
// separated by "|"; each stroke is a run of points written as two digits, xy.

var strokeFont = map[rune]string{
	'A': "06 02 20 42 46|03 43", 'B': "06 00 30 41 42 33 03|33 44 45 36 06", 'C': "41 30 10 01 05 16 36 45",
	'D': "06 00 30 41 45 36 06", 'E': "40 00 06 46|03 33", 'F': "40 00 06|03 33",
	'G': "41 30 10 01 05 16 36 45 43 23", 'H': "00 06|40 46|03 43", 'I': "10 30|20 26|16 36",
	'J': "40 45 36 16 05", 'K': "00 06|40 03 46", 'L': "00 06 46", 'M': "06 00 23 40 46", 'N': "06 00 46 40",
	'O': "10 30 41 45 36 16 05 01 10", 'P': "06 00 30 41 42 33 03", 'Q': "10 30 41 45 36 16 05 01 10|24 46",
	'R': "06 00 30 41 42 33 03|23 46", 'S': "41 30 10 01 02 13 33 44 45 36 16 05", 'T': "00 40|20 26",
	'U': "00 05 16 36 45 40", 'V': "00 26 40", 'W': "00 16 23 36 40", 'X': "00 46|40 06", 'Y': "00 23 40|23 26",
	'Z': "00 40 06 46",
	'0': "10 30 41 45 36 16 05 01 10|05 41", '1': "11 20 26|16 36", '2': "01 10 30 41 42 06 46",
	'3': "00 40 23 33 44 45 36 16 05", '4': "30 03 43|30 36", '5': "40 00 03 33 44 45 36 16 05",
	'6': "30 10 01 05 16 36 45 44 33 03", '7': "00 40 16", '8': "10 30 41 42 33 13 02 01 10|13 04 05 16 36 45 44 33",
	'9': "43 13 02 01 10 30 41 45 36 16",
	'.': "25 26", ',': "25 16", ':': "22 23|25 26", ';': "22 23|25 16", '!': "20 24|25 26",
	'?': "01 10 30 41 42 23 24|25 26", '-': "13 33", '+': "03 43|21 25", '=': "02 42|04 44", '/': "06 40",
	'\\': "00 46", '(': "30 21 25 36", ')': "10 21 25 16", '<': "40 03 46", '>': "00 43 06", '\'': "20 22",
	'"': "10 12|30 32", '*': "11 35|31 15|03 43", '#': "10 16|30 36|02 42|04 44",
	'%': "06 40|00 10 11 01 00|36 46 45 35 36", '_': "06 46", '[': "30 10 16 36", ']': "10 30 36 16",
	'|': "20 26", '^': "02 20 42", '~': "03 12 33 42", '@': "33 22 13 24 33 42 30 10 01 05 16 36",
	'$': "41 31 11 02 13 33 44 35 15 04|20 26", '&': "46 02 11 20 31 05 16 26 44", '{': "30 20 22 13 24 26 36",
	'}': "10 20 22 33 24 26 16", '`': "10 22",
}

const (
	fontUnknown = "13 33 35 15 13"
	fontMaxText = 64
)

// strokeText returns the strokes for a line of text: pairs of points in
// glyph units, with each character five units along from the last.
func strokeText(s string) [][4]float64 {
	var out [][4]float64
	col := 0
	for _, r := range s {
		if col >= fontMaxText {
			break
		}
		if r >= 'a' && r <= 'z' {
			r -= 'a' - 'A'
		}
		if r == ' ' {
			col++
			continue
		}
		glyph, ok := strokeFont[r]
		if !ok {
			glyph = fontUnknown
		}
		px, py, have := 0.0, 0.0, false
		for i := 0; i < len(glyph); i++ {
			switch c := glyph[i]; {
			case c == '|':
				have = false
			case c >= '0' && c <= '9' && i+1 < len(glyph):
				x := float64(col*5) + float64(c-'0')
				y := float64(glyph[i+1] - '0')
				i++
				if have {
					out = append(out, [4]float64{px, py, x, y})
				}
				px, py, have = x, y, true
			}
		}
		col++
	}
	return out
}
