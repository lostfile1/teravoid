// Vector-style look for 3D avatars: black body with a glowing outline.
shader_type spatial;
render_mode unshaded, fog_disabled;

uniform vec3 tint : source_color = vec3(0.3, 0.95, 1.0);

void fragment() {
	float rim = 1.0 - abs(dot(normalize(NORMAL), normalize(VIEW)));
	ALBEDO = tint * (pow(rim, 2.5) * 1.6 + 0.15);
}
