extends RefCounted
## TCP connection to a TeraVoid server.
## Frame: [u32 length][u8 type][payload], little-endian.

signal connected
signal disconnected(reason: String)
signal message(type: int, data: StreamPeerBuffer)
signal sent(type: int)  # something was sent to the server (the guided start watches for first tries)

const PROTO_VERSION := 20

# client -> server
const HELLO := 0x01
const MOVE := 0x02
const CHUNK_REQ := 0x03
const CHAT := 0x04
const AUTH := 0x05
const EDIT := 0x06
const PLACE := 0x07
const REMOVE := 0x08
const USE := 0x09
const SET_TEXT := 0x0A
const SET_CH := 0x16
const WIRE := 0x17
const AVATAR_BEGIN := 0x0B
const AVATAR_DATA := 0x0C
const AVATAR_GET := 0x0D
const AVATAR_CLEAR := 0x0E
const INPUT := 0x0F
const MAP_REQ := 0x10
const UNDO := 0x11
const VOICE := 0x13

# server -> client
const WELCOME := 0x81
const CHUNK := 0x82
const STATE := 0x83
const JOIN := 0x84
const LEAVE := 0x85
const CHAT_OUT := 0x86
const ERROR := 0x87
const CHALLENGE := 0x88
const OBJ_ADD := 0x89
const OBJ_DEL := 0x8A
const CHANNELS := 0x8B
const SCREEN := 0x8C
const AVATAR_INFO := 0x8D
const AVATAR_FILE := 0x8E
const TELEPORT := 0x8F
const AVATAR_NEED := 0x90
const MAP_DATA := 0x91
const VOICE_OUT := 0x93
const BEEP := 0x94
const TUNE := 0x96
const CREATURES := 0x97
const LANDMARKS := 0x98
const TOAST := 0x99
const WEATHER := 0x9A
const RANK := 0x9B
const SECURE := 0x20  # sent first, unencrypted: start encryption
const BUILD_PUT := 0x21   # share a blueprint with the server, in parts
const BUILD_GET := 0x22   # ask for a shared blueprint
const BUILD_DATA := 0xA1  # a shared blueprint arrives
const MONEY := 0xA2       # how much money the player has
const MARKS_ASK := 0x23   # ask for the map's markers
const MARKS := 0xA3       # plots, landmarks, jobs, friends: the markers on the map
const GOTO := 0xA4        # a gate leads to another server
const CERT := 0xA0    # the server's answer: its certificate
const ERROR_MSG := 0x87

const MAX_FRAME := 1 << 20
const CONNECT_TIMEOUT_MS := 8000

enum { IDLE, CONNECTING, ASKING, SECURING, ONLINE }

## Every server has an identity (a certificate it made for itself). The first
## time we join a server we remember its identity; after that we refuse to
## carry on if it is ever different, because that is what someone listening
## in between would look like. The file maps "host:port" to a fingerprint.
const KNOWN_FILE := "user://known_servers.json"
const CERT_NAME := "teravoid"  # the name inside every server's certificate

var _tcp := StreamPeerTCP.new()
var _tls: StreamPeerTLS = null
var _rx := PackedByteArray()
var _state := IDLE
var _started := 0
var _where := ""          # "host:port" of the server being joined
var _mark := ""           # its identity's fingerprint (hex), once it has sent it

var trust_new := false    # set before open(): accept a changed identity this once
var identity_changed := false  # why the last connection was refused
var identity_note := ""   # a line about the server's identity, for the chat


func is_online() -> bool:
	return _state == ONLINE


func open(host: String, port: int) -> void:
	close()
	_tcp = StreamPeerTCP.new()
	_tls = null
	_rx = PackedByteArray()
	_where = "%s:%d" % [host.to_lower(), port]
	_mark = ""
	identity_changed = false
	identity_note = ""
	if _tcp.connect_to_host(host, port) != OK:
		disconnected.emit("could not start connection")
		return
	_state = CONNECTING
	_started = Time.get_ticks_msec()


func close() -> void:
	if _state != IDLE:
		if _tls != null:
			_tls.disconnect_from_stream()
		_tcp.disconnect_from_host()
	_state = IDLE


func _drop(reason: String) -> void:
	if _state == IDLE:
		return
	close()
	disconnected.emit(reason)


static func known_servers() -> Dictionary:
	var known = JSON.parse_string(FileAccess.get_file_as_string(KNOWN_FILE)) if FileAccess.file_exists(KNOWN_FILE) else null
	return known if known is Dictionary else {}


static func _remember(where: String, mark: String) -> void:
	var known := known_servers()
	known[where] = mark
	var f := FileAccess.open(KNOWN_FILE, FileAccess.WRITE)
	if f != null:
		f.store_string(JSON.stringify(known, "  "))


## The start of a fingerprint in groups of four, easy to compare by eye.
static func short_mark(mark: String) -> String:
	return "%s %s %s %s" % [mark.substr(0, 4), mark.substr(4, 4), mark.substr(8, 4), mark.substr(12, 4)]


## The fingerprint of a certificate: SHA-256 of its contents, in hex.
static func cert_mark(pem: String) -> String:
	var body := ""
	for line in pem.split("\n"):
		line = line.strip_edges()
		if line != "" and not line.begins_with("-----"):
			body += line
	var der := Marshalls.base64_to_raw(body)
	if der.is_empty():
		return ""
	var h := HashingContext.new()
	h.start(HashingContext.HASH_SHA256)
	h.update(der)
	return h.finish().hex_encode()


## The server has sent its certificate: check it is the one we know, then
## switch the connection over to TLS, accepting only that certificate.
func _got_cert(pem: String) -> void:
	_mark = cert_mark(pem)
	var cert := X509Certificate.new()
	if _mark == "" or cert.load_from_string(pem) != OK:
		_drop("the server sent an identity that cannot be read")
		return
	var known: String = known_servers().get(_where, "")
	if known != "" and known != _mark and not trust_new:
		identity_changed = true
		_drop("STOP: this server's identity has changed since your last visit (was %s, now %s). Only carry on if its owner says it was reinstalled or moved; otherwise someone may be listening in between." % [short_mark(known), short_mark(_mark)])
		return
	if known == "":
		identity_note = "encrypted. First visit: remembering this server's identity, %s" % short_mark(_mark)
	elif known != _mark:
		identity_note = "encrypted. Now trusting this server's new identity, %s" % short_mark(_mark)
	else:
		identity_note = "encrypted, and the server's identity is the one remembered (%s)" % short_mark(_mark)
	trust_new = false
	_tls = StreamPeerTLS.new()
	if _tls.connect_to_stream(_tcp, CERT_NAME, TLSOptions.client(cert)) != OK:
		_drop("could not start encryption")
		return
	_rx = PackedByteArray()
	_state = SECURING


func poll() -> void:
	if _state == IDLE:
		return
	if _state != ONLINE and Time.get_ticks_msec() - _started > CONNECT_TIMEOUT_MS:
		_drop("connection timed out")
		return
	if _state == SECURING or _state == ONLINE:
		_tls.poll()
		match _tls.get_status():
			StreamPeerTLS.STATUS_HANDSHAKING:
				pass
			StreamPeerTLS.STATUS_CONNECTED:
				if _state == SECURING:
					_state = ONLINE
					_remember(_where, _mark)
					connected.emit()
				var n := _tls.get_available_bytes()
				if n > 0:
					var res: Array = _tls.get_data(n)
					if res[0] != OK:
						_drop("read error")
						return
					_rx.append_array(res[1])
					_parse()
			_:
				_drop("could not set up encryption with the server" if _state == SECURING else "connection lost")
		return
	_tcp.poll()
	match _tcp.get_status():
		StreamPeerTCP.STATUS_CONNECTING:
			pass
		StreamPeerTCP.STATUS_CONNECTED:
			if _state == CONNECTING:
				_state = ASKING
				_tcp.set_no_delay(true)
				_tcp.put_data(PackedByteArray([1, 0, 0, 0, SECURE]))
			var n := _tcp.get_available_bytes()
			if n > 0:
				var res: Array = _tcp.get_data(n)
				if res[0] != OK:
					_drop("read error")
					return
				_rx.append_array(res[1])
			if _rx.size() >= 4:  # the one unencrypted answer: the certificate, or a refusal
				var size := _rx.decode_u32(0)
				if size < 1 or size > 16384:
					_drop("this is not a TeraVoid server, or it is too old for encryption")
				elif _rx.size() >= 4 + size:
					var sp := StreamPeerBuffer.new()
					sp.data_array = _rx.slice(4, 4 + size)
					var type := sp.get_u8()
					if type == CERT:
						_got_cert(get_str(sp))
					elif type == ERROR_MSG:
						_drop(get_str(sp))
					else:
						_drop("this server is too old for encryption: it needs updating")
		_:
			_drop("could not connect" if _state == CONNECTING else "connection lost")


func _parse() -> void:
	var off := 0
	while _state == ONLINE and _rx.size() - off >= 4:
		var n := _rx.decode_u32(off)
		if n < 1 or n > MAX_FRAME:
			_drop("bad data from server")
			return
		if _rx.size() - off < 4 + n:
			break
		var sp := StreamPeerBuffer.new()
		sp.data_array = _rx.slice(off + 4, off + 4 + n)
		off += 4 + n
		message.emit(sp.get_u8(), sp)
	if _state == ONLINE:
		_rx = _rx.slice(off)


func begin(type: int) -> StreamPeerBuffer:
	var sp := StreamPeerBuffer.new()
	sp.put_u32(0)
	sp.put_u8(type)
	return sp


func finish(sp: StreamPeerBuffer) -> void:
	if _state != ONLINE:
		return
	var data := sp.data_array
	data.encode_u32(0, data.size() - 4)
	sent.emit(data[4])
	if _tls.put_data(data) != OK:
		_drop("write error")


static func put_str(sp: StreamPeerBuffer, s: String) -> void:
	var b := s.to_utf8_buffer()
	sp.put_u16(b.size())
	sp.put_data(b)


static func get_str(sp: StreamPeerBuffer) -> String:
	var n := sp.get_u16()
	if n == 0:
		return ""
	return (sp.get_data(n)[1] as PackedByteArray).get_string_from_utf8()


## Object wire format <-> Dictionary (positions and sizes in metres).
static func get_obj(sp: StreamPeerBuffer) -> Dictionary:
	var o := {}
	o.id = sp.get_u32()
	o.kind = sp.get_u8()
	o.x = sp.get_16() / 4.0
	o.y = sp.get_16() / 4.0
	o.z = sp.get_16() / 4.0
	o.rot = sp.get_u8()
	o.sx = sp.get_u8() / 2.0
	o.sy = sp.get_u8() / 2.0
	o.sz = sp.get_u8() / 2.0
	o.color = sp.get_u8()
	o.ch = sp.get_u16()
	o.text = get_str(sp)
	var ports: Array = []  # a computer's wires: the channels joined to it
	for i in sp.get_u8():
		ports.append(sp.get_u16())
	o.ports = ports
	return o


static func put_obj(sp: StreamPeerBuffer, o: Dictionary) -> void:
	sp.put_u32(0)
	sp.put_u8(o.kind)
	sp.put_16(roundi(o.x * 4.0))
	sp.put_16(roundi(o.y * 4.0))
	sp.put_16(roundi(o.z * 4.0))
	sp.put_u8(o.rot)
	sp.put_u8(roundi(o.sx * 2.0))
	sp.put_u8(roundi(o.sy * 2.0))
	sp.put_u8(roundi(o.sz * 2.0))
	sp.put_u8(o.color)
	sp.put_u16(o.ch)
	put_str(sp, o.text)
