extends RefCounted
## Custom avatars: GLB and VRM models, and ASCII art.

const GLB := 1
const VRM := 2
const ASCII := 3
const MAX_BYTES := 24 * 1024 * 1024
const HoloShader = preload("res://avatar_holo.gdshader")


static func kind_for(path: String) -> int:
	match path.get_extension().to_lower():
		"glb": return GLB
		"vrm": return VRM
		"txt", "asc", "ascii": return ASCII
	return 0


static func sha256(data: PackedByteArray) -> PackedByteArray:
	var hc := HashingContext.new()
	hc.start(HashingContext.HASH_SHA256)
	var off := 0
	while off < data.size():  # in pieces, so a 24 MB file doesn't need a second copy
		hc.update(data.slice(off, off + 1048576))
		off += 1048576
	return hc.finish()


## Builds the avatar node, or returns null if the file can't be used.
static func build(kind: int, data: PackedByteArray, tint: Color, holo: bool) -> Node3D:
	if data.size() > MAX_BYTES:
		return null
	if kind == ASCII:
		return _ascii(data.get_string_from_utf8(), tint)
	var doc := GLTFDocument.new()
	var st := GLTFState.new()
	if doc.append_from_buffer(data, "", st) != OK:
		return null
	var scene := doc.generate_scene(st)
	if scene == null or not scene is Node3D:
		return null
	var root := Node3D.new()
	root.add_child(scene)
	# VRM 0.x models face the opposite way from VRM 1.0 / plain glTF
	var ext = st.json.get("extensions", {})
	if not (ext is Dictionary and ext.has("VRM")):
		scene.rotation.y = PI

	# fit to a sensible height and stand on the ground
	var box := _bounds(scene, Transform3D.IDENTITY.rotated(Vector3.UP, scene.rotation.y), [])
	if box.size.y > 0.001:
		var s := 1.0
		if box.size.y < 0.5 or box.size.y > 3.0:
			s = 1.7 / box.size.y
		scene.scale = Vector3.ONE * s
		scene.position = Vector3(0, -box.position.y * s, 0)

	var anim := _find_anim(scene)
	if anim != null:
		var names := anim.get_animation_list()
		var pick := ""
		for n in names:
			if pick == "" or n.to_lower().contains("idle"):
				pick = n
		if pick != "":
			anim.get_animation(pick).loop_mode = Animation.LOOP_LINEAR
			anim.play(pick)
		root.set_meta("anim", anim)
	root.set_meta("tint", tint)
	set_holo(root, holo)
	return root


## Switch a model between the vector outline look and its own materials.
static func set_holo(root: Node3D, on: bool) -> void:
	if not root.has_meta("tint"):
		return
	var mat: ShaderMaterial = null
	if on:
		mat = ShaderMaterial.new()
		mat.shader = HoloShader
		var t: Color = root.get_meta("tint")
		mat.set_shader_parameter("tint", Vector3(t.r, t.g, t.b))
	for mi in _meshes(root, []):
		mi.material_override = mat


## Which clips to try for each kind of movement, best first. Models name
## their clips all sorts of ways, so each state falls back to the next best
## thing: a model with no "fly" clip runs through the air instead.
## Words looked for in a model's clip names, best first, for each kind of
## movement. "hover" is floating in the air without going anywhere.
const MOTION_CLIPS := {
	"fly": ["fly", "glide", "soar", "hover", "float", "run", "walk"],
	"hover": ["hover", "float", "levitat", "fly_idle", "flyidle", "fly idle", "idle_fly", "idlefly", "idle fly",
		"air_idle", "airidle", "air idle", "idle_air", "idleair", "idle air", "midair", "fall", "fly", "glide"],
	"swim": ["swim", "walk", "run"],
	"run": ["run", "sprint", "jog", "walk"],
	"walk": ["walk", "run", "jog"],
	"idle": ["idle", "stand", "survey", "breath", "rest"],
}
## Clip names with one of these are a hover of the model's own (as opposed to
## making do with its flying or idle clip).
const HOVER_WORDS := ["hover", "float", "levitat", "fly_idle", "flyidle", "fly idle", "idle_fly", "idlefly", "idle fly",
	"air_idle", "airidle", "air idle", "idle_air", "idleair", "idle air", "midair"]
const ACTION_WORDS := ["walk", "run", "sprint", "jog", "fly", "glide", "soar", "swim", "jump", "fall", "hover", "float",
	"wave", "dance", "cheer", "sit", "attack", "death", "die"]


## The clip a model would use for a kind of movement ("" if it has none).
static func clip_for(root: Node3D, state: String) -> String:
	if root == null or not root.has_meta("anim"):
		return ""
	var anim: AnimationPlayer = root.get_meta("anim")
	var names := anim.get_animation_list()
	for word: String in MOTION_CLIPS.get(state, []):
		# of the clips with this word, the shortest name: "Fly" before "Fly_Idle"
		var best := ""
		for n in names:
			var low := n.to_lower()
			if not low.contains(word) or n == "RESET":
				continue
			# moving through the air is not a hover clip's job, and the other way round
			if state == "fly" and word in ["fly", "glide", "soar"] and is_hover_clip(n):
				continue
			if state == "idle" and is_hover_clip(n):  # "Air_Idle" is for the air
				continue
			if best == "" or n.length() < best.length():
				best = n
		if best != "":
			return best
	if state == "idle" or state == "hover":
		for word: String in MOTION_CLIPS["idle"]:
			for n in names:
				if n.to_lower().contains(word) and not (state == "idle" and is_hover_clip(n)):
					return n
		# no clip that says it is an idle: use the first one that isn't an action
		for n in names:
			var action := false
			for w: String in ACTION_WORDS:
				if n.to_lower().contains(w):
					action = true
			if not action and n != "RESET":
				return n
	return ""


static func is_hover_clip(clip: String) -> bool:
	var low := clip.to_lower()
	for w: String in HOVER_WORDS:
		if low.contains(w):
			return true
	return false


## Play the best clip the model has for this kind of movement: "idle",
## "walk", "run", "fly", "hover" or "swim". Returns the clip chosen ("" if none).
static func set_motion(root: Node3D, state: String) -> String:
	if not root.has_meta("anim"):
		return ""
	var anim: AnimationPlayer = root.get_meta("anim")
	var want := clip_for(root, state)
	if want == "":
		if state == "idle" or state == "hover":  # nothing suitable: hold still rather than walk on the spot
			if anim.is_playing():
				anim.pause()
		return ""
	if anim.current_animation != want or not anim.is_playing():
		anim.get_animation(want).loop_mode = Animation.LOOP_LINEAR
		anim.play(want, 0.35 if state == "hover" else 0.2)  # ease into a hover
	return want


## One line saying which clip a model uses for what, for people making avatars.
static func clip_report(root: Node3D) -> String:
	if root == null or not root.has_meta("anim"):
		return "this avatar has no animation clips; it bobs gently when it hovers"
	var anim: AnimationPlayer = root.get_meta("anim")
	var parts: Array[String] = []
	for state in ["idle", "walk", "run", "fly", "hover", "swim"]:
		var clip := clip_for(root, state)
		parts.append("%s = %s" % [state, clip if clip != "" else "(none)"])
	var names: Array[String] = []
	for n in anim.get_animation_list():
		if n != "RESET":
			names.append(n)
	return "clips in the file: %s   |   used for: %s" % [", ".join(names), ", ".join(parts)]


## Play the clip whose name contains this word. Returns false if the model has none.
static func play_named(root: Node3D, word: String) -> bool:
	if not root.has_meta("anim"):
		return false
	var anim: AnimationPlayer = root.get_meta("anim")
	for n in anim.get_animation_list():
		if n.to_lower().contains(word):
			if anim.current_animation != n:
				anim.get_animation(n).loop_mode = Animation.LOOP_LINEAR
				anim.play(n, 0.2)
			return true
	return false


## ASCII avatars. Plain text is shown exactly as it is: a regular, flat avatar.
## An optional first line turns it into something that looks three-dimensional:
##
##   your own art
##     #solid     the art becomes a thick slab that turns, so you see its sides
##     #spin      the art turns like a thin sign on a pole
##     #frames 8  your own animation: frames separated by a line of ---, at
##                8 frames a second (draw the turn yourself, any way you like)
##   ready-made shapes, handy for testing
##     #donut  #cube  #sphere  #pyramid
static func _ascii(text: String, tint: Color) -> Node3D:
	var lines := text.replace("\r", "").replace("\t", "    ").split("\n")
	var mode := ""
	var fps := 8.0
	if lines.size() > 0:
		var words := lines[0].strip_edges().to_lower().split(" ", false)
		if words.size() > 0 and words[0] in ASCII_MODES:
			mode = words[0].trim_prefix("#")
			if mode == "doughnut":
				mode = "donut"
			if words.size() > 1 and words[1].is_valid_float():
				fps = clampf(float(words[1]), 1.0, 20.0)
			lines.remove_at(0)
	var frames: Array = []
	if mode == "frames":  # split the art into the player's own frames
		var cur := PackedStringArray()
		for line in lines:
			if line.strip_edges() == "---":
				frames.append(cur)
				cur = PackedStringArray()
			elif cur.size() < 48:
				cur.append(line.substr(0, 80))
		frames.append(cur)
		frames = frames.filter(func(f): return f.size() > 0).slice(0, 64)
		lines = frames[0] if frames.size() > 0 else PackedStringArray()
	if lines.size() > 48:
		lines = lines.slice(0, 48)
	for i in lines.size():
		lines[i] = lines[i].substr(0, 80)
	var font := SystemFont.new()
	font.font_names = PackedStringArray(["monospace", "Consolas", "Courier New", "Menlo"])
	var label := Ascii3D.new()
	label.mode = mode
	label.art = lines
	label.frames = frames
	label.fps = fps
	label.text = "\n".join(lines)
	label.font = font
	label.font_size = 32
	# a thin outline in the same colour fattens the strokes, so the shape
	# reads from a distance instead of dissolving into specks
	label.outline_size = 5
	label.outline_modulate = tint
	label.modulate = tint.lightened(0.35)
	label.billboard = BaseMaterial3D.BILLBOARD_FIXED_Y
	label.vertical_alignment = VERTICAL_ALIGNMENT_BOTTOM
	label.shaded = false
	var shape := mode in ["donut", "cube", "sphere", "pyramid"]
	var rows := Ascii3D.ROWS if shape else maxi(lines.size(), 1)
	label.line_spacing = -6.0 if shape else 0.0
	label.pixel_size = clampf(2.3 / (rows * 36.0), 0.002, 0.02)
	if mode != "":
		label.draw_frame()
	var root := Node3D.new()
	root.add_child(label)
	return root


const ASCII_MODES := ["#solid", "#spin", "#frames", "#donut", "#doughnut", "#cube", "#sphere", "#pyramid"]


## The text of an ASCII avatar with its first-line instruction changed.
## mode: "flat" (none), or one of the words above without the #.
static func with_ascii_mode(text: String, mode: String) -> String:
	var lines := text.replace("\r", "").split("\n")
	if lines.size() > 0:
		var words := lines[0].strip_edges().to_lower().split(" ", false)
		if words.size() > 0 and words[0] in ASCII_MODES:
			lines.remove_at(0)
	var body := "\n".join(lines)
	return body if mode == "flat" else "#%s\n%s" % [mode, body]


## A text label that redraws itself a dozen times a second to look solid.
class Ascii3D extends Label3D:
	const COLS := 34
	const ROWS := 17
	const SHADES := ".,-~:;=!*#$@"   # dimmest to brightest
	const FRAME_SEC := 1.0 / 14.0
	# seen from behind, a slanted or one-sided character has to flip too
	const MIRROR := {"/": "\\", "\\": "/", "(": ")", ")": "(", "<": ">", ">": "<", "[": "]", "]": "[",
		"{": "}", "}": "{", "d": "b", "b": "d", "p": "q", "q": "p", "`": "'", "´": "`"}

	var mode := ""
	var art := PackedStringArray()
	var frames: Array = []   # for "frames": the player's own drawings
	var fps := 8.0
	var clock := 0.0
	var since := 0.0

	func _process(delta: float) -> void:
		if mode == "" or not is_visible_in_tree():
			return
		clock += delta
		since += delta
		if since >= FRAME_SEC:
			since = 0.0
			draw_frame()

	func draw_frame() -> void:
		match mode:
			"donut":
				text = _donut(clock * 1.1, clock * 0.55)
			"cube":
				text = _cube(clock * 0.9, clock * 0.6)
			"sphere":
				text = _sphere(clock * 1.2)
			"pyramid":
				text = _pyramid(clock * 1.0)
			"spin":
				text = _spin(clock * 1.6)
			"solid":
				text = _solid(clock * 1.3)
			"frames":
				if frames.size() > 0:
					text = "\n".join(frames[int(clock * fps) % frames.size()])

	## Put the nearest point into each character cell.
	func _plot(grid: PackedByteArray, depth: PackedFloat32Array, x: float, y: float, z: float, lum: float) -> void:
		var inv := 1.0 / (z + 5.0)             # perspective: further away is smaller
		var cx := int(COLS * 0.5 + 30.0 * inv * x)
		var cy := int(ROWS * 0.5 - 15.0 * inv * y)  # characters are twice as tall as wide
		if cx < 0 or cx >= COLS or cy < 0 or cy >= ROWS:
			return
		var i := cy * COLS + cx
		if inv > depth[i]:
			depth[i] = inv
			grid[i] = SHADES.unicode_at(clampi(int(lum * 11.0), 0, 11))

	func _finish(grid: PackedByteArray) -> String:
		var out := PackedStringArray()
		for r in ROWS:
			out.append(grid.slice(r * COLS, (r + 1) * COLS).get_string_from_ascii())
		return "\n".join(out)

	static func _blank() -> PackedByteArray:
		var g := PackedByteArray()
		g.resize(COLS * ROWS)
		g.fill(32)
		return g

	## The classic spinning doughnut: a circle swept round a ring, lit from above.
	func _donut(a: float, b: float) -> String:
		var grid := _blank()
		var depth := PackedFloat32Array()
		depth.resize(COLS * ROWS)
		var ca := cos(a); var sa := sin(a); var cb := cos(b); var sb := sin(b)
		var th := 0.0
		while th < TAU:
			var ct := cos(th); var st := sin(th)
			var ph := 0.0
			while ph < TAU:
				var cp := cos(ph); var sp := sin(ph)
				var ring := 2.0 + ct                     # distance from the middle of the hole
				var x := ring * (cb * cp + sa * sb * sp) - st * ca * sb
				var y := ring * (sb * cp - sa * cb * sp) + st * ca * cb
				var z := ca * ring * sp + st * sa
				var lum := cp * ct * sb - ca * ct * sp - sa * st + cb * (ca * st - ct * sa * sp)
				_plot(grid, depth, x, y, z, clampf(lum * 0.7 + 0.15, 0.0, 1.0))
				ph += 0.05
			th += 0.16
		return _finish(grid)

	## A tumbling cube: each face is a sheet of points, brighter the more it faces the light.
	func _cube(a: float, b: float) -> String:
		var grid := _blank()
		var depth := PackedFloat32Array()
		depth.resize(COLS * ROWS)
		var turn := Basis(Vector3.UP, a) * Basis(Vector3.RIGHT, b)
		var light := Vector3(0.4, 0.8, -0.6).normalized()
		var faces: Array[Vector3] = [Vector3.RIGHT, Vector3.LEFT, Vector3.UP, Vector3.DOWN, Vector3.BACK, Vector3.FORWARD]
		for n in faces:
			var u := Vector3(n.y, n.z, n.x)
			var v := n.cross(u)
			var wn := turn * n
			if wn.z > 0.25:
				continue  # facing away: can't be seen
			var lum := clampf(wn.dot(light) * 0.55 + 0.45, 0.08, 1.0)
			for i in 15:
				for j in 15:
					var s := (i / 7.0 - 1.0) * 1.5
					var t := (j / 7.0 - 1.0) * 1.5
					var edge := i == 0 or j == 0 or i == 14 or j == 14
					var p := turn * (n * 1.5 + u * s + v * t)
					_plot(grid, depth, p.x, p.y, p.z, 1.0 if edge else lum * 0.8)
		return _finish(grid)

	## A ball with stripes running pole to pole, so you can see it turn.
	func _sphere(a: float) -> String:
		var grid := _blank()
		var depth := PackedFloat32Array()
		depth.resize(COLS * ROWS)
		var light := Vector3(0.5, 0.7, -0.5).normalized()
		var lat := -PI * 0.5
		while lat <= PI * 0.5:
			var lon := 0.0
			while lon < TAU:
				var n := Vector3(cos(lat) * cos(lon + a), sin(lat), cos(lat) * sin(lon + a))
				if n.z < 0.2:  # the half facing us
					var stripe := 0.55 + 0.45 * signf(sin(lon * 4.0))
					_plot(grid, depth, n.x * 2.2, n.y * 2.2, n.z * 2.2, clampf((n.dot(light) * 0.5 + 0.5) * stripe, 0.05, 1.0))
				lon += 0.07
			lat += 0.09
		return _finish(grid)

	## A four-sided pyramid turning on its base.
	func _pyramid(a: float) -> String:
		var grid := _blank()
		var depth := PackedFloat32Array()
		depth.resize(COLS * ROWS)
		var turn := Basis(Vector3.RIGHT, -0.35) * Basis(Vector3.UP, a)
		var light := Vector3(0.5, 0.6, -0.6).normalized()
		var apex := Vector3(0, 1.9, 0)
		for k in 4:
			var p0 := Vector3(cos(k * PI * 0.5 + PI * 0.25), 0, sin(k * PI * 0.5 + PI * 0.25)) * 2.3 + Vector3(0, -1.5, 0)
			var p1 := Vector3(cos((k + 1) * PI * 0.5 + PI * 0.25), 0, sin((k + 1) * PI * 0.5 + PI * 0.25)) * 2.3 + Vector3(0, -1.5, 0)
			var n := turn * (p1 - p0).cross(apex - p0).normalized()
			var lum := clampf(absf(n.dot(light)) * 0.7 + 0.2, 0.1, 1.0)
			for i in 20:
				for j in 20 - i:
					var u := i / 19.0
					var v := j / 19.0
					var p := turn * (p0 + (p1 - p0) * v + (apex - p0) * u)
					var edge := i == 0 or j == 0 or j == 19 - i
					_plot(grid, depth, p.x, p.y, p.z, 1.0 if edge else lum * 0.75)
		return _finish(grid)

	## Your own art as a thick slab turning on a pole. The front and back show
	## the art; in between you see its edge, so it looks like a solid object.
	func _solid(a: float) -> String:
		var width := 1
		for line in art:
			width = maxi(width, line.length())
		var thick := clampf(width * 0.12, 1.5, 4.0)       # half the slab's thickness, in characters
		var layers := int(ceil(thick))
		var out_w := width + int(thick) * 2 + 2
		var c := cos(a)
		var s := sin(a)
		# for every output column, which (source column, layer) could land there, nearest first
		var cands: Array = []
		cands.resize(out_w)
		for i in out_w:
			cands[i] = []
		for col in width:
			var x := col - (width - 1) * 0.5
			for l in range(-layers, layers + 1):
				var z := float(l) / layers * thick
				var dest := int(round(x * c + z * s + (out_w - 1) * 0.5))
				if dest >= 0 and dest < out_w:
					cands[dest].append([-x * s + z * c, col, l])
		for i in out_w:
			cands[i].sort_custom(func(p, q): return p[0] > q[0])
		var edge_char := "|" if absf(c) < 0.5 else ":"
		var out := PackedStringArray()
		for line in art:
			var full := line.rpad(width)
			var row := ""
			for i in out_w:
				var ch := " "
				for cand in cands[i]:
					var src: String = full[cand[1]]
					if src != " ":
						# the two faces carry the art; the layers between are the slab's edge
						ch = edge_char
						if absi(cand[2]) == layers:
							ch = MIRROR.get(src, src) if c < 0.0 else src
						break
				row += ch
			out.append(row)
		return "\n".join(out)

	## Your own art, turning like a sign: it narrows to a line and comes back mirrored.
	func _spin(a: float) -> String:
		var width := 1
		for line in art:
			width = maxi(width, line.length())
		var c := cos(a)
		var w := maxi(int(round(width * absf(c))), 1)
		var pad := " ".repeat((width - w) / 2)
		var out := PackedStringArray()
		for line in art:
			var row := ""
			var full := line.rpad(width)
			for k in w:
				var src := int((k + 0.5) / w * width)
				if c < 0.0:
					src = width - 1 - src  # the back of the sign is the art reversed
				var ch: String = full[clampi(src, 0, width - 1)]
				row += MIRROR.get(ch, ch) if c < 0.0 else ch
			out.append(pad + row + pad)
		return "\n".join(out)


static func _meshes(n: Node, out: Array) -> Array:
	if n is MeshInstance3D:
		out.append(n)
	for c in n.get_children():
		_meshes(c, out)
	return out


static func _find_anim(n: Node) -> AnimationPlayer:
	if n is AnimationPlayer:
		return n
	for c in n.get_children():
		var a := _find_anim(c)
		if a != null:
			return a
	return null


static func _bounds(n: Node, xf: Transform3D, acc: Array) -> AABB:
	var here := xf
	if n is Node3D and not acc.is_empty():
		here = xf * (n as Node3D).transform
	acc.append(0)
	var box := AABB()
	var have := false
	if n is MeshInstance3D and (n as MeshInstance3D).mesh != null:
		box = here * (n as MeshInstance3D).mesh.get_aabb()
		have = true
	for c in n.get_children():
		var b := _bounds(c, here, acc)
		if b.size != Vector3.ZERO:
			box = b if not have else box.merge(b)
			have = true
	return box
