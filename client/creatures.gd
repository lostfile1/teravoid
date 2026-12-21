extends RefCounted
## Wildlife drawn as vector shapes. The server says where each animal is;
## this turns one into line segments.

const BIRD := 1
const FISH := 2
const CRITTER := 3

const BIRD_COLOUR := Color("ffe94a")
const FISH_COLOUR := Color("9fffff")
const CRITTER_COLOUR := Color("ff9a3c")
const SCARED_COLOUR := Color("ff4444")


## Adds the lines for one animal. at is its place in the scene, heading the
## way it faces (radians, 0 = east), t the time in seconds, seed a number of
## its own so animals are not all in step.
static func add(verts: PackedVector3Array, cols: PackedColorArray, kind: int, at: Vector3, heading: float, state: int, t: float, seed: float) -> void:
	var c := cos(heading)
	var s := sin(heading)
	var segs: Array = []  # pairs of points: x forward, y up, z to the right
	var col := Color.WHITE
	match kind:
		BIRD:
			col = BIRD_COLOUR
			var flap := sin(t * 7.0 + seed * 6.0) * 0.55
			segs = [[-0.6, 0, 0], [0.6, 0, 0]]
			for side in [-1.0, 1.0]:
				segs.append_array([[0.15, 0, 0], [0.0, flap * 0.6, side * 0.8], [0.0, flap * 0.6, side * 0.8], [-0.25, flap, side * 1.6]])
			segs.append_array([[-0.6, 0, 0], [-0.9, 0.05, 0.2], [-0.6, 0, 0], [-0.9, 0.05, -0.2]])
		FISH:
			col = FISH_COLOUR
			var wag := sin(t * (9.0 if state != 0 else 4.0) + seed * 6.0) * 0.14
			segs = [[0.5, 0, 0], [0.05, 0, 0.17], [0.05, 0, 0.17], [-0.4, 0, wag * 0.5], [-0.4, 0, wag * 0.5], [0.05, 0, -0.17], [0.05, 0, -0.17], [0.5, 0, 0],
				[-0.4, 0, wag * 0.5], [-0.72, 0, wag + 0.2], [-0.72, 0, wag + 0.2], [-0.72, 0, wag - 0.2], [-0.72, 0, wag - 0.2], [-0.4, 0, wag * 0.5],
				[0.05, 0, 0], [0.0, 0.16, 0], [0.0, 0.16, 0], [-0.2, 0, 0]]  # a fin that breaks the surface
		CRITTER:
			col = CRITTER_COLOUR if state != 2 else SCARED_COLOUR
			var stride := t * (20.0 if state == 2 else 11.0) if state != 0 else 0.0
			var bob := absf(sin(stride)) * 0.05
			var top := 0.3 + bob
			var shell := [[0.35, top - 0.08, 0.0], [0.15, top, 0.22], [-0.25, top, 0.2], [-0.4, top - 0.1, 0.0], [-0.25, top, -0.2], [0.15, top, -0.22]]
			for i in shell.size():
				segs.append_array([shell[i], shell[(i + 1) % shell.size()]])
			for i in 3:  # three legs a side, stepping in turn
				var lx := 0.2 - i * 0.22
				var reach := sin(stride + i * 2.1) * 0.1
				for side in [-1.0, 1.0]:
					segs.append_array([[lx, top - 0.05, side * 0.2], [lx + reach * side, top + 0.08, side * 0.4],
						[lx + reach * side, top + 0.08, side * 0.4], [lx + reach * side * 1.5, 0.0, side * 0.5]])
			var look := sin(t * 1.7 + seed * 9.0) * 0.05  # eye stalks that sway
			for side in [-1.0, 1.0]:
				segs.append_array([[0.3, top - 0.04, side * 0.08], [0.38 + look, top + 0.2, side * 0.12],
					[0.36 + look, top + 0.2, side * 0.12], [0.4 + look, top + 0.24, side * 0.12]])
	var size := 1.0 if kind == BIRD else 1.6  # ground and water animals are drawn large enough to notice
	for p in segs:
		verts.append(at + Vector3(p[0] * c - p[2] * s, p[1], p[0] * s + p[2] * c) * size)
		cols.append(col)
