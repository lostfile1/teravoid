// Vectrex-style vector drawing: unshaded vertex colour that fades to black
// with distance. Lines use pull < 1 so they are drawn slightly nearer than
// the black fill they sit on; px_offset shifts a pass by whole pixels, which
// is how lines are made thicker.
shader_type spatial;
render_mode unshaded, skip_vertex_transform, fog_disabled, cull_disabled;

uniform float fade_start = 120.0;
uniform float fade_end = 400.0;
uniform float boost = 1.15;
uniform float thin_from = 70.0;  // beyond this many metres lines dim, so dense far-off grids do not merge into a solid glare
uniform float thin_floor = 0.2;
uniform float pull = 0.997;
uniform vec2 px_offset = vec2(0.0);
uniform float sway = 0.0; // plants: metres of wind sway, scaled by vertex alpha
uniform float bob = 0.0;  // water: metres of up-and-down ripple

varying float dist;

void vertex() {
	float wind = sin(TIME * 1.3 + VERTEX.x * 0.31 + VERTEX.z * 0.23) + 0.5 * sin(TIME * 2.9 + VERTEX.z * 0.7);
	VERTEX.y += sin(TIME * 1.6 + VERTEX.x * 0.45 + VERTEX.z * 0.3) * bob;
	VERTEX.x += wind * sway * COLOR.a;
	VERTEX.z += wind * 0.6 * sway * COLOR.a;
	VERTEX = (MODELVIEW_MATRIX * vec4(VERTEX, 1.0)).xyz;
	dist = length(VERTEX);
	VERTEX *= pull;
	vec4 clip = PROJECTION_MATRIX * vec4(VERTEX, 1.0);
	clip.xy += px_offset * 2.0 / VIEWPORT_SIZE * clip.w;
	POSITION = clip;
}

void fragment() {
	float k = 1.0 - smoothstep(fade_start, fade_end, dist);
	float thin = clamp(thin_from / max(dist, 1.0), thin_floor, 1.0);
	ALBEDO = COLOR.rgb * boost * k * thin;
}
