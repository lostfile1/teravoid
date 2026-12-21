// The night sky: points that twinkle, each at its own pace.
shader_type spatial;
render_mode unshaded, fog_disabled;

varying float phase;

void vertex() {
	phase = fract(sin(dot(VERTEX, vec3(12.9898, 78.233, 37.719))) * 43758.5453);
	POINT_SIZE = 1.5 + phase * 1.8;
}

void fragment() {
	float twinkle = 0.72 + 0.28 * sin(TIME * (0.6 + phase * 2.4) + phase * 6.2831);
	ALBEDO = COLOR.rgb * twinkle;
}
