package main

// A server directory: a small list of game servers that anyone can run.
// There is no central one. Game servers announce themselves to the
// directories their owner chooses; players subscribe to the ones they trust.

import (
	"bufio"
	"encoding/binary"
	"io"
	"log"
	"net"
	"strings"
	"sync"
	"time"
)

type dirEntry struct {
	name    string
	players uint16
	seen    time.Time
	from    string // IP that announced it
}

const (
	dirTTL       = 3 * time.Minute
	dirMax       = 2000
	dirPerSource = 5
)

func readOne(conn net.Conn, max uint32) (byte, *rbuf, bool) {
	br := bufio.NewReader(conn)
	hdr := make([]byte, 4)
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.ReadFull(br, hdr); err != nil {
		return 0, nil, false
	}
	n := binary.LittleEndian.Uint32(hdr)
	if n < 1 || n > max {
		return 0, nil, false
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(br, buf); err != nil {
		return 0, nil, false
	}
	return buf[0], &rbuf{b: buf[1:]}, true
}

// pingServer asks a game server who it is. Used by directories to check
// that an announced address really is a TeraVoid server before listing it.
func pingServer(address string) (name string, players uint16, ok bool) {
	conn, err := net.DialTimeout("tcp", address, 4*time.Second)
	if err != nil {
		return
	}
	defer conn.Close()
	conn.SetWriteDeadline(time.Now().Add(4 * time.Second))
	if _, err := conn.Write(newMsg(MsgPing).done()); err != nil {
		return
	}
	t, r, good := readOne(conn, 16384)
	if !good || t != MsgPong {
		return
	}
	r.u16()
	name = cleanText(r.str(), 48, false)
	players = r.u16()
	return name, players, !r.bad
}

func runDirectory(addr string) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("TeraVoid server directory listening on %s", ln.Addr())
	var mu sync.Mutex
	entries := map[string]*dirEntry{}
	for {
		conn, err := ln.Accept()
		if err != nil {
			time.Sleep(100 * time.Millisecond)
			continue
		}
		go func() {
			defer conn.Close()
			defer func() { recover() }()
			t, r, ok := readOne(conn, 1024)
			if !ok {
				return
			}
			switch t {
			case MsgDirAnnounce:
				address := cleanText(r.str(), 128, false)
				if r.bad || address == "" || strings.ContainsAny(address, " \t") {
					return
				}
				src, _, _ := net.SplitHostPort(conn.RemoteAddr().String())
				mu.Lock()
				count := 0
				for _, e := range entries {
					if e.from == src {
						count++
					}
				}
				_, known := entries[address]
				full := !known && (count >= dirPerSource || len(entries) >= dirMax)
				mu.Unlock()
				if full {
					return
				}
				name, players, ok := pingServer(address) // only list what really answers
				if !ok {
					return
				}
				mu.Lock()
				entries[address] = &dirEntry{name, players, time.Now(), src}
				mu.Unlock()
			case MsgDirList:
				m := newMsg(MsgDirData)
				mu.Lock()
				for a, e := range entries {
					if time.Since(e.seen) > dirTTL {
						delete(entries, a)
					}
				}
				m.u16(uint16(min(len(entries), 500)))
				i := 0
				for a, e := range entries {
					if i++; i > 500 {
						break
					}
					m.str(e.name)
					m.str(a)
					m.u16(e.players)
				}
				mu.Unlock()
				conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
				conn.Write(m.done())
			}
		}()
	}
}

// announceLoop keeps this game server listed on the chosen directories.
func announceLoop(directories []string, public string) {
	for {
		for _, d := range directories {
			d = strings.TrimSpace(d)
			if d == "" {
				continue
			}
			conn, err := net.DialTimeout("tcp", d, 5*time.Second)
			if err != nil {
				continue
			}
			m := newMsg(MsgDirAnnounce)
			m.str(public)
			conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			conn.Write(m.done())
			time.Sleep(200 * time.Millisecond)
			conn.Close()
		}
		time.Sleep(time.Minute)
	}
}
