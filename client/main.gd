extends Node3D
## TeraVoid client.
##
## Huge-world rule: a position is (integer chunk, small local offset). The
## scene is always drawn relative to the chunk the player stands in, so the
## renderer never sees a large number and nothing ever jitters or breaks,
## however far from spawn you go.

const Net = preload("res://net.gd")
const Terrain = preload("res://terrain.gd")
const Objects = preload("res://objects.gd")
const Avatar = preload("res://avatar.gd")
const Plants = preload("res://plants.gd")
const Menus = preload("res://menus.gd")
const Voice = preload("res://voice.gd")
const UiTheme = preload("res://ui_theme.gd")
const LuaExamples = preload("res://lua_examples.gd")
const Creatures = preload("res://creatures.gd")
const Landmarks = preload("res://landmarks.gd")
const LineShader = preload("res://vector_line.gdshader")
const StarShader = preload("res://stars.gdshader")
const TubeShader = preload("res://screen_tube.gdshader")

var view_radius := 6              # chunks
const MAX_CHUNK := 1 << 56         # the world is 2^57 chunks across: the most whole-number metres fit in 64 bits
const WALK := 6.0
const RUN := 14.0
const FLY := 60.0
const GRAVITY := 24.0
const JUMP := 8.5
const EYE := 1.7
const BODY := 0.3                 # player radius
const STEP := 0.6                 # tallest ledge you can walk up
const REACH := 60.0
const BUILD_BUDGET_USEC := 5000   # mesh-building time allowed per frame
const AUTH_PREFIX := "teravoid-auth-v1:"

enum Tool { WALK, RAISE, LOWER, FLATTEN, SMOOTH, CLEAR, BUILD, WIRE }
const TOOL_NAMES := ["walk", "raise", "lower", "flatten", "smooth", "clear", "build", "wire"]

var net := Net.new()
var crypto := Crypto.new()
var identity: CryptoKey
var my_id := 0
var my_nick := "player"
var my_tag := ""
var is_admin := false
var my_rank := ""  # my rank's prefix, as others see it
var money_on := false   # this server has an economy
var money := 0          # what I have
var money_name := ""    # what the money is called
var avatars_on := true
var world_seed := 0
var plants_on := true
var in_world := false

var cx := 0
var cz := 0
var pos := Vector3(32, 0, 32)     # x,z in [0,64); y = feet
var vel_y := 0.0
var on_ground := false
var flying := false
var need_ground := true
var yaw := 0.0
var pitch := 0.0

var chunks := {}                  # "cx,cz" -> {cx, cz, h, node, objs, obj_node, labels, dirty}
var pending := {}                 # "cx,cz" -> msec requested
var build_queue: Array = []       # [cx, cz, heights, objs]
var players := {}                 # id -> {nick, tag, node, cx, cz, pos, yaw, seen, kind, hash, body}
var channels := {}                # logic channel -> value
var screens := {}                 # "cx,cz,id" -> [running, text]
var solids: Array = []            # nearby objects as [AABB in scene space, obj, chunk]
var solids_dirty := true

var tool := Tool.WALK
var brush_radius := 6.0
var brush_strength := 1.0
var piece := 0
var piece_size := Vector3(2, 2, 2)
var piece_rot := 0
var piece_color := 0
var piece_ch := 0  # 0 = not wired to anything yet
var wire_from := {}  # wire tool: the piece the wire starts at {cx, cz, id, kind}
var wires_dirty := true          # pieces or ground changed: lay the wires again
var wire_colours_dirty := false  # only a channel changed: recolour them
var wire_wait := 0.0
var wire_node: MeshInstance3D
var wire_preview: MeshInstance3D
var piece_text := ""
var act_timer := 0.0
var aim := {}                     # what the crosshair points at
var in_gate := false
var gate_cooldown := 0.0

var holo_avatars := false
var my_avatar := PackedByteArray()
var my_avatar_kind := 0
var upload_off := -1
var downloads := {}               # hash hex -> {buf, got, kind, at}

var scan_timer := 0.0
var send_timer := 0.0
var auto_walk := false
var auto_boost := false  # test hook: hold the run key too
var quit_at := -1.0
var shot_path := ""
var lift := 0.0
var cmd_queue: Array[String] = []
var cmd_timer := 1.5
var start_at := Vector2(-1, -1)
var menu_shot_done := false
var cheat_at := -1.0
var chat_tick := 0.0
var press_key := 0
var press_at := 3.0
var tour := false
var tour_t := 0.0

var world: Node3D
var cam: Camera3D
var sky: Node3D
var ghost: MeshInstance3D
var bolt: MeshInstance3D
var bolt_timer := 4.0
var bolt_life := 0.0
var thunder: AudioStreamPlayer
var thunder_sounds: Array[AudioStreamWAV] = []
var thunder_at := -1
var thunder_on := true
var ring: MeshInstance3D
var fill_mat: StandardMaterial3D
var line_mat: ShaderMaterial
var obj_fill_mat: ShaderMaterial
var plant_mat: ShaderMaterial
var sky_mat: ShaderMaterial
var mono: SystemFont
var menus: Menus
var menu: Control
var host_edit: LineEdit
var nick_edit: LineEdit
var status: Label
var hud: Label
var cross: Crosshair
var hud_box: Control
var aim_hint: Label
var tool_corner: Control
var tool_info: Label
var tool_slots: Array[PanelContainer] = []
var shown_tool := -1


class Crosshair extends Control:
	var hot := false  # pointing at something E works on

	func _draw() -> void:
		var c := size * 0.5
		var col := Color("ff2e97") if hot else Color(1, 1, 1, 0.85)
		for d: Vector2 in [Vector2.LEFT, Vector2.RIGHT, Vector2.UP, Vector2.DOWN]:
			draw_line(c + d * 5.0, c + d * 12.0, Color(0, 0, 0, 0.7), 4.0)
			draw_line(c + d * 5.0, c + d * 12.0, col, 2.0)
		draw_circle(c, 1.5, col)


var compass: Label
var chat_log: PanelContainer
var chat_text: RichTextLabel
var chat_style: StyleBoxFlat
var chat_edit: LineEdit
var editor: PanelContainer
var ed_title: Label
var ed_screen: Label
var ed_text: CodeEdit
var ed_side: VBoxContainer
var ed_help: RichTextLabel
var ed_help_button: Button
var ed_status: Label
var ed_error: Label
var ed_save: Button
var ed_lua: CodeHighlighter
var ed_find_row: HBoxContainer
var ed_find: LineEdit
var ed_replace: LineEdit
var ed_tools: HBoxContainer
var ed_examples: MenuButton
var ed_files: FileDialog
var ed_screen_box: PanelContainer
var ed_note := ""         # a passing message on the status line
var ed_saved_text := ""   # what the computer holds; anything else is an unsaved change
var ed_warned := false     # Esc was pressed once with unsaved changes
var ed_err_line := -1      # line the last error pointed at
var ed_font := 15

const LUA_MAX_BYTES := 16384
const LUA_KEYWORDS := ["and", "break", "do", "else", "elseif", "end", "false", "for", "function", "goto", "if", "in",
	"local", "nil", "not", "or", "repeat", "return", "then", "true", "until", "while"]
## What the editor offers while you type: [name, how it is called].
const LUA_WORDS := [
	["print", "print(...)"], ["cls", "cls()"], ["line", "line(x1, y1, x2, y2)"], ["color", "color(r, g, b)"],
	["rect", "rect(x, y, width, height)"], ["circle", "circle(x, y, radius)"], ["plot", "plot(x, y)"],
	["charge", "charge(who(), amount, \"what for\")"], ["payout", "payout(who(), amount, \"what for\")"], ["who", "who()"], ["balance", "balance()"], ["currency", "currency()"],
	["wait", "wait(channel)"], ["event", "event()"], ["port", "port(\"switch\")"], ["wired", "wired()"], ["dump", "dump(value)"],
	["text", "text(x, y, words, size)"], ["screen", "screen(columns, rows)"], ["key", "key()"], ["keydown", "keydown(name)"],
	["signal", "signal(channel)"], ["out", "out(channel, value)"], ["ports", "ports()"],
	["sleep", "sleep(seconds)"], ["time", "time()"], ["stop", "stop()"], ["say", "say(text)"],
	["players", "players()"], ["near", "near()"], ["name", "name(text)"], ["send", "send(name, text)"],
	["recv", "recv(seconds)"], ["waiting", "waiting()"], ["store", "store(key, value)"], ["fetch", "fetch(key)"],
	["beep", "beep(hertz, seconds)"], ["tune", "tune(speaker, notes)"], ["radio", "radio(text, frequency)"], ["radios", "radios()"],
	["creatures", "creatures()"], ["creature", "creature()"], ["lure", "lure()"], ["scare", "scare()"], ["weather", "weather()"],
	["pairs", "pairs(t)"], ["ipairs", "ipairs(t)"], ["tostring", "tostring(v)"], ["tonumber", "tonumber(v)"],
	["type", "type(v)"], ["pcall", "pcall(f, ...)"], ["error", "error(message)"], ["assert", "assert(v, message)"],
	["select", "select(n, ...)"], ["unpack", "unpack(t)"], ["setmetatable", "setmetatable(t, mt)"],
	["getmetatable", "getmetatable(t)"], ["rawget", "rawget(t, k)"], ["rawset", "rawset(t, k, v)"],
	["next", "next(t, k)"], ["loadstring", "loadstring(text)"], ["load", "load(text)"], ["require", "require(name)"],
	["string.format", "format(pattern, ...)"], ["string.sub", "sub(s, i, j)"], ["string.find", "find(s, pattern)"],
	["string.match", "match(s, pattern)"], ["string.gmatch", "gmatch(s, pattern)"], ["string.gsub", "gsub(s, pattern, with)"],
	["string.rep", "rep(s, n)"], ["string.len", "len(s)"], ["string.upper", "upper(s)"], ["string.lower", "lower(s)"],
	["string.byte", "byte(s, i)"], ["string.char", "char(...)"], ["string.reverse", "reverse(s)"],
	["table.insert", "insert(t, v)"], ["table.remove", "remove(t, i)"], ["table.concat", "concat(t, sep)"],
	["table.sort", "sort(t, less)"],
	["math.floor", "floor(x)"], ["math.ceil", "ceil(x)"], ["math.abs", "abs(x)"], ["math.sqrt", "sqrt(x)"],
	["math.sin", "sin(x)"], ["math.cos", "cos(x)"], ["math.atan2", "atan2(y, x)"], ["math.min", "min(...)"],
	["math.max", "max(...)"], ["math.random", "random(m, n)"], ["math.pi", "pi"], ["math.huge", "huge"],
	["coroutine.create", "create(f)"], ["coroutine.resume", "resume(co, ...)"], ["coroutine.yield", "yield(...)"],
	["coroutine.wrap", "wrap(f)"], ["coroutine.status", "status(co)"],
	["os.time", "time()"], ["os.clock", "clock()"], ["os.date", "date(format)"],
	["io.write", "write(...)"],
]
const LUA_HELP := """[b][color=#5ff2ff]THIS COMPUTER[/color][/b]
[color=#5ff2ff]print(...)[/color]  write a line   [color=#5ff2ff]cls()[/color]  clear
[color=#5ff2ff]screen(columns, rows)[/color]  text size, up
  to 80 by 30 (40 by 12 to begin with)
[color=#5ff2ff]line(x1, y1, x2, y2)[/color]  draw; the screen is
  100 by 100, top-left is 0, 0
[color=#5ff2ff]rect(x, y, w, h)[/color]  [color=#5ff2ff]circle(x, y, r)[/color]  [color=#5ff2ff]plot(x, y)[/color]
[color=#5ff2ff]text(x, y, words, size)[/color]  letters anywhere
[color=#5ff2ff]color(r, g, b)[/color]  0-255 each, or
  [color=#5ff2ff]color("#ff8800")[/color], or [color=#5ff2ff]color(0-7)[/color]

[b][color=#5ff2ff]KEYBOARD[/color][/b]  (someone at a terminal)
[color=#5ff2ff]key()[/color]  next key pressed and by whom
[color=#5ff2ff]keydown("left")[/color]  is it held right now?
[color=#5ff2ff]sleep(seconds)[/color]   [color=#5ff2ff]time()[/color]   [color=#5ff2ff]stop()[/color]

[b][color=#5ff2ff]WIRES[/color][/b]
[color=#5ff2ff]port("switch")[/color]  the channel of the
  switch wired here; [color=#5ff2ff]port("lamp", 2)[/color]
  the second lamp. nil if there is none
[color=#5ff2ff]ports()[/color]  every channel wired here
[color=#5ff2ff]wired()[/color]  the same, each with its kind
[color=#5ff2ff]signal(ch)[/color]  read a channel (0 = off)
[color=#5ff2ff]out(ch, value)[/color]  set a channel
[color=#5ff2ff]wait(ch)[/color]  sleep until it changes;
  gives the new value. [color=#5ff2ff]wait()[/color] waits
  for anything wired: channel, value

[b][color=#5ff2ff]EVENTS[/color][/b]
[color=#5ff2ff]event()[/color]  sleep until something
  happens, then say what:
  "signal", channel, value
  "message", text, from
  "key", name, who
[color=#5ff2ff]event(seconds)[/color]  nil if nothing did

[b][color=#5ff2ff]RADIO[/color][/b]
needs a radio piece within 16 m
[color=#5ff2ff]radio(text)[/color]  broadcast on the nearest
  radio's frequency; everyone listening
  gets it from recv() or event(),
  sent by "radio:frequency"
[color=#5ff2ff]radio(text, frequency)[/color]
[color=#5ff2ff]radios()[/color]  frequencies in reach

[b][color=#5ff2ff]PLAYERS AND SOUND[/color][/b]
[color=#5ff2ff]say(text)[/color]  speak in chat nearby
[color=#5ff2ff]players()[/color]  how many are within 48 m
[color=#5ff2ff]near()[/color]  metres to the closest, -1 if none
[color=#5ff2ff]beep(hertz, seconds)[/color]
[color=#5ff2ff]tune(speaker, notes)[/color]

[b][color=#5ff2ff]WILDLIFE[/color][/b]
[color=#5ff2ff]creatures()[/color]  animals within 24 m
[color=#5ff2ff]creature()[/color]  distance to the nearest and
  what it is: bird, fish or critter
[color=#5ff2ff]lure()[/color]  critters and fish come to this
  computer for 10 s   [color=#5ff2ff]scare()[/color]  they run
[color=#5ff2ff]weather()[/color]  0 calm to 1 tempest, and the
  word for it: it is the server's load

[b][color=#5ff2ff]MESSAGES AND STORAGE[/color][/b]
[color=#5ff2ff]name(text)[/color]  this computer's network name
[color=#5ff2ff]send(name, text)[/color]
[color=#5ff2ff]recv()[/color]  next message and its sender, or
  nil;  [color=#5ff2ff]recv(seconds)[/color] waits for one
[color=#5ff2ff]waiting()[/color]  messages queued
[color=#5ff2ff]store(key, value)[/color]  [color=#5ff2ff]fetch(key)[/color]  kept
  through restarts, 64 per computer
[color=#5ff2ff]dump(value)[/color]  a table as readable
  text: print(dump(t))

[b][color=#5ff2ff]MONEY[/color][/b]  (shops, tolls, prizes)
[color=#5ff2ff]who()[/color]  the nearest player, or nil
[color=#5ff2ff]charge(player, amount, "why")[/color]
  asks them to pay you; they type
  /accept or /decline. true if paid
[color=#5ff2ff]payout(player, amount, "why")[/color]
  pays them from your money
[color=#5ff2ff]balance()[/color]  your money
The money is that of whoever wrote
the program. Keep shops on your plot.

[b][color=#5ff2ff]LUA 5.1[/color][/b]
The whole language, with [color=#ffd75f]string table math
coroutine[/color], plus os.time os.clock os.date,
io.write, load, loadstring, pcall, goto.
require("name") loads a module from a
disk piece within 16 m.

[b][color=#5ff2ff]LIMITS[/color][/b]
Loops can run forever: a program gets a
share of work each tick and then waits.
4 MB of memory, strings up to 64 KB,
programs up to 16 KB.

[b][color=#5ff2ff]KEYS[/color][/b]
Ctrl+S save      F5 run      F6 stop
Ctrl+K comment   Tab / Shift+Tab indent
Ctrl+Z undo      Ctrl+Space suggestions
Ctrl + and -     text size   F1 this help
Ctrl+F find and replace, F3 next match
Drop a .lua file on the window to open it
"""
var ed_run: Button
var ed_stop: Button
var ed_target := {}               # {cx, cz, id, kind}
var chat_lines: Array = []         # [formatted line, time it arrived]


static func key(x: int, z: int) -> String:
	return str(x) + "," + str(z)


func _ready() -> void:
	mono = SystemFont.new()
	mono.font_names = PackedStringArray(["monospace", "Consolas", "Courier New", "Menlo"])
	_build_scene()
	_build_sounds()
	voice = Voice.new()
	add_child(voice)
	_build_ui()
	net.connected.connect(_on_connected)
	net.disconnected.connect(_on_disconnected)
	net.message.connect(_on_message)
	get_window().files_dropped.connect(func(files):
		if files.size() == 0:
			return
		# with a program open, a dropped .lua or .txt file is a program; otherwise it is an avatar
		if editor.visible and _ed_is_code() and files[0].get_extension().to_lower() in ["lua", "txt"]:
			_ed_load_file(files[0])
		elif files[0].get_extension().to_lower() == "tvbp":  # blueprints someone handed you
			for path in files:
				if path.get_extension().to_lower() != "tvbp":
					continue
				var got: Array = _bp_import(path.get_file().get_basename(), FileAccess.get_file_as_string(path))
				if got[0] == "":
					_say("* %s is not a blueprint" % path.get_file())
				else:
					_say("* added the blueprint '%s' (%d pieces). In a world, stand where you want it and type:  /bp paste %s" % [got[0], got[1], got[0]])
		else:
			_set_avatar(files[0]))
	_load_settings()
	_load_identity()
	for a in OS.get_cmdline_user_args():  # test hooks: -- --connect=host:port ...
		if a.begins_with("--nick="):
			nick_edit.text = a.trim_prefix("--nick=")
		elif a == "--trust-new":  # accept a changed server identity (tests reuse addresses)
			net.trust_new = true
		elif a.begins_with("--tp="):
			var p := a.trim_prefix("--tp=").split(",")
			cx = int(p[0]); cz = int(p[1])
		elif a.begins_with("--shot="):
			shot_path = a.trim_prefix("--shot=")
		elif a.begins_with("--lift="):
			lift = float(a.trim_prefix("--lift="))
		elif a.begins_with("--look="):
			var l := a.trim_prefix("--look=").split(",")
			yaw = deg_to_rad(float(l[0])); pitch = deg_to_rad(float(l[1]))
		elif a.begins_with("--cmd="):
			cmd_queue.append(a.trim_prefix("--cmd="))
		elif a.begins_with("--at="):
			var l := a.trim_prefix("--at=").split(",")
			start_at = Vector2(float(l[0]), float(l[1]))
		elif a == "--tour":  # test hook: slow fly-through for recording
			tour = true
		elif a == "--cheat-jump":
			cheat_at = 2.0
		elif a.begins_with("--press="):
			press_key = OS.find_keycode_from_string(a.trim_prefix("--press="))
		elif a == "--voice-test":
			voice_test = true
		elif a == "--walk":
			auto_walk = true
		elif a == "--boost":
			auto_boost = true
		elif a.begins_with("--quit-after="):
			quit_at = float(a.trim_prefix("--quit-after="))
	if OS.get_cmdline_user_args().has("--dump-sounds"):  # test hook
		for i in thunder_sounds.size():
			thunder_sounds[i].save_to_wav("/tmp/thunder%d.wav" % i)
		step_sounds[0].save_to_wav("/tmp/step.wav")
		ambient.stream.save_to_wav("/tmp/ambient.wav")
		wind.stream.save_to_wav("/tmp/wind.wav")
		shore.stream.save_to_wav("/tmp/shore.wav")
		chirp_sounds[0].save_to_wav("/tmp/chirp.wav")
		chitter_sound.save_to_wav("/tmp/chitter.wav")
		plop_sound.save_to_wav("/tmp/plop.wav")
	for a in OS.get_cmdline_user_args():
		if a.begins_with("--connect="):
			host_edit.text = a.trim_prefix("--connect=")
			_connect_pressed()


var line_chains: Array = []       # [passes, most passes this material may use, fades with view distance]


## A vector-line material. Extra passes shifted by a pixel make lines thicker.
func _line_material(fade_end: float, passes: int) -> ShaderMaterial:
	var chain: Array[ShaderMaterial] = []
	var offsets := [Vector2.ZERO, Vector2(1, 0), Vector2(0, 1)]
	for i in 3:
		var m := ShaderMaterial.new()
		m.shader = LineShader
		m.set_shader_parameter("fade_end", fade_end)
		m.set_shader_parameter("fade_start", fade_end * 0.3)
		m.set_shader_parameter("px_offset", offsets[i])
		chain.append(m)
	line_chains.append([chain, passes, fade_end < 1e6])
	_link(chain, passes)
	return chain[0]


static func _link(chain: Array[ShaderMaterial], passes: int) -> void:
	chain[0].next_pass = chain[1] if passes >= 2 else null
	chain[1].next_pass = chain[2] if passes >= 3 else null


static func _all(chain_entry: Array, param: String, value: Variant) -> void:
	for m in chain_entry[0]:
		(m as ShaderMaterial).set_shader_parameter(param, value)


func _build_scene() -> void:
	var env := Environment.new()
	env.background_mode = Environment.BG_COLOR
	env.background_color = Color.BLACK
	env.ambient_light_source = Environment.AMBIENT_SOURCE_COLOR
	env.ambient_light_color = Color.WHITE
	env.glow_enabled = true
	env.glow_intensity = 0.9
	env.glow_bloom = 0.25
	env.glow_blend_mode = Environment.GLOW_BLEND_MODE_ADDITIVE
	var we := WorldEnvironment.new()
	we.environment = env
	add_child(we)

	world = Node3D.new()
	add_child(world)
	cam = Camera3D.new()
	cam.far = 800.0
	cam.fov = 80.0
	add_child(cam)
	cam.make_current()

	var fade := (view_radius - 0.5) * Terrain.SIZE
	fill_mat = StandardMaterial3D.new()
	fill_mat.shading_mode = BaseMaterial3D.SHADING_MODE_UNSHADED
	fill_mat.albedo_color = Color.BLACK
	fill_mat.disable_fog = true
	line_mat = _line_material(fade, 3)
	plant_mat = _line_material(fade, 2)
	_all(line_chains[-1], "sway", 0.16)
	obj_fill_mat = _line_material(fade, 1)
	obj_fill_mat.set_shader_parameter("pull", 1.0)
	water_mat = _line_material(fade, 2)
	_all(line_chains[-1], "bob", 0.1)
	sky_mat = _line_material(1e7, 3)
	_all(line_chains[-1], "fade_start", 1e6)

	_build_sky()
	ghost = MeshInstance3D.new()
	ghost.visible = false
	add_child(ghost)
	ring = MeshInstance3D.new()
	ring.visible = false
	var pts := PackedVector3Array()
	var cols := PackedColorArray()
	for i in 48:
		pts.append(Vector3(cos(i * TAU / 48.0), 0, sin(i * TAU / 48.0)))
		pts.append(Vector3(cos((i + 1) * TAU / 48.0), 0, sin((i + 1) * TAU / 48.0)))
		cols.append(Color.WHITE)
		cols.append(Color.WHITE)
	ring.mesh = _line_mesh(pts, cols)
	ring.material_override = line_mat
	add_child(ring)


static func _line_mesh(pts: PackedVector3Array, cols: PackedColorArray) -> ArrayMesh:
	var arr := []
	arr.resize(Mesh.ARRAY_MAX)
	arr[Mesh.ARRAY_VERTEX] = pts
	arr[Mesh.ARRAY_COLOR] = cols
	var mesh := ArrayMesh.new()
	mesh.add_surface_from_arrays(Mesh.PRIMITIVE_LINES, arr)
	return mesh


## A starry sky with lightning. No sun and no day/night cycle.
func _build_sky() -> void:
	sky = Node3D.new()
	add_child(sky)
	var rng := RandomNumberGenerator.new()
	rng.seed = 87
	var pts := PackedVector3Array()
	var cols := PackedColorArray()
	for i in 700:
		var d := Vector3(rng.randfn(), absf(rng.randfn()) + 0.05, rng.randfn()).normalized()
		pts.append(d * 700.0)
		var b := rng.randf_range(0.25, 1.0)
		cols.append(Color(b, b, b * rng.randf_range(0.8, 1.0)).lerp(Color("9fd0ff"), rng.randf() * 0.5))
	var arr := []
	arr.resize(Mesh.ARRAY_MAX)
	arr[Mesh.ARRAY_VERTEX] = pts
	arr[Mesh.ARRAY_COLOR] = cols
	var mesh := ArrayMesh.new()
	mesh.add_surface_from_arrays(Mesh.PRIMITIVE_POINTS, arr)
	var stars := MeshInstance3D.new()
	stars.mesh = mesh
	var sm := ShaderMaterial.new()
	sm.shader = StarShader
	stars.material_override = sm
	sky.add_child(stars)

	# A band of faint violet haze low in the sky, so the world has a horizon
	# to sit against instead of ending in plain black.
	var hv := PackedVector3Array()
	var hc := PackedColorArray()
	var hi := PackedInt32Array()
	var rings := [[-120.0, Color(0.085, 0.02, 0.13)], [10.0, Color(0.075, 0.018, 0.12)], [90.0, Color(0.03, 0.008, 0.055)], [260.0, Color(0, 0, 0)]]
	var around := 48
	for r in rings.size():
		for i in around:
			var a := TAU * i / around
			hv.append(Vector3(cos(a) * 690.0, rings[r][0], sin(a) * 690.0))
			hc.append(rings[r][1])
	for r in rings.size() - 1:
		for i in around:
			var j := (i + 1) % around
			var a0 := r * around + i
			var a1 := r * around + j
			var b0 := (r + 1) * around + i
			var b1 := (r + 1) * around + j
			hi.append_array([a0, b0, a1, a1, b0, b1])
	var harr := []
	harr.resize(Mesh.ARRAY_MAX)
	harr[Mesh.ARRAY_VERTEX] = hv
	harr[Mesh.ARRAY_COLOR] = hc
	harr[Mesh.ARRAY_INDEX] = hi
	var hmesh := ArrayMesh.new()
	hmesh.add_surface_from_arrays(Mesh.PRIMITIVE_TRIANGLES, harr)
	haze = MeshInstance3D.new()
	haze.mesh = hmesh
	var hm := StandardMaterial3D.new()
	hm.shading_mode = BaseMaterial3D.SHADING_MODE_UNSHADED
	hm.vertex_color_use_as_albedo = true
	hm.cull_mode = BaseMaterial3D.CULL_DISABLED
	hm.disable_fog = true
	hm.render_priority = -10
	haze.material_override = hm
	sky.add_child(haze)

	thunder = AudioStreamPlayer.new()
	thunder.max_polyphony = 3
	add_child(thunder)
	for i in 4:
		thunder_sounds.append(_make_thunder(rng))
	bolt = MeshInstance3D.new()
	bolt.material_override = sky_mat
	bolt.visible = false
	sky.add_child(bolt)


## Sky lightning: every few seconds a jagged bolt crawls sideways across the
## sky, high up, forking as it goes. It never comes down to the ground. The
## whole world flashes brighter for a moment.
func _strike(azimuth: float) -> void:
	var pts := PackedVector3Array()
	var cols := PackedColorArray()
	var out := Vector3(sin(azimuth), 0, -cos(azimuth))
	var side := Vector3(out.z, 0, -out.x) * (-1.0 if randf() < 0.5 else 1.0)
	var floor_y := 240.0  # bolts stay above this height
	var p := out * 620.0 + Vector3(0, randf_range(330.0, 470.0), 0) - side * randf_range(140.0, 280.0)
	var steps := randi_range(14, 22)
	var forks: Array = []
	for i in steps:
		var q: Vector3 = p + side * randf_range(16.0, 44.0) + Vector3(0, randf_range(-30.0, 30.0), 0)
		q.y = clampf(q.y, floor_y, 540.0)
		pts.append(p)
		pts.append(q)
		if i > 1 and i < steps - 2 and randf() < 0.35:
			forks.append(q)
		p = q
	for f in forks:
		var fp: Vector3 = f
		var rise := randf_range(-22.0, 26.0)
		for i in randi_range(3, 7):
			var q: Vector3 = fp + side * randf_range(8.0, 30.0) + Vector3(0, rise + randf_range(-14.0, 14.0), 0)
			q.y = clampf(q.y, floor_y, 560.0)
			pts.append(fp)
			pts.append(q)
			fp = q
	for i in pts.size():
		cols.append(Color("e6dcff"))
	bolt.mesh = _line_mesh(pts, cols)
	bolt_life = 0.34
	thunder_at = Time.get_ticks_msec() + randi_range(350, 1800)  # sound trails the flash


## Thunder is synthesised at startup (no sound files): a sharp crack of
## bright noise followed by a long, wobbling low rumble.
static func _make_thunder(rng: RandomNumberGenerator) -> AudioStreamWAV:
	var rate := 22050
	var n := int(rate * rng.randf_range(3.2, 4.4))
	var data := PackedByteArray()
	data.resize(n * 2)
	var low := 0.0
	var low2 := 0.0
	var mid := 0.0
	var wob := 0.7
	var crack := rng.randf_range(0.35, 0.8)
	var burst_left := 0
	var burst_gain := 0.0
	for i in n:
		var t := float(i) / rate
		var white := rng.randf() * 2.0 - 1.0
		low += (white - low) * 0.02
		low2 += (low - low2) * 0.05
		mid += (white - mid) * 0.3
		wob = clampf(wob + (rng.randf() - 0.5) * 0.004, 0.35, 1.0)
		var v := mid * exp(-t * 9.0) * crack
		# mid-range crackle: short bright bursts in the first second and a half
		if burst_left <= 0 and t < 1.5 and rng.randf() < 0.0012:
			burst_left = rng.randi_range(120, 500)
			burst_gain = rng.randf_range(0.25, 0.6) * (1.0 - t / 1.6)
		if burst_left > 0:
			burst_left -= 1
			v += (white - mid) * burst_gain
		v += (low2 * 15.0 + low * 2.5) * (1.0 - exp(-t * 7.0)) * exp(-t * 0.95) * wob
		v *= minf(1.0, (n - i) / (rate * 0.3))  # fade out, no click at the end
		data.encode_s16(i * 2, int(clampf(v, -1.0, 1.0) * 32000.0))
	var wav := AudioStreamWAV.new()
	wav.format = AudioStreamWAV.FORMAT_16_BITS
	wav.mix_rate = rate
	wav.data = data
	return wav


func _update_sky(delta: float) -> void:
	sky.position = cam.position
	bolt_timer -= delta
	if bolt_timer <= 0.0:
		# a calm server flashes now and then; a loaded one is a thunderstorm
		bolt_timer = randf_range(lerpf(4.0, 0.7, weather_now), lerpf(13.0, 2.5, weather_now))
		if tour:
			bolt_timer = randf_range(2.2, 3.6)
			_strike(-yaw + randf_range(-0.45, 0.45))
		else:
			_strike(randf() * TAU)
	if thunder_at >= 0 and Time.get_ticks_msec() >= thunder_at:
		thunder_at = -1
		if not thunder_on:
			return _update_bolt(delta)
		thunder.stream = thunder_sounds[randi() % thunder_sounds.size()]
		thunder.pitch_scale = randf_range(0.8, 1.1)
		thunder.volume_db = randf_range(-9.0, -2.0)
		thunder.play()
	_update_bolt(delta)


func _update_bolt(delta: float) -> void:
	var lit := false
	if bolt_life > 0.0:
		bolt_life -= delta
		lit = bolt_life > 0.0 and not (bolt_life > 0.14 and bolt_life < 0.2)  # flicker
	if lit != bolt.visible:
		bolt.visible = lit
		_all(line_chains[0], "boost", 2.1 if lit else 1.15)  # the flash lights up the world


func _build_ui() -> void:
	# the glass of the tube: corners fall away into darkness (under the HUD)
	var glass := CanvasLayer.new()
	glass.layer = -1
	add_child(glass)
	tube = ColorRect.new()
	tube.set_anchors_and_offsets_preset(Control.PRESET_FULL_RECT)
	tube.mouse_filter = Control.MOUSE_FILTER_IGNORE
	var tm := ShaderMaterial.new()
	tm.shader = TubeShader
	tube.material = tm
	tube.visible = tube_on
	glass.add_child(tube)

	var layer := CanvasLayer.new()
	layer.layer = 1
	add_child(layer)
	ui_layer = layer

	# status readout, top-left
	var hud_frame := PanelContainer.new()
	hud_frame.position = Vector2(12, 52)  # below the compass, so they never overlap
	hud_frame.mouse_filter = Control.MOUSE_FILTER_IGNORE
	hud_frame.add_theme_stylebox_override("panel", UiTheme.box(Color(0.03, 0.02, 0.07, 0.55), Color(0, 0.9, 1, 0.35), 1, 7.0))
	layer.add_child(hud_frame)
	hud = Label.new()
	hud.modulate = Color("7ef9ff")
	hud.add_theme_font_override("font", mono)  # fixed-width, so the numbers don't jiggle
	hud.add_theme_font_size_override("font_size", 14)
	hud_frame.add_child(hud)
	hud_box = hud_frame
	hud_box.visible = false

	# crosshair: four small ticks that turn pink over something you can use,
	# with a line underneath saying what E will do
	cross = Crosshair.new()
	cross.set_anchors_and_offsets_preset(Control.PRESET_FULL_RECT)
	cross.mouse_filter = Control.MOUSE_FILTER_IGNORE
	cross.visible = false
	layer.add_child(cross)
	aim_hint = Label.new()
	aim_hint.set_anchors_and_offsets_preset(Control.PRESET_CENTER)
	aim_hint.grow_horizontal = Control.GROW_DIRECTION_BOTH
	aim_hint.position.y += 26
	aim_hint.horizontal_alignment = HORIZONTAL_ALIGNMENT_CENTER
	aim_hint.add_theme_font_size_override("font_size", 14)
	aim_hint.add_theme_color_override("font_color", Color("ffd0ec"))
	aim_hint.add_theme_color_override("font_outline_color", Color.BLACK)
	aim_hint.add_theme_constant_override("outline_size", 5)
	layer.add_child(aim_hint)

	# tool bar, bottom-right, with a line above it about the tool in hand
	var corner := VBoxContainer.new()
	corner.set_anchors_and_offsets_preset(Control.PRESET_BOTTOM_RIGHT)
	corner.grow_horizontal = Control.GROW_DIRECTION_BEGIN
	corner.grow_vertical = Control.GROW_DIRECTION_BEGIN
	corner.position -= Vector2(12, 12)
	corner.alignment = BoxContainer.ALIGNMENT_END
	corner.mouse_filter = Control.MOUSE_FILTER_IGNORE
	corner.visible = false
	layer.add_child(corner)
	tool_corner = corner
	tool_info = Label.new()
	tool_info.horizontal_alignment = HORIZONTAL_ALIGNMENT_RIGHT
	tool_info.add_theme_font_size_override("font_size", 14)
	tool_info.add_theme_color_override("font_color", Color("ffe94a"))
	tool_info.add_theme_color_override("font_outline_color", Color.BLACK)
	tool_info.add_theme_constant_override("outline_size", 5)
	tool_info.autowrap_mode = TextServer.AUTOWRAP_WORD_SMART  # never wider than the tools below it
	corner.add_child(tool_info)
	var slot_row := HBoxContainer.new()
	slot_row.alignment = BoxContainer.ALIGNMENT_END
	slot_row.add_theme_constant_override("separation", 4)
	slot_row.mouse_filter = Control.MOUSE_FILTER_IGNORE
	corner.add_child(slot_row)
	for i in TOOL_NAMES.size():
		var slot := PanelContainer.new()
		slot.custom_minimum_size = Vector2(64, 44)
		slot.mouse_filter = Control.MOUSE_FILTER_IGNORE
		var l := Label.new()
		l.text = "%d\n%s" % [i + 1, TOOL_NAMES[i]]
		l.horizontal_alignment = HORIZONTAL_ALIGNMENT_CENTER
		l.add_theme_font_size_override("font_size", 12)
		l.add_theme_constant_override("line_spacing", -2)
		slot.add_child(l)
		slot_row.add_child(slot)
		tool_slots.append(slot)
	_show_tool()

	compass = Label.new()
	compass.add_theme_font_override("font", mono)
	compass.set_anchors_and_offsets_preset(Control.PRESET_CENTER_TOP)
	compass.grow_horizontal = Control.GROW_DIRECTION_BOTH
	compass.horizontal_alignment = HORIZONTAL_ALIGNMENT_CENTER
	compass.position.y = 8
	compass.modulate = Color("ffe94a")
	compass.add_theme_color_override("font_outline_color", Color.BLACK)
	compass.add_theme_constant_override("outline_size", 5)
	compass.visible = false
	layer.add_child(compass)

	# chat: a framed log above a framed input line
	chat_log = PanelContainer.new()
	chat_log.set_anchors_and_offsets_preset(Control.PRESET_BOTTOM_LEFT)
	chat_log.grow_vertical = Control.GROW_DIRECTION_BEGIN
	chat_log.position = Vector2(12, -54)
	chat_log.custom_minimum_size = Vector2(CHAT_WIDTH, 0)
	chat_log.mouse_filter = Control.MOUSE_FILTER_IGNORE
	chat_style = StyleBoxFlat.new()
	chat_style.set_corner_radius_all(3)
	chat_style.set_content_margin_all(8)
	chat_style.border_color = Color("ff2e97")
	chat_log.add_theme_stylebox_override("panel", chat_style)
	chat_log.visible = false
	layer.add_child(chat_log)
	chat_text = RichTextLabel.new()
	chat_text.bbcode_enabled = true
	chat_text.fit_content = true
	chat_text.scroll_following = true
	chat_text.mouse_filter = Control.MOUSE_FILTER_IGNORE
	chat_text.add_theme_font_size_override("normal_font_size", 15)
	chat_text.add_theme_color_override("font_outline_color", Color.BLACK)
	chat_text.add_theme_constant_override("outline_size", 4)
	chat_log.add_child(chat_text)

	chat_edit = LineEdit.new()
	chat_edit.set_anchors_and_offsets_preset(Control.PRESET_BOTTOM_LEFT)
	chat_edit.grow_vertical = Control.GROW_DIRECTION_BEGIN
	chat_edit.position = Vector2(12, -46)
	chat_edit.custom_minimum_size = Vector2(CHAT_WIDTH, 34)
	chat_edit.max_length = 256
	chat_edit.placeholder_text = CHAT_HINT
	chat_edit.visible = false
	var box_style := StyleBoxFlat.new()
	box_style.bg_color = Color(0.03, 0.02, 0.07, 0.92)
	box_style.border_color = Color("00e5ff")
	box_style.set_border_width_all(1)
	box_style.set_corner_radius_all(3)
	box_style.set_content_margin_all(7)
	chat_edit.add_theme_stylebox_override("normal", box_style)
	chat_edit.add_theme_stylebox_override("focus", box_style)
	chat_edit.add_theme_color_override("font_placeholder_color", Color(0.55, 0.6, 0.75))
	chat_edit.add_theme_color_override("caret_color", Color("00e5ff"))
	chat_edit.text_submitted.connect(_chat_submitted)
	chat_edit.visibility_changed.connect(_draw_chat)
	chat_edit.gui_input.connect(func(e: InputEvent):  # Page Up / Page Down scroll back through the log
		if e is InputEventKey and e.pressed and (e.keycode == KEY_PAGEUP or e.keycode == KEY_PAGEDOWN):
			var bar := chat_text.get_v_scroll_bar()
			bar.value += -120.0 if e.keycode == KEY_PAGEUP else 120.0
			chat_edit.accept_event())
	layer.add_child(chat_edit)
	# the chat keeps clear of the tool bar, whatever the window's size
	get_viewport().size_changed.connect(_layout_chat)
	tool_corner.resized.connect(_layout_chat)
	tool_corner.visibility_changed.connect(_layout_chat)
	_layout_chat()

	# program / settings editor for computers, gates and timers
	editor = PanelContainer.new()
	editor.set_anchors_and_offsets_preset(Control.PRESET_CENTER)
	editor.custom_minimum_size = Vector2(680, 300)
	editor.grow_horizontal = Control.GROW_DIRECTION_BOTH
	editor.grow_vertical = Control.GROW_DIRECTION_BOTH
	editor.visible = false
	layer.add_child(editor)
	editor.add_theme_stylebox_override("panel", UiTheme.box(Color(0.02, 0.02, 0.06, 1.0), Color("ff2e97"), 1, 14.0, 4))
	var eb := VBoxContainer.new()
	editor.add_child(eb)
	ed_title = Label.new()
	eb.add_child(ed_title)
	var body := HSplitContainer.new()
	body.size_flags_vertical = Control.SIZE_EXPAND_FILL
	eb.add_child(body)
	ed_text = CodeEdit.new()
	ed_text.add_theme_font_override("font", mono)
	ed_text.size_flags_vertical = Control.SIZE_EXPAND_FILL
	ed_text.size_flags_horizontal = Control.SIZE_EXPAND_FILL
	ed_text.custom_minimum_size = Vector2(420, 120)
	ed_text.highlight_current_line = true
	ed_text.caret_blink = true
	ed_text.indent_use_spaces = true
	ed_text.indent_size = 2
	ed_text.indent_automatic = true
	ed_text.indent_automatic_prefixes = ["do", "then", "else", "repeat", ")", "{", "("]
	ed_text.auto_brace_completion_enabled = true
	ed_text.auto_brace_completion_highlight_matching = true
	ed_text.add_comment_delimiter("--", "", true)
	ed_text.code_completion_prefixes = [".", ":"]
	ed_text.code_completion_requested.connect(_ed_complete)
	ed_text.text_changed.connect(_ed_changed)
	ed_text.caret_changed.connect(_ed_status_update)
	ed_text.gui_input.connect(_ed_keys)
	body.add_child(ed_text)
	ed_side = VBoxContainer.new()
	ed_side.custom_minimum_size = Vector2(350, 0)
	body.add_child(ed_side)
	var screen_box := PanelContainer.new()
	ed_screen_box = screen_box
	ed_side.add_child(screen_box)
	ed_screen = Label.new()
	ed_screen.add_theme_font_override("font", mono)
	ed_screen.add_theme_font_size_override("font_size", 13)
	ed_screen.modulate = Color("4dff88")
	ed_screen.custom_minimum_size = Vector2(340, 250)
	ed_screen.clip_text = true
	screen_box.add_child(ed_screen)
	ed_help = RichTextLabel.new()
	ed_help.bbcode_enabled = true
	ed_help.size_flags_vertical = Control.SIZE_EXPAND_FILL
	ed_help.add_theme_font_override("normal_font", mono)
	ed_help.add_theme_font_override("bold_font", mono)
	ed_help.add_theme_font_size_override("normal_font_size", 12)
	ed_help.add_theme_font_size_override("bold_font_size", 12)
	ed_help.text = LUA_HELP
	ed_side.add_child(ed_help)
	ed_find_row = HBoxContainer.new()
	ed_find_row.visible = false
	eb.add_child(ed_find_row)
	var find_label := Label.new()
	find_label.text = "Find"
	ed_find_row.add_child(find_label)
	ed_find = LineEdit.new()
	ed_find.size_flags_horizontal = Control.SIZE_EXPAND_FILL
	ed_find.text_changed.connect(func(q: String): ed_text.set_search_text(q))
	ed_find.text_submitted.connect(func(_q: String): _ed_find(1))
	ed_find.gui_input.connect(_ed_find_keys)
	ed_find_row.add_child(ed_find)
	var with_label := Label.new()
	with_label.text = "Replace with"
	ed_find_row.add_child(with_label)
	ed_replace = LineEdit.new()
	ed_replace.size_flags_horizontal = Control.SIZE_EXPAND_FILL
	ed_replace.text_submitted.connect(func(_q: String): _ed_replace_one())
	ed_replace.gui_input.connect(_ed_find_keys)
	ed_find_row.add_child(ed_replace)
	for def in [["Previous", func(): _ed_find(-1)], ["Next", func(): _ed_find(1)], ["Replace", _ed_replace_one],
			["Replace all", _ed_replace_all], ["x", _ed_close_find]]:
		var fb := Button.new()
		fb.text = def[0]
		fb.focus_mode = Control.FOCUS_NONE
		fb.pressed.connect(def[1])
		ed_find_row.add_child(fb)
	ed_error = Label.new()  # the latest mistake, in full, under the program
	ed_error.add_theme_font_override("font", mono)
	ed_error.add_theme_font_size_override("font_size", 13)
	ed_error.modulate = Color("ff5c8a")
	ed_error.autowrap_mode = TextServer.AUTOWRAP_WORD_SMART
	ed_error.visible = false
	eb.add_child(ed_error)
	ed_status = Label.new()
	ed_status.add_theme_font_override("font", mono)
	ed_status.add_theme_font_size_override("font_size", 12)
	ed_status.modulate = Color(1, 1, 1, 0.7)
	eb.add_child(ed_status)
	var row := HBoxContainer.new()
	eb.add_child(row)
	for def in [["Save  Ctrl+S", 0], ["Run  F5", 1], ["Stop  F6", 2]]:
		var b := Button.new()
		b.text = def[0]
		b.pressed.connect(_editor_action.bind(def[1]))
		row.add_child(b)
		if def[1] == 0:
			ed_save = b
		elif def[1] == 1:
			ed_run = b
		else:
			ed_stop = b
	ed_help_button = Button.new()
	ed_help_button.text = "Help  F1"
	ed_help_button.pressed.connect(func(): ed_help.visible = not ed_help.visible)
	row.add_child(ed_help_button)
	ed_tools = HBoxContainer.new()  # only for Lua: find, examples, files
	row.add_child(ed_tools)
	var find_button := Button.new()
	find_button.text = "Find  Ctrl+F"
	find_button.pressed.connect(_ed_open_find)
	ed_tools.add_child(find_button)
	ed_examples = MenuButton.new()
	ed_examples.text = "Examples"
	ed_examples.flat = false
	for i in LuaExamples.LIST.size():
		ed_examples.get_popup().add_item(LuaExamples.LIST[i][0], i)
	ed_examples.get_popup().id_pressed.connect(func(id: int):
		_ed_set_text(LuaExamples.LIST[id][1])
		ed_note = "example loaded - F5 saves and runs it")
	ed_tools.add_child(ed_examples)
	var open_button := Button.new()
	open_button.text = "Open file"
	open_button.pressed.connect(_ed_pick_file.bind(false))
	ed_tools.add_child(open_button)
	var save_button := Button.new()
	save_button.text = "Save to file"
	save_button.pressed.connect(_ed_pick_file.bind(true))
	ed_tools.add_child(save_button)
	var close := Button.new()
	close.text = "Close  Esc"
	close.pressed.connect(_close_editor)
	row.add_child(close)
	ed_lua = CodeHighlighter.new()
	ed_lua.number_color = Color("ffd75f")
	ed_lua.symbol_color = Color("c8c8ff")
	ed_lua.function_color = Color("9fe8ff")
	ed_lua.member_variable_color = Color("e6e6ff")
	for word in LUA_KEYWORDS:
		ed_lua.add_keyword_color(word, Color("ff5fd2"))
	for entry in LUA_WORDS:
		if not "." in entry[0]:
			ed_lua.add_keyword_color(entry[0], Color("5ff2ff"))
	for lib in ["string", "table", "math", "coroutine", "os", "io", "debug"]:
		ed_lua.add_keyword_color(lib, Color("ffd75f"))
	ed_lua.add_color_region("--", "", Color("6f7a99"), true)
	ed_lua.add_color_region("\"", "\"", Color("8dff9a"))
	ed_lua.add_color_region("'", "'", Color("8dff9a"))
	ed_lua.add_color_region("[[", "]]", Color("8dff9a"))

	tut_box = PanelContainer.new()  # the guided start, on the right
	tut_box.set_anchors_and_offsets_preset(Control.PRESET_CENTER_RIGHT)
	tut_box.grow_horizontal = Control.GROW_DIRECTION_BEGIN
	tut_box.grow_vertical = Control.GROW_DIRECTION_BOTH
	tut_box.offset_right = -14
	tut_box.mouse_filter = Control.MOUSE_FILTER_IGNORE
	tut_box.add_theme_stylebox_override("panel", UiTheme.box(Color(0.03, 0.02, 0.07, 0.7), Color(0.36, 1.0, 0.56, 0.6), 1, 9.0))
	tut_box.visible = false
	layer.add_child(tut_box)
	tut_label = Label.new()
	tut_label.modulate = Color("c8ffd6")
	tut_label.add_theme_font_override("font", mono)
	tut_label.add_theme_font_size_override("font_size", 14)
	tut_box.add_child(tut_label)
	net.sent.connect(_tut_sent)

	map_view = MapView.new()
	map_view.main = self
	map_view.set_anchors_and_offsets_preset(Control.PRESET_FULL_RECT)
	map_view.mouse_filter = Control.MOUSE_FILTER_IGNORE
	map_view.visible = false
	layer.add_child(map_view)

	_build_picker(layer)
	# one shared look; set on each top-level control (a theme does not pass
	# down through a CanvasLayer on its own)
	var look := UiTheme.build()
	for child in layer.get_children():
		if child is Control:
			(child as Control).theme = look
	menus = Menus.new()
	menus.look = look
	add_child(menus)
	menu = menus.main_menu
	host_edit = menus.addr_edit
	nick_edit = menus.nick_edit
	status = menus.status
	menus.connect_requested.connect(func(address: String):
		host_edit.text = address
		_connect_pressed())
	menus.trust_requested.connect(func():
		net.trust_new = true
		_connect_pressed())
	menus.resumed.connect(_resume)
	menus.leave_requested.connect(func():
		_resume()
		net.close()
		_on_disconnected("you left the server"))
	menus.quit_requested.connect(func(): get_tree().quit())
	menus.setting_changed.connect(_apply_setting)


var volume := 80.0
var sensitivity := 1.0
var thickness := 3
var fullscreen := false


func _load_settings() -> void:
	var cfg := ConfigFile.new()
	if cfg.load("user://settings.cfg") == OK:
		nick_edit.text = cfg.get_value("net", "nick", nick_edit.text)
		menus.set_servers(cfg.get_value("servers", "list", []))
		menus.set_directories(cfg.get_value("servers", "directories", []))
		friends = cfg.get_value("friends", "list", {})
		tut_done = cfg.get_value("start", "done", false)
		voice_on = cfg.get_value("sound", "voice", false)
		var last: String = cfg.get_value("net", "host", "")
		if last != "":
			menus.remember(last)
			host_edit.text = last
		my_avatar_kind = cfg.get_value("avatar", "kind", 0)
		holo_avatars = cfg.get_value("avatar", "outline", false)
		thunder_on = cfg.get_value("sound", "thunder", true)
		steps_on = cfg.get_value("sound", "steps", true)
		ambient_on = cfg.get_value("sound", "ambient", true)
		nature_on = cfg.get_value("sound", "nature", true)
		volume = cfg.get_value("sound", "volume", 80.0)
		sensitivity = cfg.get_value("input", "sensitivity", 1.0)
		view_radius = clampi(cfg.get_value("video", "view", 6), 4, 10)
		thickness = clampi(cfg.get_value("video", "thickness", 3), 1, 3)
		fullscreen = cfg.get_value("video", "fullscreen", false)
		plants_on = cfg.get_value("video", "plants", true)
		flyfx_on = cfg.get_value("video", "flight_effects", true)
		weather_on = cfg.get_value("video", "weather", true)
		tube_on = cfg.get_value("video", "tube", true)
		smooth_on = cfg.get_value("video", "smooth_lines", true)
	get_viewport().msaa_3d = Viewport.MSAA_4X if smooth_on else Viewport.MSAA_DISABLED
	if tube != null:
		tube.visible = tube_on
	if my_avatar_kind != 0 and FileAccess.file_exists("user://my_avatar.bin"):
		my_avatar = FileAccess.get_file_as_bytes("user://my_avatar.bin")
	else:
		my_avatar_kind = 0
	_default_binds()
	if cfg.has_section("keys"):
		for id in binds:
			binds[id] = int(cfg.get_value("keys", id, binds[id]))
	menus.set_binds(ACTIONS, binds)
	menus.friends = friends
	for key in ["volume", "view", "thickness", "fullscreen", "voice"]:  # put the loaded values into effect
		_apply_setting(key, _settings()[key], false)
	menus.set_values(_settings())


func _save_settings() -> void:
	var cfg := ConfigFile.new()
	cfg.set_value("net", "host", host_edit.text)
	cfg.set_value("net", "nick", nick_edit.text)
	cfg.set_value("servers", "list", menus.servers)
	cfg.set_value("servers", "directories", menus.directories)
	cfg.set_value("friends", "list", friends)
	cfg.set_value("start", "done", tut_done)
	for id in binds:
		cfg.set_value("keys", id, binds[id])
	cfg.set_value("sound", "voice", voice_on)
	cfg.set_value("avatar", "kind", my_avatar_kind)
	cfg.set_value("avatar", "outline", holo_avatars)
	cfg.set_value("sound", "thunder", thunder_on)
	cfg.set_value("sound", "steps", steps_on)
	cfg.set_value("sound", "ambient", ambient_on)
	cfg.set_value("sound", "nature", nature_on)
	cfg.set_value("sound", "volume", volume)
	cfg.set_value("input", "sensitivity", sensitivity)
	cfg.set_value("video", "view", view_radius)
	cfg.set_value("video", "thickness", thickness)
	cfg.set_value("video", "fullscreen", fullscreen)
	cfg.set_value("video", "plants", plants_on)
	cfg.set_value("video", "flight_effects", flyfx_on)
	cfg.set_value("video", "weather", weather_on)
	cfg.set_value("video", "tube", tube_on)
	cfg.set_value("video", "smooth_lines", smooth_on)
	cfg.save("user://settings.cfg")


func _settings() -> Dictionary:
	return {"volume": volume, "sensitivity": sensitivity, "view": view_radius, "thickness": thickness,
		"thunder": thunder_on, "steps": steps_on, "ambient": ambient_on, "nature": nature_on, "plants": plants_on, "flyfx": flyfx_on, "weather": weather_on, "tube": tube_on, "smooth": smooth_on,
		"holo": holo_avatars, "fullscreen": fullscreen, "voice": voice_on}


## One place where every setting takes effect, whether it came from the pause
## menu, a chat command or the saved file.
func _apply_setting(key: String, value: Variant, save := true) -> void:
	if key.begins_with("bind:"):  # a key was changed in the keys menu
		var id := key.trim_prefix("bind:")
		var other := _action(int(value))
		if other != "" and other != id:
			binds[other] = binds[id]  # the two actions swap keys, so nothing is left without one
		binds[id] = int(value)
		key = "binds_refresh"
	match key:
		"binds_reset":
			_default_binds()
			menus.set_binds(ACTIONS, binds)
		"binds_refresh":
			menus.set_binds(ACTIONS, binds)
		"volume":
			volume = clampf(value, 0.0, 100.0)
			AudioServer.set_bus_mute(0, volume <= 0.0)
			AudioServer.set_bus_volume_db(0, linear_to_db(maxf(volume, 1.0) / 100.0))
		"sensitivity":
			sensitivity = clampf(value, 0.2, 3.0)
		"view":
			view_radius = clampi(int(value), 4, 10)
			var fade := (view_radius - 0.5) * Terrain.SIZE
			for entry in line_chains:
				if entry[2]:
					_all(entry, "fade_end", fade)
					_all(entry, "fade_start", fade * 0.3)
			scan_timer = 0.0
		"thickness":
			thickness = clampi(int(value), 1, 3)
			for entry in line_chains:
				_link(entry[0], mini(thickness, entry[1]))
		"thunder":
			thunder_on = value
			if not thunder_on:
				thunder.stop()
		"steps":
			steps_on = value
		"ambient":
			ambient_on = value
		"nature":
			nature_on = value
		"plants":
			plants_on = value
			for k in chunks:
				_grow(chunks[k])
		"flyfx":
			flyfx_on = value
		"weather":
			weather_on = value
		"smooth":
			smooth_on = value
			get_viewport().msaa_3d = Viewport.MSAA_4X if smooth_on else Viewport.MSAA_DISABLED
		"tube":
			tube_on = value
			if tube != null:
				tube.visible = tube_on
		"holo":
			holo_avatars = value
			for id in players:
				if players[id].body != null:
					Avatar.set_holo(players[id].body, holo_avatars)
		"fullscreen":
			fullscreen = value
			get_window().mode = Window.MODE_FULLSCREEN if fullscreen else Window.MODE_WINDOWED
		"voice":
			voice_on = value
			voice.set_enabled(voice_on)
		"servers", "directories":
			pass  # these lists live in the menu; just save them
	if save:
		_save_settings()
		menus.set_values(_settings())


func _pause() -> void:
	menus.set_values(_settings())
	menus.pause_menu.visible = true
	Input.mouse_mode = Input.MOUSE_MODE_VISIBLE


func _resume() -> void:
	menus.pause_menu.visible = false
	menus.keys_menu.visible = false
	if in_world:
		Input.mouse_mode = Input.MOUSE_MODE_CAPTURED


## Your identity is a key pair kept on this computer; servers only ever see
## the public half. Back up user://teravoid_identity.pem to keep your identity.
const ID_FILE := "user://teravoid_identity.pem"
const OLD_ID_FILE := "user://identity.key"  # name used by earlier builds

var identity_note := ""  # shown in chat after connecting, if there is something to say


func _read_key(path: String) -> CryptoKey:
	if not FileAccess.file_exists(path):
		return null
	var text := FileAccess.get_file_as_string(path)
	if not text.begins_with("-----BEGIN"):  # not a key this build can read; don't even try
		return null
	var k := CryptoKey.new()
	if k.load_from_string(text) != OK:
		return null
	return k


const ID_BACKUP := "user://teravoid_identity.backup.pem"


func _write_key(path: String) -> bool:
	var f := FileAccess.open(path, FileAccess.WRITE)
	if f == null:
		return false
	f.store_string(identity.save_to_string())
	f.close()
	return _read_key(path) != null  # only counts if it reads back


## The six characters servers show after your name, worked out the same way
## the server does it (a hash of the public key).
func identity_tag() -> String:
	var pem := identity.save_to_string(true)
	var body := ""
	for line in pem.split("\n"):
		if not line.begins_with("-----"):
			body += line.strip_edges()
	return Avatar.sha256(Marshalls.base64_to_raw(body)).hex_encode().substr(0, 6)


func _load_identity() -> void:
	if identity != null:
		return
	identity = _read_key(ID_FILE)
	if identity == null and FileAccess.file_exists(ID_BACKUP):
		# the main file is missing or damaged: fall back to the spare copy
		identity = _read_key(ID_BACKUP)
		if identity != null:
			identity_note = "your identity file was unreadable, so the backup copy was used; you are still the same player"
	if identity == null:
		# first run of this build: adopt the key an earlier build left, if it is readable
		identity = _read_key(OLD_ID_FILE)
		if identity == null:
			if FileAccess.file_exists(ID_FILE):  # never overwrite a key file we couldn't read
				DirAccess.rename_absolute(ID_FILE, ID_FILE + ".unreadable-%d" % int(Time.get_unix_time_from_system()))
			identity = crypto.generate_rsa(2048)
			if FileAccess.file_exists(OLD_ID_FILE):
				identity_note = "an identity file from an older build could not be read (it was left untouched); a new identity was made"
	# keep the main file and a spare, and make sure both really read back
	if FileAccess.file_exists(ID_FILE) and _read_key(ID_FILE) == null:  # set a damaged file aside, never overwrite it
		DirAccess.rename_absolute(ID_FILE, ID_FILE + ".unreadable-%d" % int(Time.get_unix_time_from_system()))
	var main_ok := _read_key(ID_FILE) != null or _write_key(ID_FILE)
	var spare_ok := _read_key(ID_BACKUP) != null or _write_key(ID_BACKUP)
	if not main_ok and not spare_ok:
		identity_note = "your identity could not be saved, so you will get a new one next launch - please report this"
	menus.identity_label.text = "Your identity: #%s%s" % [identity_tag(),
		"" if main_ok or spare_ok else "   (NOT SAVED - it will change next launch)"]


# ---------------------------------------------------------------- network

func _connect_pressed() -> void:
	var addr := host_edit.text.strip_edges()
	var parts := Menus.split_address(addr)
	var host: String = parts[0]
	var port: int = parts[1]
	if host == "":
		status.text = "enter a server address"
		return
	status.text = "connecting..."
	menus.trust_button.visible = false
	_load_identity()
	net.open(host, port)


func _on_connected() -> void:
	my_nick = nick_edit.text.strip_edges()
	var sp := net.begin(Net.HELLO)
	sp.put_u16(Net.PROTO_VERSION)
	Net.put_str(sp, my_nick)
	Net.put_str(sp, identity.save_to_string(true))
	net.finish(sp)
	_save_settings()


func _on_disconnected(reason: String) -> void:
	print("disconnected: ", reason)
	in_world = false
	_map_save()
	_tut_show()
	_clear_world()
	for id in players:
		players[id].node.queue_free()
	players.clear()
	downloads.clear()
	upload_off = -1
	menu.visible = true
	menus.pause_menu.visible = false
	menus.refresh()
	key_target = {}
	if me_node != null:
		me_node.visible = false
	chat_edit.visible = false
	editor.visible = false
	cross.visible = false
	hud_box.visible = false
	tool_corner.visible = false
	aim_hint.text = ""
	compass.visible = false
	map_view.visible = false
	ambient.stop()
	place_queue.clear()
	share_queue.clear()
	ghost.visible = false
	ring.visible = false
	if not status.text.begins_with("server:"):
		status.text = reason
	menus.trust_button.visible = net.identity_changed
	Input.mouse_mode = Input.MOUSE_MODE_VISIBLE


func _on_message(type: int, sp: StreamPeerBuffer) -> void:
	match type:
		Net.CHALLENGE:
			var data := AUTH_PREFIX.to_utf8_buffer()
			data.append_array(sp.get_data(32)[1])
			var sig := crypto.sign(HashingContext.HASH_SHA256, Avatar.sha256(data), identity)
			var out := net.begin(Net.AUTH)
			out.put_u16(sig.size())
			out.put_data(sig)
			net.finish(out)
		Net.WELCOME:
			my_id = sp.get_u32()
			my_tag = Net.get_str(sp)
			var scx := sp.get_64()
			var scz := sp.get_64()
			var spos := Vector3(sp.get_float(), sp.get_float(), sp.get_float())
			is_admin = sp.get_u8() != 0
			avatars_on = sp.get_u8() != 0
			world_seed = sp.get_64()
			if cx == 0 and cz == 0:  # unless a --tp test hook already moved us
				cx = scx; cz = scz
				pos = spos
			if start_at.x >= 0.0:  # test hook
				cx = 0; cz = 0
				pos = Vector3(start_at.x, 0, start_at.y)
			in_world = true
			need_ground = true
			menu.visible = false
			cross.visible = true
			hud_box.visible = true
			tool_corner.visible = true
			compass.visible = true
			status.text = ""
			_say("* connected as %s#%s%s  -  /help lists the controls" % [my_nick, my_tag, " (admin)" if is_admin else ""])
			_map_load(host_edit.text.strip_edges())
			if not tut_done and tut_step < 0:
				tut_step = 0
			tut_from = pos
			_tut_show()
			if net.identity_note != "":
				_say("* " + net.identity_note)
			Input.mouse_mode = Input.MOUSE_MODE_CAPTURED
			if identity_note != "":
				_say("* " + identity_note)
				identity_note = ""
			_send_move()
			_offer_avatar()
		Net.CHUNK:
			var ccx := sp.get_64()
			var ccz := sp.get_64()
			if sp.get_available_bytes() < Terrain.VERTS * Terrain.VERTS * 2 + 34:
				return
			var h := Terrain.decode_heights(sp)
			var mask := [sp.get_64(), sp.get_64(), sp.get_64(), sp.get_64()]
			var objs := {}
			for i in sp.get_u16():
				var o := Net.get_obj(sp)
				objs[o.id] = o
			build_queue.append([ccx, ccz, h, objs, mask])
		Net.OBJ_ADD:
			var c = chunks.get(key(sp.get_64(), sp.get_64()))
			var o := Net.get_obj(sp)
			if c != null:
				if c.objs.has(o.id) and c.objs[o.id].has("_off"):
					o["_off"] = c.objs[o.id]["_off"]  # a moving piece keeps its place when edited
				c.objs[o.id] = o
				if editor.visible and not ed_target.is_empty() and int(ed_target.id) == int(o.id) and ed_target.cx == c.cx and ed_target.cz == c.cz \
						and int(o.kind) == Objects.COMPUTER:
					ed_title.text = "Computer  -  Lua 5.1      " + _wired_summary(o)  # wiring changed while the editor was open
				c.dirty = true
				solids_dirty = true
				wires_dirty = true
		Net.OBJ_DEL:
			var c = chunks.get(key(sp.get_64(), sp.get_64()))
			var id := sp.get_u32()
			if c != null:
				c.objs.erase(id)
				c.dirty = true
				solids_dirty = true
				wires_dirty = true
		Net.CHANNELS:
			for i in sp.get_u16():
				var ch := sp.get_u16()
				channels[ch] = sp.get_float()
			for k in chunks:
				if not chunks[k].objs.is_empty():
					chunks[k].dirty = true
			solids_dirty = true  # doors may have opened or closed
		Net.SCREEN:
			var k := "%d,%d,%d" % [sp.get_64(), sp.get_64(), sp.get_u32()]
			var running := sp.get_u8() != 0
			var cols := maxi(sp.get_u8(), 20)  # how many characters wide its text is
			var text := Net.get_str(sp)
			var gfx: PackedByteArray = PackedByteArray()
			var n := sp.get_u16()
			if n > 0:
				gfx = sp.get_data(n * 5)[1]
			screens[k] = [running, text, gfx, cols]
			_refresh_screen(k)
		Net.STATE:
			var id := sp.get_u32()
			if not players.has(id):
				return
			var p: Dictionary = players[id]
			p.cx = sp.get_64()
			p.cz = sp.get_64()
			p.pos = Vector3(sp.get_float(), sp.get_float(), sp.get_float())
			p.yaw = sp.get_float()
			p.emote = sp.get_u8()
			p.seen = Time.get_ticks_msec()
		Net.JOIN:
			var id := sp.get_u32()
			var nick := Net.get_str(sp)
			var tag := Net.get_str(sp)
			var kind := sp.get_u8()
			var hash: PackedByteArray = sp.get_data(32)[1]
			var fp := Net.get_str(sp)
			if not players.has(id):
				players[id] = {
					"nick": nick, "tag": tag, "node": _make_avatar_root(nick, tag, id), "body": null,
					"cx": 0, "cz": 0, "pos": Vector3.ZERO, "yaw": 0.0, "seen": -100000,
					"kind": 0, "hash": "", "fp": fp, "emote": 0, "muted": false,
				}
				if friends.has(fp):
					_mark_friend(players[id])
					_say("* your friend %s#%s is here" % [nick, tag])
				else:
					_say("* %s#%s joined" % [nick, tag])
				_set_player_avatar(id, kind, hash)
		Net.AVATAR_INFO:
			var id := sp.get_u32()
			var kind := sp.get_u8()
			var hash: PackedByteArray = sp.get_data(32)[1]
			if id == my_id and kind == 0 and my_avatar_kind != 0 and upload_off < 0:
				_say("* your avatar was cleared on this server")
			_set_player_avatar(id, kind, hash)
		Net.AVATAR_NEED:
			if sp.get_u8() != 0:
				upload_off = 0
			else:
				_say("* avatar set")
		Net.AVATAR_FILE:
			_avatar_chunk(sp)
		Net.VOICE_OUT:
			var id := sp.get_u32()
			var data: PackedByteArray = sp.get_data(sp.get_u16())[1]
			voice_packets += 1
			if players.has(id) and not players[id].muted:
				voice_peak = maxf(voice_peak, voice.play(players[id].node, data))
				players[id].talking = Time.get_ticks_msec()
		Net.BEEP:
			var c = chunks.get(key(sp.get_64(), sp.get_64()))
			var id := sp.get_u32()
			var hz := sp.get_u16()
			var ms := sp.get_u16()
			if c != null and c.objs.has(id):
				_beep(c, c.objs[id], hz, ms)
		Net.LANDMARKS:
			landmarks.clear()
			for i in sp.get_u8():
				var lm := {"cx": sp.get_64(), "cz": sp.get_64()}
				lm["at"] = Vector3(sp.get_float(), sp.get_float(), sp.get_float())
				lm["kind"] = sp.get_u8()
				lm["found"] = sp.get_u8() != 0
				lm["name"] = Net.get_str(sp)
				landmarks.append(lm)
			landmarks_dirty = true
		Net.TOAST:
			var toast_kind := sp.get_u8()
			var toast_title := Net.get_str(sp)
			var toast_text := Net.get_str(sp)
			toasts.append([toast_kind, toast_title, toast_text])
			_say("* %s: %s" % [["achievement", "discovered", "notice", "mail", "payment"][clampi(toast_kind, 0, 4)], toast_title])
		Net.WEATHER:
			weather_target = sp.get_u8() / 255.0
		Net.GOTO:
			_offer_server(Net.get_str(sp))
		Net.MARKS:
			map_marks.clear()
			for i in sp.get_u16():
				var mk := sp.get_u8()
				var mcx := sp.get_64()
				var mcz := sp.get_64()
				var mx := sp.get_float()
				var mz := sp.get_float()
				map_marks.append([mk, mcx, mcz, mx, mz, Net.get_str(sp)])
		Net.MONEY:  # what I have, for the corner of the screen
			money_on = sp.get_u8() != 0
			money = sp.get_64()
			money_name = Net.get_str(sp)
		Net.BUILD_DATA:  # a shared blueprint, asked for with /bp get
			var b_name := Net.get_str(sp)
			var b_author := Net.get_str(sp)
			var b_size := sp.get_u32()
			var got: Array = _bp_import(b_name, sp.get_data(b_size)[1].get_string_from_utf8() if b_size > 0 else "")
			if got[0] == "":
				_say("* that shared build could not be read")
			else:
				_say("* got '%s' by %s: %d pieces. Stand where you want it and type:  /bp paste %s" % [got[0], b_author, got[1], got[0]])
		Net.RANK:  # what to write above someone's name
			var rid := sp.get_u32()
			var rprefix := Net.get_str(sp)
			var rcol := Color8(sp.get_u8(), sp.get_u8(), sp.get_u8())
			if rid == my_id:
				my_rank = rprefix
			elif players.has(rid):
				var tag_label: Label3D = players[rid].node.get_node("rank")
				tag_label.text = ("[%s]" % rprefix) if rprefix != "" else ""
				tag_label.modulate = rcol
				tag_label.visible = rprefix != ""
		Net.CREATURES:
			var stamp := Time.get_ticks_msec()
			for i in sp.get_u8():
				var ccx := sp.get_64()
				var ccz := sp.get_64()
				for j in sp.get_u8():
					var kind := sp.get_u8()
					var at := Vector3(sp.get_16() / 16.0, sp.get_16() / 16.0, sp.get_16() / 16.0)
					var heading := sp.get_u8() / 256.0 * TAU
					var state := sp.get_u8()
					var id := "%d,%d,%d" % [ccx, ccz, j]
					var a = wild.get(id)
					if a == null or a.kind != kind:
						wild[id] = {"kind": kind, "cx": ccx, "cz": ccz, "from": at, "to": at, "t": stamp, "heading": heading,
							"state": state, "seen": stamp, "seed": fmod(absf(ccx * 0.37 + ccz * 0.73 + j * 0.61), 1.0)}
					else:
						a.from = _wild_local(a, stamp)
						a.to = at
						a.t = stamp
						if state == 2 and a.state != 2:
							a["startled"] = true
						a.state = state
						a.heading = lerp_angle(a.heading, heading, 0.6)
						a.seen = stamp
		Net.TUNE:
			var c = chunks.get(key(sp.get_64(), sp.get_64()))
			var id := sp.get_u32()
			var notes := Net.get_str(sp)
			if c != null and c.objs.has(id):
				_tune(c, c.objs[id], notes)
		Net.MAP_DATA:
			map_gates.clear()
			for i in sp.get_u16():
				var gname := Net.get_str(sp)
				map_gates.append([gname, sp.get_64(), sp.get_64()])
		Net.TELEPORT:
			var tx := sp.get_64()
			var tz := sp.get_64()
			var tp := Vector3(sp.get_float(), sp.get_float(), sp.get_float())
			var why := sp.get_u8()
			seated = false
			if why == 2:  # the server refused a move that was too fast: go back, quietly
				if tx != cx or tz != cz:
					cx = tx; cz = tz
					_reposition()
					solids_dirty = true
					scan_timer = 0.0
				pos = tp
				vel_y = 0.0
			elif why == 1:  # /tp
				teleport(tx, tz, true)
				pos = tp
			else:  # a gate: arrive just in front of it
				teleport(tx, tz, false)
				pos = tp + Vector3(0, 0, 1.5)
				need_ground = false
				gate_cooldown = 2.0
				in_gate = true
		Net.LEAVE:
			var id := sp.get_u32()
			if players.has(id):
				_say("* %s#%s left" % [players[id].nick, players[id].tag])
				players[id].node.queue_free()
				players.erase(id)
		Net.CHAT_OUT:
			var from := Net.get_str(sp)
			var text := Net.get_str(sp)
			var prefix := Net.get_str(sp)  # the speaker's rank, if it has one
			var prefix_col := Color8(sp.get_u8(), sp.get_u8(), sp.get_u8())
			_say(("* " + text) if from == "*" else ("%s: %s" % [from, text]), prefix, prefix_col)
			# the chat is behind the editor: a mistake found on saving belongs in the editor too
			if from == "*" and editor.visible and text.begins_with("saved, but the new text has a mistake ("):
				var inner := text.trim_prefix("saved, but the new text has a mistake (")
				_ed_show_error(inner.substr(0, inner.rfind(")")) + "   (the old program is still running)")
		Net.ERROR:
			status.text = "server: " + Net.get_str(sp)


func _send_move() -> void:
	var sp := net.begin(Net.MOVE)
	sp.put_64(cx)
	sp.put_64(cz)
	sp.put_float(pos.x)
	sp.put_float(pos.y)
	sp.put_float(pos.z)
	sp.put_float(yaw)
	sp.put_u8(_motion_emote())
	net.finish(sp)


# ------------------------------------------------------------------ frame

## Every key you can change: [id, what it does, the standard key].
const ACTIONS := [
	["forward", "Walk forward", KEY_W], ["back", "Walk back", KEY_S],
	["left", "Step left", KEY_A], ["right", "Step right", KEY_D],
	["jump", "Jump / fly up", KEY_SPACE], ["down", "Fly down", KEY_CTRL],
	["run", "Run", KEY_SHIFT], ["fly", "Fly on and off", KEY_F],
	["use", "Use / edit", KEY_E], ["chat", "Chat", KEY_T],
	["picker", "Choose a piece", KEY_Q], ["next_piece", "Next piece", KEY_TAB],
	["rotate", "Turn the piece", KEY_R], ["colour", "Piece colour", KEY_C],
	["grab", "Grab a piece", KEY_G], ["copy", "Copy a piece", KEY_H],
	["undo", "Undo (with Ctrl)", KEY_Z], ["smaller", "Brush smaller", KEY_BRACKETLEFT],
	["bigger", "Brush bigger", KEY_BRACKETRIGHT], ["map", "Map", KEY_M],
	["third", "Third-person view", KEY_P], ["look", "Avatar style", KEY_V],
	["talk", "Talk (hold)", KEY_B], ["photo", "Take a photo", KEY_F2],
	["hud", "Hide / show the HUD", KEY_F1],
]

var binds := {}                   # action id -> key code


func _default_binds() -> void:
	for a in ACTIONS:
		binds[a[0]] = a[2]


func _held(id: String) -> bool:
	return Input.is_physical_key_pressed(binds[id])


func _action(code: int) -> String:
	for id in binds:
		if binds[id] == code:
			return id
	return ""


const USE_HINTS := {
	Objects.SWITCH: "E  flip the switch",
	Objects.DOOR: "E  open or close the door",
	Objects.SLIDER: "E  slide it open or shut",
	Objects.COMPUTER: "E  program this computer",
	Objects.TERMINAL: "E  sit at the terminal",
	Objects.DISPLAY: "E  choose which computer it shows",
	Objects.GATE: "E  name this gate        (walk through to use it)",
	Objects.TIMER: "E  set the timer",
	Objects.SIGN: "E  write on the sign",
	Objects.SEAT: "E  sit",
	Objects.LIFT: "E  set how far it rises",
	Objects.PISTON: "E  set how far it pushes",
	Objects.CAMERA: "E  choose the computer it reports to",
	Objects.SPEAKER: "E  name this speaker",
	Objects.DELAY: "E  set the delay in seconds",
	Objects.DISK: "E  write the Lua module on this disk",
	Objects.TILL: "E  set this till's price",
	Objects.RADIO: "E  tune this radio",
	Objects.VENDOR: "E  set what this vendor sells",
}


## Light up the slot of the tool in hand.
func _show_tool() -> void:
	shown_tool = tool
	for i in tool_slots.size():
		var on := i == tool
		tool_slots[i].add_theme_stylebox_override("panel", UiTheme.box(
			Color(0.35, 0.05, 0.2, 0.9) if on else Color(0.03, 0.02, 0.07, 0.55),
			Color("ff2e97") if on else Color(0, 0.9, 1, 0.3), 2 if on else 1, 4.0))
		(tool_slots[i].get_child(0) as Label).modulate = Color.WHITE if on else Color(0.62, 0.68, 0.85)


func _ui_open() -> bool:
	return (chat_edit.visible or editor.visible or picker.visible or menus.pause_menu.visible
		or menus.keys_menu.visible or not key_target.is_empty())


func _process(delta: float) -> void:
	net.poll()
	if not in_world:
		for arg in OS.get_cmdline_user_args():  # test hook: picture of the server list
			if arg.begins_with("--menu-shot=") and Time.get_ticks_msec() > 2500 and not menu_shot_done:
				menu_shot_done = true
				await RenderingServer.frame_post_draw
				get_viewport().get_texture().get_image().save_png(arg.trim_prefix("--menu-shot="))
				get_tree().quit()
		return
	if solids_dirty:
		_rebuild_solids()
	_move(delta)
	scan_timer -= delta
	if scan_timer <= 0.0:
		scan_timer = 0.2
		_scan_chunks()
	_build_some()
	_refresh_objects()
	_update_wires()
	_update_movers(delta)
	_update_players(delta)
	_update_self()
	_update_flight(delta)
	_update_wild(delta)
	_update_landmarks()
	_update_weather(delta)
	_update_toasts(delta)
	if editor.visible and chat_log.visible:
		chat_log.visible = false  # nothing peeking out from behind the editor
	_update_voice()
	_update_tool(delta)
	_pump_avatars()
	_update_sky(delta)
	send_timer -= delta
	if send_timer <= 0.0:
		send_timer = 0.1
		_send_move()
	gate_cooldown = maxf(0.0, gate_cooldown - delta)

	var info := ""
	match tool:
		Tool.WALK:
			info = ""
		Tool.BUILD when not held.is_empty():
			info = "holding a %s\nclick: put it down    R: turn    Tab: let go" % _kind_name(held.kind)
		Tool.BUILD:
			info = "%s   %s x %s x %s m   %s\nTab: piece    R: turn    C: colour    click: place    right-click: remove" % [
				Objects.PIECES[piece][0], piece_size.x, piece_size.y, piece_size.z,
				("channel %d" % piece_ch) if piece_ch > 0 else "unwired"]
		Tool.WIRE:
			info = _wire_info()
		Tool.CLEAR:
			info = "clear plants   radius %d m\nhold click: clear    right-click: regrow    [ ]: size" % int(brush_radius)
		_:
			info = "%s terrain   radius %d m\nhold click: apply    [ ]: size" % [TOOL_NAMES[tool], int(brush_radius)]
	if talking:
		info = "((( TALKING )))\n" + info
	if not key_target.is_empty():
		info = "AT TERMINAL '%s'\nkeys go to the computer    Enter: type a line    Esc: stand up" % key_target.name
	# position in whole metres from the world's origin; worked out in integers,
	# so it is exact however far out you are
	hud.text = "x %d   y %d   z %d\nchunk %d, %d   %d online   %d fps%s" % [
		cx * 64 + floori(pos.x), floori(pos.y), cz * 64 + floori(pos.z), cx, cz, players.size() + 1,
		Engine.get_frames_per_second(), "   flying" if flying else ("   swimming" if swimming else "")]
	hud.text += "   " + weather_word()  # the sky is the server's load
	if money_on:
		hud.text += "\n%s %s" % [_commas(money), money_name]
	tool_info.text = info
	if shown_tool != tool:
		_show_tool()
	# what E would do to the thing under the crosshair
	var hint := ""
	if aim.get("obj") != null and not _ui_open():
		hint = USE_HINTS.get(int(aim.obj.kind), "")
		if tool != Tool.WIRE:
			if Objects.is_logic(aim.obj.kind) and aim.obj.kind != Objects.DELAY:
				hint = "%s  -  join it up with the wire tool (8)" % _kind_name(aim.obj.kind)
			elif aim.obj.kind == Objects.SWITCH and int(aim.obj.ch) == 0:
				hint = "E  flip the switch      (not wired to anything yet: wire tool, 8)"
			elif aim.obj.kind == Objects.DISK and _disk_name(aim.obj.text) != "":
				hint = "E  edit the module '%s' on this disk" % _disk_name(aim.obj.text)
			elif aim.obj.kind == Objects.TILL and String(aim.obj.text).strip_edges() != "":
				var spec := Objects.till_spec(aim.obj.text)
				if spec.price <= 0:
					hint = "this till's price is not a number      (/edit to fix it)"
				elif int(aim.obj.ch) == 0:
					hint = "this till is not wired to anything yet: wire tool, 8      (/edit changes its price)"
				else:
					hint = "E  pay %s %s%s      (/edit changes it)" % [_commas(spec.price), money_name if money_name != "" else "credits",
						(": " + spec.label) if spec.label != "" else ""]
			elif aim.obj.kind == Objects.VENDOR and String(aim.obj.text).strip_edges() != "":
				var vend := Objects.vend_spec(aim.obj.text)
				if vend.price <= 0 or vend.kind == "":
					hint = "this vendor is not set up yet      (/edit to fix it)"
				else:
					hint = "E  buy for %s %s: %s      (/edit changes it)" % [_commas(vend.price), money_name if money_name != "" else "credits", vend.label]
			elif aim.obj.kind == Objects.RADIO and Objects.radio_freq(aim.obj.text) != "":
				hint = "E  retune this radio      (now on %s)" % Objects.radio_freq(aim.obj.text)
	aim_hint.text = hint
	if cross.hot != (hint != ""):
		cross.hot = hint != ""
		cross.queue_redraw()

	if press_key != 0:  # test hook: a real key event through the normal input path
		press_at -= delta
		if press_at <= 0.0:
			var ev := InputEventKey.new()
			ev.keycode = press_key
			ev.physical_keycode = press_key
			ev.pressed = true
			Input.parse_input_event(ev)
			press_key = 0
	if cheat_at > 0.0:  # test hook: try to move 5 chunks in one step
		cheat_at -= delta
		if cheat_at <= 0.0:
			cx += 5
			_reposition()
	chat_tick -= delta
	if chat_tick <= 0.0:
		chat_tick = 1.0
		_draw_chat()
	_update_compass()
	if map_view.visible:
		map_view.queue_redraw()
	seen_tick += delta
	if seen_tick > 60.0:  # keep the map's memory on disk without waiting for the end
		seen_tick = 0.0
		_map_save()
	_tut_tick(delta)
	_pump_places(delta)
	_update_sounds(delta)

	if not cmd_queue.is_empty():
		cmd_timer -= delta
		if cmd_timer <= 0.0 and not need_ground:
			cmd_timer = 0.7
			_chat_submitted(cmd_queue.pop_front())
	if quit_at >= 0.0:
		quit_at -= delta
		if quit_at < 0.0:
			var nobj := 0
			for k in chunks:
				nobj += chunks[k].objs.size()
			var bodies := 0
			for id in players:
				if players[id].body != null:
					bodies += 1
			print("FLORA %d builds, %.2f ms each" % [grow_count, grow_usec / 1000.0 / maxi(grow_count, 1)])
			for k in chunks:
				for entry in chunks[k].get("mover_list", []):
					print("MOVER kind=%d off=%s on=%s" % [entry[0].kind, entry[0]["_off"], channels.get(int(entry[0].ch), 0.0)])
			for id in players:
				if players[id].body != null:
					var meshes := Avatar._meshes(players[id].body, [])
					print("AVATAR of %s: holo setting=%s, outline material on=%s" % [players[id].nick, holo_avatars,
						meshes.size() > 0 and meshes[0].material_override != null])
			if me_node != null and me_node.get_child_count() > 0:
				print("TILT of own figure: %.2f rad (0 = upright, + = nose up, - = nose down)" % (me_node.get_child(0) as Node3D).rotation.x)
			print("CLIPS mine=%s others=%s flying=%s" % [my_clip, players.values().map(func(p): return p.get("clip", "")), flying])
			print("TUNES heard=%d  keys: forward=%s picker=%s" % [tunes_heard, Menus.key_name(binds.forward), Menus.key_name(binds.picker)])
			var wired: Array = []
			for k in chunks:
				for id in chunks[k].objs:
					var wo: Dictionary = chunks[k].objs[id]
					if Objects.uses_channel(wo.kind):
						wired.append("%d:%d" % [id, wo.ch])
					elif Objects.is_logic(wo.kind):
						wired.append("%d:%s>%d" % [id, wo.get("ports", []), wo.ch])
					elif wo.kind == Objects.COMPUTER:
						wired.append("%d:%s" % [id, wo.get("ports", [])])
			var bob := 0.0
			if me_node != null:
				for child in me_node.get_children():
					if not (child is Label3D or child is AudioStreamPlayer3D):
						bob = (child as Node3D).position.y
			print("HOVER flying=%s speed=%.1f bob=%.3f clip='%s' report=%s" % [flying, fly_vel.length(), bob, my_clip, Avatar.clip_report(me_body)])
			var nearest_critter := ""
			var best := 1e9
			for id in wild:
				if wild[id].kind == Creatures.CRITTER:
					var wp := _wild_pos(wild[id], Time.get_ticks_msec())
					if wp.distance_to(pos) < best:
						best = wp.distance_to(pos)
						nearest_critter = "%s at %.0f m (scene %.1f, %.1f, %.1f) state %d" % [id, best, wp.x, wp.y, wp.z, wild[id].state]
			print("WILD birds=%d fish=%d critters=%d nearest critter: %s | wind=%.2f shore=%.2f animal sounds=%d" % [
				wild_counts[1], wild_counts[2], wild_counts[3], nearest_critter, wind_level, shore_level, animal_sounds_played])
			var lm_found := 0
			var lm_nearest := ""
			var lm_best := 1e9
			for lm in landmarks:
				if lm.found:
					lm_found += 1
				var off: Vector3 = lm.at + Vector3((lm.cx - cx) * Terrain.SIZE, 0, (lm.cz - cz) * Terrain.SIZE) - pos
				if Vector2(off.x, off.z).length() < lm_best:
					lm_best = Vector2(off.x, off.z).length()
					lm_nearest = "%s kind %d, %.0f m away at chunk %d,%d local %.0f,%.0f" % [lm.name, lm.kind, lm_best, lm.cx, lm.cz, lm.at.x, lm.at.z]
			for lm in landmarks:
				print("  LM kind %d at chunk %d,%d local %.0f,%.0f,%.0f  %s" % [lm.kind, lm.cx, lm.cz, lm.at.x, lm.at.y, lm.at.z, lm.name])
			print("LANDMARKS n=%d found=%d nearest: %s | toasts shown=%d waiting=%d title='%s'" % [
				landmarks.size(), lm_found, lm_nearest, toast_shown, toasts.size(), toast_title.text if toast_title != null else ""])
			print("WEATHER target=%.2f now=%.2f %s clouds=%d rain=%d wind=%.2f" % [weather_target, weather_now, weather_word(), weather_drawn[0], weather_drawn[1], wind_level])
			print("FLYFX amount=%.2f streaks=%d trail=%d fov=%.1f speed=%.0f" % [fly_amount, fly_streak_count, fly_trails.get(0, []).size(), cam.fov, fly_vel.length()])
			print("WIRES drawn=%d pieces=%s" % [wire_count, wired])
			print("EXTRA voice_packets=%d voice_peak=%.2f beeps=%d swimming=%s emote=%d seated=%s friends=%s others_emote=%s" % [
				voice_packets, voice_peak, beeps_heard, swimming, emote, seated, friends.values(),
				players.values().map(func(p): return p.emote)])
			print("TEST chunks=%d objs=%d chunk=%d,%d pos=%s ground=%.2f players=%d avatars=%d channels=%s screens=%s" % [
				chunks.size(), nobj, cx, cz, pos, _ground_at(pos.x, pos.z), players.size(), bodies, channels, screens])
			if shot_path != "":
				if OS.get_cmdline_user_args().has("--storm"):  # test hook: strike in view
					_strike(-yaw + 0.25)
					_update_sky(0.0)
				await RenderingServer.frame_post_draw
				get_viewport().get_texture().get_image().save_png(shot_path)
			get_tree().quit()


## Terrain height at a scene position (relative to the current chunk corner).
func _ground_at(x: float, z: float) -> float:
	var dx := floori(x / Terrain.SIZE)
	var dz := floori(z / Terrain.SIZE)
	var c = chunks.get(key(cx + dx, cz + dz))
	if c == null:
		return NAN
	return Terrain.sample(c.h, x - dx * Terrain.SIZE, z - dz * Terrain.SIZE)


func _rebuild_solids() -> void:
	solids_dirty = false
	solids.clear()
	for dz in range(-1, 2):
		for dx in range(-1, 2):
			var c = chunks.get(key(cx + dx, cz + dz))
			if c == null:
				continue
			var off := Vector3(dx * Terrain.SIZE, 0, dz * Terrain.SIZE)
			for id in c.objs:
				var o: Dictionary = c.objs[id]
				for b in Objects.solid_boxes(o):
					b.position += off
					b.position += o.get("_off", Vector3.ZERO)  # where a moving piece is right now
					solids.append([b, o, c])


func _over(b: AABB, x: float, z: float, margin: float) -> bool:
	return (x > b.position.x - margin and x < b.position.x + b.size.x + margin
		and z > b.position.z - margin and z < b.position.z + b.size.z + margin)


func _top(s: Array, x: float, z: float) -> float:
	var b: AABB = s[0]
	if s[1].kind == Objects.ARCH:
		return b.position.y + b.size.y  # each part of an arch is a plain box
	var lifted: float = s[1].get("_off", Vector3.ZERO).y  # a lift's deck rises with it
	return Objects.top_at(s[1], x - (b.position.x + b.size.x * 0.5), z - (b.position.z + b.size.z * 0.5)) + lifted


## The surface you would stand on: terrain, or the top of a piece under you.
func _support(x: float, z: float, feet: float) -> float:
	var g := _ground_at(x, z)
	if is_nan(g):
		return g
	for s in solids:
		if Objects.passable(s[1].kind) or not _over(s[0], x, z, BODY):
			continue
		var top := _top(s, x, z)
		if top <= feet + STEP and top > g:
			g = top
	return g


func _blocked(x: float, z: float, feet: float) -> bool:
	for s in solids:
		var b: AABB = s[0]
		if Objects.passable(s[1].kind) or not _over(b, x, z, BODY):
			continue
		if _top(s, x, z) > feet + STEP and b.position.y < feet + 1.8:
			return true
	return false


func _move(delta: float) -> void:
	var typing := _ui_open()
	var f := 0.0
	var r := 0.0
	var up := 0.0
	var fast := false
	if not typing:
		f = float(_held("forward")) - float(_held("back"))
		r = float(_held("right")) - float(_held("left"))
		up = float(_held("jump")) - float(_held("down"))
		fast = _held("run")
	if auto_walk:
		f = 1.0
		fast = auto_boost
		fast = true
	if tour and not need_ground:
		tour_t += delta
		f = 1.0
		yaw = sin(tour_t * 0.3) * 0.5
		pitch = 0.05 + 0.06 * sin(tour_t * 0.45)
		hud_box.visible = false
		tool_corner.visible = false
		chat_log.visible = false
		cross.visible = false
		compass.visible = false
	var dir := Vector3(-sin(yaw), 0, -cos(yaw)) * f + Vector3(cos(yaw), 0, -sin(yaw)) * r
	if dir.length() > 1.0:
		dir = dir.normalized()
	if seated:  # any movement key stands you up
		if f != 0.0 or r != 0.0 or up != 0.0:
			seated = false
			emote = 0
		else:
			cam.position = pos + Vector3(0, EYE - 0.45, 0)
			cam.rotation = Vector3(pitch, yaw, 0)
			return
	if emote != 0 and (f != 0.0 or r != 0.0):
		emote = 0  # walking off ends a wave or a dance
	var speed := FLY if flying else (RUN if fast else WALK)
	if flying and fast:
		speed *= 5.0
	if swimming and not flying:
		speed *= 0.55
	if tour:
		speed = 4.0
	var nx := pos.x + dir.x * speed * delta
	var nz := pos.z + dir.z * speed * delta
	if not flying:  # slide along pieces instead of walking through them
		if _blocked(nx, nz, pos.y):
			if not _blocked(nx, pos.z, pos.y):
				nz = pos.z
			elif not _blocked(pos.x, nz, pos.y):
				nx = pos.x
			else:
				nx = pos.x
				nz = pos.z
	pos.x = nx
	pos.z = nz

	# keep the local offset inside the chunk; carry overflow into the integer
	var ox := floori(pos.x / Terrain.SIZE)
	var oz := floori(pos.z / Terrain.SIZE)
	if ox != 0 or oz != 0:
		var ncx := clampi(cx + ox, -MAX_CHUNK, MAX_CHUNK - 1)
		var ncz := clampi(cz + oz, -MAX_CHUNK, MAX_CHUNK - 1)
		pos.x -= ox * Terrain.SIZE
		pos.z -= oz * Terrain.SIZE
		if ncx != cx + ox:  # edge of the world
			pos.x = clampf(pos.x + ox * Terrain.SIZE, 0.0, Terrain.SIZE - 0.01)
		if ncz != cz + oz:
			pos.z = clampf(pos.z + oz * Terrain.SIZE, 0.0, Terrain.SIZE - 0.01)
		if ncx != cx or ncz != cz:
			cx = ncx
			cz = ncz
			_reposition()
			_rebuild_solids()
			scan_timer = 0.0
	pos.x = clampf(pos.x, 0.0, Terrain.SIZE - 0.001)
	pos.z = clampf(pos.z, 0.0, Terrain.SIZE - 0.001)

	var g := _support(pos.x, pos.z, pos.y)
	if is_nan(g):
		vel_y = 0.0  # terrain under us hasn't arrived yet: hang in place
		if flying:
			pos.y += up * speed * delta
	elif need_ground:
		pos.y = _support(pos.x, pos.z, 1e6)
		need_ground = false
		on_ground = true
		if lift > 0.0:  # test hook: hover above the ground
			flying = true
			pos.y += lift
	elif flying:
		pos.y = maxf(pos.y + up * speed * delta, _ground_at(pos.x, pos.z))
		vel_y = 0.0
	else:
		if on_ground and up > 0.0:
			vel_y = JUMP
			on_ground = false
		vel_y -= GRAVITY * delta
		pos.y += vel_y * delta
		# land, or stay glued to the slope when walking downhill
		if pos.y <= g or (on_ground and vel_y <= 0.0 and pos.y - g < STEP):
			pos.y = g
			vel_y = 0.0
			on_ground = true
		else:
			on_ground = false
		# water holds you up: you float with your head above the surface
		swimming = pos.y < Terrain.WATER - 1.3
		if swimming:
			pos.y = Terrain.WATER - 1.3
			vel_y = 0.0
			on_ground = true

	# warp gates: walk through one to use it
	var inside := false
	for s in solids:
		if s[1].kind != Objects.GATE:
			continue
		var b: AABB = s[0]
		if _over(b, pos.x, pos.z, 0.3) and pos.y > b.position.y - 1.0 and pos.y < b.position.y + b.size.y:
			inside = true
			if not in_gate and gate_cooldown <= 0.0:
				_send_obj_msg(Net.USE, s[2], s[1].id)
				gate_cooldown = 1.0
	in_gate = inside

	if tour and not is_nan(g):  # glide a few metres above the ground
		pos.y = lerpf(pos.y, _ground_at(pos.x, pos.z) + 4.0, clampf(delta * 2.0, 0.0, 1.0))
	cam.position = pos + Vector3(0, EYE, 0)
	cam.rotation = Vector3(pitch, yaw, 0)


func _unhandled_input(e: InputEvent) -> void:
	if e is InputEventKey and e.pressed and not e.echo and e.physical_keycode == KEY_F11:
		_apply_setting("fullscreen", not fullscreen)
		return
	if not in_world:
		return
	# typing at a terminal: every key goes to the computer until Esc
	if not key_target.is_empty() and e is InputEventKey and not e.pressed and not chat_edit.visible:
		var up_name := OS.get_keycode_string(e.keycode).to_lower()
		if up_name != "":
			_send_input(key_target, "keyup:" + up_name)  # so programs can tell a key is being held
		get_viewport().set_input_as_handled()
		return
	if not key_target.is_empty() and e is InputEventKey and e.pressed and not chat_edit.visible:
		get_viewport().set_input_as_handled()
		match e.physical_keycode:
			KEY_ESCAPE:
				_send_input(key_target, "keyup:*")  # standing up lets go of every key
				key_target = {}
			KEY_ENTER, KEY_KP_ENTER:  # a whole line instead of single keys
				_send_input(key_target, "keyup:*")
				input_target = key_target
				chat_edit.placeholder_text = "type a line for the computer and press Enter"
				chat_edit.visible = true
				chat_edit.grab_focus()
			_:
				var key_name := OS.get_keycode_string(e.keycode).to_lower()
				if key_name != "" and not e.echo:
					_send_input(key_target, "key:" + key_name)
		return
	if e is InputEventMouseMotion and Input.mouse_mode == Input.MOUSE_MODE_CAPTURED:
		yaw = wrapf(yaw - e.relative.x * 0.0025 * sensitivity, -PI, PI)
		pitch = clampf(pitch - e.relative.y * 0.0025 * sensitivity, -1.5, 1.5)
	elif e is InputEventMouseButton and e.pressed and not _ui_open():
		if Input.mouse_mode != Input.MOUSE_MODE_CAPTURED:
			Input.mouse_mode = Input.MOUSE_MODE_CAPTURED
		elif tool == Tool.BUILD and e.button_index == MOUSE_BUTTON_LEFT:
			_place()
		elif tool == Tool.BUILD and e.button_index == MOUSE_BUTTON_RIGHT:
			if aim.get("obj") != null:
				_send_obj_msg(Net.REMOVE, aim.chunk, aim.obj.id)
		elif tool == Tool.WIRE and e.button_index == MOUSE_BUTTON_LEFT:
			_wire_click()
		elif tool == Tool.WIRE and e.button_index == MOUSE_BUTTON_RIGHT:
			_wire_cut()
	elif e is InputEventKey and e.pressed and not e.echo:
		if e.physical_keycode == KEY_ESCAPE:
			if editor.visible:
				_close_editor()
			elif chat_edit.visible:
				_close_chat()
			elif picker.visible:
				_close_picker()
			elif not ui_layer.visible:
				ui_layer.visible = true
			elif map_view.visible:
				map_view.visible = false
			elif menus.keys_menu.visible:
				menus.keys_menu.visible = false
				menus.pause_menu.visible = true
			elif menus.pause_menu.visible:
				_resume()
			else:
				_pause()
			return
		if _ui_open():
			return
		var code: int = e.physical_keycode
		if map_view.visible and _map_key(code):
			return
		if code >= KEY_1 and code <= KEY_8:
			tool = (code - KEY_1) as Tool
			return
		var act := _action(code)
		if code == KEY_ENTER or code == KEY_KP_ENTER or code == KEY_SLASH:
			act = "chat"
		match act:
			"chat":
				chat_edit.visible = true
				chat_edit.grab_focus()
				if code == KEY_SLASH:
					chat_edit.text = "/"
					chat_edit.caret_column = 1
				get_viewport().set_input_as_handled()
			"fly":
				flying = not flying
			"map":
				_toggle_map()
			"third":
				third_person = not third_person
			"grab":  # pick a piece up so you can put it somewhere else
				_hold(true)
			"copy":  # hold a copy of a piece, leaving the original
				_hold(false)
			"undo":
				if e.ctrl_pressed:
					net.finish(net.begin(Net.UNDO))
			"use":
				_use()
			"picker":
				_open_picker()
			"next_piece":
				_set_piece(posmod(piece + (-1 if e.shift_pressed else 1), Objects.PIECES.size()))
			"rotate":
				piece_rot = (piece_rot + 1) & 3
			"colour":
				piece_color = (piece_color + 1) % Objects.PALETTE.size()
			"smaller":
				brush_radius = maxf(2.0, brush_radius - 2.0)
			"bigger":
				brush_radius = minf(24.0, brush_radius + 2.0)
			"look":
				_toggle_avatar_look()
			"photo":
				_photo()
			"hud":
				ui_layer.visible = not ui_layer.visible


func _set_piece(i: int) -> void:
	held = {}
	piece = i
	piece_size = Objects.PIECES[i][2]


# ------------------------------------------------------------------ tools

## What the crosshair points at: {pos, normal, obj, chunk} or {}.
func _raycast() -> Dictionary:
	var origin := cam.position
	var dir := -cam.global_transform.basis.z
	var best := REACH
	var hit := {}
	# terrain: march until the ray dips below the surface, then refine
	var t := 0.0
	var prev := 0.0
	while t < REACH:
		var p := origin + dir * t
		var g := _ground_at(p.x, p.z)
		if not is_nan(g) and p.y < g:
			var lo := prev
			var hi := t
			for i in 8:
				var mid := (lo + hi) * 0.5
				var q := origin + dir * mid
				if q.y < _ground_at(q.x, q.z):
					hi = mid
				else:
					lo = mid
			best = hi
			hit = {"pos": origin + dir * hi, "normal": Vector3.UP, "obj": null, "chunk": null}
			break
		prev = t
		t += 0.5
	for s in solids:
		var r := Objects.ray_box(origin, dir, s[0])
		if not r.is_empty() and r[0] < best:
			best = r[0]
			hit = {"pos": origin + dir * best, "normal": r[1], "obj": s[1], "chunk": s[2]}
	return hit


func _candidate() -> Dictionary:
	if aim.is_empty():
		return {}
	var def: Array = Objects.PIECES[piece]
	var o := {"id": 0, "kind": def[1], "rot": piece_rot, "color": piece_color, "ch": piece_ch,
		"sx": piece_size.x, "sy": piece_size.y, "sz": piece_size.z, "text": piece_text}
	if def[1] == Objects.PLANT:
		o.ch = def[3]  # species
	if not held.is_empty():  # a piece you grabbed or copied goes down exactly as it was
		for k in ["kind", "color", "ch", "sx", "sy", "sz", "text"]:
			o[k] = held[k]
	var h := Objects.half(o)
	var p: Vector3 = aim.pos
	var n: Vector3 = aim.normal
	if n.y < -0.5:
		p.y -= o.sy
	elif absf(n.y) < 0.5:
		p += Vector3(n.x * h.x, 0, n.z * h.y)
		p.y -= o.sy * 0.5
	p.x = snappedf(p.x, 0.5)
	p.z = snappedf(p.z, 0.5)
	p.y = snappedf(p.y, 0.25)
	# which chunk does it land in?
	var dx := floori(p.x / Terrain.SIZE)
	var dz := floori(p.z / Terrain.SIZE)
	o.x = p.x - dx * Terrain.SIZE
	o.y = p.y
	o.z = p.z - dz * Terrain.SIZE
	o.dx = dx
	o.dz = dz
	return o


func _place() -> void:
	var o := _candidate()
	if o.is_empty():
		return
	var sp := net.begin(Net.PLACE)
	sp.put_64(cx + o.dx)
	sp.put_64(cz + o.dz)
	Net.put_obj(sp, o)
	net.finish(sp)


func _send_obj_msg(type: int, c: Dictionary, id: int) -> void:
	var sp := net.begin(type)
	sp.put_64(c.cx)
	sp.put_64(c.cz)
	sp.put_u32(id)
	net.finish(sp)


func _send_set_ch(c: Dictionary, id: int, ch: int) -> void:
	var sp := net.begin(Net.SET_CH)
	sp.put_64(c.cx)
	sp.put_64(c.cz)
	sp.put_u32(id)
	sp.put_u16(ch)
	net.finish(sp)


func _send_wire(from: Dictionary, c: Dictionary, id: int) -> void:
	var sp := net.begin(Net.WIRE)
	sp.put_64(from.cx)
	sp.put_64(from.cz)
	sp.put_u32(from.id)
	sp.put_64(c.cx)
	sp.put_64(c.cz)
	sp.put_u32(id)
	net.finish(sp)


## The module a disk holds: its first line says "-- module: name".
func _disk_name(text: String) -> String:
	var first := text.strip_edges(true, false).split("\n")[0].strip_edges()
	if not first.begins_with("--"):
		return ""
	first = first.lstrip("-").strip_edges()
	if not first.begins_with("module"):
		return ""
	return first.trim_prefix("module").lstrip(":").strip_edges().split(" ")[0]


func _wirable(o) -> bool:
	return o != null and (Objects.uses_channel(o.kind) or Objects.is_logic(o.kind) or o.kind == Objects.COMPUTER)


func _wire_info() -> String:
	var o = aim.get("obj")
	var what := ""
	if _wirable(o):
		if o.kind == Objects.COMPUTER:
			var ports: Array = o.get("ports", [])
			what = "computer: " + ("no wires yet" if ports.is_empty() else "wired to channel " + ", ".join(ports.map(func(c): return str(c))))
		elif Objects.is_logic(o.kind):
			var ins: Array = o.get("ports", [])
			what = "%s: %s  ->  %s" % [_kind_name(o.kind), "no input yet" if ins.is_empty() else "in " + ", ".join(ins.map(func(c): return str(c))),
				("out %d" % o.ch) if o.ch > 0 else "no output yet"]
		else:
			what = "%s: %s" % [_kind_name(o.kind), ("channel %d" % o.ch) if o.ch > 0 else "not wired"]
	if not wire_from.is_empty():
		return "wire from the %s   %s\nclick: join it to this    right-click: cancel" % [_kind_name(wire_from.kind), what]
	if _wirable(o) and Objects.is_logic(o.kind):
		return "wire   %s\nclick a piece, then this gate: adds an input    click the gate first: sends its result on    right-click: cut" % what
	return "wire   %s\nclick a piece, then another: join them    right-click: cut    /ch <n>: set by hand" % what


## Wire tool, left click: the first click picks where the wire starts, the
## second joins the two pieces (the server gives them a shared channel).
func _wire_click() -> void:
	var o = aim.get("obj")
	if not _wirable(o):
		_say("* aim at a switch, lamp, timer, door, lift, piston, plate, tripwire or computer")
		return
	if wire_from.is_empty():
		wire_from = {"cx": aim.chunk.cx, "cz": aim.chunk.cz, "id": o.id, "kind": o.kind}
		return
	if wire_from.cx == aim.chunk.cx and wire_from.cz == aim.chunk.cz and wire_from.id == o.id and not Objects.is_logic(o.kind):
		wire_from = {}  # (a gate may be wired to itself: a NOT gate then blinks)
		return
	_send_wire(wire_from, aim.chunk, o.id)
	wire_from = {}


## Wire tool, right click: cancel the wire being pulled, or cut the wires of
## the piece under the crosshair.
func _wire_cut() -> void:
	if not wire_from.is_empty():
		wire_from = {}
		return
	var o = aim.get("obj")
	if _wirable(o):
		_send_set_ch(aim.chunk, o.id, 0)


func _wire_colour(ch: int, on: bool) -> Color:
	var c := Color.from_hsv(fmod(ch * 0.381966, 1.0), 0.75, 1.0)
	return c if on else c * 0.6


## A hanging wire from a to b as line segments.
func _add_wire(verts: PackedVector3Array, cols: PackedColorArray, a: Vector3, b: Vector3, col: Color) -> void:
	var sag := minf(1.2, a.distance_to(b) * 0.06)
	var prev := a
	for i in range(1, 9):
		var t := i / 8.0
		var p := a.lerp(b, t) - Vector3(0, sag * 4.0 * t * (1.0 - t), 0)
		verts.append(prev)
		verts.append(p)
		cols.append(col)
		cols.append(col)
		prev = p


## Draws a wire between pieces that share a channel: every channel's pieces
## are joined by the shortest set of wires that reaches them all. A computer
## counts as being on each channel wired to it.
func _update_wires() -> void:
	if wire_node == null:
		wire_node = MeshInstance3D.new()
		world.add_child(wire_node)
		wire_preview = MeshInstance3D.new()
		wire_preview.mesh = ImmediateMesh.new()
		wire_preview.material_override = line_mat
		world.add_child(wire_preview)
	wire_wait -= get_process_delta_time()
	if (wires_dirty and wire_wait <= 0.0) or wire_cx != cx or wire_cz != cz:
		wires_dirty = false
		wire_colours_dirty = false
		wire_wait = 0.25  # chunks arrive in bursts; no need to relay for each one
		_rebuild_wires()
	elif wire_colours_dirty:
		wire_colours_dirty = false
		_colour_wires()
	# The mesh was built around the chunk you were in then; slide it as you move on.
	wire_node.position = Vector3((wire_cx - cx) * Terrain.SIZE, 0, (wire_cz - cz) * Terrain.SIZE)

	var im: ImmediateMesh = wire_preview.mesh
	im.clear_surfaces()
	if tool != Tool.WIRE:
		wire_from = {}
	if wire_from.is_empty() or aim.is_empty():
		return
	var c = chunks.get(key(wire_from.cx, wire_from.cz))
	if c == null or not c.objs.has(wire_from.id):
		wire_from = {}
		return
	var a: Vector3 = Objects.wire_point(c.objs[wire_from.id]) + Vector3((wire_from.cx - cx) * Terrain.SIZE, 0, (wire_from.cz - cz) * Terrain.SIZE)
	var b: Vector3 = aim.pos
	if _wirable(aim.get("obj")):
		b = Objects.wire_point(aim.obj) + Vector3((aim.chunk.cx - cx) * Terrain.SIZE, 0, (aim.chunk.cz - cz) * Terrain.SIZE)
	var verts := PackedVector3Array()
	var cols := PackedColorArray()
	_add_wire(verts, cols, a, b, Color(1, 1, 1))
	im.surface_begin(Mesh.PRIMITIVE_LINES)
	for i in verts.size():
		im.surface_set_color(cols[i])
		im.surface_add_vertex(verts[i])
	im.surface_end()


var wire_cx := 0
var wire_cz := 0
var wire_verts := PackedVector3Array()
var wire_cols := PackedColorArray()
var wire_runs: Array = []   # [channel, first vertex, vertex count] for recolouring
var wire_floors := {}       # Vector2i cell -> boxes a wire may run across
const WIRE_MAX_LEN := 96.0  # pieces further apart than this share a channel without a visible wire
const WIRE_MAX_NODES := 64  # per channel
const WIRE_CELL := 8.0
const WIRE_LIFT := 0.07     # how far above the surface a wire lies


## Height of the surface a wire lies on at a point: the ground, or the top of
## a block there, as long as that is no higher than the pieces being joined
## (so wires run across floors and platforms, not over roofs).
func _wire_surface(x: float, z: float, limit: float) -> float:
	var g := _ground_at(x, z)
	if is_nan(g):
		return g
	for b in wire_floors.get(Vector2i(floori(x / WIRE_CELL), floori(z / WIRE_CELL)), []):
		var box: AABB = b
		var top: float = box.position.y + box.size.y
		if top > g and top <= limit and x >= box.position.x and x <= box.position.x + box.size.x \
				and z >= box.position.z and z <= box.position.z + box.size.z:
			g = top
	return g


## Lays one wire along the ground from a to b: first along x, then along z,
## like a trace on a circuit board. side shifts it a little so wires of
## different channels lie next to each other instead of on top of each other.
func _lay_wire(a: Vector3, b: Vector3, side: float) -> void:
	var limit := maxf(a.y, b.y) + 0.15
	var corner := Vector2(b.x, a.z)
	var flat: Array[Vector2] = []
	for leg in [[Vector2(a.x, a.z), corner], [corner, Vector2(b.x, b.z)]]:
		var from: Vector2 = leg[0]
		var to: Vector2 = leg[1]
		var steps := maxi(1, ceili(from.distance_to(to)))
		for i in steps + (1 if leg[1] == Vector2(b.x, b.z) else 0):
			flat.append(from.lerp(to, float(i) / steps))
	var pts: Array[Vector3] = [a]
	var last_y := a.y
	for q in flat:
		var y := _wire_surface(q.x + side, q.y + side, limit)
		if is_nan(y):
			y = last_y - WIRE_LIFT
		last_y = y + WIRE_LIFT
		pts.append(Vector3(q.x + side, last_y, q.y + side))
	pts.append(b)
	# drop the points in the middle of straight stretches
	var prev := pts[0]
	for i in range(1, pts.size()):
		if i < pts.size() - 1:
			var mid := prev.lerp(pts[i + 1], prev.distance_to(pts[i]) / maxf(0.001, prev.distance_to(pts[i]) + pts[i].distance_to(pts[i + 1])))
			if mid.distance_to(pts[i]) < 0.02:
				continue
		wire_verts.append(prev)
		wire_verts.append(pts[i])
		prev = pts[i]


func _rebuild_wires() -> void:
	wire_cx = cx
	wire_cz = cz
	wire_floors = {}
	var by_ch := {}  # channel -> positions around the current chunk
	for k in chunks:
		var c: Dictionary = chunks[k]
		if c.objs.is_empty():
			continue
		var off := Vector3((c.cx - cx) * Terrain.SIZE, 0, (c.cz - cz) * Terrain.SIZE)
		for id in c.objs:
			var o: Dictionary = c.objs[id]
			if o.kind == Objects.BOX:  # floors and platforms
				var box := Objects.bounds(o)
				box.position += off
				for gx in range(floori(box.position.x / WIRE_CELL), floori((box.position.x + box.size.x) / WIRE_CELL) + 1):
					for gz in range(floori(box.position.z / WIRE_CELL), floori((box.position.z + box.size.z) / WIRE_CELL) + 1):
						var cell := Vector2i(gx, gz)
						if not wire_floors.has(cell):
							wire_floors[cell] = []
						wire_floors[cell].append(box)
				continue
			var chs: Array = []
			if Objects.uses_channel(o.kind):
				if o.ch > 0:
					chs = [o.ch]
			elif o.kind == Objects.COMPUTER:
				chs = o.get("ports", [])
			elif Objects.is_logic(o.kind):  # on its result's channel and on each input's
				chs = o.get("ports", []).duplicate()
				if o.ch > 0 and not chs.has(o.ch):
					chs.append(o.ch)
			for ch in chs:
				if not by_ch.has(ch):
					by_ch[ch] = []
				if by_ch[ch].size() < WIRE_MAX_NODES:
					by_ch[ch].append(Objects.wire_point(o) + off)
	wire_verts = PackedVector3Array()
	wire_runs = []
	wire_count = 0
	for ch in by_ch:
		var pts: Array = by_ch[ch]
		if pts.size() < 2:
			continue
		var first := wire_verts.size()
		var side: float = ((ch * 7) % 5 - 2) * 0.09
		# shortest set of wires that joins them all (Prim's algorithm)
		var best_d: Array = []
		var best_to: Array = []
		var done: Array = []
		for i in pts.size():
			best_d.append(pts[0].distance_to(pts[i]))
			best_to.append(0)
			done.append(i == 0)
		for n in pts.size() - 1:
			var pick := -1
			for i in pts.size():
				if not done[i] and (pick < 0 or best_d[i] < best_d[pick]):
					pick = i
			done[pick] = true
			if best_d[pick] <= WIRE_MAX_LEN:
				_lay_wire(pts[best_to[pick]], pts[pick], side)
				wire_count += 1
			for i in pts.size():
				if not done[i]:
					var d: float = pts[pick].distance_to(pts[i])
					if d < best_d[i]:
						best_d[i] = d
						best_to[i] = pick
		wire_runs.append([ch, first, wire_verts.size() - first])
	wire_cols = PackedColorArray()
	wire_cols.resize(wire_verts.size())
	_colour_wires()


## Gives every wire its channel's colour, bright while the channel is on.
func _colour_wires() -> void:
	if wire_verts.is_empty():
		wire_node.mesh = null
		return
	for run in wire_runs:
		var col := _wire_colour(run[0], channels.get(run[0], 0.0) != 0.0)
		for i in range(run[1], run[1] + run[2]):
			wire_cols[i] = col
	var mesh := ArrayMesh.new()
	var arr := []
	arr.resize(Mesh.ARRAY_MAX)
	arr[Mesh.ARRAY_VERTEX] = wire_verts
	arr[Mesh.ARRAY_COLOR] = wire_cols
	mesh.add_surface_from_arrays(Mesh.PRIMITIVE_LINES, arr)
	wire_node.mesh = mesh
	wire_node.set_surface_override_material(0, line_mat)


var wire_count := 0  # wires drawn (also reported by the test hook)


func _use() -> void:
	if aim.get("obj") == null:
		return
	var o: Dictionary = aim.obj
	match int(o.kind):
		Objects.SWITCH, Objects.DOOR, Objects.SLIDER:  # doors and sliders open and close by hand too
			_send_obj_msg(Net.USE, aim.chunk, o.id)
		Objects.TILL, Objects.VENDOR:  # a blank one is set up; one with a price is paid at (/edit changes it)
			if String(o.text).strip_edges() == "":
				_open_editor(aim.chunk, o)
			else:
				_send_obj_msg(Net.USE, aim.chunk, o.id)
		Objects.COMPUTER, Objects.GATE, Objects.TIMER, Objects.DISPLAY, Objects.SIGN, Objects.LIFT, Objects.PISTON, Objects.CAMERA, Objects.SPEAKER, Objects.DELAY, Objects.DISK, Objects.RADIO:
			_open_editor(aim.chunk, o)
		Objects.SEAT:
			var top := Objects.bounds(o)
			pos = Vector3(top.position.x + top.size.x * 0.5 + (aim.chunk.cx - cx) * Terrain.SIZE, top.position.y + top.size.y,
				top.position.z + top.size.z * 0.5 + (aim.chunk.cz - cz) * Terrain.SIZE)
			seated = true
			emote = EMOTE_SIT
			vel_y = 0.0
		Objects.TERMINAL:  # sit down at it: keys now go to the computer it is wired to
			key_target = {"cx": aim.chunk.cx, "cz": aim.chunk.cz, "id": o.id, "name": o.text}


func _update_tool(delta: float) -> void:
	aim = {} if _ui_open() else _raycast()
	ghost.visible = false
	ring.visible = false
	act_timer -= delta
	if aim.is_empty():
		return
	if tool == Tool.BUILD:
		var o := _candidate()
		if o.kind == Objects.PLANT:
			ghost.mesh = Plants.single(o)
			ghost.set_surface_override_material(0, line_mat)
		else:
			# doors, sliders, lifts and pistons are drawn by the "movers" pass: ask for the pass this piece is in
			ghost.mesh = Objects.build_mesh([o], {}, Objects.is_mover(int(o.kind)))
			if ghost.mesh.get_surface_count() == 2:
				ghost.set_surface_override_material(0, obj_fill_mat)
				ghost.set_surface_override_material(1, line_mat)
		ghost.position = Vector3(o.dx * Terrain.SIZE, 0, o.dz * Terrain.SIZE)
		ghost.visible = true
	elif tool == Tool.WIRE:
		pass  # the wire being pulled is drawn by _update_wires
	elif tool != Tool.WALK:
		ring.position = aim.pos + Vector3(0, 0.3, 0)
		ring.scale = Vector3.ONE * brush_radius
		ring.visible = true
		var mode := 0
		if Input.is_mouse_button_pressed(MOUSE_BUTTON_LEFT):
			mode = tool
		elif tool == Tool.CLEAR and Input.is_mouse_button_pressed(MOUSE_BUTTON_RIGHT):
			mode = 6  # regrow
		if mode != 0 and act_timer <= 0.0 and Input.mouse_mode == Input.MOUSE_MODE_CAPTURED:
			act_timer = 0.1
			_send_edit(aim.pos, mode, brush_radius, brush_strength)


func _send_edit(p: Vector3, mode: int, radius: float, strength: float) -> void:
	var dx := floori(p.x / Terrain.SIZE)
	var dz := floori(p.z / Terrain.SIZE)
	var sp := net.begin(Net.EDIT)
	sp.put_64(cx + dx)
	sp.put_64(cz + dz)
	sp.put_float(p.x - dx * Terrain.SIZE)
	sp.put_float(p.z - dz * Terrain.SIZE)
	sp.put_u8(mode)
	sp.put_float(radius)
	sp.put_float(strength)
	net.finish(sp)


# ----------------------------------------------------------------- editor

func _open_editor(c: Dictionary, o: Dictionary) -> void:
	ed_target = {"cx": c.cx, "cz": c.cz, "id": o.id, "kind": o.kind}
	var is_comp: bool = o.kind == Objects.COMPUTER
	var is_code: bool = is_comp or o.kind == Objects.DISK  # both hold Lua
	ed_run.visible = is_comp
	ed_stop.visible = is_comp
	ed_screen_box.visible = is_comp
	ed_side.visible = is_code
	ed_help_button.visible = is_code
	ed_status.visible = is_code
	ed_tools.visible = is_code
	ed_examples.visible = is_comp
	ed_find_row.visible = false
	ed_text.set_search_text("")
	ed_note = ""
	ed_save.text = "Save  Ctrl+S" if is_code else "Save"
	# Lua gets the full code editor; a gate's name or a timer's seconds get a plain box
	ed_text.syntax_highlighter = ed_lua if is_code else null
	ed_text.gutters_draw_line_numbers = is_code
	ed_text.code_completion_enabled = is_code
	ed_text.indent_automatic = is_code
	ed_text.auto_brace_completion_enabled = is_code
	var room := get_viewport().get_visible_rect().size
	editor.custom_minimum_size = Vector2(minf(1180, room.x - 60), minf(700, room.y - 60)) if is_code else Vector2(680, 260)
	editor.reset_size()
	editor.set_anchors_and_offsets_preset(Control.PRESET_CENTER)
	match int(o.kind):
		Objects.COMPUTER:
			ed_title.text = "Computer  -  Lua 5.1      " + _wired_summary(o)
		Objects.GATE:
			ed_title.text = "Warp gate  -  write  name>target   (for example  home>tower)"
		Objects.TIMER:
			ed_title.text = "Timer on channel %d  -  seconds between flips" % o.ch
		Objects.DISPLAY:
			ed_title.text = "Display  -  write the name of the computer to show (the program sets it with:  name(\"x\"))"
		Objects.TERMINAL:
			ed_title.text = "Terminal  -  write the name of the computer that receives what is typed here"
		Objects.SIGN:
			ed_title.text = "Sign  -  write what it should say"
		Objects.LIFT:
			ed_title.text = "Lift on channel %d  -  how many metres it rises (0.5 to 32)" % o.ch
		Objects.PISTON:
			ed_title.text = "Piston on channel %d  -  how many metres it pushes (0.5 to 16)" % o.ch
		Objects.CAMERA:
			ed_title.text = "Camera  -  write the name of the computer to tell when someone comes within 12 m or leaves"
		Objects.SPEAKER:
			ed_title.text = "Speaker  -  give it a name; a program plays on it with:  tune(\"name\", \"C4 E4 G4:2\")"
		Objects.DELAY:
			ed_title.text = "Delay  -  how many seconds its result lags behind its input (0.05 to 3600)"
		Objects.TILL:
			ed_title.text = "Till  -  line 1: the price.   line 2: what it is for.   line 3: seconds its wire stays on (3 if left out)"
		Objects.VENDOR:
			ed_title.text = "Vendor  -  line 1: the price.   line 2: what it is.   line 3: build <a build you shared>   or   letter <text handed to the buyer>"
		Objects.RADIO:
			ed_title.text = "Radio  -  write a frequency (any word or number). Computers within 16 m send on it with radio(\"text\")"
		Objects.DISK:
			ed_title.text = "Disk  -  a Lua module. The first line names it; computers within 16 m load it with require(\"name\")"
	ed_text.text = o.text
	ed_text.clear_undo_history()
	ed_saved_text = o.text
	ed_warned = false
	ed_err_line = -1
	ed_text.add_theme_font_size_override("font_size", ed_font)
	_ed_status_update()
	ed_text.placeholder_text = ""
	if is_comp:
		ed_text.placeholder_text = "-- Lua. For example:\nlocal n = 0\nwhile true do\n  n = n + 1\n  cls()\n  print(\"hello\", n)\n  sleep(1)\nend\n\n-- or pick one from Examples below"
	elif o.kind == Objects.DISK:
		ed_text.placeholder_text = LuaExamples.DISK_TEMPLATE
	elif o.kind == Objects.TILL:
		ed_text.placeholder_text = "25\nOpen the vault\n5"
	elif o.kind == Objects.RADIO:
		ed_text.placeholder_text = "market"
	elif o.kind == Objects.VENDOR:
		ed_text.placeholder_text = "40\nPlans for my tower\nbuild tower"
	editor.visible = true
	_refresh_screen("%d,%d,%d" % [c.cx, c.cz, o.id])
	Input.mouse_mode = Input.MOUSE_MODE_VISIBLE
	ed_text.grab_focus()


## What is wired to a computer, in the order ports() gives it:
## "wired: 1 switch (channel 1000)  2 lamp (channel 1001)".
func _wired_summary(o: Dictionary) -> String:
	var ports: Array = o.get("ports", [])
	if ports.is_empty():
		return "nothing wired yet (wire tool: key 8)"
	var parts: Array[String] = []
	for i in ports.size():
		var what := "wire"
		for c in chunks.values():
			for other in c.objs.values():
				if int(other.get("ch", 0)) == int(ports[i]) and (Objects.uses_channel(int(other.kind)) or Objects.is_logic(int(other.kind))):
					what = Objects.kind_name(int(other.kind))
					break
			if what != "wire":
				break
		parts.append("%d %s (channel %d)" % [i + 1, what, ports[i]])
	return "wired:  " + "   ".join(parts)


func _ed_is_code() -> bool:
	return ed_target.get("kind", 0) in [Objects.COMPUTER, Objects.DISK]


func _close_editor() -> void:
	if ed_find_row.visible:  # Esc closes the find bar first
		_ed_close_find()
		return
	if _ed_is_code() and ed_text.text != ed_saved_text and not ed_warned:
		ed_warned = true  # the first Esc only warns
		_ed_status_update()
		return
	editor.visible = false
	_draw_chat()
	ed_text.release_focus()
	Input.mouse_mode = Input.MOUSE_MODE_CAPTURED


func _editor_action(action: int) -> void:
	if ed_target.is_empty():
		return
	if _ed_is_code() and ed_text.text.to_utf8_buffer().size() > LUA_MAX_BYTES:
		ed_status.text = "too long to save: a program can be %d bytes" % LUA_MAX_BYTES
		return
	_set_text(ed_target.cx, ed_target.cz, ed_target.id, action, ed_text.text)
	if action != 2:
		ed_saved_text = ed_text.text
		ed_warned = false
		ed_note = ""
		_ed_mark_error(-1)
	if not _ed_is_code():
		_close_editor()
	else:
		_ed_status_update()


func _ed_changed() -> void:
	ed_warned = false
	ed_note = ""
	_ed_mark_error(-1)
	_ed_status_update()
	if ed_text.code_completion_enabled:
		ed_text.request_code_completion()


func _ed_status_update() -> void:
	var size := ed_text.text.to_utf8_buffer().size()
	var state := "saved"
	if ed_warned:
		state = "UNSAVED CHANGES - Ctrl+S saves them, Esc again closes without saving"
	elif ed_text.text != ed_saved_text:
		state = "changed"
	ed_status.text = "line %d, column %d      %d / %d bytes%s      %s" % [ed_text.get_caret_line() + 1,
		ed_text.get_caret_column() + 1, size, LUA_MAX_BYTES, "  TOO LONG" if size > LUA_MAX_BYTES else "", state]
	if ed_note != "":
		ed_status.text += "      " + ed_note


## Shows an error ("line 12: ...") in the editor: tints its line, moves the
## caret there, and puts the message in the status line, where it is not
## cut into 40-column pieces like on the computer's screen.
func _ed_show_error(msg: String) -> void:
	var digits := ""
	if msg.begins_with("line "):
		for ch in msg.substr(5, 6):
			if ch < "0" or ch > "9":
				break
			digits += ch
	if digits != "":
		var line := clampi(int(digits) - 1, 0, ed_text.get_line_count() - 1)
		_ed_mark_error(line)
		if ed_text.get_caret_line() != line:
			ed_text.set_caret_line(line)
			ed_text.set_caret_column(ed_text.get_line(line).length())
	ed_error.text = msg
	ed_error.visible = true


## Tints the line an error message points at (-1 clears it).
func _ed_mark_error(line: int) -> void:
	if line < 0 and ed_error != null:
		ed_error.visible = false
	if ed_err_line >= 0 and ed_err_line < ed_text.get_line_count():
		ed_text.set_line_background_color(ed_err_line, Color(0, 0, 0, 0))
	ed_err_line = -1
	if line >= 0 and line < ed_text.get_line_count():
		ed_text.set_line_background_color(line, Color(0.75, 0.0, 0.2, 0.45))
		ed_err_line = line


## Suggestions while typing: the computer's own functions and the Lua library.
func _ed_complete() -> void:
	var line := ed_text.get_line(ed_text.get_caret_line()).substr(0, ed_text.get_caret_column())
	if ed_text.is_in_comment(ed_text.get_caret_line(), ed_text.get_caret_column()) != -1 \
			or ed_text.is_in_string(ed_text.get_caret_line(), ed_text.get_caret_column()) != -1:
		return
	var i := line.length()
	while i > 0 and (line[i - 1] == "_" or line[i - 1] == "." or line.unicode_at(i - 1) > 127
			or (line[i - 1] >= "0" and line[i - 1] <= "9") or (line[i - 1].to_lower() >= "a" and line[i - 1].to_lower() <= "z")):
		i -= 1
	var word := line.substr(i)
	if word.is_empty() or (word[0] >= "0" and word[0] <= "9"):
		return
	var dot := word.rfind(".")
	for entry in LUA_WORDS:
		var name: String = entry[0]
		if dot >= 0:  # after "string." offer what is inside string
			if name.begins_with(word) and name != word:
				var member := name.substr(dot + 1)
				ed_text.add_code_completion_option(CodeEdit.KIND_FUNCTION, entry[1], member + ("(" if "(" in entry[1] else ""))
		elif not "." in name and name.begins_with(word) and name != word:
			ed_text.add_code_completion_option(CodeEdit.KIND_FUNCTION, entry[1], name + ("(" if "(" in entry[1] else ""))
	if dot < 0:
		for kw in LUA_KEYWORDS:
			if kw.begins_with(word) and kw != word and word.length() >= 2:
				ed_text.add_code_completion_option(CodeEdit.KIND_PLAIN_TEXT, kw, kw)
		for lib in ["string", "table", "math", "coroutine"]:
			if lib.begins_with(word) and lib != word and word.length() >= 2:
				ed_text.add_code_completion_option(CodeEdit.KIND_CLASS, lib, lib)
	ed_text.update_code_completion_options(false)


## Editor shortcuts. They are taken before the text box sees the key.
func _ed_keys(e: InputEvent) -> void:
	if not (e is InputEventKey) or not e.pressed or not _ed_is_code():
		return
	var k := e as InputEventKey
	var ctrl := k.ctrl_pressed or k.meta_pressed
	var is_comp: bool = ed_target.kind == Objects.COMPUTER
	var used := true
	if ctrl and k.keycode == KEY_S:
		_editor_action(0)
	elif is_comp and (k.keycode == KEY_F5 or (ctrl and (k.keycode == KEY_ENTER or k.keycode == KEY_KP_ENTER))):
		_editor_action(1)
	elif is_comp and k.keycode == KEY_F6:
		_editor_action(2)
	elif ctrl and (k.keycode == KEY_F or k.keycode == KEY_H):
		_ed_open_find()
	elif k.keycode == KEY_F3:
		_ed_find(-1 if k.shift_pressed else 1)
	elif k.keycode == KEY_F1:
		ed_help.visible = not ed_help.visible
	elif ctrl and (k.keycode == KEY_EQUAL or k.keycode == KEY_PLUS or k.keycode == KEY_KP_ADD):
		ed_font = mini(ed_font + 1, 28)
		ed_text.add_theme_font_size_override("font_size", ed_font)
	elif ctrl and (k.keycode == KEY_MINUS or k.keycode == KEY_KP_SUBTRACT):
		ed_font = maxi(ed_font - 1, 9)
		ed_text.add_theme_font_size_override("font_size", ed_font)
	elif ctrl and (k.keycode == KEY_K or k.keycode == KEY_SLASH):
		_ed_toggle_comment()
	else:
		used = false
	if used:
		ed_text.accept_event()


## Replaces the whole program in one step that Ctrl+Z can undo.
func _ed_set_text(text: String) -> void:
	ed_text.begin_complex_operation()
	ed_text.select_all()
	ed_text.insert_text_at_caret(text)
	ed_text.end_complex_operation()
	ed_text.deselect()
	ed_text.set_caret_line(0)
	ed_text.set_caret_column(0)
	_ed_changed()
	ed_text.cancel_code_completion()
	ed_text.grab_focus()


func _ed_open_find() -> void:
	ed_find_row.visible = true
	if ed_text.has_selection() and ed_text.get_selection_from_line() == ed_text.get_selection_to_line():
		ed_find.text = ed_text.get_selected_text()
	ed_text.set_search_text(ed_find.text)
	ed_find.grab_focus()
	ed_find.select_all()


func _ed_close_find() -> void:
	ed_find_row.visible = false
	ed_text.set_search_text("")
	ed_text.grab_focus()


func _ed_find_keys(e: InputEvent) -> void:
	if e is InputEventKey and e.pressed:
		if e.keycode == KEY_ESCAPE:
			_ed_close_find()
			get_viewport().set_input_as_handled()
		elif e.keycode == KEY_F3:
			_ed_find(-1 if e.shift_pressed else 1)
			get_viewport().set_input_as_handled()


## Search flags: capitals in what you look for make the search exact.
func _ed_find_flags() -> int:
	return TextEdit.SEARCH_MATCH_CASE if ed_find.text != ed_find.text.to_lower() else 0


## Moves to the next (dir 1) or previous (dir -1) match and selects it.
func _ed_find(dir: int) -> bool:
	var q := ed_find.text
	if q == "":
		return false
	ed_text.set_search_text(q)
	ed_text.set_search_flags(_ed_find_flags())
	var line := ed_text.get_caret_line()
	var col := ed_text.get_caret_column()
	var flags := _ed_find_flags()
	if dir < 0:
		flags |= TextEdit.SEARCH_BACKWARDS
		if ed_text.has_selection():  # start before the match we are on
			line = ed_text.get_selection_from_line()
			col = ed_text.get_selection_from_column() - 1
			if col < 0:
				line -= 1
				if line < 0:
					line = ed_text.get_line_count() - 1
				col = ed_text.get_line(line).length()
	var hit := ed_text.search(q, flags, line, col)
	if hit.x < 0:
		ed_note = "'%s' not found" % q
		_ed_status_update()
		return false
	ed_text.select(hit.y, hit.x, hit.y, hit.x + q.length())
	ed_text.set_caret_line(hit.y)
	ed_text.set_caret_column(hit.x + q.length())
	ed_text.center_viewport_to_caret()
	ed_note = ""
	_ed_status_update()
	return true


func _ed_on_match() -> bool:
	if not ed_text.has_selection():
		return false
	var sel := ed_text.get_selected_text()
	return sel == ed_find.text or (_ed_find_flags() == 0 and sel.to_lower() == ed_find.text.to_lower())


func _ed_replace_one() -> void:
	if ed_find.text == "":
		return
	if _ed_on_match():
		ed_text.insert_text_at_caret(ed_replace.text)
	_ed_find(1)


func _ed_replace_all() -> void:
	var q := ed_find.text
	if q == "":
		return
	var count := 0
	ed_text.begin_complex_operation()
	var line := 0
	var col := 0
	while count < 5000:
		var hit := ed_text.search(q, _ed_find_flags(), line, col)
		# search() wraps around: stop once it does
		if hit.x < 0 or hit.y < line or (hit.y == line and hit.x < col):
			break
		ed_text.select(hit.y, hit.x, hit.y, hit.x + q.length())
		ed_text.insert_text_at_caret(ed_replace.text)
		line = hit.y
		col = hit.x + ed_replace.text.length()
		count += 1
	ed_text.end_complex_operation()
	ed_note = "replaced %d" % count
	_ed_status_update()


## Programs as ordinary .lua files, so they can be written elsewhere and shared.
func _ed_pick_file(saving: bool) -> void:
	if ed_files == null:
		ed_files = FileDialog.new()
		ed_files.access = FileDialog.ACCESS_FILESYSTEM
		ed_files.filters = PackedStringArray(["*.lua ; Lua programs", "*.txt ; Text files"])
		ed_files.use_native_dialog = false
		ed_files.size = Vector2i(820, 520)
		ed_files.theme = menus.look
		var docs := OS.get_system_dir(OS.SYSTEM_DIR_DOCUMENTS)
		if docs != "":
			ed_files.current_dir = docs
		ed_files.file_selected.connect(_ed_file_chosen)
		add_child(ed_files)
	ed_files.file_mode = FileDialog.FILE_MODE_SAVE_FILE if saving else FileDialog.FILE_MODE_OPEN_FILE
	ed_files.title = "Save this program to a file" if saving else "Open a Lua file"
	ed_files.popup_centered()


func _ed_file_chosen(path: String) -> void:
	if ed_files.file_mode == FileDialog.FILE_MODE_SAVE_FILE:
		_ed_save_file(path)
	else:
		_ed_load_file(path)


func _ed_save_file(path: String) -> bool:
	if path.get_extension() == "":
		path += ".lua"
	var f := FileAccess.open(path, FileAccess.WRITE)
	if f == null:
		ed_note = "could not write " + path.get_file()
		_ed_status_update()
		return false
	f.store_string(ed_text.text)
	f.close()
	ed_note = "written to " + path
	_ed_status_update()
	return true


func _ed_load_file(path: String) -> bool:
	var f := FileAccess.open(path, FileAccess.READ)
	if f == null or f.get_length() > 1 << 20:
		ed_note = "could not open " + path.get_file()
		_ed_status_update()
		return false
	var text := f.get_as_text().replace("\r\n", "\n")
	f.close()
	_ed_set_text(text)
	ed_note = "opened %s - Ctrl+S puts it on the %s" % [path.get_file(), "computer" if ed_target.kind == Objects.COMPUTER else "disk"]
	_ed_status_update()
	return true


## Ctrl+K: comment out the selected lines, or bring them back.
func _ed_toggle_comment() -> void:
	var from := ed_text.get_caret_line()
	var to := from
	if ed_text.has_selection():
		from = ed_text.get_selection_from_line()
		to = ed_text.get_selection_to_line()
	var all_commented := true
	for l in range(from, to + 1):
		var t := ed_text.get_line(l).strip_edges(true, false)
		if t != "" and not t.begins_with("--"):
			all_commented = false
	ed_text.begin_complex_operation()
	for l in range(from, to + 1):
		var text := ed_text.get_line(l)
		if all_commented:
			var at := text.find("--")
			if at >= 0:
				text = text.substr(0, at) + text.substr(at + (3 if text.substr(at + 2, 1) == " " else 2))
		elif text.strip_edges() != "":
			text = "-- " + text
		ed_text.set_line(l, text)
	ed_text.end_complex_operation()


func _set_text(ocx: int, ocz: int, id: int, action: int, text: String) -> void:
	var sp := net.begin(Net.SET_TEXT)
	sp.put_64(ocx)
	sp.put_64(ocz)
	sp.put_u32(id)
	sp.put_u8(action)
	Net.put_str(sp, text.substr(0, LUA_MAX_BYTES))
	net.finish(sp)


func _refresh_screen(k: String) -> void:
	var s: Array = screens.get(k, [false, "", PackedByteArray(), 40])
	if editor.visible and not ed_target.is_empty() and k == "%d,%d,%d" % [ed_target.cx, ed_target.cz, ed_target.id]:
		ed_screen.text = ("[running]\n" if s[0] else "[stopped]\n") + s[1]
		ed_screen.add_theme_font_size_override("font_size", clampi(13 * 40 / int(s[3]), 7, 13))  # wider screens, smaller letters
		# "! line 12: ..." on a stopped computer: point at that line
		var shown: String = s[1]
		var err: int = shown.rfind("! line ") if not s[0] else -1
		if err >= 0:
			_ed_show_error(shown.substr(err + 2).replace("\n", ""))
	var parts := k.split(",")
	var c = chunks.get(parts[0] + "," + parts[1])
	if c != null and c.labels != null:
		var l: Node = c.labels.get_node_or_null("s" + parts[2])
		var o = c.objs.get(int(parts[2]))
		if l != null and o != null:
			(l as Label3D).text = s[1] if s[1] != "" else ("" if s[0] else "OFF")
			(l as Label3D).pixel_size = _screen_pixel(o, s[3])
			_draw_screen(c.labels.get_node("g" + parts[2]), o, s[2])


## Size of a letter on a screen: its columns fill the width of the piece.
func _screen_pixel(o: Dictionary, cols: int) -> float:
	return maxf(o.sx / (15.0 * cols), 0.001)


## A stroke's colour: below 64 one of the piece colours, from 64 up two bits
## each of red, green and blue.
static func _screen_colour(c: int) -> Color:
	if c < 64:
		return Objects.PALETTE[c % Objects.PALETTE.size()]
	c -= 64
	return Color(((c >> 4) & 3) / 3.0, ((c >> 2) & 3) / 3.0, (c & 3) / 3.0)


## Draw a computer's vector strokes on its front face. Stroke coordinates are
## 0..255 across the screen, left to right and top to bottom.
func _draw_screen(node: MeshInstance3D, o: Dictionary, gfx: PackedByteArray) -> void:
	if gfx.is_empty():
		node.mesh = null
		return
	var m := 0.15
	var w: float = o.sx - m * 2.0
	var hgt: float = o.sy - m * 3.0
	var pts := PackedVector3Array()
	var cols := PackedColorArray()
	for i in range(0, gfx.size() - 4, 5):
		var col: Color = _screen_colour(gfx[i + 4])
		for j in 2:
			var u := gfx[i + j * 2] / 255.0
			var v := gfx[i + j * 2 + 1] / 255.0
			pts.append(Objects.corner(o, o.sx * 0.5 - m - u * w, o.sy - m - v * hgt, -o.sz * 0.5 - 0.03))
			cols.append(col)
	node.mesh = _line_mesh(pts, cols)


# ------------------------------------------------------------------- chat

const CHAT_WIDTH := 620.0
const CHAT_HINT := "say something, or type /help      (Page Up / Page Down scroll)"
const CHAT_KEEP := 200            # lines remembered for scrolling back
const CHAT_RECENT := 7            # lines shown while you are not typing
const CHAT_FADE_SEC := 14.0       # ...and for how long


static func _bb(text: String) -> String:
	return text.replace("[", "[lb]")  # so nobody can type formatting codes into the chat


## Add a line to the chat. Lines starting with "* " are notices from the game;
## "name: text" is somebody talking, and gets the speaker's own colour.
func _say(line: String, prefix := "", prefix_col := Color.WHITE) -> void:
	print(line if prefix == "" else "[%s] %s" % [prefix, line])
	var out := ""
	if line.begins_with("* "):
		out = "[color=#9aa7c7]%s[/color]" % _bb(line.substr(2))
	else:
		var colon := line.find(": ")
		if colon > 0:
			var who := line.substr(0, colon)
			var hue := Color.from_hsv(fmod(absf(who.hash()) * 0.000001 * 0.618, 1.0), 0.55, 1.0)
			if who.begins_with("["):  # computers, mods, the server itself
				hue = Color("ff2e97")
			out = "[color=#%s]%s[/color]  %s" % [hue.to_html(false), _bb(who), _bb(line.substr(colon + 2))]
			if prefix != "":  # their rank, in its own colour
				out = "[color=#%s]%s[/color] %s" % [prefix_col.to_html(false), _bb("[%s]" % prefix), out]
		else:
			out = _bb(line)
	chat_lines.append([out, Time.get_ticks_msec()])
	if chat_lines.size() > CHAT_KEEP:
		chat_lines.pop_front()
	_draw_chat()


## While you type you see the whole log in a solid frame and can scroll it.
## Otherwise only the last few lines show, on a faint backing, and they fade
## away after a while so the world isn't covered.
var chat_lift := 0.0  # how far the chat sits above the bottom edge, when it has to clear the tool bar


## Fit the chat beside the tool bar: narrower when the window is narrow, and
## above the tool bar when there is no room beside it at all.
func _layout_chat() -> void:
	if chat_text == null or chat_edit == null:
		return
	var wide := get_viewport().get_visible_rect().size.x
	var bar := tool_corner.size.x if tool_corner != null and tool_corner.visible else 0.0
	var beside := wide - bar - 12.0 - 12.0 - 16.0  # room between the left margin and the tools
	var w := CHAT_WIDTH
	chat_lift = 0.0
	if bar <= 0.0:
		w = minf(CHAT_WIDTH, wide - 24.0)
	elif beside >= 380.0:
		w = minf(CHAT_WIDTH, beside)
	else:
		w = minf(CHAT_WIDTH, wide - 24.0)
		chat_lift = tool_corner.size.y + 10.0
	w = maxf(w, 200.0)
	chat_log.custom_minimum_size.x = w
	chat_edit.custom_minimum_size.x = w
	chat_edit.offset_left = 12.0
	chat_edit.offset_bottom = -12.0 - chat_lift
	chat_edit.offset_top = -12.0 - chat_lift
	chat_edit.reset_size()
	_draw_chat()


func _draw_chat() -> void:
	if chat_text == null:
		return
	var typing := chat_edit.visible
	var now := Time.get_ticks_msec()
	var lines: Array[String] = []
	for i in chat_lines.size():
		var fresh: bool = now - chat_lines[i][1] < CHAT_FADE_SEC * 1000.0 and i >= chat_lines.size() - CHAT_RECENT
		if typing or fresh:
			lines.append(chat_lines[i][0])
	chat_text.fit_content = not typing or lines.size() < 14
	chat_text.custom_minimum_size = Vector2(0, 0 if chat_text.fit_content else 300)
	chat_text.scroll_active = not chat_text.fit_content
	chat_text.text = "\n".join(lines)
	chat_style.bg_color = Color(0.03, 0.02, 0.07, 0.9 if typing else 0.45)
	chat_style.set_border_width_all(1 if typing else 0)
	chat_log.visible = not lines.is_empty() and not tour
	# pinned to the bottom-left corner, growing upward: just above the input
	# line while typing, lower down otherwise
	var gap := (-50.0 if typing else -12.0) - chat_lift
	chat_log.offset_left = 12.0
	chat_log.offset_bottom = gap
	chat_log.offset_top = gap
	chat_log.reset_size()


var input_target := {}            # set while typing a line at a terminal
var key_target := {}              # set while sitting at a terminal: every key press goes to its computer


func _close_chat() -> void:
	input_target = {}
	chat_edit.placeholder_text = CHAT_HINT
	chat_edit.text = ""
	chat_edit.release_focus()
	chat_edit.visible = false


func _send_input(t: Dictionary, text: String) -> void:
	var sp := net.begin(Net.INPUT)
	sp.put_64(t.cx)
	sp.put_64(t.cz)
	sp.put_u32(t.id)
	Net.put_str(sp, text.substr(0, 250))
	net.finish(sp)


func _chat_submitted(text: String) -> void:
	var typed_at := input_target
	_close_chat()
	text = text.strip_edges()
	if text == "":
		return
	if not typed_at.is_empty():
		_send_input(typed_at, text)
		return
	var a := text.split(" ", false)
	var nums: Array[float] = []
	for i in range(1, a.size()):
		if a[i].is_valid_float():
			nums.append(float(a[i]))
	match a[0]:
		"/fly":
			flying = not flying
		"/tool":
			if a.size() == 2 and TOOL_NAMES.has(a[1]):
				tool = TOOL_NAMES.find(a[1]) as Tool
			else:
				_say("* tools: " + ", ".join(TOOL_NAMES))
		"/piece":
			var found := false
			var wanted := text.trim_prefix("/piece").strip_edges().to_lower()  # names can be two words: "not gate"
			for i in Objects.PIECES.size():
				if Objects.PIECES[i][0] == wanted or Objects.PIECES[i][0] == wanted + " gate":
					_set_piece(i)
					tool = Tool.BUILD
					found = true
			if not found:
				_say("* pieces: " + ", ".join(Objects.PIECES.map(func(p): return p[0])))
		"/size":
			if nums.size() == 3:
				piece_size = Vector3(clampf(snappedf(nums[0], 0.5), 0.5, 32), clampf(snappedf(nums[1], 0.5), 0.5, 32),
					clampf(snappedf(nums[2], 0.5), 0.5, 32))
			else:
				_say("* usage: /size <x> <y> <z>   in metres, 0.5 to 32")
		"/ch":
			# aimed at a piece: put that piece on the channel. Otherwise: the channel new pieces get.
			var target = aim.get("obj")
			if nums.size() == 1 and _wirable(target):
				_send_set_ch(aim.chunk, target.id, clampi(int(nums[0]), 0, 65535))
			elif nums.size() == 1:
				piece_ch = clampi(int(nums[0]), 0, 65535)
				_say("* new switches, lamps and timers are placed %s" % (("on channel %d" % piece_ch) if piece_ch > 0 else "unwired"))
			elif target != null and Objects.uses_channel(target.kind):
				_say("* this %s is %s   -   /ch <number> moves it (0 unwires it)" % [_kind_name(target.kind), ("on channel %d" % target.ch) if target.ch > 0 else "not wired"])
			else:
				_say("* /ch <number> while aiming at a switch, lamp, door... sets its channel; aiming at nothing, it sets the channel for new pieces (now %d)" % piece_ch)
		"/_edtest":  # test hook: with the editor open, check suggestions and error marking
			if editor.visible:
				for probe in ["string.fo", "sl", "pr", "coroutine.", "wh"]:
					ed_text.text = probe
					ed_text.set_caret_column(probe.length())
					_ed_complete()
					print("COMPLETE %s -> %s" % [probe, ed_text.get_code_completion_options().map(func(o): return o.insert_text)])
					ed_text.cancel_code_completion()
				ed_text.text = "print(1)\nlocal x = = 2\nprint(3)\n"
				ed_text.select(0, 0, 1, 5)
				_ed_toggle_comment()
				print("COMMENTED %s" % [ed_text.text.split("\n")])
				_ed_toggle_comment()
				print("UNCOMMENTED %s" % [ed_text.text.split("\n")])
				ed_text.deselect()
				_editor_action(1)
		"/_edfile":  # test hook: find/replace, examples and files, with the editor open
			if editor.visible:
				_ed_set_text("local lamp = 1\nprint(lamp)\nout(lamp, 1)\nLamp = 2\n")
				ed_find.text = "lamp"
				var hits := 0
				while hits < 10 and _ed_find(1):
					hits += 1
					if ed_text.get_caret_line() == 3:
						break
				print("FIND hits=%d last=%d,%d" % [hits, ed_text.get_caret_line(), ed_text.get_caret_column()])
				_ed_find(-1)
				print("FIND back=%d,%d" % [ed_text.get_caret_line(), ed_text.get_caret_column()])
				ed_replace.text = "light"
				_ed_replace_all()
				print("REPLACED %s  note=%s" % [ed_text.text.split("\n"), ed_note])
				ed_text.undo()
				print("UNDONE %s" % [ed_text.text.split("\n")])
				var path := OS.get_user_data_dir() + "/_edtest.lua"
				print("SAVEFILE %s" % _ed_save_file(path))
				_ed_set_text("")
				print("LOADFILE %s lines=%d" % [_ed_load_file(path), ed_text.get_line_count()])
				for i in LuaExamples.LIST.size():
					_ed_set_text(LuaExamples.LIST[i][1])
				print("EXAMPLES %d last starts: %s" % [LuaExamples.LIST.size(), ed_text.get_line(0)])
		"/_edstate":
			print("EDITOR err_line=%d status=%s screen=%s" % [ed_err_line, ed_status.text, ed_screen.text.replace("\n", " | ")])
		"/_wirenear", "/_edopen":  # test hooks: wire the first switch found to the first computer; open its editor
			var comp := {}
			var sw := {}
			var comp_chunk := {}
			for c in chunks.values():
				for o in c.objs.values():
					if int(o.kind) == Objects.COMPUTER and comp.is_empty():
						comp = o
						comp_chunk = c
					elif int(o.kind) == Objects.SWITCH and sw.is_empty():
						sw = {"cx": c.cx, "cz": c.cz, "id": o.id}
			if comp.is_empty():
				print("EDHOOK no computer")
			elif a[0] == "/_edopen":
				_open_editor(comp_chunk, comp)
				print("EDHOOK title: ", ed_title.text)
			elif not sw.is_empty():
				_send_wire(sw, {"cx": comp_chunk.cx, "cz": comp_chunk.cz}, int(comp.id))
		"/_edsave", "/_edrun":  # test hooks: put a program in the open editor and save or run it (\n for new lines)
			if editor.visible:
				ed_text.text = text.substr(text.find(" ") + 1).replace("\\n", "\n")
				_editor_action(0 if a[0] == "/_edsave" else 1)
		"/_use":  # test hook: press E on whatever is in front of you
			aim = _raycast()
			print("USEHOOK aiming at kind ", aim.obj.kind if aim.get("obj") != null else -1, " id ", aim.obj.id if aim.get("obj") != null else -1, "  channels ", channels)
			_use()
		"/_wire":  # test hook: /_wire <id> <id> joins two pieces in your chunk
			if nums.size() == 2:
				_send_wire({"cx": cx, "cz": cz, "id": int(nums[0])}, {"cx": cx, "cz": cz}, int(nums[1]))
		"/_setch":  # test hook: /_setch <id> <channel>
			if nums.size() == 2:
				_send_set_ch({"cx": cx, "cz": cz}, int(nums[0]), int(nums[1]))
		"/text":
			piece_text = text.trim_prefix("/text").strip_edges().replace("\\n", "\n")  # \n starts a new line
			_say("* the next piece you place gets the text: " + piece_text.replace("\n", " / "))
		"/brush":
			if nums.size() >= 1:
				brush_radius = clampf(nums[0], 1.0, 24.0)
			if nums.size() >= 2:
				brush_strength = clampf(nums[1], 0.05, 4.0)
			_say("* brush radius %.0f m, strength %.2f" % [brush_radius, brush_strength])
		"/avatar":
			var path := text.trim_prefix("/avatar").strip_edges()
			if path == "clips":  # which animation the model uses for what
				_say("* " + Avatar.clip_report(me_body))
				_say("* a clip named hover, float, fly_idle or air_idle plays while you float in place; without one the avatar bobs gently")
				return
			if path == "off":
				my_avatar_kind = 0
				my_avatar = PackedByteArray()
				_save_settings()
				net.finish(net.begin(Net.AVATAR_CLEAR))
				_say("* avatar removed")
			elif path.to_lower() in ["donut", "doughnut", "cube", "sphere", "pyramid"]:
				# ready-made ASCII avatars that look solid as they turn
				_use_avatar(Avatar.ASCII, ("#%s\n" % path.to_lower()).to_utf8_buffer())
			elif path.to_lower() in ["flat", "solid", "spin"]:
				# change how your own ASCII art is shown, without editing the file
				if my_avatar_kind != Avatar.ASCII:
					_say("* that works on an ASCII avatar: load your .txt first with /avatar <file.txt>")
				else:
					_use_avatar(Avatar.ASCII, Avatar.with_ascii_mode(my_avatar.get_string_from_utf8(), path.to_lower()).to_utf8_buffer())
					_say("* your ASCII avatar now shows as: %s" % {"flat": "regular flat art", "solid": "a solid slab that turns", "spin": "a thin sign that turns"}[path.to_lower()])
			elif path != "":
				_set_avatar(path)
			else:
				_say("* usage: /avatar <file.glb|.vrm|.txt>, or drop the file on the window;  /avatar off removes it")
				_say("* your own ASCII art (.txt): /avatar flat = regular, /avatar solid or /avatar spin = looks 3D")
				_say("* ready-made ASCII shapes: /avatar donut, cube, sphere, pyramid")
		"/raise", "/lower", "/flatten", "/smooth", "/clear", "/regrow":
			# brush at your feet, e.g. /raise 5 applies it five times; /clear removes plants
			var times := clampi(int(nums[0]) if nums.size() > 0 else 1, 1, 20)
			var mode := 6 if a[0] == "/regrow" else TOOL_NAMES.find(a[0].substr(1))
			for i in times:
				_send_edit(Vector3(pos.x, 0, pos.z), mode, brush_radius, brush_strength)
		"/place":
			tool = Tool.BUILD
			aim = _raycast()
			_place()
		"/remove":
			aim = _raycast()
			if aim.get("obj") != null:
				_send_obj_msg(Net.REMOVE, aim.chunk, aim.obj.id)
		"/use":
			aim = _raycast()
			_use()
		"/plants":
			_apply_setting("plants", not plants_on)
			_say("* plants " + ("on" if plants_on else "off"))
		"/undo":
			net.finish(net.begin(Net.UNDO))
		"/wave", "/dance", "/cheer", "/sit":
			var e: int = EMOTE_NAMES[a[0].substr(1)]
			emote = 0 if emote == e else e
			seated = false
		"/grab":
			_hold(true)
		"/copy":
			_hold(false)
		"/friend", "/unfriend", "/mute":
			# /friend add|accept|decline|remove|go|let ... are the server's; a bare
			# /friend <name> marks them here (that mark travels with you) and asks them on this server
			if a[0] == "/friend" and a.size() > 1 and a[1].to_lower() in ["add", "accept", "decline", "remove", "delete", "go", "visit", "join", "let", "allow", "yes", "list"]:
				_send_chat_line(text)
				return
			var id := _find_player(a[1]) if a.size() > 1 else -1
			if id < 0:
				if a[0] == "/friend" and a.size() > 1:
					_send_chat_line("/friend add " + a[1])  # not in sight: the server may still know them
				elif a[0] == "/unfriend" and a.size() > 1:
					_send_chat_line("/friend remove " + a[1])
				else:
					_say("* usage: %s <player id, name or tag>   (/who lists ids)" % a[0])
			elif a[0] == "/mute":
				players[id].muted = not players[id].muted
				_say("* %s is %s" % [players[id].nick, "muted" if players[id].muted else "no longer muted"])
			elif a[0] == "/friend":
				friends[players[id].fp] = players[id].nick
				_mark_friend(players[id])
				_save_settings()
				_say("* %s is marked as a friend; the server list will point out servers they are on" % players[id].nick)
				_send_chat_line("/friend add " + players[id].tag)
			else:
				friends.erase(players[id].fp)
				_save_settings()
				_say("* %s removed from friends" % players[id].nick)
				_send_chat_line("/friend remove " + players[id].tag)
		"/friends":
			_say("* marked as friends (on every server): " + (", ".join(friends.values()) if not friends.is_empty() else "(none yet - /friend <name>)"))
			_send_chat_line("/friends")
		"/go":  # through a gate to another server
			_goto_server()
		"/tutorial":
			_tutorial_command(a[1].to_lower() if a.size() > 1 else "")
		"/voice":
			_apply_setting("voice", not voice_on)
			_say("* voice chat %s%s" % ["on" if voice_on else "off", " - hold B to talk" if voice_on else ""])
		"/settings":
			_pause()
		"/photo":
			_photo()
		"/keys":
			_pause()
			menus.pause_menu.visible = false
			menus.keys_menu.visible = true
		"/pieces":
			_open_picker()
		"/view":
			third_person = not third_person
		"/bp":
			_bp_command(a)
		"/edit":  # open the settings of whatever you are looking at
			aim = _raycast()
			if aim.get("obj") != null and aim.obj.kind in [Objects.COMPUTER, Objects.DISK, Objects.DELAY, Objects.GATE, Objects.TIMER, Objects.DISPLAY, Objects.TERMINAL, Objects.SIGN, Objects.LIFT, Objects.PISTON, Objects.CAMERA, Objects.SPEAKER, Objects.TILL, Objects.RADIO, Objects.VENDOR]:
				_open_editor(aim.chunk, aim.obj)
			else:
				_say("* look at a computer, display, terminal, gate, timer, till or radio first")
		"/type":  # same as pressing E on a terminal and typing
			aim = _raycast()
			if aim.get("obj") != null and aim.obj.kind in [Objects.COMPUTER, Objects.TERMINAL]:
				_send_input({"cx": aim.chunk.cx, "cz": aim.chunk.cz, "id": aim.obj.id}, text.trim_prefix("/type").strip_edges())
		"/run", "/stop":  # start or stop the computer you are looking at
			aim = _raycast()
			if aim.get("obj") != null and aim.obj.kind == Objects.COMPUTER:
				_set_text(aim.chunk.cx, aim.chunk.cz, aim.obj.id, 1 if a[0] == "/run" else 2, aim.obj.text)
			else:
				_say("* look at a computer first")
		"/map":
			_toggle_map()
		"/steps", "/ambient", "/thunder", "/nature":  # the sounds; lightning itself stays
			var which := a[0].substr(1)
			var now_on: bool = _settings()[which]
			_apply_setting(which, (a[1] == "on") if a.size() == 2 and (a[1] == "on" or a[1] == "off") else not now_on)
			_say("* %s sound %s" % [which, "on" if _settings()[which] else "off"])
		"/strike":
			_strike(-yaw)
		"/volume":
			if nums.size() == 1:
				_apply_setting("volume", nums[0])
				_say("* volume %d" % int(volume))
			else:
				_say("* usage: /volume <0-100>")
		"/demo":
			_demo()
		"/help":
			_say("* move WASD, Shift run, Space jump, F fly, Enter chat, E use/edit, M map, P third person")
			_say("* Ctrl+Z undo, Esc pause and settings, F11 fullscreen, V avatar look, G grab, H copy, hold B talk")
			_say("* Q choose a piece, F2 photo, F1 hide the HUD   -   change any key under Esc > Change keys")
			_say("* plots: /claim [size] /unclaim /trust <name> /untrust <name> /plot")
			_say("* /spawn takes you to where new players appear (admins move it with /setspawn)")
			_say("* griefing (mods and admins): /inspect shows who changed what around you; /rollback <name#tag> <6h> undoes one player's changes")
			_say("* ranks: /rank shows yours and every other; /rank help for giving and changing them")
			_say("* /wave /dance /cheer /sit   /mute <name>   /voice")
			_say("* tools 1 walk  2 raise  3 lower  4 flatten  5 smooth  6 clear plants  7 build  8 wire")
			_say("* wire tool: click a switch, then a lamp, door or computer to join them; right-click cuts; /ch <n> sets a channel by hand")
			_say("* logic without code: and gate, or gate, not gate, delay (Q to pick them); wire into a gate = input, from a gate = result")
			_say("* computers run Lua: E opens the editor (examples, find, .lua files); a disk piece holds a module for require()")
			_say("* /tp /fly /tool /piece /size /ch /text /brush /place /remove /use /raise /lower /flatten /smooth")
			_say("* /clear /regrow /plants /undo /bp /edit /map /avatar (/avatar clips) /demo   sound: /thunder /steps /ambient /nature, /volume")
			_say("* friends: /friend <name> marks and asks someone; /friends; /friend go <name> asks to join them.   parties: /party invite <name>, /p <text>, /trust party")
			_say("* map: M (- and = zoom). radio: /radio <text> by a radio. gates can lead to other servers: /go. /tutorial shows the guided start")
			_say("* shops without code: a till piece takes a price and switches its wire on when paid; a vendor sells a build or a letter; a radio piece lets computers broadcast")
			_say("* jobs: /jobs lists paid work other players have posted; /job post <reward> <what you want done> posts your own; /job explains the rest")
			_say("* money: /money shows yours and how to earn it; /pay <name#tag> <amount>; /accept or /decline when a computer asks you to pay")
			_say("* builds to share: /bp save <name>, /bp share <name>, /bp shared, /bp get <name>, /bp paste <name>   (/bp lists it all)")
			_say("* this server: /motd, /rules, /key (your key, for the owner setting)")
			_say("* /mail <name#tag> <message> leaves a letter for someone, online or not; /mail reads yours")
			_say("* weather follows the server's load: calm when it is idle, a storm when it is busy (shown in the corner)")
			_say("* exploring: rare landmarks are hidden across the world; /landmarks says if one is near; /achievements; /journey")
			_say("* server: /who /gates /protect /unprotect   admins: /kick /ban /unban /bans /whitelist")
		_:
			var sp := net.begin(Net.CHAT)  # plain chat, or a server command
			Net.put_str(sp, text)
			net.finish(sp)


func _send_chat_line(line: String) -> void:
	var sp := net.begin(Net.CHAT)
	Net.put_str(sp, line)
	net.finish(sp)


# ------------------------------------------------- gates to other servers

var goto_addr := ""      # where the gate you last stepped into leads
var goto_until := 0      # ticks (ms) until that offer lapses


## A gate leads to another server. Nothing happens until the player says /go:
## a gate must not be able to carry anyone off their server by itself.
func _offer_server(addr: String) -> void:
	if addr == "" or addr.length() > 80:
		return
	var fresh := addr != goto_addr or Time.get_ticks_msec() > goto_until
	goto_addr = addr
	goto_until = Time.get_ticks_msec() + 30000
	if fresh:
		toasts.append([2, "Gate to another server", addr + "  -  type /go to travel there"])
		_say("* this gate leads to another server: %s" % addr)
		_say("* type /go to travel there (your key and avatar go with you; money, builds and ranks belong to each server). Walk away to stay")


func _goto_server() -> void:
	if goto_addr == "" or Time.get_ticks_msec() > goto_until:
		_say("* /go follows a gate that leads to another server: step into one first")
		return
	var addr := goto_addr
	goto_addr = ""
	_map_save()
	net.close()
	_on_disconnected("travelling to " + addr)
	cx = 0
	cz = 0
	host_edit.text = addr
	_connect_pressed()


func teleport(tx: int, tz: int, announce: bool) -> void:
	cx = clampi(tx, -MAX_CHUNK, MAX_CHUNK - 1)
	cz = clampi(tz, -MAX_CHUNK, MAX_CHUNK - 1)
	_clear_world()
	need_ground = true
	vel_y = 0.0
	scan_timer = 0.0
	if announce:
		_say("* teleported to chunk %d, %d" % [cx, cz])


## Builds a small showcase a few metres north of you: a pad with a running
## computer, a switch and lamp, a timer and lamp, and a gate.
func _demo() -> void:
	var gx := snappedf(pos.x, 0.5)
	var gz := snappedf(pos.z, 0.5) - 8.0
	var gy := snappedf(pos.y, 0.25)
	var items := [
		# kind, dx, dy, dz, size, colour, channel, text
		[Objects.BOX, 0, 0, 0, Vector3(12, 0.5, 8), 5, 0, ""],
		[Objects.COMPUTER, -4, 0.5, -3, Vector3(3, 2.5, 0.5), 3, 0, ""],
		[Objects.SWITCH, -1.5, 0.5, -2, Vector3(0.5, 0.5, 0.5), 2, 101, ""],
		[Objects.LAMP, 0, 0.5, -2, Vector3(1, 1, 1), 2, 101, ""],
		[Objects.TIMER, 2, 0.5, -2, Vector3(0.5, 0.5, 0.5), 1, 102, "0.5"],
		[Objects.LAMP, 3.5, 0.5, -2, Vector3(1, 1, 1), 1, 102, ""],
		[Objects.WEDGE, 0, 0, 6, Vector3(2, 0.5, 4), 0, 0, ""],
		[Objects.GATE, 4, 0.5, 2, Vector3(3, 4, 0.5), 0, 0, "demo"],
	]
	for it in items:
		var x: float = gx + it[1]
		var z: float = gz + it[3]
		var dx := floori(x / Terrain.SIZE)
		var dz := floori(z / Terrain.SIZE)
		var o := {"kind": it[0], "x": x - dx * Terrain.SIZE, "y": gy + it[2], "z": z - dz * Terrain.SIZE,
			"rot": 2 if (it[0] == Objects.WEDGE or it[0] == Objects.COMPUTER) else 0, "sx": it[4].x, "sy": it[4].y, "sz": it[4].z,
			"color": it[5], "ch": it[6], "text": it[7]}
		if it[0] == Objects.COMPUTER:
			o.text = "-- counts, draws a spinning star, beeps, blinks the lamp on channel 101,\n-- and remembers its count through restarts\nlocal n = tonumber(fetch(\"n\")) or 0\nwhile true do\n  n = n + 1\n  store(\"n\", n)\n  cls()\n  print(\"TERAVOID\", n)\n  print(\"near\", math.floor(near()), \"m\")\n  color(n % 8)\n  for i = 0, 4 do\n    local a = n * 0.4 + i * 2.513\n    local b = a + 2.513\n    line(50 + math.cos(a) * 28, 62 + math.sin(a) * 28, 50 + math.cos(b) * 28, 62 + math.sin(b) * 28)\n  end\n  beep(330 + (n % 4) * 110, 0.08)\n  out(101, n % 2)\n  sleep(1)\nend\n"
			o.sx = 3.0; o.sy = 2.5; o.sz = 0.5
		var sp := net.begin(Net.PLACE)
		sp.put_64(cx + dx)
		sp.put_64(cz + dz)
		Net.put_obj(sp, o)
		net.finish(sp)
	demo_run_at = Time.get_ticks_msec() + 800


var demo_run_at := 0







# ----------------------------------------------------------- piece picker

var ui_layer: CanvasLayer
var picker: PanelContainer


## A small wireframe picture of a piece, drawn from the same shapes the world uses.
class PieceIcon extends Control:
	var segs := PackedVector2Array()  # pairs of points in -1..1
	var col := Color.WHITE

	func _draw() -> void:
		var mid := size * 0.5
		var k := minf(size.x, size.y) * 0.42
		for i in range(0, segs.size() - 1, 2):
			draw_line(mid + segs[i] * k, mid + segs[i + 1] * k, col, 1.5, true)


static func _icon_segments(def: Array) -> PackedVector2Array:
	var o := {"id": 1, "kind": def[1], "x": 0.0, "y": 0.0, "z": 0.0, "rot": 0, "color": 0, "ch": 0,
		"sx": def[2].x, "sy": def[2].y, "sz": def[2].z, "text": ""}
	var pts := PackedVector3Array()
	if def[1] == Objects.PLANT:
		o.ch = def[3]
		var mesh := Plants.single(o)
		if mesh != null:
			pts = mesh.surface_get_arrays(0)[Mesh.ARRAY_VERTEX]
	else:
		var verts := PackedVector3Array()
		var lines := PackedInt32Array()
		Objects.add_shape(o, true, verts, PackedColorArray(), PackedColorArray(), lines, PackedInt32Array())
		for i in lines:
			pts.append(verts[i])
	# look at it from above and to one side, then fit it into the square
	var view := Basis(Vector3.RIGHT, 0.45) * Basis(Vector3.UP, -0.65)
	var out := PackedVector2Array()
	var lo := Vector2(1e9, 1e9)
	var hi := Vector2(-1e9, -1e9)
	for p in pts:
		var q := view * p
		var v := Vector2(q.x, -q.y)
		out.append(v)
		lo = Vector2(minf(lo.x, v.x), minf(lo.y, v.y))
		hi = Vector2(maxf(hi.x, v.x), maxf(hi.y, v.y))
	var centre := (lo + hi) * 0.5
	var half := maxf(maxf(hi.x - lo.x, hi.y - lo.y) * 0.5, 0.001)
	for i in out.size():
		out[i] = (out[i] - centre) / half
	return out


func _build_picker(layer: CanvasLayer) -> void:
	picker = PanelContainer.new()
	picker.set_anchors_and_offsets_preset(Control.PRESET_CENTER)
	picker.grow_horizontal = Control.GROW_DIRECTION_BOTH
	picker.grow_vertical = Control.GROW_DIRECTION_BOTH
	picker.visible = false
	layer.add_child(picker)
	var box := VBoxContainer.new()
	picker.add_child(box)
	var title := Label.new()
	title.text = "CHOOSE A PIECE"
	title.horizontal_alignment = HORIZONTAL_ALIGNMENT_CENTER
	title.modulate = Color("ff2e97")
	box.add_child(title)
	var grid := GridContainer.new()
	grid.columns = 8
	grid.add_theme_constant_override("h_separation", 6)
	grid.add_theme_constant_override("v_separation", 6)
	box.add_child(grid)
	for i in Objects.PIECES.size():
		var def: Array = Objects.PIECES[i]
		var b := Button.new()
		b.custom_minimum_size = Vector2(92, 104)
		b.pressed.connect(func():
			_set_piece(i)
			tool = Tool.BUILD
			_close_picker())
		var icon := PieceIcon.new()
		icon.segs = _icon_segments(def)
		icon.col = Color("ff2e97") if def[1] == Objects.PLANT else Color("00e5ff")
		icon.set_anchors_and_offsets_preset(Control.PRESET_FULL_RECT)
		icon.offset_bottom = -22
		icon.mouse_filter = Control.MOUSE_FILTER_IGNORE
		b.add_child(icon)
		var l := Label.new()
		l.text = def[0]
		l.horizontal_alignment = HORIZONTAL_ALIGNMENT_CENTER
		l.add_theme_font_size_override("font_size", 12)
		l.set_anchors_and_offsets_preset(Control.PRESET_BOTTOM_WIDE)
		l.offset_top = -22
		l.mouse_filter = Control.MOUSE_FILTER_IGNORE
		b.add_child(l)
		grid.add_child(b)
	var hint := Label.new()
	hint.text = "click a piece to build with it      Esc closes"
	hint.horizontal_alignment = HORIZONTAL_ALIGNMENT_CENTER
	hint.add_theme_font_size_override("font_size", 12)
	hint.modulate = Color("8c95b8")
	box.add_child(hint)


func _open_picker() -> void:
	picker.visible = true
	Input.mouse_mode = Input.MOUSE_MODE_VISIBLE


func _close_picker() -> void:
	picker.visible = false
	Input.mouse_mode = Input.MOUSE_MODE_CAPTURED


# ------------------------------------------------------------------ photo

## Save a picture of the world with the HUD hidden.
func _photo() -> void:
	var shown := ui_layer.visible
	ui_layer.visible = false
	await get_tree().process_frame
	await RenderingServer.frame_post_draw
	var image := get_viewport().get_texture().get_image()
	ui_layer.visible = shown
	DirAccess.make_dir_recursive_absolute("user://photos")
	var stamp := Time.get_datetime_string_from_system().replace(":", "").replace("T", "_")
	var path := "user://photos/teravoid_%s.png" % stamp
	var n := 2
	while FileAccess.file_exists(path):  # more than one in the same second
		path = "user://photos/teravoid_%s_%d.png" % [stamp, n]
		n += 1
	if image != null and image.save_png(path) == OK:
		_say("* photo saved: " + ProjectSettings.globalize_path(path))
	else:
		_say("* the photo could not be saved")


# ------------------------------------------------------------------ tunes

var tune_cache := {}
var tunes_heard := 0

const NOTE_STEPS := {"c": 0, "d": 2, "e": 4, "f": 5, "g": 7, "a": 9, "b": 11}


## Turn "C4 E4 G4:2 -:1" into sound. Each note is a letter, an optional # or b,
## an octave, and optionally :beats. "-" is a rest. A first word like "t180"
## sets the speed in beats per minute (the standard is 240).
static func _tune_samples(notes: String) -> PackedFloat32Array:
	var rate := 22050
	var bpm := 240.0
	var out := PackedFloat32Array()
	for word in notes.to_lower().split(" ", false):
		if word.begins_with("t") and word.substr(1).is_valid_float():
			bpm = clampf(float(word.substr(1)), 30.0, 960.0)
			continue
		var parts := word.split(":")
		var beats := clampf(float(parts[1]) if parts.size() > 1 and parts[1].is_valid_float() else 1.0, 0.125, 16.0)
		var n := int(rate * beats * 60.0 / bpm)
		if out.size() + n > rate * 20:  # twenty seconds is plenty
			break
		var hz := 0.0
		var name := parts[0]
		if name != "-" and name.length() >= 2 and NOTE_STEPS.has(name[0]):
			var step: int = NOTE_STEPS[name[0]]
			var rest := name.substr(1)
			if rest.begins_with("#"):
				step += 1
				rest = rest.substr(1)
			elif rest.begins_with("b") and rest.length() > 1:
				step -= 1
				rest = rest.substr(1)
			if rest.is_valid_int():
				hz = 440.0 * pow(2.0, ((int(rest) + 1) * 12 + step - 69) / 12.0)
		var start := out.size()
		out.resize(start + n)
		for i in n:
			var v := 0.0
			if hz > 0.0:
				var t := float(i) / rate
				var edge := minf(1.0, minf(i / 110.0, (n - i) / 660.0))  # quick attack, soft release
				v = (0.55 * signf(sin(TAU * hz * t)) + 0.45 * sin(TAU * hz * t)) * 0.28 * edge
			out[start + i] = v
	return out


func _tune(c: Dictionary, o: Dictionary, notes: String) -> void:
	if not tune_cache.has(notes):
		if tune_cache.size() > 24:
			tune_cache.clear()
		var samples := _tune_samples(notes)
		tune_cache[notes] = _wav(samples, 22050, false) if samples.size() > 0 else null
	if tune_cache[notes] == null:
		return
	var old: Node = c.node.get_node_or_null("tune%d" % o.id)
	if old != null:
		old.queue_free()  # a new tune on the same speaker replaces the old one
		old.name = "old"
	var pl := AudioStreamPlayer3D.new()
	pl.name = "tune%d" % o.id
	pl.stream = tune_cache[notes]
	pl.unit_size = 14.0
	pl.max_distance = 120.0
	pl.position = Vector3(o.x, o.y + o.sy * 0.5, o.z)
	pl.finished.connect(pl.queue_free)
	c.node.add_child(pl)
	pl.play()
	tunes_heard += 1


# ----------------------------------------------------------------- emotes

const EMOTE_WAVE := 1
const EMOTE_DANCE := 2
const EMOTE_CHEER := 3
const EMOTE_SIT := 4
const EMOTE_FLY := 5   # these two are not chosen by the player: they tell
const EMOTE_SWIM := 6  # others how you are moving, so avatars animate to match
const EMOTE_NAMES := {"wave": EMOTE_WAVE, "dance": EMOTE_DANCE, "cheer": EMOTE_CHEER, "sit": EMOTE_SIT}

var emote := 0
var seated := false
var swimming := false
var held := {}                    # a piece picked up with G or copied with H


## Show an emote on an avatar. A model that has a clip with the emote's name
## plays it; every avatar also gets a simple movement, so emotes work even on
## the wireframe marker and on ASCII art.
func _pose(node: Node3D, body: Node3D, what: int, vel: Vector3) -> String:
	var speed := Vector2(vel.x, vel.z).length()  # across the ground; climbing is handled separately
	var t := Time.get_ticks_msec() / 1000.0
	var lift_y := 0.0
	var lean := 0.0
	var spin := 0.0
	var pitch_fwd := 0.0
	match what:
		EMOTE_WAVE:
			lean = sin(t * 9.0) * 0.18
		EMOTE_DANCE:
			lift_y = absf(sin(t * 6.0)) * 0.3
			spin = sin(t * 3.0) * 0.8
		EMOTE_CHEER:
			lift_y = absf(sin(t * 9.0)) * 0.6
		EMOTE_SIT:
			lift_y = -0.45
		EMOTE_FLY:
			# In level flight the model stays upright. It only tips when you
			# climb or dive, nose up or nose down, and never steeply.
			if speed > 1.0 or absf(vel.y) > 1.0:
				pitch_fwd = clampf(atan2(vel.y, maxf(speed, 4.0)), -0.45, 0.45)
			speed = maxf(speed, absf(vel.y))  # going straight up still counts as flying
			if speed <= 1.0 and not Avatar.is_hover_clip(Avatar.clip_for(body, "hover")):
				# Hovering in place. A model with a hover clip of its own plays
				# that; anything else (models without one, the plain figure,
				# ASCII avatars) floats: a slow bob and a slight sway.
				var phase := t + node.get_instance_id() % 7  # not everyone in step
				lift_y = sin(phase * 2.1) * 0.14
				lean = sin(phase * 1.05) * 0.05
				pitch_fwd = sin(phase * 0.7) * 0.03
	for child in node.get_children():  # move the figure, not its name tag or voice
		if child is Label3D or child is AudioStreamPlayer3D:
			continue
		(child as Node3D).position.y = lift_y
		# ease into the tilt so it never snaps
		var tilt: float = lerpf((child as Node3D).rotation.x, pitch_fwd, 0.15)
		(child as Node3D).rotation = Vector3(tilt, spin, lean)
	if body == null:
		return ""
	for n in EMOTE_NAMES:  # a model with a clip named after the emote plays it
		if EMOTE_NAMES[n] == what and Avatar.play_named(body, n):
			return n
	var state := "idle"
	if what == EMOTE_FLY:
		state = "fly" if speed > 1.0 else "hover"
	elif what == EMOTE_SWIM:
		state = "swim" if speed > 0.5 else "idle"
	elif speed > 9.0:
		state = "run"
	elif speed > 0.5:
		state = "walk"
	return Avatar.set_motion(body, state)


## V: draw model avatars as vector outlines, or with their own colours and
## textures. Always says what happened, since with nobody around wearing a
## model avatar there is nothing on screen to change.
func _toggle_avatar_look() -> void:
	_apply_setting("holo", not holo_avatars)
	var models := 0
	for id in players:
		if players[id].body != null and players[id].body.has_meta("tint"):
			models += 1
	if me_body != null and me_body.has_meta("tint"):
		Avatar.set_holo(me_body, holo_avatars)
		if third_person:
			models += 1
	var style := "vector outlines" if holo_avatars else "their own colours and textures"
	if models > 0:
		_say("* model avatars now show as %s" % style)
	elif my_avatar_kind == Avatar.GLB or my_avatar_kind == Avatar.VRM:
		_say("* model avatars will show as %s - press P to see your own" % style)
	else:
		_say("* model avatars will show as %s (nobody here is wearing a .glb or .vrm avatar right now)" % style)


## What others should see: your emote if you chose one, else how you are moving.
func _motion_emote() -> int:
	if emote != 0:
		return emote
	if flying:
		return EMOTE_FLY
	if swimming:
		return EMOTE_SWIM
	return 0


func _kind_name(kind: int) -> String:
	for p in Objects.PIECES:
		if p[1] == kind:
			return p[0] if kind != Objects.PLANT else "plant"
	return "piece"


## G picks a piece up (it leaves the world until you put it down); H holds a copy.
func _hold(take: bool) -> void:
	aim = _raycast()
	if aim.get("obj") == null:
		_say("* look at a piece first")
		return
	held = aim.obj.duplicate()
	held.erase("_off")
	piece_rot = held.rot
	tool = Tool.BUILD
	if take:
		_send_obj_msg(Net.REMOVE, aim.chunk, aim.obj.id)


# ------------------------------------------------------------------ water

var water_mat: ShaderMaterial


func _flood(c: Dictionary) -> void:
	var mesh := Terrain.build_water(c.h)
	if mesh == null:
		if c.water != null:
			c.water.queue_free()
			c.water = null
		return
	if c.water == null:
		c.water = MeshInstance3D.new()
		c.water.material_override = water_mat
		c.node.add_child(c.water)
	c.water.mesh = mesh


# ------------------------------------------------------- beeps and voices

var voice: Node
var voice_on := false
var talking := false
var voice_packets := 0            # received; shown by the test hook
var voice_peak := 0.0
var voice_test := false
var voice_test_phase := 0.0
var beep_cache := {}
var friends := {}                 # key fingerprint -> the name you know them by


## A computer's beep: a soft square wave played from where the computer is.
func _beep(c: Dictionary, o: Dictionary, hz: int, ms: int) -> void:
	var k := "%d_%d" % [hz, ms]
	if not beep_cache.has(k):
		if beep_cache.size() > 96:
			beep_cache.clear()
		var rate := 22050
		var n := maxi(int(rate * ms / 1000.0), 64)
		var out := PackedFloat32Array()
		out.resize(n)
		for i in n:
			var t := float(i) / rate
			var edge := minf(1.0, minf(i, n - i) / 120.0)  # no clicks at the ends
			out[i] = (0.6 * signf(sin(TAU * hz * t)) + 0.4 * sin(TAU * hz * t)) * 0.3 * edge
		beep_cache[k] = _wav(out, rate, false)
	var pl := AudioStreamPlayer3D.new()
	pl.stream = beep_cache[k]
	pl.unit_size = 10.0
	pl.max_distance = 90.0
	pl.position = Vector3(o.x, o.y + o.sy * 0.5, o.z)
	pl.finished.connect(pl.queue_free)
	c.node.add_child(pl)
	pl.play()
	beeps_heard += 1


var beeps_heard := 0


func _update_voice() -> void:
	talking = voice_on and not _ui_open() and _held("talk")
	var packets: Array[PackedByteArray] = voice.poll(talking)
	if voice_test:  # test hook: talk with a 440 Hz tone instead of a microphone
		talking = true
		for i in int(Voice.RATE * get_process_delta_time()):
			voice.pending.append(sin(voice_test_phase) * 0.5)
			voice_test_phase += TAU * 440.0 / Voice.RATE
		packets = voice.take_packets()
	for data in packets:
		var sp := net.begin(Net.VOICE)
		sp.put_u16(data.size())
		sp.put_data(data)
		net.finish(sp)


func _mark_friend(p: Dictionary) -> void:
	var label: Label3D = p.node.get_node("label")
	label.text = "* %s#%s" % [p.nick, p.tag]
	label.modulate = Color("ffe94a")


func _find_player(who: String) -> int:
	for id in players:
		if str(id) == who or players[id].nick.to_lower() == who.to_lower() or players[id].tag == who.trim_prefix("#"):
			return id
	return -1


# ---------------------------------------------------------- moving pieces

const MOVER_SPEED := 3.0  # metres per second


## Slide doors, sliders, lifts and pistons toward where their channel puts
## them. A lift carries you (you stand on it); a slider or piston shoves you.
func _update_movers(delta: float) -> void:
	for k in chunks:
		var c: Dictionary = chunks[k]
		if c.get("mover_list") == null or c.mover_list.is_empty():
			continue
		var off := Vector3((c.cx - cx) * Terrain.SIZE, 0, (c.cz - cz) * Terrain.SIZE)
		for entry in c.mover_list:
			var o: Dictionary = entry[0]
			var target := Objects.travel(o) if channels.get(int(o.ch), 0.0) != 0.0 else Vector3.ZERO
			var cur: Vector3 = o["_off"]
			if cur.is_equal_approx(target):
				continue
			var next := cur.move_toward(target, MOVER_SPEED * delta)
			o["_off"] = next
			(entry[1] as MeshInstance3D).position = next
			solids_dirty = true
			var step := next - cur
			if step.x != 0.0 or step.z != 0.0:  # pushed sideways: take the player along
				var b := Objects.bounds(o)
				b.position += off + next
				if _over(b, pos.x, pos.z, BODY) and pos.y < b.position.y + b.size.y and pos.y + 1.8 > b.position.y:
					pos.x += step.x
					pos.z += step.z


# ----------------------------------------------------------- third person

var third_person := false
var me_node: Node3D
var me_body: Node3D
var my_clip := ""                 # animation our own avatar is playing (shown by the test hook)
var me_built_for := -1            # avatar kind the body was built from


## In third person the camera sits behind you and you can see your own
## avatar (P switches). In first person your avatar is hidden.
# ---------- weather ----------
# The server sends one number: how hard it is working (0 calm, 1 tempest).
# Everything you see and hear of the weather is made from it here: wind,
# how often the lightning comes, clouds gathering, and rain in a storm.

var weather_target := 0.0   # what the server last said
var weather_now := 0.0      # eased towards it
var weather_on := true      # the "Clouds and rain" setting (wind and lightning follow the load regardless)
var weather_node: MeshInstance3D
var cloud_node: MeshInstance3D
var clouds: Array = []      # [offset from you (x, z), height, size, seed]
var rain: Array[Vector3] = []
var weather_drawn := [0, 0] # clouds, raindrops: for the test printout
const CLOUDS := 16
const CLOUD_SPAN := 460.0   # clouds live in a square this far each way from you
const RAIN_DROPS := 170
const RAIN_SPAN := 34.0
const WIND_DIR := Vector3(0.94, 0.0, 0.34)


## 1234567 -> "1,234,567"
static func _commas(n: int) -> String:
	var digits := str(absi(n))
	var out := ""
	while digits.length() > 3:
		out = "," + digits.right(3) + out
		digits = digits.left(digits.length() - 3)
	return ("-" if n < 0 else "") + digits + out


func weather_word() -> String:
	if weather_now < 0.2:
		return "calm"
	if weather_now < 0.45:
		return "breezy"
	if weather_now < 0.7:
		return "stormy"
	return "tempest"


func _update_weather(delta: float) -> void:
	weather_now = lerpf(weather_now, weather_target, clampf(delta * 0.5, 0.0, 1.0))
	if weather_node == null:
		weather_node = MeshInstance3D.new()
		weather_node.mesh = ImmediateMesh.new()
		weather_node.material_override = line_mat
		world.add_child(weather_node)
		# clouds are far away: they get a material that does not dim them for it
		cloud_node = MeshInstance3D.new()
		cloud_node.mesh = ImmediateMesh.new()
		cloud_node.material_override = _line_material(2000000.0, 2)
		_all(line_chains[-1], "fade_start", 400.0)
		_all(line_chains[-1], "fade_end", 620.0)
		_all(line_chains[-1], "thin_from", 900.0)
		world.add_child(cloud_node)
		var rng := RandomNumberGenerator.new()
		rng.seed = 77
		for i in CLOUDS:
			clouds.append([Vector2(rng.randf_range(-CLOUD_SPAN, CLOUD_SPAN), rng.randf_range(-CLOUD_SPAN, CLOUD_SPAN)),
				rng.randf_range(120.0, 190.0), rng.randf_range(45.0, 95.0), rng.randf() * 100.0])
		for i in RAIN_DROPS:
			rain.append(Vector3(rng.randf_range(-RAIN_SPAN, RAIN_SPAN), rng.randf_range(-16.0, 26.0), rng.randf_range(-RAIN_SPAN, RAIN_SPAN)))
	var im: ImmediateMesh = weather_node.mesh
	im.clear_surfaces()
	var cim: ImmediateMesh = cloud_node.mesh
	cim.clear_surfaces()
	weather_drawn = [0, 0]
	if not weather_on or not in_world or weather_now < 0.12:
		return
	var verts := PackedVector3Array()
	var cols := PackedColorArray()
	var eye := cam.position
	var t := Time.get_ticks_msec() / 1000.0
	# clouds: more of them, and darker and lower, as the weather builds
	var drift := WIND_DIR * (5.0 + 26.0 * weather_now) * delta
	var gathering := clampf((weather_now - 0.12) / 0.5, 0.0, 1.0)
	for i in clouds.size():
		var c: Array = clouds[i]
		var off: Vector2 = c[0] + Vector2(drift.x, drift.z)
		# we move, they stay put; and they come round again at the edge of their square
		off -= Vector2(fly_vel.x, fly_vel.z) * delta
		off.x = wrapf(off.x, -CLOUD_SPAN, CLOUD_SPAN)
		off.y = wrapf(off.y, -CLOUD_SPAN, CLOUD_SPAN)
		c[0] = off
		var appears := float(i) / clouds.size() * 0.85  # each cloud has its own moment to roll in
		var strength := clampf((gathering - appears) * 4.0, 0.0, 1.0)
		if strength <= 0.0:
			continue
		weather_drawn[0] += 1
		var edge := clampf((CLOUD_SPAN - maxf(absf(off.x), absf(off.y))) / 80.0, 0.0, 1.0)  # fade at the edge of the square
		var col := Color(0.5, 0.36, 0.85).lerp(Color(0.6, 0.66, 0.95), weather_now) * strength * edge * (0.45 + 0.4 * weather_now)
		var centre := Vector3(eye.x + off.x, c[1] - 40.0 * weather_now, eye.z + off.y)
		var size: float = c[2]
		var seed: float = c[3]
		for layer in 3:  # three ragged outlines, one over another
			var prev := Vector3.ZERO
			var first := Vector3.ZERO
			for k in 14:
				var a := TAU * k / 14.0
				var r := size * (0.62 + 0.38 * sin(a * 3.0 + seed + layer * 1.7 + t * 0.05) * sin(a * 2.0 + seed * 1.3)) * (1.0 - layer * 0.22)
				var p := centre + Vector3(cos(a) * r * 1.5 + layer * size * 0.1, layer * size * 0.11, sin(a) * r * 0.8)
				if k == 0:
					first = p
				else:
					verts.append(prev)
					verts.append(p)
					cols.append(col)
					cols.append(col)
				prev = p
			verts.append(prev)
			verts.append(first)
			cols.append(col)
			cols.append(col)
	if not verts.is_empty():
		cim.surface_begin(Mesh.PRIMITIVE_LINES)
		for i in verts.size():
			cim.surface_set_color(cols[i])
			cim.surface_add_vertex(verts[i])
		cim.surface_end()
	verts = PackedVector3Array()
	cols = PackedColorArray()
	# rain: only in a real storm
	var pouring := clampf((weather_now - 0.55) / 0.4, 0.0, 1.0)
	if pouring > 0.0:
		var fall := Vector3(WIND_DIR.x * 9.0, -46.0, WIND_DIR.z * 9.0)
		var streak := fall.normalized() * 1.3
		var drops := int(rain.size() * pouring)
		weather_drawn[1] = drops
		var rc := Color(0.45, 0.85, 1.0) * (0.35 + 0.3 * pouring)
		for i in drops:
			var p: Vector3 = rain[i] + (fall - fly_vel) * delta
			p.x = wrapf(p.x, -RAIN_SPAN, RAIN_SPAN)
			p.y = wrapf(p.y, -16.0, 26.0)
			p.z = wrapf(p.z, -RAIN_SPAN, RAIN_SPAN)
			rain[i] = p
			verts.append(eye + p)
			verts.append(eye + p + streak)
			cols.append(rc)
			cols.append(rc * 0.3)
	if verts.is_empty():
		return
	im.surface_begin(Mesh.PRIMITIVE_LINES)
	for i in verts.size():
		im.surface_set_color(cols[i])
		im.surface_add_vertex(verts[i])
	im.surface_end()


# ---------- landmarks ----------
# Relics the server scatters over the world. They are rare and unmarked:
# you have to come across one. Once found, it stands under a beam of light.

var landmarks: Array = []      # {cx, cz, at, kind, found, name}
var landmarks_dirty := false
var lm_node: MeshInstance3D
var lm_mat: ShaderMaterial
var lm_labels: Node3D
var lm_cx := 0
var lm_cz := 0
const LM_SEEN_FROM := 420.0    # metres: about as far as the land itself can be seen


func _update_landmarks() -> void:
	if lm_node == null:
		lm_node = MeshInstance3D.new()
		world.add_child(lm_node)
		lm_labels = Node3D.new()
		world.add_child(lm_labels)
		# its own line material: landmarks show from much further than terrain does
		lm_mat = _line_material(2000000.0, 2)
		_all(line_chains[-1], "fade_start", LM_SEEN_FROM * 0.55)
		_all(line_chains[-1], "fade_end", LM_SEEN_FROM)
		_all(line_chains[-1], "thin_from", 160.0)
	if landmarks_dirty or lm_cx != cx or lm_cz != cz:
		landmarks_dirty = false
		lm_cx = cx
		lm_cz = cz
		var verts := PackedVector3Array()
		var cols := PackedColorArray()
		for child in lm_labels.get_children():
			child.queue_free()
		for lm in landmarks:
			var base: Vector3 = lm.at + Vector3((lm.cx - cx) * Terrain.SIZE, 0, (lm.cz - cz) * Terrain.SIZE)
			if base.length() > LM_SEEN_FROM + 120.0:
				continue
			var built: Array = Landmarks.build(lm.kind, lm.name)
			var col: Color = Landmarks.COLOURS.get(lm.kind, Color.WHITE)
			for p in built[0]:
				verts.append(base + p)
				cols.append(col)
			var top: float = built[1]
			if lm.found:  # only a landmark you have found is marked: a beam, and its name
				verts.append(base + Vector3(0, top, 0))
				verts.append(base + Vector3(0, top + 260.0, 0))
				cols.append(Landmarks.BEAM_FOUND)
				cols.append(Landmarks.BEAM_FOUND * 0.25)
				var l := Label3D.new()
				l.text = lm.name
				l.font = mono
				l.billboard = BaseMaterial3D.BILLBOARD_ENABLED
				l.shaded = false
				l.pixel_size = 0.03
				l.modulate = col
				l.position = base + Vector3(0, top + 4.0, 0)
				lm_labels.add_child(l)
		if verts.is_empty():
			lm_node.mesh = null
		else:
			var mesh := ArrayMesh.new()
			var arr := []
			arr.resize(Mesh.ARRAY_MAX)
			arr[Mesh.ARRAY_VERTEX] = verts
			arr[Mesh.ARRAY_COLOR] = cols
			mesh.add_surface_from_arrays(Mesh.PRIMITIVE_LINES, arr)
			lm_node.mesh = mesh
			lm_node.set_surface_override_material(0, lm_mat)


# ---------- toasts ----------
# A card that slides in at the top of the screen for an achievement or a
# discovery, with a little fanfare.

var toasts: Array = []         # waiting: [kind, title, text]
var toast_panel: PanelContainer
var toast_caption: Label
var toast_title: Label
var toast_text: Label
var toast_left := 0.0
var toast_shown := 0           # for the test printout
var toast_sounds: Array[AudioStreamWAV] = []
var toast_player: AudioStreamPlayer
const TOAST_TIME := 7.0


static func _make_fanfare(notes: Array) -> AudioStreamWAV:
	var rate := 22050
	var out := PackedFloat32Array()
	for i in notes.size():
		var length := int(rate * (0.13 if i < notes.size() - 1 else 0.5))
		for k in length:
			var t := float(k) / rate
			var env := minf(1.0, t * 80.0) * exp(-t * (5.0 if i == notes.size() - 1 else 9.0))
			var f: float = notes[i]
			out.append((sin(TAU * f * t) * 0.5 + sin(TAU * f * 2.0 * t) * 0.18 + sin(TAU * f * 3.0 * t) * 0.08) * env * 0.6)
	return _wav(out, rate, false)


func _update_toasts(delta: float) -> void:
	if toast_panel == null:
		toast_panel = PanelContainer.new()
		toast_panel.theme = menus.look
		toast_panel.set_anchors_and_offsets_preset(Control.PRESET_CENTER_TOP)
		toast_panel.grow_horizontal = Control.GROW_DIRECTION_BOTH
		toast_panel.offset_top = 64
		toast_panel.custom_minimum_size = Vector2(520, 0)
		toast_panel.mouse_filter = Control.MOUSE_FILTER_IGNORE
		toast_panel.visible = false
		ui_layer.add_child(toast_panel)
		var box := VBoxContainer.new()
		box.mouse_filter = Control.MOUSE_FILTER_IGNORE
		toast_panel.add_child(box)
		toast_caption = Label.new()
		toast_caption.horizontal_alignment = HORIZONTAL_ALIGNMENT_CENTER
		toast_caption.add_theme_font_size_override("font_size", 12)
		box.add_child(toast_caption)
		toast_title = Label.new()
		toast_title.horizontal_alignment = HORIZONTAL_ALIGNMENT_CENTER
		toast_title.add_theme_font_size_override("font_size", 26)
		box.add_child(toast_title)
		toast_text = Label.new()
		toast_text.horizontal_alignment = HORIZONTAL_ALIGNMENT_CENTER
		toast_text.autowrap_mode = TextServer.AUTOWRAP_WORD_SMART
		toast_text.custom_minimum_size = Vector2(500, 0)
		toast_text.modulate = Color(1, 1, 1, 0.8)
		box.add_child(toast_text)
		toast_player = AudioStreamPlayer.new()
		toast_player.volume_db = -8.0
		add_child(toast_player)
		toast_sounds = [_make_fanfare([523.25, 659.25, 783.99, 1046.5]),  # achievement: a rising chord
			_make_fanfare([392.0, 587.33, 880.0]),                         # discovery: an open fifth and up
			_make_fanfare([440.0, 349.23]),                                # notice: two notes down
			_make_fanfare([659.25, 880.0]),                                # mail: two notes up
			_make_fanfare([880.0, 880.0, 1174.66])]                        # a request for money: a till
	if toast_left > 0.0:
		toast_left -= delta
		# ease in, hold, fade out
		toast_panel.modulate.a = clampf(minf((TOAST_TIME - toast_left) * 4.0, toast_left * 1.5), 0.0, 1.0)
		if toast_left <= 0.0:
			toast_panel.visible = false
		return
	if toasts.is_empty() or not in_world:
		return
	var next: Array = toasts.pop_front()
	var kind: int = clampi(next[0], 0, 4)
	toast_caption.text = ["A C H I E V E M E N T", "D I S C O V E R E D", "T H E   L O N G   W A Y", "M A I L", "P A Y ?"][kind]
	toast_caption.modulate = [Color("ffe94a"), Color("00e5ff"), Color("ff2e97"), Color("4dff88"), Color("ffb000")][kind]
	toast_title.text = next[1]
	toast_title.modulate = [Color("ffe94a"), Color("00e5ff"), Color("f4f4ff"), Color("4dff88"), Color("ffb000")][kind]
	toast_text.text = next[2]
	toast_panel.modulate.a = 0.0
	toast_panel.visible = true
	toast_panel.reset_size()
	toast_left = TOAST_TIME
	toast_shown += 1
	toast_player.stream = toast_sounds[kind]
	toast_player.play()


# ---------- wildlife ----------
# The server moves the animals and tells us where they are five times a
# second; in between we glide each one towards its latest place.

var wild := {}            # "chunk x,chunk z,number" -> animal
var wild_node: MeshInstance3D
var wild_counts := [0, 0, 0, 0]  # by kind, for the test printout
const WILD_GLIDE := 0.22  # seconds to reach the latest reported place


func _wild_local(a: Dictionary, now: int) -> Vector3:
	return (a.from as Vector3).lerp(a.to, clampf((now - a.t) / 1000.0 / WILD_GLIDE, 0.0, 1.0))


## Where an animal is in the scene right now.
func _wild_pos(a: Dictionary, now: int) -> Vector3:
	return _wild_local(a, now) + Vector3((a.cx - cx) * Terrain.SIZE, 0, (a.cz - cz) * Terrain.SIZE)


func _update_wild(_delta: float) -> void:
	if wild_node == null:
		wild_node = MeshInstance3D.new()
		wild_node.mesh = ImmediateMesh.new()
		wild_node.material_override = line_mat
		world.add_child(wild_node)
	var im: ImmediateMesh = wild_node.mesh
	im.clear_surfaces()
	var now := Time.get_ticks_msec()
	var t := now / 1000.0
	var verts := PackedVector3Array()
	var cols := PackedColorArray()
	wild_counts = [0, 0, 0, 0]
	for id in wild.keys():
		var a: Dictionary = wild[id]
		if now - a.seen > 1200:  # the server stopped mentioning it: it is out of range
			wild.erase(id)
			continue
		wild_counts[a.kind] += 1
		var at := _wild_pos(a, now)
		if at.distance_to(cam.position) > 220.0:
			continue
		Creatures.add(verts, cols, a.kind, at, a.heading, a.state, t, a.seed)
	if verts.is_empty():
		return
	im.surface_begin(Mesh.PRIMITIVE_LINES)
	for i in verts.size():
		im.surface_set_color(cols[i])
		im.surface_add_vertex(verts[i])
	im.surface_end()


# ---------- flight effects ----------
# Flying fast pulls streaks of light past you, widens the view a little, and
# leaves a pair of fading vector trails behind everyone who is flying.

var flyfx_on := true
var tube_on := true   # darkened screen corners
var smooth_on := true # anti-aliased lines (4x MSAA)
var tube: ColorRect
var haze: MeshInstance3D
var fly_node: MeshInstance3D
var fly_streaks: Array[Vector3] = []   # offsets from the camera, in world axes
var fly_last := Vector3.ZERO            # where we were last frame, to measure real speed
var fly_last_chunk := Vector2i.ZERO
var fly_vel := Vector3.ZERO
var fly_amount := 0.0                   # 0 = standing still, 1 = full boost
var fly_trails := {}                    # player id (0 = you) -> [[chunk x, chunk z, left tip, right tip, age], ...]
const FLY_STREAKS := 46
const FLY_REACH := 22.0                 # how far from you streaks appear
const FLY_TRAIL_LIFE := 1.1            # seconds a trail takes to fade
const FLY_TRAIL_STEP := 1.5            # metres between trail points
const FLY_FOV := 80.0
const FLY_FOV_BOOST := 12.0


func _fly_spawn(dir: Vector3, anywhere: bool) -> Vector3:
	var v := Vector3(randf_range(-1, 1), randf_range(-1, 1), randf_range(-1, 1))
	if v.length() < 0.05:
		v = Vector3.UP
	v = v.normalized()
	if not anywhere:  # ahead of you, off to the sides rather than dead centre
		v = (v + dir * 1.2).normalized()
		return v * FLY_REACH * randf_range(0.75, 1.0)
	return v * FLY_REACH * randf_range(0.25, 1.0)


func _fly_trail_add(id: int, at: Vector3, vel: Vector3, delta: float, live: bool) -> void:
	var trail: Array = fly_trails.get(id, [])
	for pt in trail:
		pt[4] += delta
	while not trail.is_empty() and trail[0][4] > FLY_TRAIL_LIFE:
		trail.pop_front()
	if live and vel.length() > 5.0:
		var side := vel.cross(Vector3.UP)
		side = (side.normalized() if side.length() > 0.01 else Vector3.RIGHT) * 0.45
		var mid := at + Vector3(0, 0.9, 0)
		var far_enough := true
		if not trail.is_empty():
			var last: Array = trail[-1]
			var last_mid: Vector3 = (last[2] + last[3]) * 0.5 + Vector3((last[0] - cx) * Terrain.SIZE, 0, (last[1] - cz) * Terrain.SIZE)
			far_enough = last_mid.distance_to(mid) >= FLY_TRAIL_STEP
		if far_enough:
			trail.append([cx, cz, mid - side, mid + side, 0.0])
			if trail.size() > 64:
				trail.pop_front()
	if trail.is_empty():
		fly_trails.erase(id)
	else:
		fly_trails[id] = trail


func _update_flight(delta: float) -> void:
	if fly_node == null:
		fly_node = MeshInstance3D.new()
		fly_node.mesh = ImmediateMesh.new()
		fly_node.material_override = line_mat
		world.add_child(fly_node)
		for i in FLY_STREAKS:
			fly_streaks.append(_fly_spawn(Vector3.FORWARD, true))
	# our real velocity, measured across chunk changes
	var moved := pos - fly_last + Vector3((cx - fly_last_chunk.x) * Terrain.SIZE, 0, (cz - fly_last_chunk.y) * Terrain.SIZE)
	fly_last = pos
	fly_last_chunk = Vector2i(cx, cz)
	if delta > 0.0 and moved.length() < 200.0:  # (a teleport is not flying)
		fly_vel = fly_vel.lerp(moved / delta, clampf(delta * 10.0, 0.0, 1.0))
	else:
		fly_vel = Vector3.ZERO
	var speed := fly_vel.length()
	var want := smoothstep(FLY * 0.35, FLY * 3.0, speed) if (flying and flyfx_on) else 0.0
	fly_amount = lerpf(fly_amount, want, clampf(delta * 4.0, 0.0, 1.0))
	cam.fov = FLY_FOV + FLY_FOV_BOOST * fly_amount

	var im: ImmediateMesh = fly_node.mesh
	im.clear_surfaces()
	if not flyfx_on:
		fly_trails.clear()
		return
	# trails: ours, and everyone else who is flying
	_fly_trail_add(0, pos, fly_vel, delta, flying)
	for id in players:
		var p: Dictionary = players[id]
		if p.get("node") != null:
			_fly_trail_add(id, (p.node as Node3D).position, p.get("vel", Vector3.ZERO), delta, p.get("emote", 0) == EMOTE_FLY)
	for id in fly_trails.keys():
		if id != 0 and not players.has(id):
			fly_trails.erase(id)

	var verts := PackedVector3Array()
	var cols := PackedColorArray()
	for id in fly_trails:
		var trail: Array = fly_trails[id]
		var tint: Color = Color("00e5ff") if id == 0 else Color.from_hsv(fmod(id * 0.381966, 1.0), 0.8, 1.0)
		for i in range(1, trail.size()):
			var a: Array = trail[i - 1]
			var b: Array = trail[i]
			var off_a := Vector3((a[0] - cx) * Terrain.SIZE, 0, (a[1] - cz) * Terrain.SIZE)
			var off_b := Vector3((b[0] - cx) * Terrain.SIZE, 0, (b[1] - cz) * Terrain.SIZE)
			var ca: Color = tint * (1.0 - float(a[4]) / FLY_TRAIL_LIFE)
			var cb: Color = tint * (1.0 - float(b[4]) / FLY_TRAIL_LIFE)
			for tip in [2, 3]:
				verts.append(a[tip] + off_a)
				verts.append(b[tip] + off_b)
				cols.append(ca)
				cols.append(cb)
	# streaks: points of light that hang in the air while you rush past them
	if fly_amount > 0.02 and speed > 1.0:
		var dir := fly_vel / speed
		var eye := cam.position
		var length := lerpf(0.5, 7.0, fly_amount)
		for i in fly_streaks.size():
			var o: Vector3 = fly_streaks[i] - fly_vel * delta
			if o.length() > FLY_REACH or o.dot(dir) < -FLY_REACH * 0.4:
				o = _fly_spawn(dir, false)
			fly_streaks[i] = o
			var near_fade := clampf((o.length() - 2.0) / 4.0, 0.0, 1.0)  # nothing right in your face
			var c := (Color("00e5ff") if i % 3 != 0 else Color("ff2e97")) * fly_amount * near_fade
			verts.append(eye + o)
			verts.append(eye + o + dir * length)
			cols.append(c)
			cols.append(c * 0.15)
	fly_streak_count = 0 if fly_amount <= 0.02 else fly_streaks.size()
	if verts.is_empty():
		return
	im.surface_begin(Mesh.PRIMITIVE_LINES)
	for i in verts.size():
		im.surface_set_color(cols[i])
		im.surface_add_vertex(verts[i])
	im.surface_end()


var fly_streak_count := 0  # for the test printout


func _update_self() -> void:
	if me_node == null:
		me_node = _make_avatar_root(my_nick, my_tag, my_id)
	if me_built_for != my_avatar_kind:  # avatar changed: rebuild our own copy
		me_built_for = my_avatar_kind
		if me_body != null:
			me_body.queue_free()
			me_body = null
		if my_avatar_kind != 0:
			me_body = Avatar.build(my_avatar_kind, my_avatar, Color("7ef9ff"), holo_avatars)
			if me_body != null:
				me_node.add_child(me_body)
		me_node.get_node("marker").visible = me_body == null
	me_node.visible = third_person
	if not third_person:
		return
	var my_vel := (pos - me_node.position) / maxf(get_process_delta_time(), 0.001)
	if my_vel.length() > 400.0:  # a teleport, not movement
		my_vel = Vector3.ZERO
	me_node.position = pos
	me_node.rotation.y = yaw
	if me_body != null:
		Avatar.set_holo(me_body, holo_avatars)
	my_clip = _pose(me_node, me_body, _motion_emote(), my_vel)
	var back := cam.global_transform.basis.z  # the camera looks along -z, so +z is behind
	cam.position = pos + Vector3(0, EYE + 0.4, 0) + back * 4.5


# -------------------------------------------------------------------- map

class MapView extends Control:
	var main: Node

	func _draw() -> void:
		main._draw_map(self)


var map_view: MapView
var map_gates: Array = []         # [name, chunk x, chunk z] for every gate on the server
var map_marks: Array = []         # [kind, chunk x, chunk z, x, z, label] from the server: plots, landmarks, jobs, friends
var map_zoom := 0.0               # pixels per chunk; 0 = fit what is loaded
var seen := {}                    # chunk key -> [chunk x, chunk z, height in the middle]: ground you have seen on this server
var seen_shops := {}              # "cx,cz,id" -> [chunk x, chunk z, x, z, label]: tills and vendors you have passed
var seen_dirty := false
var seen_file := ""
var seen_tick := 0.0

const DIRS := ["N", "NE", "E", "SE", "S", "SW", "W", "NW"]
const SEEN_MAX := 30000
const MARK_LOOK := [  # colour and letter for each kind of marker
	["ffffff", "S"], ["5dff8f", "P"], ["a7ffbf", "p"], ["ffd75f", "L"], ["ff9f1c", "J"], ["7ef9ff", "F"], ["ff7ad9", "T"], ["ff9f1c", "j"]]


func _toggle_map() -> void:
	map_view.visible = not map_view.visible
	if map_view.visible:
		net.finish(net.begin(Net.MAP_REQ))  # ask for the full gate list
		net.finish(net.begin(Net.MARKS_ASK))  # and for plots, landmarks, jobs and friends
		_note_shops()
	else:
		_map_save()


## Remember the ground of a chunk that has just been drawn.
func _seen_note(k: String, ccx: int, ccz: int, h) -> void:
	var mid: int = h[16 * Terrain.VERTS + 16]
	if seen.has(k) and seen[k][2] == mid:
		return
	seen[k] = [ccx, ccz, mid]
	seen_dirty = true
	if seen.size() > SEEN_MAX:  # the oldest memories go first
		var drop := seen.size() - SEEN_MAX + 500
		for old in seen.keys().slice(0, drop):
			seen.erase(old)


## Note the tills and vendors in the chunks around, and forget ones that are gone.
func _note_shops() -> void:
	for sk in seen_shops.keys():
		var sh: Array = seen_shops[sk]
		if chunks.has(key(sh[0], sh[1])):
			seen_shops.erase(sk)
	for k in chunks:
		var ch: Dictionary = chunks[k]
		for id in ch.objs:
			var o: Dictionary = ch.objs[id]
			var label := ""
			if o.kind == Objects.TILL and String(o.text).strip_edges() != "":
				var spec := Objects.till_spec(o.text)
				label = ("%s: %s" % [spec.label if spec.label != "" else "till", _commas(spec.price)])
			elif o.kind == Objects.VENDOR and String(o.text).strip_edges() != "":
				var vend := Objects.vend_spec(o.text)
				label = "%s: %s" % [vend.label, _commas(vend.price)]
			if label != "" and seen_shops.size() < 500:
				seen_shops["%d,%d,%d" % [ch.cx, ch.cz, id]] = [ch.cx, ch.cz, float(o.x), float(o.z), label]
				seen_dirty = true


func _exit_tree() -> void:
	_map_save()


## Each server's map is kept in its own file, named after its address.
func _map_load(address: String) -> void:
	seen.clear()
	seen_shops.clear()
	map_marks.clear()
	seen_dirty = false
	var safe := ""
	for ch in address.to_lower():
		safe += ch if (ch >= "a" and ch <= "z") or (ch >= "0" and ch <= "9") or ch == "." or ch == "-" else "_"
	DirAccess.make_dir_recursive_absolute("user://maps")
	seen_file = "user://maps/%s.map" % safe
	var f := FileAccess.open(seen_file, FileAccess.READ)
	if f == null:
		return
	var data = f.get_var()  # plain data only: no objects are decoded
	if typeof(data) != TYPE_DICTIONARY or typeof(data.get("seen")) != TYPE_ARRAY or typeof(data.get("shops", [])) != TYPE_ARRAY:
		return
	for e in data.seen:
		if typeof(e) == TYPE_ARRAY and e.size() == 3 and typeof(e[0]) == TYPE_INT and typeof(e[1]) == TYPE_INT and typeof(e[2]) == TYPE_INT and seen.size() < SEEN_MAX:
			seen[key(e[0], e[1])] = e
	for e in data.get("shops", []):
		if typeof(e) == TYPE_ARRAY and e.size() == 5 and typeof(e[0]) == TYPE_INT and typeof(e[1]) == TYPE_INT and typeof(e[4]) == TYPE_STRING and seen_shops.size() < 500:
			seen_shops["%d,%d,%d" % [e[0], e[1], seen_shops.size()]] = [e[0], e[1], float(e[2]), float(e[3]), e[4].substr(0, 80)]


func _map_save() -> void:
	if not seen_dirty or seen_file == "":
		return
	var f := FileAccess.open(seen_file, FileAccess.WRITE)
	if f == null:
		return
	f.store_var({"v": 1, "seen": seen.values(), "shops": seen_shops.values()})
	seen_dirty = false


## Writes a label on the map, moved down a line at a time until it is clear of the labels already there.
func _map_label(c: Control, used: Array, at: Vector2, text: String, font_size: int, colour: Color) -> void:
	var box := Rect2(at + Vector2(0, -font_size), Vector2(mono.get_string_size(text, HORIZONTAL_ALIGNMENT_LEFT, -1, font_size).x, font_size + 2))
	for tries in 10:
		var clash := false
		for u: Rect2 in used:
			if u.intersects(box):
				clash = true
				break
		if not clash:
			break
		box.position.y += font_size + 3
	used.append(box)
	c.draw_string(mono, box.position + Vector2(0, font_size), text, HORIZONTAL_ALIGNMENT_LEFT, -1, font_size, colour)


## Where a spot in the world lands on the map, in pixels.
func _map_px(here: Vector2, cell: float, mcx: int, mcz: int, mx: float, mz: float) -> Vector2:
	return here + (Vector2(float(mcx - cx), float(mcz - cz)) + Vector2(mx, mz) / Terrain.SIZE) * cell


## Top-down map. North is up and you are in the middle. The ground you have
## seen on this server is remembered and drawn dimmer than what is loaded
## now; - and = zoom. Plots, landmarks you found, open jobs, friends and your
## party come from the server; anything off the edge is listed with its
## distance and direction.
func _draw_map(c: Control) -> void:
	var size := c.size
	var fit := minf(size.x, size.y) / (view_radius * 2 + 3.0)
	var cell := map_zoom if map_zoom > 0.0 else fit
	var mid := size * 0.5
	var here := mid - Vector2(pos.x, pos.z) / Terrain.SIZE * cell  # corner of our chunk
	c.draw_rect(Rect2(Vector2.ZERO, size), Color(0, 0, 0, 0.88))
	var used: Array = []  # where labels already are, so that they do not pile up
	var span_x := int(size.x / cell / 2.0) + 2
	var span_z := int(size.y / cell / 2.0) + 2
	for k in seen:  # remembered ground
		if chunks.has(k):
			continue
		var e: Array = seen[k]
		var dx: int = e[0] - cx
		var dz: int = e[1] - cz
		if absi(dx) > span_x or absi(dz) > span_z:
			continue
		var col := Terrain.color_for(e[2])
		var corner := here + Vector2(dx, dz) * cell
		c.draw_rect(Rect2(corner, Vector2(cell, cell)), Color(col.r, col.g, col.b, 0.13))
		if cell >= 8.0:
			c.draw_rect(Rect2(corner, Vector2(cell, cell)), Color(col.r, col.g, col.b, 0.25), false, 1.0)
	for k in chunks:
		var ch: Dictionary = chunks[k]
		if absi(ch.cx - cx) > span_x or absi(ch.cz - cz) > span_z:
			continue
		var corner := here + Vector2(ch.cx - cx, ch.cz - cz) * cell
		var col := Terrain.color_for(ch.h[16 * Terrain.VERTS + 16])
		c.draw_rect(Rect2(corner, Vector2(cell, cell)), Color(col.r, col.g, col.b, 0.22))
		if cell >= 5.0:
			c.draw_rect(Rect2(corner, Vector2(cell, cell)), Color(col.r, col.g, col.b, 0.6), false, 1.0)
		if cell < 10.0:
			continue  # too small to show pieces
		for id in ch.objs:
			var o: Dictionary = ch.objs[id]
			var p := corner + Vector2(o.x, o.z) / Terrain.SIZE * cell
			var oc: Color = Objects.PALETTE[int(o.color) % Objects.PALETTE.size()]
			if o.kind == Objects.GATE:
				c.draw_polyline(PackedVector2Array([p + Vector2(0, -6), p + Vector2(6, 0), p + Vector2(0, 6),
					p + Vector2(-6, 0), p + Vector2(0, -6)]), oc, 2.0)
				_map_label(c, used, p + Vector2(9, 4), String(o.text).get_slice(">", 0), 12, oc)
			elif o.kind != Objects.PLANT:  # footprint, to scale
				var hs := Objects.half(o) / Terrain.SIZE * cell
				hs = Vector2(maxf(hs.x, 1.5), maxf(hs.y, 1.5))
				c.draw_rect(Rect2(p - hs, hs * 2.0), oc, false, 1.0)
	# shops: tills and vendors you have passed
	var inside := Rect2(Vector2(8, 8), size - Vector2(16, 16))
	for sk in seen_shops:
		var sh: Array = seen_shops[sk]
		var p := _map_px(here, cell, sh[0], sh[1], sh[2], sh[3])
		if inside.has_point(p):
			c.draw_rect(Rect2(p - Vector2(4, 4), Vector2(8, 8)), Color("5dff8f"), false, 2.0)
			if cell >= 10.0:
				_map_label(c, used, p + Vector2(8, 4), sh[4], 11, Color("5dff8f"))
	# the server's markers; the ones off the edge go in the list
	var far: Array = []  # [metres, text, colour]
	for m in map_marks:
		var look: Array = MARK_LOOK[clampi(m[0], 0, MARK_LOOK.size() - 1)]
		var colour := Color(look[0])
		var p := _map_px(here, cell, m[1], m[2], m[3], m[4])
		if inside.has_point(p):
			c.draw_circle(p, 7.0, Color(colour.r, colour.g, colour.b, 0.25))
			c.draw_arc(p, 7.0, 0, TAU, 16, colour, 1.5)
			c.draw_string(mono, p + Vector2(-3.5, 4), look[1], HORIZONTAL_ALIGNMENT_LEFT, -1, 11, colour)
			_map_label(c, used, p + Vector2(11, 4), String(m[5]).substr(0, 60), 12, colour)
		else:
			var d := (Vector2(float(m[1] - cx), float(m[2] - cz)) + (Vector2(m[3], m[4]) - Vector2(pos.x, pos.z)) / Terrain.SIZE) * Terrain.SIZE
			far.append([d.length(), "%s  %s  %s %s" % [look[1], String(m[5]).substr(0, 34), _nice_distance(d.length()),
				DIRS[posmod(int(round(atan2(d.x, -d.y) / (TAU / 8.0))), 8)]], colour])
	for g in map_gates:
		var d := Vector2(float(g[1] - cx), float(g[2] - cz)) * Terrain.SIZE
		if absf(d.x) > span_x * Terrain.SIZE or absf(d.y) > span_z * Terrain.SIZE or not chunks.has(key(g[1], g[2])):
			far.append([d.length(), "G  %s  %s %s" % [g[0], _nice_distance(d.length()),
				DIRS[posmod(int(round(atan2(d.x, -d.y) / (TAU / 8.0))), 8)]], Color("ffd0ec")])
	var now := Time.get_ticks_msec()
	for id in players:
		var pl: Dictionary = players[id]
		if now - pl.seen > 3000:
			continue
		var p := here + (Vector2(pl.cx - cx, pl.cz - cz) + Vector2(pl.pos.x, pl.pos.z) / Terrain.SIZE) * cell
		c.draw_circle(p, 4.0, Color("ffe94a"))
		_map_label(c, used, p + Vector2(7, 4), "%s#%s" % [pl.nick, pl.tag], 12, Color("ffe94a"))
	# you: an arrow pointing the way you face
	var fwd := Vector2(-sin(yaw), -cos(yaw))
	var side := Vector2(-fwd.y, fwd.x)
	c.draw_colored_polygon(PackedVector2Array([mid + fwd * 12, mid - fwd * 7 + side * 7, mid - fwd * 7 - side * 7]), Color.WHITE)
	c.draw_string(mono, Vector2(16, 28), "MAP   north is up   M closes   - and = zoom   0 fits", HORIZONTAL_ALIGNMENT_LEFT, -1, 16, Color("7ef9ff"))
	c.draw_string(mono, Vector2(16, 48), "you: chunk %d, %d      one square is %d m      %d squares remembered" % [cx, cz, int(Terrain.SIZE), seen.size()],
		HORIZONTAL_ALIGNMENT_LEFT, -1, 13, Color("7ef9ff"))
	c.draw_string(mono, Vector2(16, size.y - 14), "S spawn   P your plot   p plot you can build in   L landmark   J job   j your job   F friend   T party   G gate   square: shop",
		HORIZONTAL_ALIGNMENT_LEFT, -1, 12, Color("6f7a99"))
	far.sort_custom(func(a, b): return a[0] < b[0])
	var y := 78.0
	if not far.is_empty():
		c.draw_string(mono, Vector2(16, y), "OFF THE MAP, NEAREST FIRST", HORIZONTAL_ALIGNMENT_LEFT, -1, 13, Color("ff2e97"))
	for f in far:
		y += 17.0
		if y > size.y - 40.0:
			break
		c.draw_string(mono, Vector2(16, y), f[1], HORIZONTAL_ALIGNMENT_LEFT, -1, 12, f[2])


## - and = zoom the map; 0 goes back to fitting what is loaded.
func _map_key(code: int) -> bool:
	var fit := minf(map_view.size.x, map_view.size.y) / (view_radius * 2 + 3.0)
	var now := map_zoom if map_zoom > 0.0 else fit
	match code:
		KEY_MINUS, KEY_KP_SUBTRACT:
			map_zoom = maxf(now / 1.5, 1.5)
		KEY_EQUAL, KEY_PLUS, KEY_KP_ADD:
			map_zoom = minf(now * 1.5, 96.0)
		KEY_0, KEY_KP_0:
			map_zoom = 0.0
		_:
			return false
	return true


# ---------------------------------------------------------- guided start

var tut_step := -1          # -1: not showing
var tut_done := false       # finished or switched off, remembered in settings
var tut_box: PanelContainer
var tut_label: Label
var tut_from := Vector3.ZERO
var tut_flash := 0.0

const TUT_STEPS := [  # [what to do (with %s for keys), how it is noticed]
	["Move the mouse to look around.\nWalk with %s %s %s %s.", "walk"],
	["Press %s to fly, then hold %s to rise.\n%s again lands you.", "fly"],
	["Press 7 for the build tool and %s to\nchoose a piece. Click to place it.", "place"],
	["Place a switch and a door. Press 8 for\nthe wire tool, then click one and the other.", "wire"],
	["Press 1 to put the tools away, look at\nthe switch and press %s.", "use"],
	["Place a computer and press %s on it.\nPick one from Examples, then press Run.", "run"],
	["Press %s for the map: it remembers\nwhere you have been.", "map"],
]


func _tut_keys(step: int) -> Array:
	var name := func(act: String) -> String: return Menus.key_name(int(binds.get(act, 0)))
	match step:
		0: return [name.call("forward"), name.call("left"), name.call("back"), name.call("right")]
		1: return [name.call("fly"), name.call("jump"), name.call("fly")]
		2: return [name.call("picker")]
		4, 5: return [name.call("use")]
		6: return [name.call("map")]
	return []


func _tut_show() -> void:
	if tut_box == null:
		return
	tut_box.visible = tut_step >= 0 and in_world
	if tut_step < 0:
		return
	if tut_step >= TUT_STEPS.size():
		tut_label.text = "That is the start.\n/help lists the rest: money, jobs,\nshops, friends, radios.   /tutorial shows this again."
		return
	tut_label.text = "GETTING STARTED  %d of %d\n%s\n/tutorial off hides this" % [tut_step + 1, TUT_STEPS.size(), TUT_STEPS[tut_step][0] % _tut_keys(tut_step)]


## Something happened that a step may be waiting for.
func _tut_note(what: String) -> void:
	if tut_step < 0 or tut_step >= TUT_STEPS.size() or TUT_STEPS[tut_step][1] != what:
		return
	tut_step += 1
	tut_flash = 1.0
	if tut_step >= TUT_STEPS.size():
		tut_done = true
		_save_settings()
		get_tree().create_timer(12.0).timeout.connect(func():
			if tut_step >= TUT_STEPS.size():
				tut_step = -1
				_tut_show())
	_tut_show()


func _tut_sent(type: int) -> void:
	match type:
		Net.PLACE: _tut_note("place")
		Net.WIRE: _tut_note("wire")
		Net.USE: _tut_note("use")
		Net.SET_TEXT: _tut_note("run")


func _tut_tick(delta: float) -> void:
	if tut_step < 0 or tut_box == null:
		return
	if tut_flash > 0.0:
		tut_flash = maxf(tut_flash - delta, 0.0)
		tut_box.modulate = Color(1, 1, 1).lerp(Color(0.6, 1.0, 0.7), tut_flash)
	if tut_step == 0 and Vector2(pos.x - tut_from.x, pos.z - tut_from.z).length() > 5.0:
		_tut_note("walk")
	elif tut_step == 1 and flying and pos.y > _ground_at(pos.x, pos.z) + 3.0:
		_tut_note("fly")
	elif tut_step == 6 and map_view.visible:
		_tut_note("map")


func _tutorial_command(arg: String) -> void:
	if arg == "off" or arg == "hide" or arg == "stop":
		tut_step = -1
		tut_done = true
		_save_settings()
		_say("* guided start hidden.   /tutorial shows it again")
	else:
		tut_step = 0
		tut_from = pos
		_say("* guided start: follow the box on the right.   /tutorial off hides it")
	_tut_show()


static func _nice_distance(m: float) -> String:
	if m < 1000.0:
		return "%d m" % int(m)
	if m < 1e6:
		return "%.1f km" % (m / 1000.0)
	return "%.3g km" % (m / 1000.0)


# ---------------------------------------------------------------- compass

const COMPASS_RING := "N . . . . . NE. . . . . E . . . . . SE. . . . . S . . . . . SW. . . . . W . . . . . NW. . . . . "

## A strip across the top that slides as you turn. North is -z; with no sun
## in the sky this is how you keep your bearings.
func _update_compass() -> void:
	var n := COMPASS_RING.length()
	var heading := fposmod(-yaw, TAU) / TAU  # 0 = north, 0.25 = east
	var centre := int(round(heading * n))
	var strip := ""
	for i in range(-18, 19):
		strip += COMPASS_RING[posmod(centre + i, n)]
	compass.text = strip + "\n" + " ".repeat(18) + "^"


# ----------------------------------------------------------------- sounds

## Every sound is synthesised at startup; the game ships no audio files.
var steps_player: AudioStreamPlayer
var ambient: AudioStreamPlayer
var step_sounds: Array[AudioStreamWAV] = []
var steps_on := true
var ambient_on := true
var step_timer := 0.0
var last_step_pos := Vector3.ZERO


static func _wav(samples: PackedFloat32Array, rate: int, looped: bool) -> AudioStreamWAV:
	var data := PackedByteArray()
	data.resize(samples.size() * 2)
	for i in samples.size():
		data.encode_s16(i * 2, int(clampf(samples[i], -1.0, 1.0) * 32000.0))
	var wav := AudioStreamWAV.new()
	wav.format = AudioStreamWAV.FORMAT_16_BITS
	wav.mix_rate = rate
	wav.data = data
	if looped:
		wav.loop_mode = AudioStreamWAV.LOOP_FORWARD
		wav.loop_end = samples.size()
	return wav


## A short soft thud with a little electronic blip on top.
static func _make_step(rng: RandomNumberGenerator) -> AudioStreamWAV:
	var rate := 22050
	var n := int(rate * 0.13)
	var out := PackedFloat32Array()
	out.resize(n)
	var low := 0.0
	var tone := rng.randf_range(150.0, 210.0)
	for i in n:
		var t := float(i) / rate
		low += ((rng.randf() * 2.0 - 1.0) - low) * 0.12
		out[i] = low * 1.6 * exp(-t * 38.0) + sin(TAU * tone * t * (1.0 - t * 2.5)) * 0.35 * exp(-t * 30.0)
	return _wav(out, rate, false)


## A slow synth drone with wind over it, built to loop without a seam.
static func _make_ambient(rng: RandomNumberGenerator) -> AudioStreamWAV:
	var rate := 22050
	var secs := 12
	var n := rate * secs
	var out := PackedFloat32Array()
	out.resize(n)
	var low := 0.0
	var low2 := 0.0
	# every sine completes a whole number of cycles in the loop, so it joins up
	var notes := [55.0, 82.5, 110.0, 165.0]
	for i in n:
		var t := float(i) / rate
		var v := 0.0
		for k in notes.size():
			var f: float = round(notes[k] * secs) / secs
			var swell := 0.5 + 0.5 * sin(TAU * (k + 1) * t / secs + k)
			v += sin(TAU * f * t) * swell * (0.22 if k < 2 else 0.1)
		low += ((rng.randf() * 2.0 - 1.0) - low) * 0.05
		low2 += (low - low2) * 0.05
		v += low2 * 9.0 * (0.5 + 0.5 * sin(TAU * 2.0 * t / secs))  # wind gusts
		out[i] = v * 0.5
	var fade := rate / 2  # blend the tail of the noise into the head
	for i in fade:
		var w := float(i) / fade
		out[i] = out[i] * w + out[n - fade + i] * (1.0 - w)
	out.resize(n - fade)
	return _wav(out, rate, true)


func _build_sounds() -> void:
	var rng := RandomNumberGenerator.new()
	rng.seed = 1987
	steps_player = AudioStreamPlayer.new()
	steps_player.max_polyphony = 2
	steps_player.volume_db = -10.0
	add_child(steps_player)
	for i in 4:
		step_sounds.append(_make_step(rng))
	ambient = AudioStreamPlayer.new()
	ambient.stream = _make_ambient(rng)
	ambient.volume_db = -16.0
	add_child(ambient)
	# the sounds of where you are: wind up high, water at the shore, animals
	wind = AudioStreamPlayer.new()
	wind.stream = _make_wind(rng)
	wind.volume_db = -60.0
	add_child(wind)
	shore = AudioStreamPlayer.new()
	shore.stream = _make_shore(rng)
	shore.volume_db = -60.0
	add_child(shore)
	for i in 4:
		chirp_sounds.append(_make_chirp(rng))
	chitter_sound = _make_chitter(rng)
	plop_sound = _make_plop(rng)
	animal_voice = AudioStreamPlayer3D.new()
	animal_voice.max_distance = 110.0
	animal_voice.unit_size = 14.0
	animal_voice.max_polyphony = 3
	animal_voice.volume_db = -4.0
	add_child(animal_voice)


var nature_on := true
var wind: AudioStreamPlayer
var shore: AudioStreamPlayer
var animal_voice: AudioStreamPlayer3D
var chirp_sounds: Array[AudioStreamWAV] = []
var chitter_sound: AudioStreamWAV
var plop_sound: AudioStreamWAV
var wind_level := 0.0    # 0..1, how hard the wind is blowing in your ears
var shore_level := 0.0   # 0..1, how close the water is
var next_chirp := 3.0
var next_plop := 6.0
var chitter_wait := 0.0
var animal_sounds_played := 0  # for the test printout


## Wind: a long loop of soft hiss that swells and fades.
static func _make_wind(rng: RandomNumberGenerator) -> AudioStreamWAV:
	var rate := 22050
	var secs := 9
	var n := rate * secs
	var out := PackedFloat32Array()
	out.resize(n)
	var a := 0.0
	var b := 0.0
	for i in n:
		var t := float(i) / rate
		a += ((rng.randf() * 2.0 - 1.0) - a) * 0.12
		b += (a - b) * 0.12
		var gust := 0.55 + 0.3 * sin(TAU * t / secs * 2.0) + 0.15 * sin(TAU * t / secs * 5.0 + 1.0)
		out[i] = (a - b * 0.6) * gust * 1.6
	var fade := rate / 2
	for i in fade:
		var w := float(i) / fade
		out[i] = out[i] * w + out[n - fade + i] * (1.0 - w)
	out.resize(n - fade)
	return _wav(out, rate, true)


## Water at the shore: slow washes of darker hiss.
static func _make_shore(rng: RandomNumberGenerator) -> AudioStreamWAV:
	var rate := 22050
	var secs := 10
	var n := rate * secs
	var out := PackedFloat32Array()
	out.resize(n)
	var a := 0.0
	var b := 0.0
	for i in n:
		var t := float(i) / rate
		a += ((rng.randf() * 2.0 - 1.0) - a) * 0.3
		b += (a - b) * 0.04
		var wave := pow(0.5 + 0.5 * sin(TAU * t / secs * 3.0 - 1.2), 2.5)  # three washes in the loop
		var ripple := 0.5 + 0.5 * sin(TAU * t * 0.9)
		out[i] = (b * 5.0 * (0.25 + wave) + (a - b) * 0.25 * wave * ripple) * 0.6
	var fade := rate / 2
	for i in fade:
		var w := float(i) / fade
		out[i] = out[i] * w + out[n - fade + i] * (1.0 - w)
	out.resize(n - fade)
	return _wav(out, rate, true)


## A bird: two or three quick rising or falling whistles.
static func _make_chirp(rng: RandomNumberGenerator) -> AudioStreamWAV:
	var rate := 22050
	var out := PackedFloat32Array()
	var phase := 0.0
	for note in rng.randi_range(2, 3):
		var length := int(rate * rng.randf_range(0.06, 0.11))
		var f0 := rng.randf_range(2300.0, 3600.0)
		var f1 := f0 * rng.randf_range(0.75, 1.45)
		for i in length:
			var k := float(i) / length
			phase += TAU * lerpf(f0, f1, k) / rate
			out.append(sin(phase) * sin(PI * k) * 0.5)
		for i in int(rate * rng.randf_range(0.03, 0.07)):
			out.append(0.0)
	return _wav(out, rate, false)


## A startled critter: a short dry rattle.
static func _make_chitter(rng: RandomNumberGenerator) -> AudioStreamWAV:
	var rate := 22050
	var n := int(rate * 0.28)
	var out := PackedFloat32Array()
	out.resize(n)
	for i in n:
		var k := float(i) / n
		var click := pow(maxf(0.0, sin(TAU * 34.0 * k * (1.0 + k * 0.5))), 6.0)
		out[i] = (rng.randf() * 2.0 - 1.0) * click * (1.0 - k) * 0.6 + sin(TAU * 1500.0 * i / rate) * click * (1.0 - k) * 0.2
	return _wav(out, rate, false)


## A fish at the surface: one soft plop.
static func _make_plop(_rng: RandomNumberGenerator) -> AudioStreamWAV:
	var rate := 22050
	var n := int(rate * 0.16)
	var out := PackedFloat32Array()
	out.resize(n)
	var phase := 0.0
	for i in n:
		var k := float(i) / n
		phase += TAU * lerpf(520.0, 190.0, sqrt(k)) / rate
		out[i] = sin(phase) * exp(-k * 7.0) * 0.6
	return _wav(out, rate, false)


func _animal_says(what: AudioStreamWAV, where: Vector3, pitch: float) -> void:
	animal_voice.position = where
	animal_voice.stream = what
	animal_voice.pitch_scale = pitch
	animal_voice.play()
	animal_sounds_played += 1


## Wind grows with height and speed, water with how near the shore is, and
## the animals speak up now and then. All of it is the "nature" sound setting.
func _update_nature(delta: float) -> void:
	var want_wind := 0.0
	var want_shore := 0.0
	if nature_on and in_world:
		var g := _ground_at(pos.x, pos.z)
		if not is_nan(g):
			var height := pos.y - maxf(g, Terrain.WATER)
			want_wind = clampf((height - 6.0) / 70.0, 0.0, 1.0) * 0.7 + clampf(fly_vel.length() / (FLY * 4.0), 0.0, 1.0) * 0.6
			want_wind += weather_now * 0.6  # the wind gets up with the weather
			# water within a dozen metres, and you not far above it
			var wet := 0
			for i in 8:
				var a := TAU * i / 8.0
				for r in [5.0, 12.0]:
					var h := _ground_at(pos.x + cos(a) * r, pos.z + sin(a) * r)
					if not is_nan(h) and h < Terrain.WATER:
						wet += 1
			if g < Terrain.WATER:
				wet += 6
			want_shore = clampf(wet / 10.0, 0.0, 1.0) * clampf(1.0 - (pos.y - Terrain.WATER - 2.0) / 14.0, 0.0, 1.0)
	wind_level = lerpf(wind_level, clampf(want_wind, 0.0, 1.0), clampf(delta * 1.5, 0.0, 1.0))
	shore_level = lerpf(shore_level, want_shore, clampf(delta * 1.5, 0.0, 1.0))
	for pair in [[wind, wind_level, -9.0], [shore, shore_level, -11.0]]:
		var player: AudioStreamPlayer = pair[0]
		var level: float = pair[1]
		if level > 0.01:
			if not player.playing:
				player.play()
			player.volume_db = pair[2] + linear_to_db(level)
		elif player.playing:
			player.stop()
	if not nature_on or not in_world:
		return
	# animals
	var now := Time.get_ticks_msec()
	chitter_wait -= delta
	next_chirp -= delta
	next_plop -= delta
	var birds: Array = []
	var fish: Array = []
	for id in wild:
		var a: Dictionary = wild[id]
		var at := _wild_pos(a, now)
		var d := at.distance_to(cam.position)
		if a.kind == Creatures.BIRD and d < 90.0:
			birds.append(at)
		elif a.kind == Creatures.FISH and d < 25.0:
			fish.append(at)
		elif a.kind == Creatures.CRITTER and a.get("startled", false):
			a["startled"] = false
			if d < 30.0 and chitter_wait <= 0.0:
				chitter_wait = 0.5
				_animal_says(chitter_sound, at, randf_range(0.9, 1.2))
	if next_chirp <= 0.0:
		next_chirp = randf_range(2.0, 7.0)
		if not birds.is_empty():
			_animal_says(chirp_sounds[randi() % chirp_sounds.size()], birds[randi() % birds.size()], randf_range(0.9, 1.15))
	if next_plop <= 0.0:
		next_plop = randf_range(5.0, 14.0)
		if not fish.is_empty():
			_animal_says(plop_sound, fish[randi() % fish.size()], randf_range(0.85, 1.2))


func _update_sounds(delta: float) -> void:
	_update_nature(delta)
	if ambient_on != ambient.playing:
		if ambient_on:
			ambient.play()
		else:
			ambient.stop()
	# a footstep for every stride actually travelled on the ground
	var moved := Vector2(pos.x - last_step_pos.x, pos.z - last_step_pos.z).length()
	if moved > 30.0:  # crossed a chunk edge or teleported
		moved = 0.0
	last_step_pos = pos
	if not on_ground or flying:
		step_timer = 0.0
		return
	step_timer += moved
	if step_timer >= 2.2:
		step_timer = 0.0
		if steps_on:
			steps_player.stream = step_sounds[randi() % step_sounds.size()]
			steps_player.pitch_scale = randf_range(0.9, 1.1)
			steps_player.play()


# ------------------------------------------------------------- blueprints

## A blueprint is a list of pieces relative to where you stood when you saved
## it, kept as a small text file you can hand to someone else.
var place_queue: Array = []       # [chunk x, chunk z, object, paste group] waiting to be sent
var share_queue: Array = []       # [name, total bytes, offset, part] of a blueprint being shared
var place_timer := 0.0

const BP_DIR := "user://blueprints"
const BP_SHARE_MAX := 400 * 1024   # the most a server takes
const BP_SHARE_PART := 48 * 1024   # sent a part at a time


## Checks blueprint text and keeps it under a name that is free; returns
## [name it was saved as, how many pieces], or ["", 0] if it is not a blueprint.
func _bp_import(wanted: String, text: String) -> Array:
	var parsed = JSON.parse_string(text)
	if not parsed is Dictionary or not parsed.get("objects") is Array or parsed.objects.is_empty():
		return ["", 0]
	DirAccess.make_dir_recursive_absolute(BP_DIR)
	var base := wanted.validate_filename().replace(" ", "_")
	if base == "":
		base = "build"
	var final := base
	var n := 2
	while FileAccess.file_exists(_bp_path(final)) and FileAccess.get_file_as_string(_bp_path(final)) != text:
		final = "%s_%d" % [base, n]  # never write over a different blueprint of the same name
		n += 1
	var f := FileAccess.open(_bp_path(final), FileAccess.WRITE)
	if f == null:
		return ["", 0]
	f.store_string(text)
	f.close()
	return [final, parsed.objects.size()]

var bp_corners := [null, null]    # each: [chunk x, chunk z, local position]
var bp_box: MeshInstance3D


## The selection box in scene coordinates, or an empty AABB if not both corners are set.
func _bp_selection() -> AABB:
	if bp_corners[0] == null or bp_corners[1] == null:
		return AABB()
	var pts: Array[Vector3] = []
	for corner in bp_corners:
		pts.append(Vector3((corner[0] - cx) * Terrain.SIZE, 0, (corner[1] - cz) * Terrain.SIZE) + corner[2])
	var lo := Vector3(minf(pts[0].x, pts[1].x), minf(pts[0].y, pts[1].y), minf(pts[0].z, pts[1].z))
	var hi := Vector3(maxf(pts[0].x, pts[1].x), maxf(pts[0].y, pts[1].y), maxf(pts[0].z, pts[1].z))
	return AABB(lo, hi - lo + Vector3(0.01, 0.01, 0.01))


func _update_bp_box() -> void:
	var box := _bp_selection()
	if bp_box == null:
		bp_box = MeshInstance3D.new()
		bp_box.material_override = line_mat
		add_child(bp_box)
	bp_box.visible = box.size != Vector3.ZERO
	if not bp_box.visible:
		return
	var o := {"id": 0, "kind": Objects.GATE, "rot": 0, "color": 2, "ch": 0, "text": "",
		"x": box.position.x + box.size.x * 0.5, "y": box.position.y - 1.0, "z": box.position.z + box.size.z * 0.5,
		"sx": box.size.x, "sy": box.size.y + 12.0, "sz": box.size.z}
	var pts := PackedVector3Array()
	var cols := PackedColorArray()
	Objects.add_shape(o, true, pts, cols, PackedColorArray(), PackedInt32Array(), PackedInt32Array())
	var lines := PackedVector3Array()
	var lcols := PackedColorArray()
	for e in Objects.BOX_EDGES:
		lines.append(pts[e])
		lcols.append(Color("ffe94a"))
	bp_box.mesh = _line_mesh(lines, lcols)


func _pump_places(delta: float) -> void:
	place_timer -= delta
	if place_timer > 0.0:
		return
	if not share_queue.is_empty():  # a blueprint on its way to the server, a part at a time
		place_timer = 0.06
		var part: Array = share_queue.pop_front()
		var up := net.begin(Net.BUILD_PUT)
		Net.put_str(up, part[0])
		up.put_u32(part[1])
		up.put_u32(part[2])
		up.put_data(part[3])
		net.finish(up)
		return
	if place_queue.is_empty():
		return
	place_timer = 0.06  # stay under the server's rate limit
	var it: Array = place_queue.pop_front()
	var sp := net.begin(Net.PLACE)
	sp.put_64(it[0])
	sp.put_64(it[1])
	Net.put_obj(sp, it[2])
	# the paste this piece belongs to, and what it is wired to: the server
	# gives each paste wire channels of its own, so a copy works by itself
	var ports: Array = it[2].get("ports", [])
	sp.put_u32(it[3])
	sp.put_u8(mini(ports.size(), 16))
	for i in mini(ports.size(), 16):
		sp.put_u16(clampi(int(ports[i]), 0, 65535))
	net.finish(sp)
	if place_queue.is_empty():
		_say("* blueprint placed")


func _bp_path(bp_name: String) -> String:
	return BP_DIR + "/" + bp_name.validate_filename().replace(" ", "_") + ".tvbp"


func _bp_command(a: PackedStringArray) -> void:
	var sub := a[1] if a.size() > 1 else ""
	var bp_name := a[2] if a.size() > 2 else ""
	DirAccess.make_dir_recursive_absolute(BP_DIR)
	match sub:
		"pos1", "pos2":  # mark the two opposite corners of what you want to save
			bp_corners[0 if sub == "pos1" else 1] = [cx, cz, Vector3(snappedf(pos.x, 0.5), snappedf(pos.y, 0.25), snappedf(pos.z, 0.5))]
			_update_bp_box()
			_say("* corner %s set%s" % [sub.substr(3), "" if _bp_selection().size != Vector3.ZERO else "; now stand at the opposite corner and use the other one"])
		"clear":
			bp_corners = [null, null]
			_update_bp_box()
			_say("* selection cleared; /bp save will use a radius again")
		"save":
			if bp_name == "":
				_say("* usage: /bp save <name> [radius]   (or mark a box first with /bp pos1 and /bp pos2)")
				return
			var radius := clampf(float(a[3]) if a.size() > 3 and a[3].is_valid_float() else 16.0, 1.0, 96.0)
			var ox := snappedf(pos.x, 0.5)
			var oy := snappedf(pos.y, 0.25)
			var oz := snappedf(pos.z, 0.5)
			var box := _bp_selection()
			var boxed := box.size != Vector3.ZERO
			if boxed:  # the box's low corner becomes the blueprint's origin
				ox = box.position.x
				oy = box.position.y
				oz = box.position.z
			var items: Array = []
			for k in chunks:
				var c: Dictionary = chunks[k]
				var off := Vector3((c.cx - cx) * Terrain.SIZE, 0, (c.cz - cz) * Terrain.SIZE)
				for id in c.objs:
					var o: Dictionary = c.objs[id]
					var dx: float = off.x + o.x - ox
					var dz: float = off.z + o.z - oz
					if boxed:
						if dx < -0.01 or dz < -0.01 or dx > box.size.x or dz > box.size.z:
							continue
					elif Vector2(dx, dz).length() > radius:
						continue
					var item := {"kind": o.kind, "dx": dx, "dy": o.y - oy, "dz": dz, "rot": o.rot,
						"sx": o.sx, "sy": o.sy, "sz": o.sz, "color": o.color, "ch": o.ch, "text": o.text}
					if not o.get("ports", []).is_empty():  # what a computer or logic gate is wired to
						item["ports"] = o.ports
					items.append(item)
			if items.is_empty():
				_say("* nothing built " + ("inside the box" if boxed else "within %d m of you" % int(radius)))
				return
			var f := FileAccess.open(_bp_path(bp_name), FileAccess.WRITE)
			f.store_string(JSON.stringify({"teravoid_blueprint": 1, "name": bp_name, "objects": items}, " "))
			f.close()
			_say("* saved %d pieces as '%s'" % [items.size(), bp_name])
		"paste":
			if not FileAccess.file_exists(_bp_path(bp_name)):
				_say("* no blueprint called '%s' (see /bp list)" % bp_name)
				return
			var parsed = JSON.parse_string(FileAccess.get_file_as_string(_bp_path(bp_name)))
			if not parsed is Dictionary or not parsed.get("objects") is Array:
				_say("* that blueprint file is damaged")
				return
			var turn := (int(a[3]) if a.size() > 3 and a[3].is_valid_int() else 0) & 3
			var ox := snappedf(pos.x, 0.5)
			var oy := snappedf(pos.y, 0.25)
			var oz := snappedf(pos.z, 0.5)
			var count := 0
			var group := (randi() & 0x7FFFFFFF) | 1  # names this paste, so its wires stay its own
			for it in parsed.objects:
				if not it is Dictionary or count >= 4000:
					continue
				var d := Objects.rot_xz(float(it.get("dx", 0)), float(it.get("dz", 0)), turn)
				var x := ox + d.x
				var z := oz + d.y
				var dcx := floori(x / Terrain.SIZE)
				var dcz := floori(z / Terrain.SIZE)
				var o := {
					"kind": clampi(int(it.get("kind", 1)), 1, Objects.KIND_MAX), "x": x - dcx * Terrain.SIZE,
					"y": oy + float(it.get("dy", 0)), "z": z - dcz * Terrain.SIZE,
					"rot": (int(it.get("rot", 0)) + turn) & 3,
					"sx": clampf(float(it.get("sx", 1)), 0.5, 32), "sy": clampf(float(it.get("sy", 1)), 0.5, 32),
					"sz": clampf(float(it.get("sz", 1)), 0.5, 32), "color": int(it.get("color", 0)) & 255,
					"ch": clampi(int(it.get("ch", 0)), 0, 65535), "text": str(it.get("text", "")).substr(0, LUA_MAX_BYTES),
				}
				if it.get("ports") is Array:
					o["ports"] = it.ports.slice(0, 16)
				place_queue.append([cx + dcx, cz + dcz, o, group])
				count += 1
			_say("* placing %d pieces..." % count)
		"list":
			var names: Array = []
			for f in DirAccess.get_files_at(BP_DIR):
				if f.ends_with(".tvbp"):
					names.append(f.trim_suffix(".tvbp"))
			_say("* blueprints: " + (", ".join(names) if not names.is_empty() else "(none yet)"))
		"delete":
			if FileAccess.file_exists(_bp_path(bp_name)):
				DirAccess.remove_absolute(_bp_path(bp_name))
				_say("* deleted '%s'" % bp_name)
		"share":  # put one of your blueprints in this server's library, for everyone here
			if bp_name == "" or not FileAccess.file_exists(_bp_path(bp_name)):
				_say("* usage: /bp share <name>   - one of your own blueprints (see /bp list)")
				return
			var data := FileAccess.get_file_as_bytes(_bp_path(bp_name))
			if data.size() > BP_SHARE_MAX:
				_say("* '%s' is too big to share (%d KB; a shared build can be %d KB)" % [bp_name, data.size() / 1024, BP_SHARE_MAX / 1024])
				return
			if not share_queue.is_empty():
				_say("* still sending the last one")
				return
			var share_name := bp_name.validate_filename().replace(" ", "_")
			var at := 0
			while at < data.size():
				share_queue.append([share_name, data.size(), at, data.slice(at, at + BP_SHARE_PART)])
				at += BP_SHARE_PART
			_say("* sending '%s' to the server..." % bp_name)
		"get":  # fetch a shared blueprint from this server's library
			if bp_name == "":
				_say("* usage: /bp get <name>   (/bp shared lists what this server has)")
				return
			var ask := net.begin(Net.BUILD_GET)
			Net.put_str(ask, bp_name)
			net.finish(ask)
		"shared":
			var list := net.begin(Net.CHAT)
			Net.put_str(list, "/builds")
			net.finish(list)
		"folder":
			OS.shell_open(ProjectSettings.globalize_path(BP_DIR))
			_say("* blueprints are .tvbp files in " + ProjectSettings.globalize_path(BP_DIR))
		_:
			_say("* /bp pos1, /bp pos2, /bp clear, /bp save <name> [radius], /bp paste <name> [quarter turns]")
			_say("* /bp list, /bp delete <name>, /bp folder")
			_say("* sharing: /bp share <name> puts it in this server's library; /bp shared lists it; /bp get <name> fetches one")
			_say("* or hand someone the .tvbp file: dropping one on the game window adds it to your blueprints")


# ---------------------------------------------------------------- terrain

func _clear_world() -> void:
	for k in chunks:
		chunks[k].node.queue_free()
	chunks.clear()
	pending.clear()
	build_queue.clear()
	solids.clear()
	aim = {}


func _reposition() -> void:
	_update_bp_box()
	for k in chunks:
		var c: Dictionary = chunks[k]
		c.node.position = Vector3((c.cx - cx) * Terrain.SIZE, 0, (c.cz - cz) * Terrain.SIZE)


func _scan_chunks() -> void:
	var now := Time.get_ticks_msec()
	var want: Array = []
	for dz in range(-view_radius, view_radius + 1):
		for dx in range(-view_radius, view_radius + 1):
			var d2 := dx * dx + dz * dz
			if d2 > view_radius * view_radius:
				continue
			var x := cx + dx
			var z := cz + dz
			if x < -MAX_CHUNK or x >= MAX_CHUNK or z < -MAX_CHUNK or z >= MAX_CHUNK:
				continue
			var k := key(x, z)
			if chunks.has(k) or (pending.has(k) and now - pending[k] < 3000):
				continue
			want.append([d2, x, z, k])
	want.sort()
	for i in mini(want.size(), 16):
		var w: Array = want[i]
		pending[w[3]] = now
		var sp := net.begin(Net.CHUNK_REQ)
		sp.put_64(w[1])
		sp.put_64(w[2])
		net.finish(sp)

	var limit := view_radius + 2
	for k in chunks.keys():
		var c: Dictionary = chunks[k]
		if absi(c.cx - cx) > limit or absi(c.cz - cz) > limit:
			c.node.queue_free()
			chunks.erase(k)
			wires_dirty = true
	for k in pending.keys():
		if now - pending[k] > 10000:
			pending.erase(k)

	# the /demo computer is started once the server has confirmed it exists
	if demo_run_at > 0 and now > demo_run_at:
		demo_run_at = 0
		for s in solids:
			if s[1].kind == Objects.COMPUTER and s[1].text.begins_with("-- counts, draws"):
				if not s[1].get("ports", []).has(101):
					_send_set_ch(s[2], s[1].id, 101)  # show the wire to the lamp it blinks
				_set_text(s[2].cx, s[2].cz, s[1].id, 1, s[1].text)


func _build_some() -> void:
	if build_queue.is_empty():
		return
	var start := Time.get_ticks_usec()
	while not build_queue.is_empty():
		# nearest first
		var best := 0
		var best_d := 1 << 62
		for i in build_queue.size():
			var q: Array = build_queue[i]
			var d: int = maxi(absi(q[0] - cx), absi(q[1] - cz))
			if d < best_d:
				best_d = d
				best = i
		var item: Array = build_queue[best]
		build_queue.remove_at(best)
		var k := key(item[0], item[1])
		pending.erase(k)
		if best_d > view_radius + 2:
			continue
		var mesh := Terrain.build_mesh(item[2])
		if chunks.has(k):  # terrain was edited: swap in the new surface
			var c: Dictionary = chunks[k]
			c.h = item[2]
			c.node.mesh = mesh
			c.objs = item[3]
			c.mask = item[4]
			c.dirty = true
		else:
			var mi := MeshInstance3D.new()
			mi.mesh = mesh
			mi.position = Vector3((item[0] - cx) * Terrain.SIZE, 0, (item[1] - cz) * Terrain.SIZE)
			world.add_child(mi)
			chunks[k] = {"cx": item[0], "cz": item[1], "h": item[2], "node": mi, "objs": item[3],
				"mask": item[4], "obj_node": null, "labels": null, "flora": null, "water": null, "dirty": not item[3].is_empty()}
		_seen_note(k, item[0], item[1], item[2])
		chunks[k].node.set_surface_override_material(0, fill_mat)
		chunks[k].node.set_surface_override_material(1, line_mat)
		_grow(chunks[k])
		_flood(chunks[k])
		solids_dirty = true
		wires_dirty = true  # wires follow the ground, and the ground just changed
		if Time.get_ticks_usec() - start > BUILD_BUDGET_USEC:
			break


## (Re)grow the plants of a chunk from the world seed.
func _grow(c: Dictionary) -> void:
	var t0 := Time.get_ticks_usec()
	_grow_inner(c)
	grow_usec += Time.get_ticks_usec() - t0
	grow_count += 1


var grow_usec := 0
var grow_count := 0


func _grow_inner(c: Dictionary) -> void:
	var mesh: ArrayMesh = Plants.build(world_seed, c.cx, c.cz, c.h, c.objs.values(), c.mask) if plants_on else null
	if mesh == null:
		if c.flora != null:
			c.flora.queue_free()
			c.flora = null
		return
	if c.flora == null:
		c.flora = MeshInstance3D.new()
		c.flora.material_override = plant_mat
		c.node.add_child(c.flora)
	c.flora.mesh = mesh


## Redraw the placed objects of chunks whose contents changed.
func _refresh_objects() -> void:
	for k in chunks:
		var c: Dictionary = chunks[k]
		if not c.dirty:
			continue
		c.dirty = false
		wire_colours_dirty = true
		_grow(c)  # plants make room for whatever was built
		if c.obj_node == null:
			c.obj_node = MeshInstance3D.new()
			c.node.add_child(c.obj_node)
		var mesh := Objects.build_mesh(c.objs.values(), channels)
		c.obj_node.mesh = mesh
		if mesh.get_surface_count() == 2:
			c.obj_node.set_surface_override_material(0, obj_fill_mat)
			c.obj_node.set_surface_override_material(1, line_mat)
		if c.labels != null:
			c.labels.queue_free()
			c.labels = null
		if c.get("movers") != null:
			c.movers.queue_free()
		c.movers = null
		c.mover_list = []
		for id in c.objs:
			var o: Dictionary = c.objs[id]
			if Objects.is_mover(o.kind):  # its own node, so it can slide smoothly
				if c.movers == null:
					c.movers = Node3D.new()
					c.node.add_child(c.movers)
				var mi := MeshInstance3D.new()
				mi.mesh = Objects.build_mesh([o], channels, true)
				mi.set_surface_override_material(0, obj_fill_mat)
				mi.set_surface_override_material(1, line_mat)
				if not o.has("_off"):  # first sight: already where its channel puts it
					o["_off"] = Objects.travel(o) if channels.get(int(o.ch), 0.0) != 0.0 else Vector3.ZERO
				mi.position = o["_off"]
				c.movers.add_child(mi)
				c.mover_list.append([o, mi])
				continue
			if o.kind != Objects.COMPUTER and o.kind != Objects.GATE and o.kind != Objects.DISPLAY and o.kind != Objects.SIGN and o.kind != Objects.DISK and o.kind != Objects.TILL and o.kind != Objects.RADIO and o.kind != Objects.VENDOR:
				continue
			if c.labels == null:
				c.labels = Node3D.new()
				c.node.add_child(c.labels)
			var l := Label3D.new()
			l.font = mono
			l.shaded = false
			l.double_sided = false
			l.modulate = Objects.PALETTE[int(o.color) % Objects.PALETTE.size()]
			if o.kind == Objects.COMPUTER or o.kind == Objects.DISPLAY:
				l.name = "s%d" % id
				var s: Array = screens.get("%d,%d,%d" % [c.cx, c.cz, id], [false, "", PackedByteArray(), 40])
				l.text = s[1] if s[1] != "" else ("" if s[0] else "OFF")
				l.vertical_alignment = VERTICAL_ALIGNMENT_TOP
				var g := MeshInstance3D.new()
				g.name = "g%d" % id
				g.material_override = line_mat
				c.labels.add_child(g)
				_draw_screen(g, o, s[2])
				l.font_size = 24
				l.pixel_size = _screen_pixel(o, s[3])  # its columns fit the screen width
				l.horizontal_alignment = HORIZONTAL_ALIGNMENT_LEFT
				l.position = Objects.corner(o, o.sx * 0.5 - 0.2, o.sy - 0.2, -o.sz * 0.5 - 0.02)
				l.rotation.y = PI - o.rot * PI * 0.5
			elif o.kind == Objects.SIGN:
				var lines_ := (o.text as String).split("\n")
				var longest := 1
				for line in lines_:
					longest = maxi(longest, line.length())
				l.text = o.text if o.text != "" else "(blank sign - press E)"
				l.font_size = 32
				# as big as fits the board in both directions
				l.pixel_size = minf(o.sx * 0.9 / (longest * 20.0), o.sy * 0.8 / (lines_.size() * 44.0))
				l.position = Objects.corner(o, 0, o.sy * 0.5, -o.sz * 0.5 - 0.02)
				l.rotation.y = PI - o.rot * PI * 0.5
			elif o.kind == Objects.TILL:  # the price, where a buyer can read it
				var spec := Objects.till_spec(o.text)
				l.text = "(blank till - press E)" if String(o.text).strip_edges() == "" else ("%s %s\n%s" % [_commas(spec.price), money_name, spec.label]).strip_edges()
				l.billboard = BaseMaterial3D.BILLBOARD_ENABLED
				l.pixel_size = 0.008
				l.position = Vector3(o.x, o.y + o.sy + 0.45, o.z)
			elif o.kind == Objects.VENDOR:  # what is sold and for how much, where a buyer can read it
				var vend := Objects.vend_spec(o.text)
				l.text = "(blank vendor - press E)" if String(o.text).strip_edges() == "" else ("%s\n%s %s" % [vend.label, _commas(vend.price), money_name]).strip_edges()
				l.billboard = BaseMaterial3D.BILLBOARD_ENABLED
				l.pixel_size = 0.008
				l.position = Vector3(o.x, o.y + o.sy + 0.45, o.z)
			elif o.kind == Objects.RADIO:
				var freq := Objects.radio_freq(o.text)
				l.text = freq if freq != "" else "(radio off - press E)"
				l.billboard = BaseMaterial3D.BILLBOARD_ENABLED
				l.pixel_size = 0.006
				l.position = Vector3(o.x, o.y + o.sy + 1.5, o.z)
			elif o.kind == Objects.DISK:
				var module := _disk_name(o.text)
				l.text = module if module != "" else "(blank disk)"
				l.billboard = BaseMaterial3D.BILLBOARD_ENABLED
				l.pixel_size = 0.006
				l.position = Vector3(o.x, o.y + o.sy + 0.3, o.z)
			else:
				l.text = o.text if o.text != "" else "(unnamed gate)"
				l.billboard = BaseMaterial3D.BILLBOARD_ENABLED
				l.pixel_size = 0.01
				l.position = Vector3(o.x, o.y + o.sy + 0.5, o.z)
			c.labels.add_child(l)


# ---------------------------------------------------------------- avatars

func _set_avatar(path: String) -> void:
	var kind := Avatar.kind_for(path)
	if kind == 0:
		_say("* avatars can be .glb, .vrm or .txt (ASCII art)")
		return
	var data := FileAccess.get_file_as_bytes(path)
	if data.is_empty():
		_say("* couldn't read " + path)
		return
	_use_avatar(kind, data)


func _use_avatar(kind: int, data: PackedByteArray) -> void:
	if data.size() > Avatar.MAX_BYTES:
		_say("* that file is %.1f MB; the limit is 24 MB" % (data.size() / 1048576.0))
		return
	var test := Avatar.build(kind, data, Color.WHITE, true)
	if test == null:
		_say("* that file couldn't be loaded as an avatar")
		return
	test.free()
	my_avatar = data
	my_avatar_kind = kind
	var f := FileAccess.open("user://my_avatar.bin", FileAccess.WRITE)
	f.store_buffer(data)
	f.close()
	_save_settings()
	me_built_for = -1  # rebuild our own copy for third-person view
	_say("* avatar loaded (%.1f MB); it stays yours on every server until you change it" % (data.size() / 1048576.0))
	_offer_avatar()


func _offer_avatar() -> void:
	if not in_world or my_avatar_kind == 0:
		return
	if not avatars_on:
		_say("* this server has custom avatars turned off")
		return
	var sp := net.begin(Net.AVATAR_BEGIN)
	sp.put_u8(my_avatar_kind)
	sp.put_u32(my_avatar.size())
	sp.put_data(Avatar.sha256(my_avatar))
	net.finish(sp)


func _pump_avatars() -> void:
	# upload ours in pieces so the game never freezes on a big file
	var sent := 0
	while upload_off >= 0 and sent < 4:
		var n := mini(48000, my_avatar.size() - upload_off)
		var sp := net.begin(Net.AVATAR_DATA)
		sp.put_u32(n)
		sp.put_data(my_avatar.slice(upload_off, upload_off + n))
		net.finish(sp)
		upload_off += n
		sent += 1
		if upload_off >= my_avatar.size():
			upload_off = -1
			_say("* avatar uploaded")
	# re-ask for downloads that stalled
	var now := Time.get_ticks_msec()
	for h in downloads:
		var d: Dictionary = downloads[h]
		if now - d.at > 5000:
			d.at = now
			d.got = 0
			var sp := net.begin(Net.AVATAR_GET)
			sp.put_data(h.hex_decode())
			net.finish(sp)


func _set_player_avatar(id: int, kind: int, hash: PackedByteArray) -> void:
	if not players.has(id):
		return
	var p: Dictionary = players[id]
	p.kind = kind
	p.hash = hash.hex_encode() if kind != 0 else ""
	if p.body != null:
		p.body.queue_free()
		p.body = null
	p.node.get_node("marker").visible = true
	if kind == 0:
		return
	var cache: String = "user://avatar_cache/" + p.hash
	if FileAccess.file_exists(cache):
		_attach_avatar(id, FileAccess.get_file_as_bytes(cache))
	elif not downloads.has(p.hash):
		downloads[p.hash] = {"buf": PackedByteArray(), "got": 0, "kind": kind, "at": -100000}


func _avatar_chunk(sp: StreamPeerBuffer) -> void:
	var h: String = (sp.get_data(32)[1] as PackedByteArray).hex_encode()
	sp.get_u8()
	var total := sp.get_u32()
	var off := sp.get_u32()
	var n := sp.get_u32()
	if not downloads.has(h) or total > Avatar.MAX_BYTES or off + n > total:
		return
	var d: Dictionary = downloads[h]
	if d.buf.size() != total:
		d.buf.resize(total)
	if off != d.got:
		return  # out of order (a restarted transfer): wait for the next clean run
	var data: PackedByteArray = sp.get_data(n)[1]
	for i in n:
		d.buf[off + i] = data[i]
	d.got = off + n
	d.at = Time.get_ticks_msec()
	if d.got < total:
		return
	downloads.erase(h)
	if Avatar.sha256(d.buf).hex_encode() != h:
		return
	DirAccess.make_dir_recursive_absolute("user://avatar_cache")
	var f := FileAccess.open("user://avatar_cache/" + h, FileAccess.WRITE)
	if f != null:
		f.store_buffer(d.buf)
		f.close()
	for id in players:
		if players[id].hash == h:
			_attach_avatar(id, d.buf)


func _attach_avatar(id: int, data: PackedByteArray) -> void:
	var p: Dictionary = players[id]
	var tint := Color.from_hsv(fmod(id * 0.381966, 1.0), 0.6, 1.0)
	var body := Avatar.build(p.kind, data, tint, holo_avatars)
	if body == null:
		return
	p.body = body
	p.node.add_child(body)
	p.node.get_node("marker").visible = false


## Every player gets a name tag and a wireframe marker; a custom avatar,
## when they have one, replaces the marker.
func _make_avatar_root(nick: String, tag: String, id: int) -> Node3D:
	var root := Node3D.new()
	root.visible = false
	var col := Color.from_hsv(fmod(id * 0.381966, 1.0), 0.7, 1.0)
	var pts := PackedVector3Array()
	var top := Vector3(0, 1.8, 0)
	var bottom := Vector3(0, 0, 0)
	var ring_pts := [Vector3(0.4, 1.0, 0), Vector3(0, 1.0, 0.4), Vector3(-0.4, 1.0, 0), Vector3(0, 1.0, -0.4)]
	for i in 4:
		pts.append_array([top, ring_pts[i], ring_pts[i], bottom, ring_pts[i], ring_pts[(i + 1) % 4]])
	pts.append_array([Vector3(0, 1.5, 0), Vector3(0, 1.5, -0.6)])  # facing marker
	var cols := PackedColorArray()
	cols.resize(pts.size())
	cols.fill(col)
	var mi := MeshInstance3D.new()
	mi.name = "marker"
	mi.mesh = _line_mesh(pts, cols)
	mi.material_override = line_mat
	root.add_child(mi)
	var label := Label3D.new()
	label.name = "label"
	label.text = "%s#%s" % [nick, tag]
	label.billboard = BaseMaterial3D.BILLBOARD_ENABLED
	label.no_depth_test = true
	label.modulate = col
	label.position = Vector3(0, 2.55, 0)
	label.pixel_size = 0.008
	root.add_child(label)
	var rank_label := Label3D.new()  # their rank, above the name; filled in when the server says
	rank_label.name = "rank"
	rank_label.billboard = BaseMaterial3D.BILLBOARD_ENABLED
	rank_label.no_depth_test = true
	rank_label.position = Vector3(0, 2.85, 0)
	rank_label.pixel_size = 0.006
	rank_label.visible = false
	root.add_child(rank_label)
	world.add_child(root)
	return root


func _update_players(delta: float) -> void:
	var now := Time.get_ticks_msec()
	for id in players:
		var p: Dictionary = players[id]
		var dcx: int = p.cx - cx
		var dcz: int = p.cz - cz
		var node: Node3D = p.node
		if now - p.seen > 3000 or absi(dcx) > 32 or absi(dcz) > 32:
			node.visible = false
			continue
		# chunk difference is taken in integers first, so this stays exact
		var target: Vector3 = Vector3(dcx * Terrain.SIZE, 0, dcz * Terrain.SIZE) + p.pos
		var before := node.position
		if not node.visible or node.position.distance_to(target) > 20.0:
			node.position = target
		else:
			node.position = node.position.lerp(target, clampf(delta * 12.0, 0.0, 1.0))
		node.rotation.y = lerp_angle(node.rotation.y, p.yaw, clampf(delta * 12.0, 0.0, 1.0))
		node.visible = true
		# smoothed speed, so the walk/run choice doesn't flicker between updates
		var v: Vector3 = (node.position - before) / maxf(delta, 0.001)
		if v.length() > 400.0:
			v = Vector3.ZERO
		p.vel = (p.get("vel", Vector3.ZERO) as Vector3).lerp(v, clampf(delta * 8.0, 0.0, 1.0))
		p.clip = _pose(node, p.body, p.emote, p.vel)
		var label: Label3D = node.get_node("label")
		label.outline_modulate = Color("4dff88") if now - p.get("talking", -100000) < 400 else Color.BLACK
