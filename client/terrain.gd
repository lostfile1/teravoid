extends RefCounted
## Smooth-terrain chunk: 33x33 heights on a 2 m grid, drawn Vectrex-style as
## glowing vector lines over a black surface (the black fill hides the lines
## of hills behind it).

const CELLS := 32
const VERTS := 33
const CELL := 2.0
const SIZE := 64.0
const WATER := 0.0  # everything below this height is under water

# height (m) -> line colour
const STOPS_H: Array[float] = [-160.0, -40.0, 30.0, 110.0, 200.0, 300.0]
const STOPS_C: Array[Color] = [
	Color("1b4dff"), Color("00e5ff"), Color("a02bff"),
	Color("ff2e97"), Color("ff9a3c"), Color("fff6c8"),
]


static func decode_heights(sp: StreamPeerBuffer) -> PackedFloat32Array:
	var h := PackedFloat32Array()
	h.resize(VERTS * VERTS)
	for i in VERTS * VERTS:
		h[i] = sp.get_16() / 16.0
	return h


static func color_for(height: float) -> Color:
	if height <= STOPS_H[0]:
		return STOPS_C[0]
	for i in range(1, STOPS_H.size()):
		if height < STOPS_H[i]:
			var t := (height - STOPS_H[i - 1]) / (STOPS_H[i] - STOPS_H[i - 1])
			return STOPS_C[i - 1].lerp(STOPS_C[i], t)
	return STOPS_C[STOPS_C.size() - 1]


## Surface 0 = black fill triangles, surface 1 = grid lines.
static func build_mesh(h: PackedFloat32Array) -> ArrayMesh:
	var verts := PackedVector3Array()
	var colors := PackedColorArray()
	verts.resize(VERTS * VERTS)
	colors.resize(VERTS * VERTS)
	for z in VERTS:
		for x in VERTS:
			var i := z * VERTS + x
			verts[i] = Vector3(x * CELL, h[i], z * CELL)
			colors[i] = color_for(h[i])
			if h[i] < WATER:  # the bed of a lake fades into the deep
				colors[i] = colors[i].darkened(clampf(0.45 + (WATER - h[i]) * 0.05, 0.45, 0.85))

	var fill := PackedInt32Array()
	fill.resize(CELLS * CELLS * 6)
	var lines := PackedInt32Array()
	lines.resize(VERTS * CELLS * 4)
	var f := 0
	var l := 0
	for z in VERTS:
		for x in CELLS:
			var a := z * VERTS + x
			lines[l] = a; lines[l + 1] = a + 1  # along x
			var v := x * VERTS + z
			lines[l + 2] = v; lines[l + 3] = v + VERTS  # along z
			l += 4
			if z < CELLS:
				var c := a + VERTS
				fill[f] = a; fill[f + 1] = a + 1; fill[f + 2] = c
				fill[f + 3] = a + 1; fill[f + 4] = c + 1; fill[f + 5] = c
				f += 6

	var mesh := ArrayMesh.new()
	var arr := []
	arr.resize(Mesh.ARRAY_MAX)
	arr[Mesh.ARRAY_VERTEX] = verts
	arr[Mesh.ARRAY_INDEX] = fill
	mesh.add_surface_from_arrays(Mesh.PRIMITIVE_TRIANGLES, arr)
	arr = []
	arr.resize(Mesh.ARRAY_MAX)
	arr[Mesh.ARRAY_VERTEX] = verts
	arr[Mesh.ARRAY_COLOR] = colors
	arr[Mesh.ARRAY_INDEX] = lines
	mesh.add_surface_from_arrays(Mesh.PRIMITIVE_LINES, arr)
	return mesh


## Exact height of the drawn surface at a local position (0..64).
static func sample(h: PackedFloat32Array, lx: float, lz: float) -> float:
	var gx := clampf(lx / CELL, 0.0, CELLS - 0.0001)
	var gz := clampf(lz / CELL, 0.0, CELLS - 0.0001)
	var x := int(gx)
	var z := int(gz)
	var fx := gx - x
	var fz := gz - z
	var ha := h[z * VERTS + x]
	var hb := h[z * VERTS + x + 1]
	var hc := h[(z + 1) * VERTS + x]
	var hd := h[(z + 1) * VERTS + x + 1]
	if fx + fz <= 1.0:
		return ha + (hb - ha) * fx + (hc - ha) * fz
	return hd + (hc - hd) * (1.0 - fx) + (hb - hd) * (1.0 - fz)


## Water surface for a chunk, or null if none of it is below the water line.
## Drawn as rows of lines at water level; the black terrain fill hides them
## wherever the ground rises above the water, which gives the shoreline.
static func build_water(h: PackedFloat32Array) -> ArrayMesh:
	var pts := PackedVector3Array()
	var cols := PackedColorArray()
	var col := Color(0.45, 0.9, 1.0)
	for z in range(0, VERTS, 1):
		var row := z * VERTS
		var start := -1
		for x in VERTS:
			var wet := h[row + x] < WATER + 0.4
			if wet and start < 0:
				start = maxi(x - 1, 0)
			if (not wet or x == VERTS - 1) and start >= 0:
				for sx in range(start, x):  # short pieces, so the ripple can bend the line
					pts.append(Vector3(sx * CELL, WATER, z * CELL))
					pts.append(Vector3((sx + 1) * CELL, WATER, z * CELL))
					cols.append(col)
					cols.append(col)
				start = -1
	if pts.is_empty():
		return null
	var arr := []
	arr.resize(Mesh.ARRAY_MAX)
	arr[Mesh.ARRAY_VERTEX] = pts
	arr[Mesh.ARRAY_COLOR] = cols
	var mesh := ArrayMesh.new()
	mesh.add_surface_from_arrays(Mesh.PRIMITIVE_LINES, arr)
	return mesh
