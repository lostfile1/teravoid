package main

import (
	"encoding/binary"
	"math"
)

// Wire format: every frame is [u32 length][u8 type][payload], little-endian.
// str = u16 length + UTF-8. obj = u32 id, u8 kind, i16 x,y,z, u8 rot,
// u8 sx,sy,sz, u8 color, u16 channel, str text.
const (
	ProtoVersion   = 20
	MaxClientFrame = 70 * 1024

	// client -> server
	MsgHello       = 0x01 // u16 version, str nickname, str public key (PEM)
	MsgMove        = 0x02 // i64 cx, i64 cz, f32 x, f32 y, f32 z, f32 yaw, u8 emote
	MsgChunkReq    = 0x03 // i64 cx, i64 cz
	MsgChat        = 0x04 // str text ("/..." = server command)
	MsgAuth        = 0x05 // str signature of the challenge
	MsgEdit        = 0x06 // i64 cx, i64 cz, f32 x, f32 z, u8 mode (1 raise 2 lower 3 flatten 4 smooth 5 clear plants 6 regrow), f32 radius, f32 strength
	MsgPlace       = 0x07 // i64 cx, i64 cz, obj (id ignored); optionally followed by u32 paste group (0 = none), u8 n, n x u16 ports
	MsgRemove      = 0x08 // i64 cx, i64 cz, u32 id
	MsgUse         = 0x09 // i64 cx, i64 cz, u32 id
	MsgSetCh       = 0x16 // i64 cx, i64 cz, u32 id, u16 channel (a device: move to that channel, 0 = unwired; a computer: add or drop that port, 0 = drop all)
	MsgWire        = 0x17 // i64 cx, i64 cz, u32 id, i64 cx, i64 cz, u32 id: join two pieces with a wire
	MsgSetText     = 0x0A // i64 cx, i64 cz, u32 id, u8 action (0 save, 1 save+run, 2 stop), str text
	MsgAvatarBegin = 0x0B // u8 kind, u32 size, 32 bytes sha256
	MsgAvatarData  = 0x0C // u32 n, n bytes
	MsgAvatarGet   = 0x0D // 32 bytes sha256
	MsgAvatarClear = 0x0E
	MsgInput       = 0x0F // i64 cx, i64 cz, u32 id, str text (typed at a terminal or computer)
	MsgMapReq      = 0x10
	MsgUndo        = 0x11 // undo your last build, removal, paste or brush stroke
	MsgPing        = 0x12 // instead of Hello: ask who is home, then the server hangs up
	MsgSecure      = 0x20 // the first thing a client sends: start encryption. The server answers MsgCert, then both sides switch to TLS
	MsgBuildPut    = 0x21 // str name, u32 total bytes, u32 offset, then the bytes of this part: share a blueprint with the server
	MsgBuildGet    = 0x22 // str name: ask for a shared blueprint
	MsgMapAsk      = 0x23 // nothing: ask for the map's markers
	MsgVoice       = 0x13 // u16 n, n bytes of mu-law speech at 16 kHz
	MsgDirAnnounce = 0x14 // to a directory: str public address of a game server to list
	MsgDirList     = 0x15 // to a directory: ask for its list

	// server -> client
	MsgWelcome    = 0x81 // u32 id, str tag, i64 cx, i64 cz, f32 x, f32 y, f32 z, u8 admin, u8 avatars on, u64 seed
	MsgChunk      = 0x82 // i64 cx, i64 cz, int16[33*33] heights (1/16 m), u64[4] cleared-plants mask, u16 n, n obj
	MsgState      = 0x83 // u32 id, i64 cx, i64 cz, f32 x, f32 y, f32 z, f32 yaw, u8 emote
	MsgJoin       = 0x84 // u32 id, str nickname, str tag, u8 avatar kind, 32 bytes avatar hash, str key fingerprint
	MsgLeave      = 0x85 // u32 id
	MsgChatOut    = 0x86 // str from, str text, str rank prefix ("" = none), u8 r, u8 g, u8 b (the prefix colour)
	MsgError      = 0x87 // str reason (connection closes after)
	MsgChallenge  = 0x88 // 32 random bytes
	MsgObjAdd     = 0x89 // i64 cx, i64 cz, obj (also used to update an object)
	MsgObjDel     = 0x8A // i64 cx, i64 cz, u32 id
	MsgChannels   = 0x8B // u16 n, n x (u16 channel, f32 value)
	MsgScreen     = 0x8C // i64 cx, i64 cz, u32 id, u8 running, u8 text columns, str text, u16 n, n x (u8 x1, y1, x2, y2, colour)
	MsgAvatarInfo = 0x8D // u32 id, u8 kind, 32 bytes hash
	MsgAvatarFile = 0x8E // 32 bytes hash, u8 kind, u32 total, u32 offset, u32 n, n bytes
	MsgTeleport   = 0x8F // i64 cx, i64 cz, f32 x, f32 y, f32 z, u8 why (0 gate, 1 command, 2 moved too fast: put back)
	MsgAvatarNeed = 0x90 // u8 need upload (1) or already stored (0)
	MsgMapData    = 0x91 // u16 n, n x (str gate name, i64 cx, i64 cz)
	MsgPong       = 0x92 // u16 protocol version, str server name, u16 players online, u16 n, n x (str nickname, str key fingerprint)
	MsgVoiceOut   = 0x93 // u32 player id, u16 n, n bytes
	MsgBeep       = 0x94 // i64 cx, i64 cz, u32 id, u16 hertz, u16 milliseconds
	MsgDirData    = 0x95 // u16 n, n x (str name, str address, u16 players)
	MsgTune       = 0x96 // i64 cx, i64 cz, u32 id of the speaker, str notes
	MsgLandmarks  = 0x98 // u8 n, n x (i64 cx, i64 cz, f32 x, f32 y, f32 z, u8 kind, u8 found, str name): the landmarks around you
	MsgToast      = 0x99 // u8 kind (0 achievement, 1 discovery, 2 notice, 3 mail, 4 a request for money), str title, str text
	MsgWeather    = 0x9A // u8 level: 0 calm .. 255 tempest, from the server's own load
	MsgRank       = 0x9B // u32 id, str rank prefix, u8 r, u8 g, u8 b: what to write above a player
	MsgCert       = 0xA0 // str certificate (PEM): the server's identity, sent unencrypted in answer to MsgSecure
	MsgBuildData  = 0xA1 // str name, str author, u32 n, n bytes: a shared blueprint (the text of a .tvbp file)
	MsgMap        = 0xA3 // u16 n, then n times: u8 kind, i64 cx, i64 cz, f32 x, f32 z, str label. Kinds: 0 spawn, 1 your plot, 2 a plot you may build in, 3 a landmark you found, 4 an open job, 5 a friend, 6 someone in your party, 7 a job you took
	MsgGoto       = 0xA4 // str address: a gate leads to another server; the game asks the player whether to go
	MsgMoney      = 0xA2 // u8 economy on, i64 balance, str currency name: the player's money, for the screen
	MsgCreatures  = 0x97 // u8 chunks, each: i64 cx, i64 cz, u8 n, n x (u8 kind, i16 x, i16 y, i16 z in 1/16 m, u8 heading, u8 state)
)

type wbuf struct{ b []byte }

func newMsg(t byte) *wbuf     { return &wbuf{b: []byte{0, 0, 0, 0, t}} }
func (w *wbuf) u8(v uint8)    { w.b = append(w.b, v) }
func (w *wbuf) u16(v uint16)  { w.b = binary.LittleEndian.AppendUint16(w.b, v) }
func (w *wbuf) u32(v uint32)  { w.b = binary.LittleEndian.AppendUint32(w.b, v) }
func (w *wbuf) u64(v uint64)  { w.b = binary.LittleEndian.AppendUint64(w.b, v) }
func (w *wbuf) i64(v int64)   { w.u64(uint64(v)) }
func (w *wbuf) f32(v float32) { w.u32(math.Float32bits(v)) }
func (w *wbuf) raw(b []byte)  { w.b = append(w.b, b...) }
func (w *wbuf) str(s string) {
	if len(s) > 0xFFFF {
		s = s[:0xFFFF]
	}
	w.u16(uint16(len(s)))
	w.b = append(w.b, s...)
}
func (w *wbuf) obj(o *Object) {
	w.u32(o.ID)
	w.u8(o.Kind)
	w.u16(uint16(o.X))
	w.u16(uint16(o.Y))
	w.u16(uint16(o.Z))
	w.u8(o.Rot)
	w.u8(o.SX)
	w.u8(o.SY)
	w.u8(o.SZ)
	w.u8(o.Color)
	w.u16(o.Ch)
	w.str(o.Text)
	w.u8(uint8(len(o.Ports))) // a computer's wires (server to client only)
	for _, c := range o.Ports {
		w.u16(c)
	}
}
func (w *wbuf) done() []byte {
	binary.LittleEndian.PutUint32(w.b, uint32(len(w.b)-4))
	return w.b
}

type rbuf struct {
	b   []byte
	bad bool
}

func (r *rbuf) take(n int) []byte {
	if r.bad || n < 0 || len(r.b) < n {
		r.bad = true
		return make([]byte, max(n, 0))
	}
	v := r.b[:n]
	r.b = r.b[n:]
	return v
}
func (r *rbuf) u8() uint8    { return r.take(1)[0] }
func (r *rbuf) u16() uint16  { return binary.LittleEndian.Uint16(r.take(2)) }
func (r *rbuf) u32() uint32  { return binary.LittleEndian.Uint32(r.take(4)) }
func (r *rbuf) i64() int64   { return int64(binary.LittleEndian.Uint64(r.take(8))) }
func (r *rbuf) f32() float32 { return math.Float32frombits(binary.LittleEndian.Uint32(r.take(4))) }
func (r *rbuf) str() string {
	n := int(r.u16())
	if r.bad || len(r.b) < n {
		r.bad = true
		return ""
	}
	return string(r.take(n))
}
func (r *rbuf) obj() Object {
	return Object{
		ID: r.u32(), Kind: r.u8(), X: int16(r.u16()), Y: int16(r.u16()), Z: int16(r.u16()),
		Rot: r.u8(), SX: r.u8(), SY: r.u8(), SZ: r.u8(), Color: r.u8(), Ch: r.u16(), Text: r.str(),
	}
}
