extends RefCounted
## One look for every menu, button and text box: dark glass panels with thin
## neon edges, to match the vector world behind them.

const INK := Color(0.03, 0.02, 0.07)
const CYAN := Color("00e5ff")
const PINK := Color("ff2e97")
const TEXT := Color("e8ecff")
const DIM := Color("8c95b8")


static func box(bg: Color, edge: Color, width := 1, margin := 8.0, radius := 3) -> StyleBoxFlat:
	var s := StyleBoxFlat.new()
	s.bg_color = bg
	s.border_color = edge
	s.set_border_width_all(width)
	s.set_corner_radius_all(radius)
	s.set_content_margin_all(margin)
	return s


static func build() -> Theme:
	var t := Theme.new()
	t.default_font_size = 15
	var glass := Color(INK.r, INK.g, INK.b, 0.9)
	var none := StyleBoxEmpty.new()

	# buttons: quiet until you point at them
	t.set_stylebox("normal", "Button", box(Color(0.07, 0.06, 0.14, 0.92), Color(CYAN.r, CYAN.g, CYAN.b, 0.45)))
	t.set_stylebox("hover", "Button", box(Color(0.0, 0.25, 0.32, 0.95), CYAN))
	t.set_stylebox("pressed", "Button", box(Color(0.35, 0.05, 0.2, 0.95), PINK))
	t.set_stylebox("disabled", "Button", box(Color(0.05, 0.05, 0.08, 0.8), Color(DIM.r, DIM.g, DIM.b, 0.3)))
	t.set_stylebox("focus", "Button", box(Color(0, 0, 0, 0), PINK))
	t.set_color("font_color", "Button", TEXT)
	t.set_color("font_hover_color", "Button", Color.WHITE)
	t.set_color("font_pressed_color", "Button", Color.WHITE)
	t.set_color("font_disabled_color", "Button", DIM)

	# text boxes
	for kind in ["LineEdit", "TextEdit", "CodeEdit"]:
		t.set_stylebox("normal", kind, box(glass, Color(CYAN.r, CYAN.g, CYAN.b, 0.4), 1, 7.0))
		t.set_stylebox("focus", kind, box(glass, CYAN, 1, 7.0))
		t.set_stylebox("read_only", kind, box(glass, Color(DIM.r, DIM.g, DIM.b, 0.3), 1, 7.0))
		t.set_color("font_color", kind, TEXT)
		t.set_color("font_placeholder_color", kind, DIM)
		t.set_color("caret_color", kind, CYAN)
		t.set_color("selection_color", kind, Color(PINK.r, PINK.g, PINK.b, 0.45))
	t.set_color("current_line_color", "TextEdit", Color(1, 1, 1, 0.04))
	t.set_color("current_line_color", "CodeEdit", Color(1, 1, 1, 0.06))
	t.set_color("line_number_color", "CodeEdit", Color(DIM.r, DIM.g, DIM.b, 0.8))
	t.set_color("brace_mismatch_color", "CodeEdit", PINK)
	t.set_color("code_folding_color", "CodeEdit", DIM)
	t.set_color("completion_background_color", "CodeEdit", Color(0.05, 0.04, 0.12))
	t.set_color("completion_selected_color", "CodeEdit", Color(0.0, 0.25, 0.32))
	t.set_color("completion_existing_color", "CodeEdit", Color(PINK.r, PINK.g, PINK.b, 0.25))
	t.set_stylebox("completion", "CodeEdit", box(Color(0.05, 0.04, 0.12, 0.98), CYAN, 1, 4.0))

	# lists
	t.set_stylebox("panel", "ItemList", box(glass, Color(CYAN.r, CYAN.g, CYAN.b, 0.4), 1, 6.0))
	t.set_stylebox("focus", "ItemList", none)
	t.set_stylebox("selected", "ItemList", box(Color(0.35, 0.05, 0.2, 0.9), PINK, 1, 4.0))
	t.set_stylebox("selected_focus", "ItemList", box(Color(0.35, 0.05, 0.2, 0.9), PINK, 1, 4.0))
	t.set_stylebox("hovered", "ItemList", box(Color(0.0, 0.25, 0.32, 0.6), Color(0, 0, 0, 0), 0, 4.0))
	t.set_stylebox("cursor", "ItemList", none)
	t.set_stylebox("cursor_unfocused", "ItemList", none)
	t.set_color("font_color", "ItemList", TEXT)
	t.set_color("font_selected_color", "ItemList", Color.WHITE)
	t.set_constant("v_separation", "ItemList", 6)

	# panels
	t.set_stylebox("panel", "PanelContainer", box(Color(INK.r, INK.g, INK.b, 0.95), PINK, 1, 14.0, 4))
	t.set_stylebox("panel", "Panel", box(Color(INK.r, INK.g, INK.b, 0.95), PINK, 1, 14.0, 4))

	# sliders and check boxes
	t.set_stylebox("slider", "HSlider", box(Color(0.12, 0.12, 0.2), Color(0, 0, 0, 0), 0, 3.0, 2))
	t.set_stylebox("grabber_area", "HSlider", box(CYAN, CYAN, 0, 3.0, 2))
	t.set_stylebox("grabber_area_highlight", "HSlider", box(PINK, PINK, 0, 3.0, 2))
	for state in ["normal", "hover", "pressed", "hover_pressed", "focus", "disabled"]:
		t.set_stylebox(state, "CheckBox", none)
	t.set_icon("unchecked", "CheckBox", _tick_box(false))
	t.set_icon("checked", "CheckBox", _tick_box(true))
	t.set_icon("unchecked_disabled", "CheckBox", _tick_box(false))
	t.set_icon("checked_disabled", "CheckBox", _tick_box(true))
	t.set_constant("h_separation", "CheckBox", 8)
	t.set_color("font_color", "CheckBox", TEXT)
	t.set_color("font_hover_color", "CheckBox", Color.WHITE)
	t.set_color("font_pressed_color", "CheckBox", CYAN)
	t.set_color("font_hover_pressed_color", "CheckBox", CYAN)

	t.set_color("font_color", "Label", TEXT)
	return t


## A tick box drawn to match the rest: an outlined square, filled in when on.
static func _tick_box(on: bool) -> ImageTexture:
	var n := 18
	var img := Image.create(n, n, false, Image.FORMAT_RGBA8)
	img.fill(Color(0, 0, 0, 0))
	var edge := CYAN if on else Color(DIM.r, DIM.g, DIM.b, 0.95)
	for i in range(1, n - 1):
		for w in 2:
			img.set_pixel(i, 1 + w, edge)
			img.set_pixel(i, n - 2 - w, edge)
			img.set_pixel(1 + w, i, edge)
			img.set_pixel(n - 2 - w, i, edge)
	if on:
		for y in range(5, n - 5):
			for x in range(5, n - 5):
				img.set_pixel(x, y, CYAN)
	return ImageTexture.create_from_image(img)
