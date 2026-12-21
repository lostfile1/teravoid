extends Node
## Proximity voice chat. Hold the talk key and your microphone is sent to the
## players near you, who hear it coming from where your avatar stands.
##
## Speech is sent as 16 kHz mono, compressed to one byte per sample with
## mu-law (the same trick old phone lines used): about 16 kB per second while
## someone is talking and nothing at all while they are not.

const RATE := 16000
const FRAME := 640                # samples per packet = 40 ms
const MU := 255.0

var enabled := false
var mic: AudioStreamPlayer
var capture: AudioEffectCapture
var bus := -1
var pending := PackedFloat32Array()   # 16 kHz samples waiting to fill a packet
var resample_pos := 0.0


func set_enabled(on: bool) -> void:
	enabled = on
	if on and mic == null:
		# a silent bus that only exists so the capture effect can listen to the mic
		bus = AudioServer.bus_count
		AudioServer.add_bus(bus)
		AudioServer.set_bus_name(bus, "Mic")
		AudioServer.set_bus_volume_db(bus, -80.0)
		capture = AudioEffectCapture.new()
		capture.buffer_length = 0.5
		AudioServer.add_bus_effect(bus, capture)
		mic = AudioStreamPlayer.new()
		mic.stream = AudioStreamMicrophone.new()
		mic.bus = "Mic"
		add_child(mic)
	if mic != null:
		if on and not mic.playing:
			mic.play()
		elif not on:
			mic.stop()


static func encode(samples: PackedFloat32Array) -> PackedByteArray:
	var out := PackedByteArray()
	out.resize(samples.size())
	var k := 1.0 / log(1.0 + MU)
	for i in samples.size():
		var x := clampf(samples[i], -1.0, 1.0)
		var y := signf(x) * log(1.0 + MU * absf(x)) * k
		out[i] = int(round((y + 1.0) * 127.5))
	return out


static func decode(data: PackedByteArray) -> PackedFloat32Array:
	var out := PackedFloat32Array()
	out.resize(data.size())
	for i in data.size():
		var y := data[i] / 127.5 - 1.0
		out[i] = signf(y) * (pow(1.0 + MU, absf(y)) - 1.0) / MU
	return out


## Call every frame. While talking is true, returns the packets that are
## ready to send; otherwise throws away whatever the microphone picked up.
func poll(talking: bool) -> Array[PackedByteArray]:
	var packets: Array[PackedByteArray] = []
	if not enabled or capture == null:
		return packets
	var n := capture.get_frames_available()
	if n <= 0:
		return packets
	var frames := capture.get_buffer(n)
	if not talking:
		pending.clear()
		return packets
	# the sound card runs at 44.1 or 48 kHz; pick every nth sample to get 16 kHz
	var step := AudioServer.get_mix_rate() / float(RATE)
	while resample_pos < frames.size():
		var f: Vector2 = frames[int(resample_pos)]
		pending.append((f.x + f.y) * 0.5)
		resample_pos += step
	resample_pos -= frames.size()
	return take_packets()


## Split whatever is waiting into whole packets.
func take_packets() -> Array[PackedByteArray]:
	var packets: Array[PackedByteArray] = []
	while pending.size() >= FRAME:
		packets.append(encode(pending.slice(0, FRAME)))
		pending = pending.slice(FRAME)
	return packets


## Play a packet from another player at their avatar. Returns how loud it was
## (0..1), which is handy for showing who is talking.
func play(at: Node3D, data: PackedByteArray) -> float:
	var player: AudioStreamPlayer3D = at.get_node_or_null("voice")
	if player == null:
		player = AudioStreamPlayer3D.new()
		player.name = "voice"
		var gen := AudioStreamGenerator.new()
		gen.mix_rate = RATE
		gen.buffer_length = 0.6
		player.stream = gen
		player.unit_size = 12.0       # clearly audible out to a dozen metres, fading after
		player.max_distance = 110.0
		player.position = Vector3(0, 1.6, 0)
		at.add_child(player)
	if not player.playing:
		player.play()
	var pb := player.get_stream_playback() as AudioStreamGeneratorPlayback
	var samples := decode(data)
	var peak := 0.0
	if pb != null:
		var room := pb.get_frames_available()
		for i in mini(samples.size(), room):
			pb.push_frame(Vector2(samples[i], samples[i]))
	for v in samples:
		peak = maxf(peak, absf(v))
	return peak
