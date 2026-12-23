extends CanvasLayer
## The two full-screen menus: the server list you start on, and the pause /
## settings menu you get with Esc while playing.

signal connect_requested(address: String)
signal resumed
signal leave_requested
signal quit_requested
signal setting_changed(key: String, value: Variant)

const PROTO_VERSION := 17
const PING := 0x12
const PONG := 0x92
const DIR_LIST := 0x15
const DIR_DATA := 0x95
const PING_TIMEOUT_MS := 3000

var servers: Array = [["Local server", "127.0.0.1:7777"]]  # [name, address]
var server_status: Array[String] = []
var pings: Array = []             # {tcp, index, started, sent, buf}; index -1 = a directory query
var directories: Array = []       # addresses of server directories you subscribe to
var found: Array = []             # [name, address, players] learned from those directories
var friends := {}                 # key fingerprint -> the name you gave them
var dir_edit: LineEdit
var look: Theme

var main_menu: Control
var pause_menu: Control
var nick_edit: LineEdit
var name_edit: LineEdit
var addr_edit: LineEdit
var status: Label
var trust_button: Button
signal trust_requested
var identity_label: Label
var list: ItemList
var controls := {}                # setting key -> its slider or checkbox
var value_labels := {}


func _ready() -> void:
	layer = 5
	_build_main()
	_build_pause()
	main_menu.theme = look
	pause_menu.theme = look
	refresh()


static func _button(text: String, fn: Callable) -> Button:
	var b := Button.new()
	b.text = text
	b.pressed.connect(fn)
	return b


func _build_main() -> void:
	main_menu = CenterContainer.new()
	main_menu.set_anchors_and_offsets_preset(Control.PRESET_FULL_RECT)
	add_child(main_menu)
	var frame := PanelContainer.new()
	main_menu.add_child(frame)
	var box := VBoxContainer.new()
	box.custom_minimum_size = Vector2(640, 0)
	box.add_theme_constant_override("separation", 8)
	frame.add_child(box)

	var title := Label.new()
	title.text = "T E R A V O I D"
	title.horizontal_alignment = HORIZONTAL_ALIGNMENT_CENTER
	title.add_theme_font_size_override("font_size", 34)
	title.modulate = Color("ff2e97")
	box.add_child(title)
	var tagline := Label.new()
	tagline.text = "a vector world without edges"
	tagline.horizontal_alignment = HORIZONTAL_ALIGNMENT_CENTER
	tagline.modulate = Color("8c95b8")
	box.add_child(tagline)
	box.add_child(HSeparator.new())

	var row := HBoxContainer.new()
	box.add_child(row)
	var nl := Label.new()
	nl.text = "Nickname"
	nl.custom_minimum_size = Vector2(90, 0)
	row.add_child(nl)
	nick_edit = LineEdit.new()
	nick_edit.text = "player"
	nick_edit.max_length = 24
	nick_edit.size_flags_horizontal = Control.SIZE_EXPAND_FILL
	row.add_child(nick_edit)

	var sl := Label.new()
	sl.text = "Servers"
	sl.modulate = Color("7ef9ff")
	box.add_child(sl)
	list = ItemList.new()
	list.custom_minimum_size = Vector2(0, 190)
	list.item_selected.connect(_on_selected)
	list.item_activated.connect(func(i): _on_selected(i); _connect())
	box.add_child(list)

	row = HBoxContainer.new()
	row.add_theme_constant_override("separation", 8)
	box.add_child(row)
	var cb := _button("Connect", _connect)
	cb.size_flags_horizontal = Control.SIZE_EXPAND_FILL
	row.add_child(cb)
	row.add_child(_button("Refresh", refresh))
	row.add_child(_button("Remove", _remove))

	var al := Label.new()
	al.text = "Add or edit a server"
	al.modulate = Color("7ef9ff")
	box.add_child(al)
	row = HBoxContainer.new()
	row.add_theme_constant_override("separation", 8)
	box.add_child(row)
	name_edit = LineEdit.new()
	name_edit.placeholder_text = "name (your choice)"
	name_edit.max_length = 40
	name_edit.size_flags_horizontal = Control.SIZE_EXPAND_FILL
	row.add_child(name_edit)
	addr_edit = LineEdit.new()
	addr_edit.placeholder_text = "address, e.g. example.org:7777"
	addr_edit.size_flags_horizontal = Control.SIZE_EXPAND_FILL
	addr_edit.text_submitted.connect(func(_t): _connect())
	row.add_child(addr_edit)
	row.add_child(_button("Save", _save_entry))

	var dl := Label.new()
	dl.text = "Server directories you trust (addresses, separated by commas)"
	dl.modulate = Color("7ef9ff")
	box.add_child(dl)
	dir_edit = LineEdit.new()
	dir_edit.placeholder_text = "none - anyone can run one with:  server -directory"
	dir_edit.text_submitted.connect(func(_t): _directories_changed())
	dir_edit.focus_exited.connect(_directories_changed)
	box.add_child(dir_edit)

	identity_label = Label.new()  # so you can see at a glance that you are still you
	identity_label.horizontal_alignment = HORIZONTAL_ALIGNMENT_CENTER
	identity_label.modulate = Color("ffe94a")
	box.add_child(identity_label)

	status = Label.new()
	status.horizontal_alignment = HORIZONTAL_ALIGNMENT_CENTER
	status.autowrap_mode = TextServer.AUTOWRAP_WORD_SMART
	status.modulate = Color("ff9a3c")
	box.add_child(status)
	trust_button = Button.new()  # only shown when a server's identity has changed
	trust_button.text = "Trust the new identity and join"
	trust_button.size_flags_horizontal = Control.SIZE_SHRINK_CENTER
	trust_button.visible = false
	trust_button.pressed.connect(func(): trust_requested.emit())
	box.add_child(trust_button)
	var foot := Label.new()
	foot.text = "double-click a server to join   -   F11 fullscreen   -   Esc in game for settings"
	foot.horizontal_alignment = HORIZONTAL_ALIGNMENT_CENTER
	foot.add_theme_font_size_override("font_size", 12)
	foot.modulate = Color("8c95b8")
	box.add_child(foot)
	_fill_list()


func _build_pause() -> void:
	pause_menu = CenterContainer.new()
	pause_menu.set_anchors_and_offsets_preset(Control.PRESET_FULL_RECT)
	pause_menu.visible = false
	add_child(pause_menu)
	var panel := PanelContainer.new()
	pause_menu.add_child(panel)
	var margin := MarginContainer.new()
	for side in ["left", "right", "top", "bottom"]:
		margin.add_theme_constant_override("margin_" + side, 18)
	panel.add_child(margin)
	var box := VBoxContainer.new()
	box.custom_minimum_size = Vector2(440, 0)
	box.add_theme_constant_override("separation", 8)
	margin.add_child(box)

	var title := Label.new()
	title.text = "PAUSED"
	title.horizontal_alignment = HORIZONTAL_ALIGNMENT_CENTER
	title.add_theme_font_size_override("font_size", 22)
	title.modulate = Color("ff2e97")
	box.add_child(title)
	box.add_child(_button("Back to the game (Esc)", func(): resumed.emit()))

	_slider(box, "volume", "Volume", 0, 100, 5)
	_slider(box, "sensitivity", "Mouse sensitivity", 0.2, 3.0, 0.1)
	_slider(box, "view", "View distance (chunks)", 4, 10, 1)
	_slider(box, "thickness", "Line thickness", 1, 3, 1)
	var grid := GridContainer.new()
	grid.columns = 2
	box.add_child(grid)
	_check(grid, "thunder", "Thunder sound")
	_check(grid, "steps", "Footsteps")
	_check(grid, "ambient", "Ambient drone")
	_check(grid, "nature", "Wind, water and animal sounds")
	_check(grid, "plants", "Plants")
	_check(grid, "flyfx", "Flight streaks and trails")
	_check(grid, "weather", "Clouds and rain")
	_check(grid, "tube", "Darkened screen corners")
	_check(grid, "smooth", "Smooth lines (turn off if slow)")
	_check(grid, "holo", "Outline-only avatars (V)")
	_check(grid, "fullscreen", "Fullscreen (F11)")
	_check(grid, "voice", "Voice chat (hold the talk key)")
	box.add_child(_button("Change keys...", func():
		pause_menu.visible = false
		keys_menu.visible = true))

	var row := HBoxContainer.new()
	row.add_theme_constant_override("separation", 8)
	box.add_child(row)
	var leave := _button("Leave server", func(): leave_requested.emit())
	leave.size_flags_horizontal = Control.SIZE_EXPAND_FILL
	row.add_child(leave)
	var quit := _button("Quit game", func(): quit_requested.emit())
	quit.size_flags_horizontal = Control.SIZE_EXPAND_FILL
	row.add_child(quit)


# ------------------------------------------------------------------- keys

var keys_menu: Control
var key_buttons := {}             # action id -> its button
var waiting_for := ""             # the action whose new key we are listening for


static func key_name(code: int) -> String:
	if code == KEY_NONE:
		return "(none)"
	# what is printed on the key in the player's own keyboard layout
	var label := ""
	if DisplayServer.get_name() != "headless":
		label = OS.get_keycode_string(DisplayServer.keyboard_get_keycode_from_physical(code))
	return label if label != "" else OS.get_keycode_string(code)


## actions: [id, label, default key]; binds: id -> key code
func set_binds(actions: Array, binds: Dictionary) -> void:
	if keys_menu == null:
		keys_menu = CenterContainer.new()
		keys_menu.set_anchors_and_offsets_preset(Control.PRESET_FULL_RECT)
		keys_menu.visible = false
		keys_menu.theme = look
		add_child(keys_menu)
		var panel := PanelContainer.new()
		keys_menu.add_child(panel)
		var box := VBoxContainer.new()
		box.add_theme_constant_override("separation", 8)
		panel.add_child(box)
		var title := Label.new()
		title.text = "KEYS"
		title.horizontal_alignment = HORIZONTAL_ALIGNMENT_CENTER
		title.add_theme_font_size_override("font_size", 22)
		title.modulate = Color("ff2e97")
		box.add_child(title)
		var hint := Label.new()
		hint.text = "click a key, then press the one you want.   Esc cancels.\nfixed keys: 1-7 tools, Enter and / chat, Esc pause, F11 fullscreen"
		hint.horizontal_alignment = HORIZONTAL_ALIGNMENT_CENTER
		hint.modulate = Color("8c95b8")
		box.add_child(hint)
		var grid := GridContainer.new()
		grid.columns = 4
		grid.add_theme_constant_override("h_separation", 10)
		grid.add_theme_constant_override("v_separation", 4)
		box.add_child(grid)
		for a in actions:
			var l := Label.new()
			l.text = a[1]
			l.custom_minimum_size = Vector2(170, 0)
			grid.add_child(l)
			var b := Button.new()
			b.custom_minimum_size = Vector2(120, 0)
			b.pressed.connect(func():
				waiting_for = a[0]
				b.text = "press a key...")
			grid.add_child(b)
			key_buttons[a[0]] = b
		var row := HBoxContainer.new()
		row.add_theme_constant_override("separation", 8)
		box.add_child(row)
		var reset := _button("Back to the standard keys", func(): setting_changed.emit("binds_reset", true))
		reset.size_flags_horizontal = Control.SIZE_EXPAND_FILL
		row.add_child(reset)
		var done := _button("Done", func():
			waiting_for = ""
			keys_menu.visible = false
			pause_menu.visible = true)
		done.size_flags_horizontal = Control.SIZE_EXPAND_FILL
		row.add_child(done)
	for id in key_buttons:
		key_buttons[id].text = key_name(binds.get(id, KEY_NONE))


func _input(e: InputEvent) -> void:
	if waiting_for == "" or not (e is InputEventKey) or not e.pressed or e.echo:
		return
	get_viewport().set_input_as_handled()
	var id := waiting_for
	waiting_for = ""
	if e.physical_keycode == KEY_ESCAPE:
		setting_changed.emit("binds_refresh", true)  # put the old label back
	else:
		setting_changed.emit("bind:" + id, e.physical_keycode)


func _slider(box: Control, key: String, text: String, lo: float, hi: float, step: float) -> void:
	var row := HBoxContainer.new()
	box.add_child(row)
	var l := Label.new()
	l.text = text
	l.custom_minimum_size = Vector2(190, 0)
	row.add_child(l)
	var s := HSlider.new()
	s.min_value = lo
	s.max_value = hi
	s.step = step
	s.size_flags_horizontal = Control.SIZE_EXPAND_FILL
	s.size_flags_vertical = Control.SIZE_SHRINK_CENTER
	row.add_child(s)
	var v := Label.new()
	v.custom_minimum_size = Vector2(44, 0)
	v.horizontal_alignment = HORIZONTAL_ALIGNMENT_RIGHT
	row.add_child(v)
	controls[key] = s
	value_labels[key] = v
	s.value_changed.connect(func(value: float):
		v.text = str(snappedf(value, step))
		setting_changed.emit(key, value))


func _check(box: Control, key: String, text: String) -> void:
	var c := CheckBox.new()
	c.text = text
	c.custom_minimum_size = Vector2(215, 0)
	box.add_child(c)
	controls[key] = c
	c.toggled.connect(func(on: bool): setting_changed.emit(key, on))


## Show the current settings without firing setting_changed.
func set_values(values: Dictionary) -> void:
	for key in values:
		if not controls.has(key):
			continue
		var c: Control = controls[key]
		if c is HSlider:
			(c as HSlider).set_value_no_signal(values[key])
			value_labels[key].text = str(snappedf(values[key], (c as HSlider).step))
		else:
			(c as CheckBox).set_pressed_no_signal(values[key])


# ------------------------------------------------------------ server list

func set_servers(saved: Array) -> void:
	var clean: Array = []
	for e in saved:
		if e is Array and e.size() == 2 and str(e[1]).strip_edges() != "":
			clean.append([str(e[0]), str(e[1]).strip_edges()])
	if not clean.is_empty():
		servers = clean
	_fill_list()
	refresh()


func set_directories(saved: Array) -> void:
	directories = []
	for d in saved:
		if str(d).strip_edges() != "":
			directories.append(str(d).strip_edges())
	dir_edit.text = ", ".join(directories)
	refresh()


func _directories_changed() -> void:
	var now: Array = []
	for d in dir_edit.text.split(",", false):
		if d.strip_edges() != "":
			now.append(d.strip_edges())
	if now == directories:
		return
	directories = now
	setting_changed.emit("directories", directories)
	refresh()


## Make sure an address is in the list (used for the server you last joined).
func remember(address: String) -> void:
	for e in servers:
		if e[1] == address:
			return
	servers.append([address, address])
	_fill_list()


func _fill_list() -> void:
	var keep := list.get_selected_items()
	server_status.resize(servers.size())
	list.clear()
	for i in servers.size():
		var st := server_status[i]
		list.add_item("%s   -   %s   (%s)" % [servers[i][0], st, servers[i][1]])
		list.set_item_custom_fg_color(i, Color("4dff88") if st.begins_with("online") else Color("d0d0e0"))
	for f in found:  # from directories; not saved until you press Save
		var known := false
		for e in servers:
			if e[1] == f[1]:
				known = true
		if known:
			continue
		list.add_item("%s   -   online: %d playing   (%s, from a directory)" % [f[0], f[2], f[1]])
		list.set_item_custom_fg_color(list.item_count - 1, Color("7ef9ff"))
		list.set_item_metadata(list.item_count - 1, f)
	if not keep.is_empty() and keep[0] < list.item_count:
		list.select(keep[0])


func _on_selected(i: int) -> void:
	if i < servers.size():
		name_edit.text = servers[i][0]
		addr_edit.text = servers[i][1]
	else:
		var f: Array = list.get_item_metadata(i)
		name_edit.text = f[0]
		addr_edit.text = f[1]


func _connect() -> void:
	var address := addr_edit.text.strip_edges()
	if address == "":
		status.text = "pick a server from the list, or type an address"
		return
	connect_requested.emit(address)


func _save_entry() -> void:
	var address := addr_edit.text.strip_edges()
	if address == "":
		status.text = "type the server's address first"
		return
	var label := name_edit.text.strip_edges()
	if label == "":
		label = address
	for e in servers:
		if e[1] == address:  # same address: just rename it
			e[0] = label
			_fill_list()
			setting_changed.emit("servers", servers)
			return
	servers.append([label, address])
	_fill_list()
	refresh()
	setting_changed.emit("servers", servers)


func _remove() -> void:
	var sel := list.get_selected_items()
	if sel.is_empty() or sel[0] >= servers.size():
		return
	servers.remove_at(sel[0])
	server_status.remove_at(sel[0])
	_fill_list()
	refresh()
	setting_changed.emit("servers", servers)


static func split_address(address: String) -> Array:
	var host := address
	var port := 7777
	var colon := address.rfind(":")
	if colon > 0 and address.substr(colon + 1).is_valid_int():
		host = address.substr(0, colon)
		port = int(address.substr(colon + 1))
	return [host, port]


func _start_query(address: String, index: int) -> bool:
	var a := split_address(address)
	var tcp := StreamPeerTCP.new()
	if tcp.connect_to_host(a[0], a[1]) != OK:
		return false
	pings.append({"tcp": tcp, "index": index, "started": Time.get_ticks_msec(), "sent": false, "buf": PackedByteArray()})
	return true


## Ask every saved server whether it is up, who is on it, and ask each
## directory for the servers it knows.
func refresh() -> void:
	pings.clear()
	found.clear()
	server_status.resize(servers.size())
	for i in servers.size():
		server_status[i] = "..." if _start_query(servers[i][1], i) else "offline"
	for d in directories:
		_start_query(d, -1)
	_fill_list()


func _process(_delta: float) -> void:
	if pings.is_empty() or not main_menu.visible:
		return
	var changed := false
	for p in pings.duplicate():
		var tcp: StreamPeerTCP = p.tcp
		tcp.poll()
		var result := ""
		var done := false
		var st := tcp.get_status()
		if st == StreamPeerTCP.STATUS_CONNECTED:
			if not p.sent:
				p.sent = true
				tcp.put_data(PackedByteArray([1, 0, 0, 0, PING if p.index >= 0 else DIR_LIST]))
			var n := tcp.get_available_bytes()
			if n > 0:
				p.buf.append_array(tcp.get_data(n)[1])
			var buf: PackedByteArray = p.buf
			if buf.size() >= 4 and buf.size() >= 4 + buf.decode_u32(0):  # the whole reply is here
				var sp := StreamPeerBuffer.new()
				sp.data_array = buf.slice(4)
				var type := sp.get_u8()
				if p.index >= 0:
					result = _read_pong(sp) if type == PONG else "not a TeraVoid server"
				elif type == DIR_DATA:
					for i in sp.get_u16():
						var title := _str(sp)
						var address := _str(sp)
						found.append([title, address, sp.get_u16()])
				done = true
		elif st != StreamPeerTCP.STATUS_CONNECTING:
			result = "offline"
			done = true
		if not done and Time.get_ticks_msec() - p.started > PING_TIMEOUT_MS:
			result = "offline"
			done = true
		if done:
			tcp.disconnect_from_host()
			if p.index >= 0 and p.index < server_status.size():
				server_status[p.index] = result
			pings.erase(p)
			changed = true
	if changed:
		_fill_list()


static func _str(sp: StreamPeerBuffer) -> String:
	var n := sp.get_u16()
	if n == 0:
		return ""
	return (sp.get_data(n)[1] as PackedByteArray).get_string_from_utf8()


func _read_pong(sp: StreamPeerBuffer) -> String:
	var ver := sp.get_u16()
	var title := _str(sp)
	var count := sp.get_u16()
	if ver != PROTO_VERSION:
		return "online, but a different version"
	var here: Array = []
	if sp.get_available_bytes() >= 2:
		for i in sp.get_u16():  # who is on, so friends can be pointed out
			var nick := _str(sp)
			var fp := _str(sp)
			if friends.has(fp):
				here.append(friends[fp] if friends[fp] != "" else nick)
	var text := "online: %d playing" % count
	if not here.is_empty():
		text += ", friends here: " + ", ".join(here)
	return text
