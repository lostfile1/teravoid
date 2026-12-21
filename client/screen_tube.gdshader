// A soft darkening toward the corners of the screen, like the glass of an
// old vector display. Drawn over the world and under the HUD.
shader_type canvas_item;

uniform float strength = 0.55;

void fragment() {
	vec2 p = UV * 2.0 - 1.0;
	float d = dot(p * vec2(0.85, 1.0), p * vec2(0.85, 1.0));
	COLOR = vec4(0.0, 0.0, 0.0, smoothstep(0.45, 1.9, d) * strength);
}
