extends RefCounted
## Landmarks: big relics scattered over the world, drawn as vector shapes.
## The server says where they are and what kind; this builds the lines.

const MONOLITH := 1
const RUINS := 2
const CRYSTALS := 3
const ISLAND := 4
const ZIGGURAT := 5
const RING := 6
const SPIRE := 7  # the Decade Spire

const COLOURS := {
	MONOLITH: Color("a02bff"), RUINS: Color("ffe94a"), CRYSTALS: Color("00e5ff"), ISLAND: Color("4dff88"),
	ZIGGURAT: Color("ff9a3c"), RING: Color("ff2e97"), SPIRE: Color("f4f4ff"),
}
const BEAM_FOUND := Color(0.0, 0.7, 0.8)  # the beam over a landmark you have found


static func _seg(v: PackedVector3Array, a: Vector3, b: Vector3) -> void:
	v.append(a)
	v.append(b)


## A box standing on y = base.y, centred on base in x and z.
static func _box(v: PackedVector3Array, base: Vector3, size: Vector3) -> void:
	var h := size * 0.5
	var c: Array[Vector3] = []
	for y in [0.0, size.y]:
		for corner in [Vector2(-1, -1), Vector2(1, -1), Vector2(1, 1), Vector2(-1, 1)]:
			c.append(base + Vector3(corner.x * h.x, y, corner.y * h.z))
	for i in 4:
		_seg(v, c[i], c[(i + 1) % 4])
		_seg(v, c[4 + i], c[4 + (i + 1) % 4])
		_seg(v, c[i], c[4 + i])


## A polygon of n sides lying flat, as a list of points.
static func _poly(centre: Vector3, radius: float, n: int, turn := 0.0) -> Array[Vector3]:
	var out: Array[Vector3] = []
	for i in n:
		var a := TAU * i / n + turn
		out.append(centre + Vector3(cos(a) * radius, 0, sin(a) * radius))
	return out


static func _loop(v: PackedVector3Array, pts: Array[Vector3]) -> void:
	for i in pts.size():
		_seg(v, pts[i], pts[(i + 1) % pts.size()])


static func _link(v: PackedVector3Array, a: Array[Vector3], b: Array[Vector3]) -> void:
	for i in a.size():
		_seg(v, a[i], b[i % b.size()])


## Lines for one landmark, standing at the origin. Returns [points, height].
static func build(kind: int, name: String) -> Array:
	var v := PackedVector3Array()
	var rng := RandomNumberGenerator.new()
	rng.seed = name.hash()
	var top := 30.0
	match kind:
		MONOLITH:
			_box(v, Vector3.ZERO, Vector3(11, 1.2, 8))
			_box(v, Vector3(0, 1.2, 0), Vector3(5, 32, 2.5))
			for z in [-1.25, 1.25]:  # an inset panel on each broad face
				var p: Array[Vector3] = [Vector3(-1.6, 4, z), Vector3(1.6, 4, z), Vector3(1.6, 30, z), Vector3(-1.6, 30, z)]
				_loop(v, p)
				for y in [10.0, 17.0, 24.0]:
					_seg(v, Vector3(-1.6, y, z), Vector3(1.6, y, z))
			top = 33.2
		RUINS:
			var n := 9
			var heights: Array[float] = []
			for i in n:
				heights.append(rng.randf_range(2.5, 13.0) if rng.randf() < 0.8 else 0.0)
			for i in n:
				var a := TAU * i / n
				var at := Vector3(cos(a) * 15.0, 0, sin(a) * 15.0)
				if heights[i] <= 0.0:  # this one fell over
					var along := Vector3(cos(a + 1.3), 0, sin(a + 1.3)) * 7.0
					for off in [Vector3(0, 0.1, 0), Vector3(0, 1.6, 0)]:
						_seg(v, at + off, at + along + off)
					_seg(v, at + Vector3(0, 0.1, 0), at + Vector3(0, 1.6, 0))
					_seg(v, at + along + Vector3(0, 0.1, 0), at + along + Vector3(0, 1.6, 0))
					continue
				_box(v, at, Vector3(1.8, heights[i], 1.8))
				var j := (i + 1) % n
				if heights[i] > 9.0 and heights[j] > 9.0:  # a lintel still joins two tall neighbours
					var b := TAU * j / n
					var hi := minf(heights[i], heights[j])
					_seg(v, at + Vector3(0, hi, 0), Vector3(cos(b) * 15.0, hi, sin(b) * 15.0))
					_seg(v, at + Vector3(0, hi - 1.2, 0), Vector3(cos(b) * 15.0, hi - 1.2, sin(b) * 15.0))
			_loop(v, _poly(Vector3(0, 0.3, 0), 5.0, 8))  # the altar in the middle
			_loop(v, _poly(Vector3(0, 1.5, 0), 4.0, 8))
			_link(v, _poly(Vector3(0, 0.3, 0), 5.0, 8), _poly(Vector3(0, 1.5, 0), 4.0, 8))
			top = 13.0
		CRYSTALS:
			top = 0.0
			for i in 7:
				var a := rng.randf() * TAU
				var r := rng.randf_range(0.0, 10.0) if i > 0 else 0.0
				var at := Vector3(cos(a) * r, 0, sin(a) * r)
				var height := rng.randf_range(8.0, 22.0) if i > 0 else 30.0
				var width := height * rng.randf_range(0.09, 0.14)
				var lean := Vector3(at.x, 0, at.z) * 0.035 * height / 10.0 + Vector3(rng.randf_range(-1, 1), 0, rng.randf_range(-1, 1))
				var foot := _poly(at, width, 6, a)
				var shoulder := _poly(at + lean * 0.8 + Vector3(0, height * 0.8, 0), width * 0.85, 6, a)
				var tip := at + lean + Vector3(0, height, 0)
				_loop(v, foot)
				_loop(v, shoulder)
				_link(v, foot, shoulder)
				for p in shoulder:
					_seg(v, p, tip)
				top = maxf(top, height)
		ISLAND:
			var rim: Array[Vector3] = []
			var belly: Array[Vector3] = []
			for i in 11:
				var a := TAU * i / 11
				var r := rng.randf_range(11.0, 16.0)
				rim.append(Vector3(cos(a) * r, 34.0, sin(a) * r))
				belly.append(Vector3(cos(a) * r * 0.5, 25.0 + rng.randf_range(-2, 2), sin(a) * r * 0.5))
			var keel := Vector3(rng.randf_range(-2, 2), 13.0, rng.randf_range(-2, 2))
			_loop(v, rim)
			_loop(v, belly)
			_link(v, rim, belly)
			for p in belly:
				_seg(v, p, keel)
			for i in 3:  # a few standing stones on top
				var a := TAU * i / 3 + 0.4
				_box(v, Vector3(cos(a) * 6.0, 34.0, sin(a) * 6.0), Vector3(1.4, rng.randf_range(3.0, 7.0), 1.4))
			_seg(v, keel, Vector3(keel.x, 0.0, keel.z))  # the thread it hangs by, upside down
			top = 41.0
		ZIGGURAT:
			var y := 0.0
			var size := 40.0
			for tier in 5:
				_box(v, Vector3(0, y, 0), Vector3(size, 4.0, size))
				y += 4.0
				size -= 8.0
			_box(v, Vector3(0, y, 0), Vector3(4, 4, 4))
			for side in [-1.5, 1.5]:  # a stair up the south face
				_seg(v, Vector3(side, 0, 22), Vector3(side, 20, 4))
			for step in 10:
				var k := step / 10.0
				_seg(v, Vector3(-1.5, k * 20.0, 22.0 - k * 18.0), Vector3(1.5, k * 20.0, 22.0 - k * 18.0))
			top = 24.0
		RING:
			_box(v, Vector3.ZERO, Vector3(12, 2, 5))
			var outer: Array[Vector3] = []
			var inner: Array[Vector3] = []
			for i in 28:
				var a := TAU * i / 28
				outer.append(Vector3(cos(a) * 13.0, 15.5 + sin(a) * 13.0, 0))
				inner.append(Vector3(cos(a) * 10.8, 15.5 + sin(a) * 10.8, 0))
			for z in [-0.8, 0.8]:
				var o: Array[Vector3] = []
				var n2: Array[Vector3] = []
				for p in outer:
					o.append(p + Vector3(0, 0, z))
				for p in inner:
					n2.append(p + Vector3(0, 0, z))
				_loop(v, o)
				_loop(v, n2)
			for i in range(0, 28, 2):
				_seg(v, outer[i] + Vector3(0, 0, -0.8), outer[i] + Vector3(0, 0, 0.8))
				_seg(v, outer[i] + Vector3(0, 0, 0.8), inner[i] + Vector3(0, 0, 0.8))
				_seg(v, outer[i] + Vector3(0, 0, -0.8), inner[i] + Vector3(0, 0, -0.8))
			top = 28.5
		SPIRE:
			var levels := [[0.0, 34.0], [20.0, 26.0], [60.0, 18.0], [110.0, 11.0], [160.0, 6.0], [205.0, 2.5], [230.0, 0.6]]
			var prev: Array[Vector3] = []
			for i in levels.size():
				var ring := _poly(Vector3(0, levels[i][0], 0), levels[i][1], 10, i * 0.31)
				_loop(v, ring)
				if not prev.is_empty():
					_link(v, prev, ring)
					for k in ring.size():  # cross-bracing
						_seg(v, prev[k], ring[(k + 1) % ring.size()])
				prev = ring
			for y in [80.0, 135.0, 185.0]:  # ten bands, one for each year
				_loop(v, _poly(Vector3(0, y, 0), 24.0 - y * 0.09, 20))
			_seg(v, Vector3(0, 230, 0), Vector3(0, 300, 0))
			top = 300.0
	return [v, top]
