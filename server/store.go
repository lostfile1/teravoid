package main

// Disk storage. Untouched terrain is never stored: it is regenerated from
// the seed. Only chunks a player has edited or built in are saved, grouped
// 16x16 into compressed region files that are rewritten atomically.

import (
	"bytes"
	"compress/flate"
	"encoding/gob"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"
)

const (
	KindBox = iota + 1
	KindWedge
	KindComputer
	KindSwitch
	KindLamp
	KindTimer
	KindGate
	KindPlant    // a plant somebody planted; Ch picks the species
	KindDisplay  // shows the screen of the computer named in Text
	KindTerminal // typing at it sends a message to the computer named in Text
	KindDoor     // slides up out of the way while its channel is on
	KindSlider   // slides sideways by its own width while its channel is on
	KindLift     // rises by Text metres (default 4) while its channel is on, carrying whoever stands on it
	KindPiston   // pushes forward by Text metres (default 2) while its channel is on
	KindSign     // shows Text
	KindSeat     // press E to sit
	KindPlate    // pressure plate: its channel is on while someone stands on it
	KindTripwire // walk-through beam: its channel is on while someone is inside it
	KindCylinder // round pillar
	KindSphere   // ball
	KindArch     // doorway with a round top
	KindCamera   // tells the computer named in Text who comes near and who leaves
	KindSpeaker  // plays tunes sent to the name in Text
	KindAnd      // logic gate: its channel is on while every input (Ports) is on
	KindOr       // logic gate: on while any input is on
	KindNot      // logic gate: on while its input is off
	KindDelay    // logic gate: follows its input Text seconds later (default 1)
	KindDisk     // holds a Lua module in Text; computers within 16 m can require() it
	KindTill     // a shop counter: Text is price, what for, seconds; pressing E pays and switches its channel on
	KindRadio    // Text is a frequency; computers within 16 m broadcast and listen on it
	KindVendor   // a shop counter that hands something over: Text is price, what it is, "build <name>" or "letter <text>"
	kindMax      = KindVendor

	maxObjectsPerChunk = 2048
	maxTextLen         = vmMaxSource
)

// Object is anything placed in the world. Position is the centre of its
// base, in quarter metres from the chunk corner; size is in half metres.
type Object struct {
	ID         uint32
	Kind       uint8
	X, Y, Z    int16
	Rot        uint8
	SX, SY, SZ uint8
	Color      uint8
	Ch         uint16
	Owner      string
	Coder      string // a computer: who last wrote its program, whose money it handles ("" = the owner)
	Text       string
	Data       map[string]string // a computer's saved values (never sent to clients)
	Ports      []uint16          // a computer: the channels wired to it, in the order they were wired; a logic gate: its inputs
}

type ChunkData struct {
	Heights  []int16   // nil = terrain not edited here
	NoPlants [4]uint64 // 16x16 cells of 4 m: bit set = plants cleared there
	Objects  []Object
	NextID   uint32
}

type region struct {
	chunks  map[[2]int64]*ChunkData
	dirty   bool
	lastUse time.Time
}

type Store struct {
	dir     string
	regions map[[2]int64]*region
	onLoad  func(cx, cz int64, cd *ChunkData)
}

func NewStore(dir string) *Store {
	os.MkdirAll(filepath.Join(dir, "regions"), 0o755)
	return &Store{dir: dir, regions: map[[2]int64]*region{}}
}

func (st *Store) path(rk [2]int64) string {
	return filepath.Join(st.dir, "regions", fmt.Sprintf("r.%d.%d.bin", rk[0], rk[1]))
}

func (st *Store) region(cx, cz int64, create bool) *region {
	rk := [2]int64{cx >> 4, cz >> 4}
	if r, ok := st.regions[rk]; ok {
		r.lastUse = time.Now()
		return r
	}
	r := &region{chunks: map[[2]int64]*ChunkData{}, lastUse: time.Now()}
	f, err := os.Open(st.path(rk))
	if err == nil {
		err = gob.NewDecoder(flate.NewReader(f)).Decode(&r.chunks)
		f.Close()
		if err != nil {
			// keep the damaged file for inspection instead of overwriting it
			bad := st.path(rk) + fmt.Sprintf(".damaged-%d", time.Now().Unix())
			os.Rename(st.path(rk), bad)
			log.Printf("region %v unreadable (%v); moved to %s", rk, err, bad)
			r.chunks = map[[2]int64]*ChunkData{}
		}
	} else if !create {
		return nil
	}
	st.regions[rk] = r
	if st.onLoad != nil {
		for k, cd := range r.chunks {
			st.onLoad(k[0], k[1], cd)
		}
	}
	return r
}

func (st *Store) Get(cx, cz int64) *ChunkData {
	r := st.region(cx, cz, false)
	if r == nil {
		return nil
	}
	return r.chunks[[2]int64{cx, cz}]
}

// Ensure returns the chunk's stored data, creating it, and marks it changed.
func (st *Store) Ensure(cx, cz int64) *ChunkData {
	r := st.region(cx, cz, true)
	r.dirty = true
	k := [2]int64{cx, cz}
	cd := r.chunks[k]
	if cd == nil {
		cd = &ChunkData{}
		r.chunks[k] = cd
	}
	return cd
}

func (st *Store) Flush() {
	for rk, r := range st.regions {
		if !r.dirty {
			continue
		}
		var buf bytes.Buffer
		zw, _ := flate.NewWriter(&buf, flate.BestSpeed)
		err := gob.NewEncoder(zw).Encode(r.chunks)
		if err == nil {
			err = zw.Close()
		}
		if err == nil {
			err = writeAtomic(st.path(rk), buf.Bytes())
		}
		if err != nil {
			log.Printf("saving region %v failed: %v (will retry)", rk, err)
			continue
		}
		r.dirty = false
	}
}

// Unload drops clean regions that haven't been touched for a while and that
// keep() doesn't want in memory.
func (st *Store) Unload(idle time.Duration, keep func(rk [2]int64, r *region) bool) {
	for rk, r := range st.regions {
		if !r.dirty && time.Since(r.lastUse) > idle && !keep(rk, r) {
			delete(st.regions, rk)
		}
	}
}

func writeAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

func saveJSON(path string, v any) {
	b, err := json.MarshalIndent(v, "", " ")
	if err == nil {
		err = writeAtomic(path, b)
	}
	if err != nil {
		log.Printf("saving %s failed: %v", path, err)
	}
}

func loadJSON(path string, v any) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	if err := json.Unmarshal(b, v); err != nil {
		log.Printf("%s is unreadable: %v", path, err)
		return false
	}
	return true
}
