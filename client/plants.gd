extends RefCounted
## Vector flora, drawn the way an old vector arcade screen would: straight
## strokes, hard angles, simple wire solids, and only two neon colours per
## plant, chosen to stand out against the ground they grow on.
##
## Plants are not stored anywhere: they grow from the world seed and the
## chunk coordinates, so every player sees the same ones, and they follow the
## terrain when it is edited. Players can clear them with the clear brush
## (that part is stored, as a small mask per chunk). You can walk through
## them. Vertex alpha = how much a point sways.
##
## Lowlands: vector palms and orb trees.  Hills: wire pines, orb trees and
## helix stalks.  Peaks: crystal clusters and helix stalks.
## Everywhere: equaliser grass and dish flowers.

const Terrain = preload("res://terrain.gd")

const MAGENTA := Color("ff2e97")
const YELLOW := Color("ffe94a")
const CYAN := Color("00e5ff")
const ICE := Color("d8fbff")
const VIOLET := Color("b455ff")

const MASK_CELLS := 16  # the "plants cleared" mask is 16 x 16 cells of 4 m


static func _mix(a: int, b: int, c: int) -> int:
	var h := a ^ (b * -7046029254386353131)
	h = (h ^ (h >> 31)) * -4658895280553007687
	h ^= c * -3335678366873096957
	h = (h ^ (h >> 29)) * -7046029254386353131
	return h ^ (h >> 32)


## Smooth 0..1 value that changes slowly from chunk to chunk, so plants grow
## in groves with clearings between them.
static func _patch(wseed: int, cx: int, cz: int, salt: int) -> float:
	var x0 := cx >> 2
	var z0 := cz >> 2
	var fx := (cx & 3) / 4.0
	var fz := (cz & 3) / 4.0
	var v := [0.0, 0.0, 0.0, 0.0]
	for i in 4:
		v[i] = (_mix(wseed + salt, x0 + (i & 1), z0 + (i >> 1)) & 0xFFFF) / 65535.0
	return lerpf(lerpf(v[0], v[1], fx), lerpf(v[2], v[3], fx), fz)


static func is_cleared(mask: Array, x: float, z: float) -> bool:
	var i := clampi(int(z / 4.0), 0, MASK_CELLS - 1) * MASK_CELLS + clampi(int(x / 4.0), 0, MASK_CELLS - 1)
	return (int(mask[i >> 6]) >> (i & 63)) & 1 == 1


static func build(wseed: int, cx: int, cz: int, h: PackedFloat32Array, objs: Array, mask: Array) -> ArrayMesh:
	var rng := RandomNumberGenerator.new()
	rng.seed = _mix(wseed, cx, cz)
	var pts := PackedVector3Array()
	var cols := PackedColorArray()
	var grove := _patch(wseed, cx, cz, 11)
	var big := int(pow(grove, 1.6) * 20.0)
	var small := int(_patch(wseed, cx, cz, 23) * 22.0) + 2
	for i in big + small:
		var x := rng.randf_range(1.0, Terrain.SIZE - 1.0)
		var z := rng.randf_range(1.0, Terrain.SIZE - 1.0)
		var roll := rng.randf()
		var plant_seed := rng.randi()
		var y := Terrain.sample(h, x, z)
		# not on steep ground, not where a player cleared, not through a build
		var slope := absf(Terrain.sample(h, x + 1.0, z) - y) + absf(Terrain.sample(h, x, z + 1.0) - y)
		if slope > 1.3 or y < Terrain.WATER + 0.3 or is_cleared(mask, x, z) or _covered(objs, x, z):
			continue
		var r := RandomNumberGenerator.new()
		r.seed = plant_seed
		var base := Vector3(x, y, z)
		# two colours per plant, picked against the colour of the ground here
		var main := MAGENTA
		var accent := YELLOW
		if y >= 110.0:
			main = ICE
			accent = VIOLET
		elif y >= 20.0:
			main = CYAN
			accent = ICE
		if i < big:
			if y < 20.0:
				if roll < 0.8:
					_palm(r, base, main, accent, pts, cols)
				else:
					_orb_tree(r, base, main, accent, pts, cols)
			elif y < 110.0:
				if roll < 0.55:
					_pine(r, base, main, accent, pts, cols)
				elif roll < 0.85:
					_orb_tree(r, base, main, accent, pts, cols)
				else:
					_helix(r, base, main, accent, pts, cols)
			elif roll < 0.8:
				_crystals(r, base, main, accent, pts, cols)
			else:
				_helix(r, base, main, accent, pts, cols)
		elif roll < 0.72:
			_equaliser(r, base, main, accent, pts, cols)
		else:
			_dish(r, base, main, accent, pts, cols)
	for o in objs:  # plants somebody planted
		if o.kind == 8:
			_planted(o, pts, cols)
	return _mesh(pts, cols)


## One planted object, for the placement preview.
static func single(o: Dictionary) -> ArrayMesh:
	var pts := PackedVector3Array()
	var cols := PackedColorArray()
	_planted(o, pts, cols)
	return _mesh(pts, cols)


static func _planted(o: Dictionary, pts: PackedVector3Array, cols: PackedColorArray) -> void:
	var r := RandomNumberGenerator.new()
	r.seed = _mix(int(o.id), roundi(o.x * 4.0), roundi(o.z * 4.0))
	var base := Vector3(o.x, o.y, o.z)
	var pal: Array[Color] = [CYAN, MAGENTA, YELLOW, Color("4dff88"), Color("ff9a3c"), VIOLET, ICE, Color("ff4444")]
	var main: Color = pal[int(o.color) % pal.size()]
	var accent := YELLOW if main != YELLOW else MAGENTA
	match int(o.ch):
		0: _palm(r, base, main, accent, pts, cols)
		1: _pine(r, base, main, accent, pts, cols)
		2: _orb_tree(r, base, main, accent, pts, cols)
		3: _helix(r, base, main, accent, pts, cols)
		4: _crystals(r, base, main, accent, pts, cols)
		5: _equaliser(r, base, main, accent, pts, cols)
		_: _dish(r, base, main, accent, pts, cols)


static func _mesh(pts: PackedVector3Array, cols: PackedColorArray) -> ArrayMesh:
	if pts.is_empty():
		return null
	var arr := []
	arr.resize(Mesh.ARRAY_MAX)
	arr[Mesh.ARRAY_VERTEX] = pts
	arr[Mesh.ARRAY_COLOR] = cols
	var mesh := ArrayMesh.new()
	mesh.add_surface_from_arrays(Mesh.PRIMITIVE_LINES, arr)
	return mesh


static func _covered(objs: Array, x: float, z: float) -> bool:
	for o in objs:
		if o.kind == 8:
			continue
		var hx: float = (o.sz if int(o.rot) & 1 else o.sx) * 0.5 + 0.6
		var hz: float = (o.sx if int(o.rot) & 1 else o.sz) * 0.5 + 0.6
		if absf(x - o.x) < hx and absf(z - o.z) < hz:
			return true
	return false


static func _seg(pts: PackedVector3Array, cols: PackedColorArray, a: Vector3, b: Vector3,
		col: Color, sa: float, sb: float) -> void:
	pts.append(a)
	pts.append(b)
	cols.append(Color(col.r, col.g, col.b, sa))
	cols.append(Color(col.r, col.g, col.b, sb))


static func _loop(pts: PackedVector3Array, cols: PackedColorArray, ring: Array, col: Color, sway: float) -> void:
	for i in ring.size():
		_seg(pts, cols, ring[i], ring[(i + 1) % ring.size()], col, sway, sway)


## Palm: a trunk of three straight strokes with a kink, and fronds drawn as
## long drooping kites.
static func _palm(r: RandomNumberGenerator, base: Vector3, main: Color, accent: Color,
		pts: PackedVector3Array, cols: PackedColorArray) -> void:
	var height := r.randf_range(8.0, 14.0)
	var lean := Vector3(r.randf_range(-1.0, 1.0), 0, r.randf_range(-1.0, 1.0)).normalized()
	var p := base
	for i in 3:
		var t := (i + 1) / 3.0
		var q := base + Vector3(0, height * t, 0) + lean * height * 0.16 * t * t
		_seg(pts, cols, p, q, accent, (t - 1.0 / 3.0) * 0.4, t * 0.4)
		if i < 2:  # a tick at each kink
			var tick := Vector3(-lean.z, 0, lean.x) * 0.3
			_seg(pts, cols, q - tick, q + tick, accent, t * 0.4, t * 0.4)
		p = q
	var fronds := r.randi_range(7, 9)
	var spin := r.randf() * TAU
	for f in fronds:
		var a := spin + f * TAU / fronds
		var out := Vector3(cos(a), 0, sin(a))
		var side := Vector3(-out.z, 0, out.x)
		var reach := height * r.randf_range(0.3, 0.4)
		var elbow := p + out * reach * 0.45 + Vector3(0, reach * 0.22, 0)
		var tip := p + out * reach + Vector3(0, -reach * 0.42, 0)
		var w := reach * 0.13
		_seg(pts, cols, p, elbow + side * w, main, 0.4, 0.7)
		_seg(pts, cols, p, elbow - side * w, main, 0.4, 0.7)
		_seg(pts, cols, elbow + side * w, tip, main, 0.7, 1.0)
		_seg(pts, cols, elbow - side * w, tip, main, 0.7, 1.0)
		_seg(pts, cols, p, tip, main, 0.4, 1.0)  # midrib


## Pine: a pole carrying three stacked wire pyramids.
static func _pine(r: RandomNumberGenerator, base: Vector3, main: Color, accent: Color,
		pts: PackedVector3Array, cols: PackedColorArray) -> void:
	var height := r.randf_range(7.0, 13.0)
	var spin := r.randf() * TAU
	_seg(pts, cols, base, base + Vector3(0, height * 0.3, 0), accent, 0.0, 0.0)
	for tier in 3:
		var y0 := height * (0.22 + tier * 0.24)
		var y1 := y0 + height * 0.34
		var w := height * (0.26 - tier * 0.06)
		var apex := base + Vector3(0, y1, 0)
		var ring: Array = []
		for i in 4:
			var a := spin + i * TAU / 4.0 + tier * 0.4
			ring.append(base + Vector3(cos(a) * w, y0, sin(a) * w))
		_loop(pts, cols, ring, main, 0.1 * tier)
		for q in ring:
			_seg(pts, cols, q, apex, main, 0.1 * tier, 0.1 * (tier + 1))


## Orb tree: a pole carrying a wire icosahedron.
static func _orb_tree(r: RandomNumberGenerator, base: Vector3, main: Color, accent: Color,
		pts: PackedVector3Array, cols: PackedColorArray) -> void:
	var height := r.randf_range(5.0, 9.0)
	var rad := height * r.randf_range(0.22, 0.3)
	var centre := base + Vector3(0, height, 0)
	_seg(pts, cols, base, centre - Vector3(0, rad, 0), accent, 0.0, 0.3)
	var g := 1.618034
	var v: Array[Vector3] = []
	for s1: float in [-1.0, 1.0]:
		for s2: float in [-1.0, 1.0]:
			v.append(Vector3(0, s1, s2 * g))
			v.append(Vector3(s1, s2 * g, 0))
			v.append(Vector3(s1 * g, 0, s2))
	var turn := Basis(Vector3.UP, r.randf() * TAU) * Basis(Vector3(1, 0, 0), r.randf() * TAU)
	var k := rad / v[0].length()
	for i in 12:
		for j in range(i + 1, 12):
			if v[i].distance_squared_to(v[j]) < 4.1:  # neighbours are 2 apart
				_seg(pts, cols, centre + turn * v[i] * k, centre + turn * v[j] * k, main, 0.35, 0.35)


## Helix: two strands twisting up around each other, joined by rungs.
static func _helix(r: RandomNumberGenerator, base: Vector3, main: Color, accent: Color,
		pts: PackedVector3Array, cols: PackedColorArray) -> void:
	var height := r.randf_range(4.0, 8.0)
	var rad := r.randf_range(0.45, 0.8)
	var steps := 14
	var spin := r.randf() * TAU
	var pa := Vector3.ZERO
	var pb := Vector3.ZERO
	for i in steps + 1:
		var t := float(i) / steps
		var a := spin + t * TAU * 1.75
		var off := Vector3(cos(a), 0, sin(a)) * rad
		var c := base + Vector3(0, height * t, 0)
		if i > 0:
			_seg(pts, cols, pa, c + off, main, t * 0.5, t * 0.5)
			_seg(pts, cols, pb, c - off, main, t * 0.5, t * 0.5)
		if i % 2 == 0:
			_seg(pts, cols, c + off, c - off, accent, t * 0.5, t * 0.5)
		pa = c + off
		pb = c - off


## Crystals: a cluster of tall wire shards.
static func _crystals(r: RandomNumberGenerator, base: Vector3, main: Color, accent: Color,
		pts: PackedVector3Array, cols: PackedColorArray) -> void:
	for c in r.randi_range(3, 6):
		var off := Vector3(r.randf_range(-1.6, 1.6), 0, r.randf_range(-1.6, 1.6))
		var height := r.randf_range(1.5, 6.5)
		var w := height * r.randf_range(0.11, 0.18)
		var tilt := Vector3(r.randf_range(-0.35, 0.35), 1, r.randf_range(-0.35, 0.35)).normalized()
		var foot := base + off
		var mid := foot + tilt * height * 0.35
		var tip := foot + tilt * height
		var col := main if c % 3 != 2 else accent
		var ring: Array = []
		var spin := r.randf() * TAU
		for i in 4:
			ring.append(mid + Vector3(cos(spin + i * TAU / 4.0), 0, sin(spin + i * TAU / 4.0)) * w)
		_loop(pts, cols, ring, col, 0.0)
		for q in ring:
			_seg(pts, cols, foot, q, col, 0.0, 0.0)
			_seg(pts, cols, q, tip, col, 0.0, 0.0)


## Equaliser grass: a row of upright bars of different heights, like the
## level meter on a stereo.
static func _equaliser(r: RandomNumberGenerator, base: Vector3, main: Color, accent: Color,
		pts: PackedVector3Array, cols: PackedColorArray) -> void:
	var a := r.randf() * TAU
	var along := Vector3(cos(a), 0, sin(a))
	var n := r.randi_range(5, 9)
	var peak := r.randf_range(0.9, 2.2)
	var phase := r.randf() * TAU
	for i in n:
		var foot := base + along * (i - (n - 1) * 0.5) * 0.3
		var height := peak * (0.25 + 0.75 * absf(sin(phase + i * 0.9)))
		var top := foot + Vector3(0, height, 0)
		_seg(pts, cols, foot, top, main, 0.0, 0.6)
		_seg(pts, cols, top - along * 0.09, top + along * 0.09, accent, 0.6, 0.6)


## Dish flower: a stalk topped with a tilted ring and spokes.
static func _dish(r: RandomNumberGenerator, base: Vector3, main: Color, accent: Color,
		pts: PackedVector3Array, cols: PackedColorArray) -> void:
	var height := r.randf_range(1.6, 3.4)
	var top := base + Vector3(0, height, 0)
	_seg(pts, cols, base, top, main, 0.0, 0.8)
	var n := r.randi_range(5, 8)
	var rad := r.randf_range(0.4, 0.75)
	var tilt := Basis(Vector3(1, 0, 0), r.randf_range(-0.5, 0.5)) * Basis(Vector3(0, 0, 1), r.randf_range(-0.5, 0.5))
	var ring: Array = []
	for i in n:
		var p := top + tilt * Vector3(cos(i * TAU / n) * rad, 0.15, sin(i * TAU / n) * rad)
		ring.append(p)
		_seg(pts, cols, top, p, accent, 0.8, 1.0)
	_loop(pts, cols, ring, accent, 1.0)
