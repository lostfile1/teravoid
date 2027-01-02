extends RefCounted
## Placed objects: shapes, drawing and collision maths.

const BOX := 1
const WEDGE := 2
const COMPUTER := 3
const SWITCH := 4
const LAMP := 5
const TIMER := 6
const GATE := 7
const PLANT := 8  # ch = species, see plants.gd
const DISPLAY := 9   # text = name of the computer whose screen it shows
const TERMINAL := 10 # text = name of the computer you type to
const DOOR := 11     # slides up while its channel is on
const SLIDER := 12   # slides sideways by its own width while its channel is on
const LIFT := 13     # rises by <text> metres while its channel is on; carries you
const PISTON := 14   # pushes forward by <text> metres while its channel is on
const SIGN := 15     # shows its text
const SEAT := 16     # press E to sit
const PLATE := 17    # pressure plate: channel on while someone stands on it
const TRIPWIRE := 18 # walk-through beam: channel on while someone is inside
const CYLINDER := 19
const SPHERE := 20
const ARCH := 21
const CAMERA := 22   # text = the computer it reports to
const SPEAKER := 23  # text = its name; computers play tunes on it
const AND := 24      # logic gate: on while every input is on (o.ports = inputs, o.ch = result)
const OR := 25       # logic gate: on while any input is on
const NOT := 26      # logic gate: on while its input is off
const DELAY := 27    # logic gate: follows its input <text> seconds later
const DISK := 28     # text = a Lua module computers nearby can require()
const TILL := 29     # shop counter: text = price / what for / seconds; E pays, its channel switches on
const RADIO := 30    # text = a frequency; computers within 16 m broadcast and listen on it
const VENDOR := 31   # shop counter that hands something over: text = price / what it is / "build name" or "letter text"
const KIND_MAX := 31  # keep in step with the server

const PALETTE: Array[Color] = [
	Color("00e5ff"), Color("ff2e97"), Color("ffe94a"), Color("4dff88"),
	Color("ff9a3c"), Color("a02bff"), Color("f4f4ff"), Color("ff4444"),
]

# name, kind, size (x, y, z) in metres
const PIECES := [
	["cube", BOX, Vector3(2, 2, 2)],
	["floor", BOX, Vector3(4, 0.5, 4)],
	["wall", BOX, Vector3(4, 3, 0.5)],
	["pillar", BOX, Vector3(0.5, 4, 0.5)],
	["ramp", WEDGE, Vector3(2, 2, 4)],
	["computer", COMPUTER, Vector3(1, 1, 1)],
	["switch", SWITCH, Vector3(0.5, 0.5, 0.5)],
	["lamp", LAMP, Vector3(1, 1, 1)],
	["timer", TIMER, Vector3(0.5, 0.5, 0.5)],
	["gate", GATE, Vector3(3, 4, 0.5)],
	["display", DISPLAY, Vector3(4, 3, 0.5)],
	["big screen", DISPLAY, Vector3(12, 7, 0.5)],  # the same thing, wall sized
	["terminal", TERMINAL, Vector3(1, 1, 0.5)],
	["door", DOOR, Vector3(2, 3, 0.5)],
	["slider", SLIDER, Vector3(2, 3, 0.5)],
	["lift", LIFT, Vector3(3, 0.5, 3)],
	["piston", PISTON, Vector3(1, 1, 1)],
	["sign", SIGN, Vector3(3, 1.5, 0.5)],
	["seat", SEAT, Vector3(1, 0.5, 1)],
	["plate", PLATE, Vector3(2, 0.5, 2)],
	["tripwire", TRIPWIRE, Vector3(3, 2, 0.5)],
	["cylinder", CYLINDER, Vector3(2, 4, 2)],
	["sphere", SPHERE, Vector3(3, 3, 3)],
	["arch", ARCH, Vector3(4, 4, 1)],
	["camera", CAMERA, Vector3(0.5, 0.5, 0.5)],
	["speaker", SPEAKER, Vector3(1, 1, 0.5)],
	["and gate", AND, Vector3(1, 0.5, 1)],
	["or gate", OR, Vector3(1, 0.5, 1)],
	["not gate", NOT, Vector3(1, 0.5, 1)],
	["delay", DELAY, Vector3(1, 0.5, 1)],
	["disk", DISK, Vector3(1, 0.5, 1)],
	["till", TILL, Vector3(1, 1.5, 1)],
	["radio", RADIO, Vector3(1, 1, 0.5)],
	["vendor", VENDOR, Vector3(1, 2, 1)],
	# plants you can plant yourself (walk-through, like the wild ones)
	["palm", PLANT, Vector3(1, 3, 1), 0],
	["pine", PLANT, Vector3(1, 3, 1), 1],
	["orb tree", PLANT, Vector3(1, 3, 1), 2],
	["helix", PLANT, Vector3(1, 3, 1), 3],
	["crystals", PLANT, Vector3(1, 3, 1), 4],
	["grass", PLANT, Vector3(1, 1, 1), 5],
	["flower", PLANT, Vector3(1, 2, 1), 6],
]


## Pieces that move when their channel turns on.
static func is_mover(kind: int) -> bool:
	return kind == DOOR or kind == SLIDER or kind == LIFT or kind == PISTON


static func _metres(text: String, fallback: float, most: float) -> float:
	var t := text.strip_edges()
	return clampf(float(t), 0.5, most) if t.is_valid_float() else fallback


## How far a mover travels when fully on, in chunk axes.
static func travel(o: Dictionary) -> Vector3:
	match int(o.kind):
		DOOR:
			return Vector3(0, o.sy, 0)
		SLIDER:
			var r := rot_xz(o.sx, 0, o.rot)
			return Vector3(r.x, 0, r.y)
		LIFT:
			return Vector3(0, _metres(o.text, 4.0, 32.0), 0)
		PISTON:
			var r := rot_xz(0, -_metres(o.text, 2.0, 16.0), o.rot)
			return Vector3(r.x, 0, r.y)
	return Vector3.ZERO


## Logic gates: their channel is their result, their ports are their inputs.
## What a kind of piece is called ("switch", "lamp", ...).
static func kind_name(kind: int) -> String:
	for piece in PIECES:
		if int(piece[1]) == kind:
			return String(piece[0])
	return "piece"


static func is_logic(kind: int) -> bool:
	return kind >= AND and kind <= DELAY


## Pieces that sit on a logic channel, so a wire can be run to them.
static func uses_channel(kind: int) -> bool:
	return kind in [SWITCH, LAMP, TIMER, DOOR, SLIDER, LIFT, PISTON, PLATE, TRIPWIRE, TILL]


## Where a wire meets a piece, in its chunk's axes: the middle of its base.
static func wire_point(o: Dictionary) -> Vector3:
	return Vector3(o.x, o.y + 0.07, o.z)


## Things you can walk through.
static func passable(kind: int) -> bool:
	return kind == GATE or kind == PLANT or kind == TRIPWIRE


## The solid parts of a piece, relative to its chunk corner. Most pieces are
## one box; an arch is two posts and a beam, so you can walk through it.
static func solid_boxes(o: Dictionary) -> Array[AABB]:
	var b := bounds(o)
	if o.kind != ARCH:
		return [b]
	var post: float = o.sx * 0.15
	var out: Array[AABB] = []
	for side: float in [-1.0, 1.0]:
		var c := corner(o, side * (o.sx * 0.5 - post * 0.5), 0, 0)
		var h := rot_xz(post * 0.5, o.sz * 0.5, o.rot).abs()
		out.append(AABB(Vector3(c.x - h.x, o.y, c.z - h.y), Vector3(h.x * 2.0, o.sy, h.y * 2.0)))
	out.append(AABB(Vector3(b.position.x, o.y + o.sy * 0.72, b.position.z), Vector3(b.size.x, o.sy * 0.28, b.size.z)))
	return out


## The logic channel that opens a gate ("name>target@5"), or -1 if it is always open.
static func gate_channel(text: String) -> int:
	var at := text.find("@")
	if at < 0 or not text.substr(at + 1).strip_edges().is_valid_int():
		return -1
	return int(text.substr(at + 1).strip_edges())

const BOX_EDGES := [0, 1, 1, 3, 3, 2, 2, 0, 4, 5, 5, 7, 7, 6, 6, 4, 0, 4, 1, 5, 2, 6, 3, 7]
const BOX_TRIS := [0, 1, 3, 0, 3, 2, 4, 7, 5, 4, 6, 7, 0, 4, 5, 0, 5, 1, 2, 3, 7, 2, 7, 6, 0, 2, 6, 0, 6, 4, 1, 5, 7, 1, 7, 3]


## Rotate a horizontal offset by rot quarter turns.
static func rot_xz(x: float, z: float, rot: int) -> Vector2:
	match rot & 3:
		1: return Vector2(-z, x)
		2: return Vector2(-x, -z)
		3: return Vector2(z, -x)
	return Vector2(x, z)


## Half size on the world axes after rotation.
static func half(o: Dictionary) -> Vector2:
	if int(o.rot) & 1:
		return Vector2(o.sz * 0.5, o.sx * 0.5)
	return Vector2(o.sx * 0.5, o.sz * 0.5)


## Bounding box, relative to the object's chunk corner.
static func bounds(o: Dictionary) -> AABB:
	var h := half(o)
	return AABB(Vector3(o.x - h.x, o.y, o.z - h.y), Vector3(h.x * 2.0, o.sy, h.y * 2.0))


## Height of the top surface under a point (dx, dz are relative to the centre).
static func top_at(o: Dictionary, dx: float, dz: float) -> float:
	if o.kind != WEDGE:
		return o.y + o.sy
	var l := rot_xz(dx, dz, (4 - int(o.rot)) & 3)
	return o.y + o.sy * clampf((l.y + o.sz * 0.5) / o.sz, 0.0, 1.0)


static func corner(o: Dictionary, lx: float, ly: float, lz: float) -> Vector3:
	var r := rot_xz(lx, lz, o.rot)
	return Vector3(o.x + r.x, o.y + ly, o.z + r.y)


## Adds one object to the vertex/index arrays. lit = its logic channel is on.
static func add_shape(o: Dictionary, lit: bool, verts: PackedVector3Array, cols: PackedColorArray,
		fcols: PackedColorArray, lines: PackedInt32Array, tris: PackedInt32Array) -> void:
	if o.kind == PLANT:
		return  # drawn with the other plants
	if o.kind == CYLINDER or o.kind == SPHERE or o.kind == ARCH:
		_add_round(o, verts, cols, fcols, lines, tris)
		return
	var col: Color = PALETTE[int(o.color) % PALETTE.size()]
	var fill := Color.BLACK
	if lit and (o.kind == LAMP or o.kind == SWITCH or o.kind == TIMER):
		fill = col
	var hx: float = o.sx * 0.5
	var hz: float = o.sz * 0.5
	var base := verts.size()
	var top_low: float = 0.0 if o.kind == WEDGE else o.sy
	# corners: bit0 = +x, bit1 = +z, bit2 = top
	for i in 8:
		var lx := hx if i & 1 else -hx
		var lz := hz if i & 2 else -hz
		var ly := 0.0
		if i & 4:
			ly = o.sy if i & 2 else top_low
		verts.append(corner(o, lx, ly, lz))
		cols.append(col)
		fcols.append(fill)
	for e in BOX_EDGES:
		lines.append(base + e)
	if o.kind != GATE and o.kind != TRIPWIRE:  # gates and tripwires are see-through
		for t in BOX_TRIS:
			tris.append(base + t)

	# extra detail lines per kind, drawn on the front (-z) face or the top
	var extra: Array = []
	match int(o.kind):
		TERMINAL:  # a little keyboard on top
			for i in 3:
				var z: float = -hz + (i + 1) * o.sz / 4.0
				extra.append_array([[-hx * 0.7, o.sy, z], [hx * 0.7, o.sy, z]])
		DOOR, SLIDER:  # handle
			extra = [[hx * 0.6, o.sy * 0.45, -hz], [hx * 0.6, o.sy * 0.55, -hz]]
		LIFT:  # cross on the deck
			extra = [[-hx, o.sy, -hz], [hx, o.sy, hz], [hx, o.sy, -hz], [-hx, o.sy, hz]]
		PISTON:  # arrow on the pushing face
			extra = [[0, o.sy * 0.2, -hz], [0, o.sy * 0.8, -hz], [-hx * 0.5, o.sy * 0.5, -hz], [0, o.sy * 0.8, -hz],
				[hx * 0.5, o.sy * 0.5, -hz], [0, o.sy * 0.8, -hz]]
		AND:  # the "D" of circuit diagrams, drawn on top; inputs on the left
			var a := hx * 0.6
			var b := hz * 0.6
			extra = [[-a, o.sy, -b], [-a, o.sy, b], [-a, o.sy, -b], [0, o.sy, -b], [-a, o.sy, b], [0, o.sy, b],
				[0, o.sy, -b], [a * 0.7, o.sy, -b * 0.6], [a * 0.7, o.sy, -b * 0.6], [a, o.sy, 0],
				[a, o.sy, 0], [a * 0.7, o.sy, b * 0.6], [a * 0.7, o.sy, b * 0.6], [0, o.sy, b]]
		OR:  # the pointed shield
			var a := hx * 0.6
			var b := hz * 0.6
			extra = [[-a, o.sy, -b], [-a * 0.5, o.sy, 0], [-a * 0.5, o.sy, 0], [-a, o.sy, b],
				[-a, o.sy, -b], [a * 0.2, o.sy, -b * 0.8], [a * 0.2, o.sy, -b * 0.8], [a, o.sy, 0],
				[a, o.sy, 0], [a * 0.2, o.sy, b * 0.8], [a * 0.2, o.sy, b * 0.8], [-a, o.sy, b]]
		NOT:  # triangle with a dot on its point
			var a := hx * 0.6
			var b := hz * 0.6
			extra = [[-a, o.sy, -b], [-a, o.sy, b], [-a, o.sy, -b], [a * 0.5, o.sy, 0], [-a, o.sy, b], [a * 0.5, o.sy, 0],
				[a * 0.5, o.sy, 0], [a * 0.75, o.sy, -b * 0.25], [a * 0.75, o.sy, -b * 0.25], [a, o.sy, 0],
				[a, o.sy, 0], [a * 0.75, o.sy, b * 0.25], [a * 0.75, o.sy, b * 0.25], [a * 0.5, o.sy, 0]]
		DELAY:  # hourglass
			var a := hx * 0.5
			var b := hz * 0.6
			extra = [[-a, o.sy, -b], [a, o.sy, -b], [-a, o.sy, b], [a, o.sy, b], [-a, o.sy, -b], [a, o.sy, b], [a, o.sy, -b], [-a, o.sy, b]]
		DISK:  # a floppy: shutter and label
			var a := hx * 0.7
			var b := hz * 0.7
			extra = [[-a * 0.5, o.sy, -b], [-a * 0.5, o.sy, -b * 0.4], [-a * 0.5, o.sy, -b * 0.4], [a * 0.5, o.sy, -b * 0.4],
				[a * 0.5, o.sy, -b * 0.4], [a * 0.5, o.sy, -b], [-a * 0.7, o.sy, b], [-a * 0.7, o.sy, b * 0.1],
				[-a * 0.7, o.sy, b * 0.1], [a * 0.7, o.sy, b * 0.1], [a * 0.7, o.sy, b * 0.1], [a * 0.7, o.sy, b]]
		TILL:  # a coin on the front, and a slot on top that glows while it is on
			var r := minf(hx, o.sy * 0.5) * 0.55
			var cy: float = o.sy * 0.55
			for k in 8:
				var a0 := TAU * k / 8.0
				var a1 := TAU * (k + 1) / 8.0
				extra.append_array([[cos(a0) * r, cy + sin(a0) * r, -hz], [cos(a1) * r, cy + sin(a1) * r, -hz]])
			extra.append_array([[0, cy - r * 0.55, -hz], [0, cy + r * 0.55, -hz]])
			extra.append_array([[-hx * 0.5, o.sy, 0], [hx * 0.5, o.sy, 0]])
			if lit:
				extra.append_array([[-hx * 0.5, o.sy, -hz * 0.3], [hx * 0.5, o.sy, -hz * 0.3], [-hx * 0.5, o.sy, hz * 0.3], [hx * 0.5, o.sy, hz * 0.3]])
		VENDOR:  # a window in the upper half, a tray below it, and a coin slot
			var wy0: float = o.sy * 0.5
			var wy1: float = o.sy * 0.9
			extra = [[-hx * 0.7, wy0, -hz], [hx * 0.7, wy0, -hz], [hx * 0.7, wy0, -hz], [hx * 0.7, wy1, -hz],
				[hx * 0.7, wy1, -hz], [-hx * 0.7, wy1, -hz], [-hx * 0.7, wy1, -hz], [-hx * 0.7, wy0, -hz],
				[-hx * 0.5, o.sy * 0.12, -hz], [hx * 0.5, o.sy * 0.12, -hz], [-hx * 0.5, o.sy * 0.12, -hz], [-hx * 0.5, o.sy * 0.25, -hz],
				[hx * 0.5, o.sy * 0.12, -hz], [hx * 0.5, o.sy * 0.25, -hz], [-hx * 0.5, o.sy * 0.25, -hz], [hx * 0.5, o.sy * 0.25, -hz],
				[hx * 0.85, o.sy * 0.36, -hz], [hx * 0.85, o.sy * 0.44, -hz]]
		RADIO:  # an aerial, and waves coming off it
			var top: float = o.sy + 1.2
			extra = [[hx * 0.6, o.sy, 0], [hx * 0.6, top, 0]]
			for k: float in [0.25, 0.45]:
				extra.append_array([[hx * 0.6 - k, top - k, 0], [hx * 0.6 - k * 1.5, top, 0], [hx * 0.6 - k * 1.5, top, 0], [hx * 0.6 - k, top + k, 0]])
			extra.append_array([[-hx * 0.7, o.sy * 0.3, -hz], [hx * 0.7, o.sy * 0.3, -hz], [-hx * 0.7, o.sy * 0.5, -hz], [hx * 0.7, o.sy * 0.5, -hz],
				[-hx * 0.7, o.sy * 0.7, -hz], [hx * 0.7, o.sy * 0.7, -hz]])
		COMPUTER, DISPLAY:
			var m := 0.15
			extra = [[-hx + m, o.sy - m, -hz], [hx - m, o.sy - m, -hz], [hx - m, o.sy - m, -hz], [hx - m, m * 2, -hz],
				[hx - m, m * 2, -hz], [-hx + m, m * 2, -hz], [-hx + m, m * 2, -hz], [-hx + m, o.sy - m, -hz]]
		TIMER, PLATE:
			extra = [[-hx, o.sy, -hz], [hx, o.sy, hz], [hx, o.sy, -hz], [-hx, o.sy, hz]]
		CAMERA:  # lens
			extra = [[-hx * 0.5, o.sy * 0.5, -hz], [0, o.sy * 0.85, -hz], [0, o.sy * 0.85, -hz], [hx * 0.5, o.sy * 0.5, -hz],
				[hx * 0.5, o.sy * 0.5, -hz], [0, o.sy * 0.15, -hz], [0, o.sy * 0.15, -hz], [-hx * 0.5, o.sy * 0.5, -hz]]
		SPEAKER:  # cone
			for k: float in [0.7, 0.4]:
				extra.append_array([[-hx * k, o.sy * (0.5 - k * 0.5), -hz], [hx * k, o.sy * (0.5 - k * 0.5), -hz],
					[hx * k, o.sy * (0.5 - k * 0.5), -hz], [hx * k, o.sy * (0.5 + k * 0.5), -hz],
					[hx * k, o.sy * (0.5 + k * 0.5), -hz], [-hx * k, o.sy * (0.5 + k * 0.5), -hz],
					[-hx * k, o.sy * (0.5 + k * 0.5), -hz], [-hx * k, o.sy * (0.5 - k * 0.5), -hz]])
		TRIPWIRE:  # the beam itself
			extra = [[-hx, o.sy * 0.5, 0], [hx, o.sy * 0.5, 0]]
		SEAT:  # backrest
			extra = [[-hx, o.sy, hz], [-hx, o.sy + 0.6, hz], [-hx, o.sy + 0.6, hz], [hx, o.sy + 0.6, hz],
				[hx, o.sy + 0.6, hz], [hx, o.sy, hz]]
		SWITCH:
			extra = [[0, o.sy, 0], [0, o.sy + 0.3, -0.15 if lit else 0.15]]
		GATE:
			var m := 0.3
			extra = [[-hx + m, 0, 0], [-hx + m, o.sy - m, 0], [-hx + m, o.sy - m, 0], [hx - m, o.sy - m, 0],
				[hx - m, o.sy - m, 0], [hx - m, 0, 0]]
			if not lit:  # a closed gate is crossed out
				extra.append_array([[-hx + m, 0, 0], [hx - m, o.sy - m, 0], [hx - m, 0, 0], [-hx + m, o.sy - m, 0]])
	for p in extra:
		lines.append(verts.size())
		verts.append(corner(o, p[0], p[1], p[2]))
		cols.append(col)
		fcols.append(Color.BLACK)


const ROUND := 12  # sides used for curves


static func _add_round(o: Dictionary, verts: PackedVector3Array, cols: PackedColorArray,
		fcols: PackedColorArray, lines: PackedInt32Array, tris: PackedInt32Array) -> void:
	var col: Color = PALETTE[int(o.color) % PALETTE.size()]
	var hx: float = o.sx * 0.5
	var hz: float = o.sz * 0.5
	var base := verts.size()
	var add := func(lx: float, ly: float, lz: float) -> int:
		verts.append(corner(o, lx, ly, lz))
		cols.append(col)
		fcols.append(Color.BLACK)
		return verts.size() - 1
	match int(o.kind):
		CYLINDER:
			for i in ROUND:
				var a := i * TAU / ROUND
				add.call(cos(a) * hx, 0, sin(a) * hz)
				add.call(cos(a) * hx, o.sy, sin(a) * hz)
			var top_mid: int = add.call(0, o.sy, 0)
			for i in ROUND:
				var b0 := base + i * 2
				var b1 := base + ((i + 1) % ROUND) * 2
				lines.append_array([b0, b1, b0 + 1, b1 + 1])
				if i % 3 == 0:
					lines.append_array([b0, b0 + 1])
				tris.append_array([b0, b0 + 1, b1, b1, b0 + 1, b1 + 1, b0 + 1, top_mid, b1 + 1])
		SPHERE:
			var rings := 6
			for r in rings + 1:
				var lat := -PI * 0.5 + r * PI / rings
				for i in ROUND:
					var a := i * TAU / ROUND
					add.call(cos(a) * cos(lat) * hx, o.sy * 0.5 + sin(lat) * o.sy * 0.5, sin(a) * cos(lat) * hz)
			for r in rings:
				for i in ROUND:
					var p0 := base + r * ROUND + i
					var p1 := base + r * ROUND + (i + 1) % ROUND
					var q0 := p0 + ROUND
					var q1 := p1 + ROUND
					if r > 0 and r % 2 == 1:
						lines.append_array([p0, p1])
					if i % 2 == 0:
						lines.append_array([p0, q0])
					tris.append_array([p0, q0, p1, p1, q0, q1])
		ARCH:  # outline of the doorway on the front and the back, joined at the corners
			var post: float = o.sx * 0.15
			var inner := hx - post
			var spring: float = maxf(o.sy - post - inner, o.sy * 0.3)  # where the curve starts
			for face: float in [-hz, hz]:
				var first := verts.size()
				add.call(-hx, 0, face)
				add.call(-hx, o.sy, face)
				add.call(hx, o.sy, face)
				add.call(hx, 0, face)
				add.call(inner, 0, face)
				for i in ROUND / 2 + 1:
					var a := i * PI / (ROUND / 2.0)
					add.call(cos(a) * inner, spring + sin(a) * (o.sy - post - spring), face)
				add.call(-inner, 0, face)
				var count := verts.size() - first
				for i in count:
					lines.append_array([first + i, first + (i + 1) % count])
			var per := (verts.size() - base) / 2
			for i in [0, 1, 2, 3, 4, per - 1]:
				lines.append_array([base + i, base + per + i])


## Mesh for a list of objects. Surface 0 = fill, surface 1 = lines (when present).
## Moving pieces are left out unless movers is true: each of those gets its
## own mesh so it can slide without redrawing everything else.
static func build_mesh(objs: Array, channels: Dictionary, movers := false) -> ArrayMesh:
	var verts := PackedVector3Array()
	var cols := PackedColorArray()
	var fcols := PackedColorArray()
	var lines := PackedInt32Array()
	var tris := PackedInt32Array()
	for o in objs:
		var lit: bool = channels.get(int(o.ch), 0.0) != 0.0
		if o.kind == GATE:  # for a gate, lit means open
			var gc := gate_channel(o.text)
			lit = gc < 0 or channels.get(gc, 0.0) != 0.0
		if is_mover(o.kind) != movers:
			continue
		add_shape(o, lit, verts, cols, fcols, lines, tris)
	var mesh := ArrayMesh.new()
	if verts.is_empty():
		return mesh
	var arr := []
	if tris.is_empty():
		tris = PackedInt32Array([0, 0, 0])
	arr.resize(Mesh.ARRAY_MAX)
	arr[Mesh.ARRAY_VERTEX] = verts
	arr[Mesh.ARRAY_COLOR] = fcols
	arr[Mesh.ARRAY_INDEX] = tris
	mesh.add_surface_from_arrays(Mesh.PRIMITIVE_TRIANGLES, arr)
	arr = []
	arr.resize(Mesh.ARRAY_MAX)
	arr[Mesh.ARRAY_VERTEX] = verts
	arr[Mesh.ARRAY_COLOR] = cols
	arr[Mesh.ARRAY_INDEX] = lines
	mesh.add_surface_from_arrays(Mesh.PRIMITIVE_LINES, arr)
	return mesh


## Ray against a box. Returns [distance, normal] or [] when it misses.
static func ray_box(origin: Vector3, dir: Vector3, box: AABB) -> Array:
	var tmin := 0.0
	var tmax := 1e9
	var normal := Vector3.ZERO
	for a in 3:
		var lo: float = box.position[a]
		var hi: float = box.position[a] + box.size[a]
		if absf(dir[a]) < 1e-9:
			if origin[a] < lo or origin[a] > hi:
				return []
			continue
		var t1: float = (lo - origin[a]) / dir[a]
		var t2: float = (hi - origin[a]) / dir[a]
		var n := Vector3.ZERO
		n[a] = -1.0
		if t1 > t2:
			var tmp := t1
			t1 = t2
			t2 = tmp
			n[a] = 1.0
		if t1 > tmin:
			tmin = t1
			normal = n
		tmax = minf(tmax, t2)
		if tmin > tmax:
			return []
	if normal == Vector3.ZERO:
		return []  # started inside the box
	return [tmin, normal]


## A till's text: price, what the money is for, seconds its wire stays on.
static func till_spec(text: String) -> Dictionary:
	var lines := text.split("\n")
	var first := lines[0].strip_edges().replace(",", "") if lines.size() > 0 else ""
	var price := int(first) if first.is_valid_int() and int(first) > 0 else 0
	var secs := 3.0
	if lines.size() > 2 and lines[2].strip_edges().is_valid_float():
		secs = clampf(float(lines[2].strip_edges()), 0.5, 600.0)
	return {"price": price, "label": lines[1].strip_edges() if lines.size() > 1 else "", "seconds": secs}


## The frequency a radio's text tunes it to (the server reads it the same way).
static func radio_freq(text: String) -> String:
	var out := ""
	for ch in text.split("\n")[0].strip_edges().to_lower():
		if (ch >= "a" and ch <= "z") or (ch >= "0" and ch <= "9") or ch == "." or ch == "-" or ch == "_":
			out += ch
		elif ch == " ":
			out += "-"
		if out.length() >= 24:
			break
	return out


## A vendor's text: price, what it is, and "build <name>" or "letter <text>".
static func vend_spec(text: String) -> Dictionary:
	var lines := text.split("\n")
	var first := lines[0].strip_edges().replace(",", "") if lines.size() > 0 else ""
	var price := int(first) if first.is_valid_int() and int(first) > 0 else 0
	var kind := ""
	var arg := ""
	if lines.size() > 2:
		var third := lines[2].strip_edges()
		var word := third.get_slice(" ", 0).to_lower()
		if (word == "build" or word == "letter") and third.length() > word.length() + 1:
			kind = word
			arg = third.substr(word.length() + 1).strip_edges()
	var label := lines[1].strip_edges() if lines.size() > 1 else ""
	if label == "":
		label = "a letter" if kind == "letter" else ("%s %s" % [kind, arg]).strip_edges()
	return {"price": price, "label": label, "kind": kind, "arg": arg}
