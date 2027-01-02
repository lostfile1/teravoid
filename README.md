<p align="center"><img src="client/icon.png" width="128" height="128" alt="TeraVoid icon"></p>

# TeraVoid

![TeraVoid](screenshots/teravoid-screenshot.png)

Vectrex-style vector world: glowing lines on black, smooth terrain, Go server,
Godot client.

- **A world too big to run out of**, as exact at the far edge as at spawn.
- **Build and wire**: 41 pieces, doors and lifts that move, switches, logic
  gates, and wires laid along the ground.
- **Computers you program in Lua**, with screens, keyboards, sound, and
  radios that let them broadcast to each other across the world.
- **Money made by the players**: tills, vendors and computer-run shops, land
  plots, shared builds with a price, and a job board for paid work.
- **Other people**: friends, parties with their own chat, a map that
  remembers where you have been, and gates that lead to other servers.
- **Your own server in one file**: encrypted, with ranks, rollback of
  griefing, and nobody above you. Players are known by their keys.
- **Your own look**: GLB, VRM or ASCII-art avatars.

New in this version: a bigger **map**, **friends and parties**, a **guided
start** for new players, the **vendor** piece, talking on **radios**,
**gates to other servers**, and the game for **Mac**.

## Download

Ready-made builds are on the [releases page](https://github.com/lostfile1/teravoid/releases/latest). Nothing to install first.

| You want to | Download |
|---|---|
| Play on Linux | `TeraVoid-…-linux-x86_64.tar.gz` |
| Play on Windows | `TeraVoid-…-windows-x86_64.zip` |
| Play on a Mac | `TeraVoid-…-macos.zip` (Apple and Intel chips) |
| Run a server on Linux | `teravoid-server-…-linux-x86_64.tar.gz` (or `linux-arm64` for a Raspberry Pi) |
| Run a server on Windows | `teravoid-server-…-windows-x86_64.zip` |
| Run a server on a Mac | `teravoid-server-…-macos-arm64.tar.gz` (Apple chips) or `macos-x86_64` (Intel) |

Unpack, then start `TeraVoid` to play or `teravoid-server` to host; each
download has a short README. The game and the server must be the same
version. Windows will warn that the program is not signed by a company:
choose "More info", then "Run anyway". A Mac refuses the first time for the
same reason: open System Settings, Privacy & Security, and choose "Open
Anyway" (the download's README has the details). To build from source instead, read on.


## Run

Server (Go 1.23+, no dependencies, one `data/` folder holds the whole world):

    cd server
    go build -o teravoid-server .
    ./teravoid-server -addr :7777 -data data

Build it once and it starts at once every time after; build again only when
the code changes. (`go run .` works too, but it builds the program first
every time, which takes from a second to ten or more; the server's own
start-up line says how long the server itself took: "Ready in 7ms".)

Client: open `client/` in Godot 4.3 or newer and press Play. You start on the
server list: pick a server (it shows whether each one is up and how many are
playing) or type an address, then Connect. Give your server a name for other
people's lists with `-name "My world"`.

## Controls

| Key | Does |
| --- | --- |
| WASD, Shift, Space | move, run, jump |
| F | fly |
| 1 | walk mode (no tool) |
| 2 3 4 5 | raise, lower, flatten, smooth terrain (hold click; `[` `]` change size) |
| 6 | clear plants (hold click to clear, right-click to regrow) |
| 7 | build (click place, right-click remove, Tab piece, R turn, C colour) |
| 8 | wire (click a piece, then another to join them; right-click cuts) |
| E | use a switch; sit at a terminal; open a computer, display, sign, gate, timer, lift or piston |
| M | the map (see below); `-` and `=` zoom it, `0` fits it |
| P | third-person view (see your own avatar) |
| Ctrl+Z | undo your last build, removal, paste or brush stroke |
| Q | choose a piece from a grid of pictures |
| G / H | grab a piece to move it / hold a copy of it |
| F2 / F1 | save a photo without the HUD / hide or show the HUD |
| B (hold) | talk to players near you (turn voice chat on in settings first) |
| Esc | pause menu: settings, leave server, quit |
| F11 | fullscreen |
| V | show model avatars with their own textures (the default) or as dark outlines |
| Enter or / | chat and commands |

Every key in this table except the number keys, Enter, `/`, Esc and F11 can be
changed under Esc > Change keys.

The strip at the top of the screen is a compass (north is where you face when you first spawn).

Commands (everything a key does has a command too):
`/tp <chunk x> <chunk z>`, `/fly`, `/tool <name>`, `/piece <name>`,
`/size <x> <y> <z>`, `/ch <channel>`, `/text <text>`, `/brush <radius> [strength]`,
`/place`, `/remove`, `/use`, `/raise [n]`, `/lower [n]`, `/flatten [n]`, `/smooth [n]`,
`/avatar <file>`, `/avatar off`, `/demo`, `/clear [n]`, `/regrow [n]`, `/plants`, `/thunder on|off` (the sound only),
`/strike`, `/steps on|off`, `/ambient on|off`, `/volume <0-100>`,
`/bp pos1`, `/bp pos2`, `/bp clear`, `/bp save <name> [radius]`,
`/bp paste <name> [quarter turns]`, `/bp list`, `/bp delete <name>`, `/bp folder`, `/bp share <name>`, `/bp shared`, `/bp get <name>`,
`/run`, `/stop`, `/edit`, `/type <text>` (all four act on what you look at),
`/map`, `/undo`, `/view` (third person), `/settings`, `/grab`, `/copy`,
`/wave`, `/dance`, `/cheer`, `/sit`, `/friend <name>`, `/unfriend <name>`,
`/friends`, `/party`, `/p <text>`, `/radio <text>`, `/go`, `/tutorial`,
`/mute <name>`, `/voice`, `/help`.
Server commands: `/claim [size]`, `/unclaim`, `/trust <name>`, `/untrust <name>`,
`/plot`, `/tp <chunk x> <chunk z>`, `/who`, `/gates`, `/protect [chunks]`, `/unprotect`,
`/kick <id>`, `/clearavatar <id>`.

`/demo` builds a small showcase in front of you. Try
`/tp 72057594037927000 -72057594037927936` (the far corner of the world) to
check there are no Far Lands.

## Wires

Switches, lamps, timers, doors, lifts, pistons, pressure plates, tripwires
and tills each sit on a numbered **channel**; pieces on the same channel act together,
and a glowing wire is laid between them along the ground and across floors,
like a trace on a circuit board (brighter while the channel is on).

- **Wire tool (key 8)**: click one piece, then another, and they are joined.
  If neither had a channel yet they get a fresh one, so you never have to
  think about numbers. Right-click a piece to cut its wires.
- **By hand**: aim at a piece and type `/ch 5` to put it on channel 5
  (`/ch 0` unwires it; `/ch` alone tells you its channel). With nothing under
  the crosshair, `/ch 5` sets the channel new pieces are placed on.
- **Computers**: wire a piece to a computer and its channel is added to the
  computer's `ports()` list, in the order you wired things (up to 16). A
  computer can also use any channel by number without a wire.
- New pieces start unwired: an unwired switch tells you so when you press E.
- **Logic gates** (pieces `and gate`, `or gate`, `not gate`, `delay`) need no
  code. The order you click in matters for these: wire **into** a gate and the
  first piece becomes one of its inputs; wire **from** a gate and its result
  goes to the second piece. AND is on while all its inputs are on, OR while
  any is, NOT while its input is off, and a delay follows its input some
  seconds later (press E on it to set how many). AND and OR take up to 8
  inputs. A NOT gate wired to itself blinks. Each gate takes a twentieth of a
  second, so chains and loops of gates behave the same way every time.

    -- wire a switch to this computer, then press E on the switch
    local sw = ports()[1]
    local last = signal(sw)
    while true do
      local now = signal(sw)
      if now ~= last then
        last = now
        say("Hello!")
      end
      sleep(0.1)
    end

## What's in

- **Huge world.** A position is an int64 chunk plus a small offset inside that
  64 m chunk; the client draws relative to the chunk you stand in. The world is
  2^63 m across (about 9.2e18 m, or 975 light-years): the most that
  whole-number metre coordinates can hold in 64 bits, and about 150 billion
  times wider than a 60,000 km block world. It is exactly as precise at the
  edge as at spawn, and the HUD shows your position in whole metres.
- **Key login.** The client makes an RSA key on first run (`user://teravoid_identity.pem`,
  back it up; a spare copy is kept beside it and the start screen shows your tag). Servers see only the public half; you show up as `nick#abc123`.
- **Saving.** Player positions, edits, builds, gates and protected areas persist.
  Untouched terrain is never stored; edited chunks go into compressed region
  files written atomically. Saves every 30 s and on shutdown.
- **Plants**, drawn like the rest of the world in straight vector strokes and
  two neon colours each: vector palms and orb trees in the lowlands, wire pines,
  orb trees and helix stalks on the hills, crystal clusters on the peaks, and
  equaliser grass and dish flowers everywhere. They grow from the world seed
  (nothing is stored), follow terrain edits and make room for builds. The clear
  brush removes them for everyone, and that is saved. `/plants` hides them on
  your screen only. You can also plant your own: palm, pine, orb tree, helix,
  crystals, grass and flower are pieces in build mode (C changes the colour).
- **Sky**: stars, sky lightning and thunder. No sun, no day/night cycle.
  `/thunder off` silences the thunder and is remembered.
- **Terrain editing** with four brushes.
- **Building**: cube, floor, wall, pillar, ramp (any size with `/size`), with
  collision, so you can walk on what you build.
- **Computers** you program in-world (see below), with a live screen that shows
  text and vector graphics. Make one any size with `/size` for a big display.
  Running computers start again by themselves after a server restart.
- **Computer networks**: a program names itself with `name "hub"`; any other
  computer can then `send "hub", "hello"`, and the receiver reads its mail with
  `recv()`. Names work across the whole server.
- **Displays and terminals**: a display piece shows the screen of the computer
  whose name you give it, so a small computer can drive a big screen across
  the room. A terminal piece sends what a player types to the named computer.
- **Moving pieces**, all driven by a channel so a switch, timer or computer can
  work them: a door slides up, a slider slides sideways, a lift rises and
  carries whoever stands on it, and a piston pushes forward and shoves you
  along. Press E on a lift or piston to set how many metres it travels.
  Doors and sliders also open and close by hand: press E on one. A door
  wired to a switch stays in step with it, whichever you use.
- **Signs**: a board that shows whatever you type on it (press E).
- **Round pieces**: cylinder, sphere and arch. You can walk through an arch;
  cylinders and spheres collide as their bounding box.
- **Plots**: `/claim` makes the chunks around you yours, so only you can build
  there; `/trust <name>` lets someone else build too. Plots cannot overlap
  another player's. A server sets the largest size and how many each player
  may have with `-claim-size` and `-claim-max`; admins are not limited.
- **Camera**: tells a computer who is nearby. Give it the computer's name; the
  program then receives `enter:name#tag` and `leave:name#tag` from `camera`
  when someone comes within 12 m or goes.
- **Speaker**: give it a name, and a program plays notes on it with
  `tune "name", "t180 C4 E4 G4:2 -:1 C5"`. A note is a letter, an optional
  `#` or `b`, an octave, and optionally `:beats`; `-` is a rest and `t180`
  sets the beats per minute.
- **Photos**: F2 saves a picture without the HUD; the chat line says where.
- **Sensors**: a pressure plate turns its channel on while someone stands on
  it, and a tripwire while someone is inside its beam. Give a sensor its own
  channel: it sets the channel off again when nobody is there.
- **Seats and emotes**: press E on a seat to sit; `/wave`, `/dance`, `/cheer`
  and `/sit` are seen by everyone. Models with clips of those names play them.
- **Grab and copy**: G picks a piece up so you can put it down elsewhere; H
  holds a copy and leaves the original.
- **Water**: everything below height 0 is a lake. You float and swim slowly.
  Digging below the water line floods the hole.
- **Voice chat**: off until you turn it on in settings. Hold B to talk; players
  within about two chunks hear you from where you stand. `/mute <name>`
  silences someone for you. A server can turn relaying off with `-voice=false`.
- **Undo**: Ctrl+Z takes back your last action. A held brush stroke or a pasted
  blueprint counts as one action. Each player has their own history of 40
  steps, which lasts until they leave. Undoing a terrain edit puts the affected
  chunks back as they were, including anything others changed there since.
- **Game keys at a terminal**: press E on a terminal to sit at it. The
  computer then sees your keyboard: `key()` gives each key as it is pressed
  and `keydown("left")` says whether one is being held, which is what games
  need. Enter types a whole line; Esc stands up.
- **Big screens**: the "big screen" piece is a 12 x 7 m display (any display
  can be resized). A program can ask for more text with `screen(80, 30)` and
  draw in 64 colours with shapes and letters of any size.
- **Mail**: `/mail name#tag your message` leaves a letter for someone who has
  played here, online or not. They are told when they join, and `/mail` reads
  the mailbox. `/mail clear` empties it; `/mail block name#tag` stops someone
  writing to you (they are not told). Letters are up to 300 characters, a
  mailbox keeps the newest 50, and one sender can have at most 5 unread
  letters waiting for you. Mail is kept in `data/mail/`.
- **Blueprints**: mark a box with `/bp pos1` and `/bp pos2` (stand at two
  opposite corners) and `/bp save castle` saves exactly what is inside. Without
  a box, `/bp save castle 20` saves every piece within 20 m of you;
  `/bp paste castle` rebuilds it where you stand (`/bp paste castle 1` turned
  a quarter). A blueprint keeps programs, text and wiring.
- **Sharing builds**, two ways:
  - **On a server**: `/bp share castle` puts your blueprint in that server's
    library. Anyone there sees it with `/bp shared` (or `/builds`), fetches it
    with `/bp get castle` and builds it with `/bp paste castle`. Only you (or
    an admin) can delete it: `/builds delete castle`. A shared build can be up
    to 400 KB and 4,000 pieces; each player can share 20.
  - **As a file**: blueprints are small `.tvbp` text files (`/bp folder` opens
    the folder). Send one to a friend any way you like; they drop it on the
    game window and it is added to their blueprints.
  - A pasted build has **its own wires**: every wire made with the wire tool
    gets a fresh channel, so two copies of a door-and-switch do not open each
    other. Channels you set by hand with `/ch` (below 1000) are kept as they
    are, so pieces meant to listen to a shared channel still do.
- **Sound**: thunder, footsteps and an ambient drone, all generated by the
  game (no audio files). Each can be switched off and the choice is remembered.
- **Settings** (Esc): volume, mouse sensitivity, view distance, line thickness,
  each sound, plants, avatar style and fullscreen.
- **Logic survives restarts**: channel values are saved, so lamps, doors, lifts
  and channel-locked gates come back exactly as they were.
- **Logic**: switches, lamps and timers share numbered channels, which computers
  read with `in(ch)` and set with `out ch, value`. Channels are wireless: there
  are no physical wire pieces.
- **Warp gates**: name a gate `home>tower` and it sends you to the gate named
  `tower`. Walk through to use it. Add a channel, `home>tower@5`, and the gate
  only works while channel 5 is on, so a switch or a computer can open and
  close it. A closed gate is drawn crossed out.
- **Gates to other servers**: name a gate `out>//play.example.org` (or
  `//203.0.113.5:7777`) and it leads to another TeraVoid server. Stepping in
  only makes an offer: the game shows the address and the player types `/go`
  to travel, or walks away. Your key and avatar go with you, so you are the
  same `nick#tag` there; money, builds, plots and ranks belong to each
  server. The first visit remembers the new server's identity like any other
  (see Encryption). `@channel` works on these gates too.
- **The map** (M): north is up and you are in the middle. The ground you
  have seen on a server is remembered (per server, in the game's own
  folder, up to 30,000 squares) and drawn dimmer than what is loaded now.
  On it: the spawn, your plots and plots you may build in, landmarks you
  have found, open jobs and jobs you took, friends and your party, gates,
  and the tills and vendors you have passed. Anything off the edge is
  listed with its distance and direction.
- **Friends**: `/friend <name>` marks a player by their key (the mark
  travels with you: name tags, and the server list says which servers they
  are on) and asks them to be friends on this server; they answer with
  `/friend accept <name>`. Friends are told when you come and go, show on
  each other's map, and can ask to join each other: `/friend go <name>`
  asks, `/friend let <name>` brings them over, and nobody is moved without
  that yes (it follows the server's teleport setting). `/friends` lists
  them, `/unfriend <name>` ends it quietly. Servers can opt out of reporting
  who is online with `-list-players=false`.
- **Parties**: `/party invite <name>` starts a group for this sitting (up to
  16); they join with `/party join`. `/p <text>` talks to the party only,
  its members show on the map, and standing in your plot, `/trust party`
  lets them all build there (`/untrust <name>` takes one off again).
  `/party leave`, `/party kick <name>`; leaving the server leaves the party.
- **Guided start**: a new player gets a small box that walks them through
  moving, flying, placing a piece, wiring a switch to a door, running a
  program and opening the map, each step ticking off when they do it.
  `/tutorial` shows it again, `/tutorial off` hides it.
- **Avatars**: `.glb`, `.vrm` or `.txt` (ASCII art), 24 MB limit. Drop the file
  on the window or use `/avatar`. It is stored with your client and offered to
  every server you join. Files are shared by content hash, so the same avatar
  is only uploaded once.
  ASCII avatars are your own `.txt` art, shown flat as it is, or made to
  look three-dimensional by one line at the top of the file:
  `#solid` turns your art as a thick slab so you see its sides, `#spin` turns
  it like a thin sign, and `#frames 8` plays your own animation (frames
  separated by a line of `---`, 8 a second). You can switch without editing
  the file: `/avatar flat`, `/avatar solid`, `/avatar spin`. For testing there
  are ready-made shapes: `/avatar donut`, `cube`, `sphere`, `pyramid`.
  Models animate to match how you move: a clip with "idle", "walk", "run",
  "fly" or "swim" in its name is used for that; a model without a fly clip
  runs through the air and leans into the flight instead.
- **Hovering**: when you float in the air without moving, a model avatar
  plays its hover clip (a clip whose name contains `hover`, `float`,
  `fly_idle` or `air_idle`); a model without one, the plain figure and ASCII
  avatars bob and sway gently instead. `/avatar clips` shows which clip your
  model uses for idle, walk, run, fly, hover and swim.
- **Wildlife**: flocks of birds circle overhead, fish swim just under the
  surface, and critters scuttle about on land and run when you come close.
  The server moves them, so everyone sees the same animals; they live in the
  chunks around players and are worked out from the world seed, so they cost
  nothing where nobody is (`-wildlife=false` turns them off). Computers can
  sense and call them: see `creatures()` below.
- **Weather that is the server's load**: the sky shows how hard the server
  is working. Idle, it is calm with the odd flash of lightning; as players
  arrive and computers work harder the wind gets up, clouds roll in and the
  lightning comes faster; a server that is struggling to keep time is in a
  full storm with rain. The word in the corner of the screen (calm, breezy,
  stormy, tempest) says which. The server only works out one number and
  sends it, so the weather adds nothing to the load it reports, and it
  changes over about a minute rather than flickering. "Clouds and rain" in
  the settings hides the visuals. In the server terminal `weather` shows what
  it is made of, `weather 80` holds it at 80% so you can see a storm, and
  `weather auto` lets it follow the load again; `-weather=false` turns it off.
- **Sounds of the place**: wind that rises the higher and faster you go,
  water washing when you are near a shore, birds calling, a rattle from a
  startled critter, a plop from a fish. "Wind, water and animal sounds" in
  the settings, or `/nature off`, silences them all.
- **Look**: lines dim with distance so far-off grids fade into a violet haze
  on the horizon instead of merging into a glare; lines are anti-aliased;
  stars twinkle; the corners of the screen darken slightly like the glass of
  a vector tube. "Smooth lines" and "Darkened screen corners" can be turned
  off in the settings (turn smooth lines off if the game runs slowly).
- **Flight effects**: fly fast (F, then hold Shift) and streaks of light rush
  past, the view widens a little, and everyone who is flying leaves a pair of
  fading vector trails. Esc > settings > "Flight streaks and trails" turns
  them off.
- **Server tools**: ranks with permissions and chat prefixes, protected areas, kick, bans, a whitelist, avatar clear, a console
  (type `help` in the server terminal), and mods.
- **Directories you host yourself**: there is no central server list. Anyone
  can run one with `server -directory -addr :7800`. A game server asks to be
  listed with `-announce host:7800 -public-address my.host:7777`; the directory
  only lists servers that answer at the address they give. Players type the
  directories they trust into the start screen.
- **Movement checks**: nobody can move faster than fast flight; a bigger jump
  is refused and the player is put back. `/tp` is carried out by the server
  (`-tp=false` limits it to admins). Walking through walls is not checked.
- **Looking after itself**: `status` in the server terminal prints uptime,
  players, running computers, memory, disk use and when it last saved and
  backed up; the same line is logged every hour. The whole world is copied to
  `data/backups/<date>/` every 24 hours and the newest 7 copies are kept
  (`-backup-hours`, `-backup-keep`; `backup` in the terminal does one now).
  To restore, stop the server and copy a backup's contents over `data/`.
- **Mods**: put `.lua` scripts in `data/mods/`; see `server/examples/tips.lua`.

## Lua (computers and mods)

Computers run **Lua 5.1**. Press E on a computer to open its editor, write a
program, press Run (F5).

The editor has line numbers, Lua colouring, automatic indenting, bracket
matching, suggestions as you type (the computer's own functions and the Lua
library; Ctrl+Space asks for them), undo, Ctrl+K to comment lines out, and
Ctrl + and - for the text size. The computer's screen is shown beside the
code while it runs, with a reference for every function under it (F1). If a
program stops with an error, the line it points at is tinted. Ctrl+S saves,
F5 saves and runs, F6 stops; Esc warns once if there are unsaved changes.
Programs can be up to 16 KB.

- **Find and replace**: Ctrl+F; Enter or F3 goes to the next match, Shift+F3
  to the previous one. Typing a capital letter makes the search exact.
- **Examples**: a menu of ready programs (a blinking lamp, a greeter, an
  automatic door, a clock, a small game, coroutines, modules...).
- **Files**: "Open file" and "Save to file" read and write ordinary `.lua`
  files, so you can write in your own editor and share programs. Dropping a
  `.lua` file on the window while the editor is open loads it too.

### Radios

`send()` reaches one computer whose name you know, anywhere in the world. A
**radio** is for telling many at once without knowing who is listening.
Place a radio within 16 m of a computer, press E on it and write a
frequency: any word or number, like `market`. Then

    radio("wood for sale, 5 each")

broadcasts on it. Every running computer within 16 m of *any* radio tuned
to `market`, however far away, gets the text from `recv()` or `event()`,
with `radio:market` as the sender:

    local text, from = recv(5)
    if from == "radio:market" then print(text) end

Players standing within 24 m of such a radio hear it in chat too, at most
one line a second per radio, and can talk on it: `/radio hello` speaks on
the radio you stand by (`/radio market hello` if several are in earshot).
Everyone by a radio on that frequency hears it, and computers get it as
`nick#tag: hello`. That makes a pair of radios a long-distance chat line. With several radios nearby, `radio(text,
"frequency")` picks one and `radios()` lists them. A computer can broadcast
once a second, 200 characters at a time, and a frequency holds 64 radios on
a server. Anyone can place a radio and listen, so a frequency is public:
do not broadcast what should stay private. The Examples menu has a price
board built on this.

### Modules on disks

`require` works, without giving programs the server's files: place a **disk**
piece, press E on it and write a Lua module whose first line names it.

    -- module: greet
    local M = {}
    function M.hello(who) return "hello, " .. who end
    return M

Any computer within 16 m can then load it:

    local greet = require("greet")
    print(greet.hello("world"))

As in ordinary Lua a module runs once per program and its result is kept in
`package.loaded`. Disks can be copied with H like any piece, so libraries can
be handed around.

    -- blink the lamp on channel 5 and count
    local n = 0
    while true do
      n = n + 1
      cls()
      print("count", n)
      out(5, n % 2)
      sleep(1)
    end

All of the language is there (tables, closures, metatables, coroutines,
`goto`, `pcall`, `load`, `loadstring`) with the standard `string`, `table`,
`math` and `coroutine` libraries, `os.time`, `os.clock`, `os.date`,
`os.difftime`, `io.write`, `debug.traceback` and `collectgarbage("count")`.
The only parts of standard Lua left out are the ones that reach the machine
the server runs on: files (`io.open`, `dofile`, `loadfile`; `require` loads
from disk pieces instead, see above), processes and the environment (`os.execute`, `os.exit`, `os.getenv`,
`os.remove`...). On top of that a computer has:

| | |
|---|---|
| `print(...)`, `cls()` | the text screen, 40 x 12 to begin with |
| `screen(columns, rows)` | change the text screen's size, from 20 x 4 up to 80 x 30, and clear it |
| `line(x1, y1, x2, y2)` | vector drawing; the screen is 100 by 100, top-left is 0, 0. Up to 600 strokes |
| `rect(x, y, w, h)`, `circle(x, y, r)`, `plot(x, y)` | shapes |
| `text(x, y, words, size)` | letters drawn with strokes anywhere on the screen; size is their height (6 if left out). Returns the x after the last letter |
| `color(r, g, b)`, `color("#ff8800")`, `color(0-7)` | colour for what is drawn next: red, green and blue from 0 to 255 (rounded to one of 64 colours), or one of the eight piece colours |
| `key()` | the next key pressed at a terminal joined to this computer, and who pressed it, or `nil`. Names are like `left`, `space`, `a` |
| `keydown(name)` | whether that key is held down right now |
| `signal(ch)`, `out(ch, value)` | read and set a wire channel (switches, lamps, doors, ...) |
| `ports()` | the channels wired to this computer with the wire tool, in order |
| `port("switch")`, `port("lamp", 2)` | the channel of the first switch wired here, the second lamp, ...; `nil` if there is none. Saves counting wires |
| `wired()` | everything wired here, in order: a list of `{channel = 1000, kind = "switch"}` |
| `wait(channel)` | sleep until that channel changes; gives its new value. `wait()` waits for anything wired here and gives channel, value. A second number is the longest to wait, in seconds (then `nil`) |
| `event()` | sleep until something happens and say what: `"signal", channel, value` (something wired changed), `"message", text, from` (what `recv` gives), or `"key", name, who`. `event(seconds)` gives `nil` if nothing did. Nothing is missed between calls |
| `dump(value)` | a value as readable text, tables with their contents: `print(dump(t))` |
| `who()` | the name#tag of the nearest player within 32 m, or `nil` |
| `charge(player, amount, "why")` | ask that player to pay whoever wrote this program; waits for their `/accept` or `/decline`. `true`, or `false` and the reason |
| `payout(player, amount, "why")` | pay that player from the money of whoever wrote this program. `true`, or `false` and the reason |
| `balance()`, `currency()` | the program writer's money; what the money is called |
| `sleep(seconds)`, `time()`, `stop()` | |
| `say(text)` | speak in chat to players nearby |
| `players()`, `near()` | players within 48 m; metres to the closest one (-1 if nobody) |
| `name(text)` | give this computer a network name (displays and terminals use it) |
| `send(name, text)` | message another computer |
| `recv()` / `recv(seconds)` | next message and who sent it, or `nil`; with a number it waits that long. The sender is a computer's name, or `nick#tag` for something typed at a terminal |
| `waiting()` | how many messages are queued |
| `store(key, value)`, `fetch(key)` | 64 values per computer that survive restarts |
| `beep(hertz, seconds)`, `tune(speaker, notes)` | sound |
| `radio(text)`, `radio(text, frequency)` | broadcast to every computer near a radio on that frequency (see Radios); `true`, or `false` and why not |
| `radios()` | the frequencies of the radios within 16 m, nearest first |
| `creatures()` | how many animals are within 24 m |
| `creature()` | distance to the nearest animal and what it is (`"bird"`, `"fish"` or `"critter"`), or `nil` |
| `weather()` | the server's load as weather: a number from 0 (calm) to 1 (tempest), and the word for it |
| `lure()`, `scare()` | critters and fish within 30 m come to the computer for ten seconds (call it again to keep them); send them running |

**Guardrails.** Programs are free to do anything the list above allows, and
nothing they do can take the server down:

- An endless loop is fine. Every program gets a budget of instructions per
  tick (`-lua-steps`, default 8000, twenty ticks a second) and simply pauses
  until the next tick when it is used up. Building big strings and matching
  patterns is paid for from the same budget.
- A program may hold 4 MB (`-lua-mem`); all programs together 256 MB
  (`-lua-total-mem`). One that goes over is stopped with "out of memory" on
  its screen; nothing else is affected.
- No single string is longer than 64 KB, a pattern match that would take
  too long ends with an error, and a list cannot jump more than 65536 places
  past its end in one step. These are ordinary errors: `pcall` catches them.
- There are no files, no processes and no network. Each computer has its
  own separate Lua, so one program cannot touch another.
- Coroutines are paid for and measured like everything else, so they cannot
  be used to get around the limits.
- At most 256 computers run at once, and they never use every processor
  core, so the world keeps ticking whatever they are doing.

A tiny game: wire a terminal and a display to a computer running this, sit at
the terminal, and steer the dot with the arrow keys.

    name("game")
    local x, y = 50, 50
    while true do
      if keydown("left") then x = x - 2 end
      if keydown("right") then x = x + 2 end
      if keydown("up") then y = y - 2 end
      if keydown("down") then y = y + 2 end
      cls()
      color(0, 255, 255)
      circle(x, y, 3)
      sleep(0.05)
    end

Reacting to a switch takes three lines, with no loop that keeps asking:

    local switch = port("switch")
    while true do
      local value = wait(switch)      -- sleeps here until it is flipped
      say(value > 0 and "on" or "off")
    end

**Mistakes are explained.** Saving a program checks it straight away,
without running it, and the editor marks the line, moves to it and shows
the message in full under the program. Messages say what to fix:

- `line 1: attempt to call a non-function object: there is nothing called
  'sya' - did you mean say?`
- `line 2: this 'while' is never closed: an 'end' is missing`
- `line 4: ... near '=': to compare two things write ==`
- `line 3: ... 'totl' has no value - did you mean total?`
- `line 2: bad argument #1 to signal ...: is the wire there?`

The editor's title also lists what is wired to the computer, in the order
`ports()` gives it: `wired:  1 switch (channel 1000)   2 lamp (channel 1001)`.

Keys no longer arrive through `recv()` as `key:left` messages; programs
written that way need `key()` or `keydown()` instead. Lines typed at a
terminal still arrive through `recv()`.

The interpreter is GopherLua (MIT licence), included in
`server/internal/lua/` so the server still builds with nothing to download.

## Landmarks, achievements and the long way

**Landmarks.** Relics are hidden across the whole world: monoliths, ruins,
giant crystals, floating isles, ziggurats and great rings, each with a name
of its own. They are rare (about one every two kilometres, and only on dry
land) and nothing marks them: you have to come across one, and it only comes
into view from a few hundred metres. Walk right up to it to discover it;
from then on it stands under a beam of light with its name over it.
`/landmarks` says how many you have found and whether an undiscovered one is
near, but not which way. They follow from the world seed, so nothing is
stored and they never run out.

**Achievements.** Twenty of them, for building, wiring, programming,
exploring and finding landmarks. A card and a short fanfare mark each one;
`/achievements` lists them. They are kept with your player on the server.
The two for distance (10 km and 1,000 km) only count if you travelled there
yourself.

**The Long Way.** One achievement cannot be hurried. The Decade Spire stands
94,672,800 km due north of the origin (chunk 0, -1479262500): exactly as far
as full-speed flight covers in ten years without stopping. It only counts as
one unbroken journey from the origin:

- a teleport, a gate, or any jump the server cannot explain ends the journey,
  and it begins again the next time you leave the origin (within 1 km of
  0, 0) under your own power;
- the server limits how fast anyone can move, so the distance alone takes
  ten years;
- and, in case anything ever got past that, the server also checks the
  calendar: ten years must have passed since you left the origin.

`/journey` shows how far you have to go and whether your journey is still in
one piece. The only way round it is for whoever runs the server to edit its
files or its clock, which no game can prevent.

## Bans and the whitelist

In the server terminal, or in chat for ranks that may (with a `/` in front):

- `ban <who> [reason]` keeps a player out; `banip <who>` also bans the
  address they are connected from (a ban on its own follows their key, and a
  determined player can make a new key). `unban <who>`, `bans`.
- `whitelist on` makes the server invite-only: only listed players and
  admins can join. Everyone online at that moment is added. `whitelist add
  <who>`, `whitelist remove <who>`, `whitelist off`, `whitelist` (shows the
  list, and who was turned away recently so you can add them by name).
  Starting the server with `-whitelist` does the same as `whitelist on`.

`<who>` is a player id from `list`, or `name#tag`. It works for people who are
offline too. Both lists are kept in `data/access.json`.

## Money

Every server has its own money ("credits" unless the owner renames it).
Your balance is in the corner of the screen; `/money` shows it and how it
is earned.

**Earning it**

- 100 credits to start with.
- 10 credits for every 10 minutes of play. Minutes only count while you are
  moving about, so standing still earns nothing.
- 25 for each achievement, 50 for each landmark you find.
- From other players: `/pay name#tag 25 thanks for the help`. This works
  once you have played 30 minutes on the server, so that throwaway
  identities cannot be used to feed money to one player.

**Spending it**

- **Land.** A plot costs 10 credits for each chunk it covers: `/claim 1` is
  3 x 3 chunks, so 90. Half comes back when you `/unclaim` it.
- **Shared builds.** An author can put a price on a build in the server's
  library: `/builds price castle 40`. `/builds` shows prices; `/builds buy
  castle` pays the author and fetches it. You pay once and can fetch it
  again any time.
- **Whatever players build.** A computer can ask for money and pay it out,
  which is all a shop, a toll door or an arcade machine needs:

      local customer = who()                      -- the nearest player
      if charge(customer, 5, "the toll door") then
        out(port("door"), 1)
      end

  The player sees who is asking, how much and what for, and types `/accept`
  or `/decline`. `payout(player, amount, "why")` pays a player, for prizes
  or change. `balance()` is your own money. The editor's Examples menu has
  a toll door and an arcade game.

**Tills: a shop without a program.** Place a **till** (Q to pick pieces),
press E on it and write up to three lines:

    25
    Open the vault
    5

The price, what it is for, and how many seconds its wire stays on (3 if you
leave that out). Then join it with the wire tool to a door, a lamp, a lift,
or anything else on a wire. A buyer presses E on the till, is told the price
and who gets it, and presses E again (or types `/accept`) to pay; the money
goes to you and the wire switches on for those seconds. Nothing is taken on
the first press, and a second press within a second of the first is taken
for a slip. A till that is not wired takes no money, and if the price was
changed between the two presses nothing is paid. Press E on your own till
to try it without money moving; `/edit` while looking at it changes the
price. A computer wired to a till sees it as a signal, so `wait()` can count
sales or do more than switch a wire. As with computers, the money goes to
whoever last set the price, so keep your tills on your own plot.

**Vendors: selling a build or a note.** A **vendor** is a till that hands
something over instead of switching a wire. Its three lines:

    40
    Plans for my tower
    build tower

The price, what it is, and what the buyer gets: `build <name>` is a build
you shared with the server (`/bp share <name>`): the buyer owns it from then
on and it lands in their blueprints, whatever price it has in `/builds`.
Only the player who shared a build can sell it. `letter <text>` hands the
buyer a note, which also goes into their `/mail`: a door code, a ticket, a
clue. Paying works as at a till: E, then E again or `/accept`; pressing E on
a build you already own just gives it to you again.

**The job board.** Players post paid work for each other:

    /job post 200 build a bridge over this river

posts a job at the spot where you stand, and tells everyone online. The 200
credits leave your pocket at once and are held by the board, so whoever
takes the job knows the money is there.

| | |
|---|---|
| `/jobs` | the open jobs, newest first; `/jobs mine` for the ones you posted or took |
| `/job 7` | one job in full |
| `/job take 7` | take it (up to 3 at a time); `/job go 7` teleports you to it |
| `/job done 7` | worker: report it finished. `/job drop 7` gives it up, and it is open again |
| `/job pay 7` | poster: approve the work; the reward goes to the worker |
| `/job reject 7 the railing is missing` | poster: send it back to be fixed |
| `/job cancel 7` | poster: take the job down and get the reward back |

So that nobody is cheated: once a worker has reported a job finished, the
poster can no longer cancel it, only approve it or send it back; and if the
poster says nothing for three days, the worker is paid anyway. A job nobody
takes in two weeks is withdrawn and refunded. An admin (the `money`
permission) can settle a disagreement with `/job pay` or `/job cancel`, and
`/inspect` shows who built what. A player can have 5 jobs posted.

**Two rules that keep it safe**

- Nothing takes your money without you typing `/accept`.
- A computer handles the money of **whoever last wrote its program**. If
  someone rewrites your shop to pay themselves, it is their own money it
  pays out, and from then on their pocket the takings go to. So build shops
  on your own plot, where nobody else can edit them.

Other things to know: a computer only deals with players within 32 m; it
cannot ask the same player again for 20 seconds after a refusal; and it can
make at most 30 payouts a minute. `/money log` lists your last payments and
`/money top` the richest players.

**For the server's owner.** Admins (the `money` permission) hand money out
and take it away: `/money give name#tag 500`, `/money take ...`,
`/money set ...`; the same without the `/` in the server terminal. Settings,
in `server.conf`:

    economy = true            # false switches all of it off
    currency = credits
    start-money = 100
    wage = 10                 # per 10 minutes of play
    reward-achievement = 25
    reward-landmark = 50
    plot-price = 10           # per chunk of a plot

Balances are in `data/economy.json`, and every movement of money is written
to `data/ledger/`, one line each, so anything odd can be traced.

## Running a server for real

**Settings in a file.** The first start writes `data/server.conf`, which
lists every setting with what it does, all switched off:

    # name shown in players' server lists
    # name = A TeraVoid server

Remove the `#`, change the value, restart. Anything on the command line
(`-name "My server"`) wins over the file. A setting the server does not
know, or a value it cannot use, is reported when it starts and otherwise
ignored.

**Start on boot (Linux with systemd).** From the `server` folder:

    sudo ./deploy/install.sh

That builds the server, installs it as the `teravoid` service, and starts it
now and on every boot. It restarts by itself if it ever stops, runs as its
own locked-down user, and saves the world when the machine shuts down. The
world and settings are in `/var/lib/teravoid`; `journalctl -u teravoid -f`
shows what it says. Running the script again updates the server and leaves
the world alone.

**Docker.** `docker compose -f deploy/docker-compose.yml up -d` from the
`server` folder; the world lives in the `teravoid-data` volume.

**Becoming admin without a terminal.** A service has no terminal to type
`admin 1` into. Join the game, type `/key`, and put the first 16 characters
of your key in `server.conf`:

    owner = fb199eb0925fece4

Owners are admins from the moment they join. Several keys are separated by
commas. (It is your key and not your name#tag on purpose: the tag is short
enough that someone could make a key to match it.)

**Welcome message and rules.** `motd = ...` in `server.conf` is one line told
to every player who joins. For more lines write `data/motd.txt`; for rules,
`data/rules.txt`. Players read them with `/motd` and `/rules`. Admins (the
`motd` permission) can set them from the game: `/motd set Welcome! | Be kind`
and `/rules set ...`, where `|` starts a new line; `/motd clear` empties it.

## Encryption

Everything between a player and a server is encrypted (TLS): chat, mail,
programs, building, avatars. Only the server-list ping, which is public
information, is not.

There is no central authority handing out certificates. Instead, like SSH:

- The first time a server starts it makes its own identity, kept in
  `data/identity.pem`, and prints a short form of it, like
  `2e1c 734e 1248 fb60`. **Back this file up and keep it private.** Whoever
  has it can pretend to be your server.
- The first time a player joins a server, their client remembers that
  server's identity. Chat shows it once: "First visit: remembering this
  server's identity, 2e1c 734e 1248 fb60". If you want to be certain nobody
  was in between on that first visit, compare it with what the owner sees
  in the server's terminal.
- From then on the client refuses to join if the identity is ever
  different, and says so in large letters. That is what someone listening in
  between would look like. If the owner really did reinstall or move the
  server, the player presses "trust the new identity" once.

If `identity.pem` is damaged the server refuses to start and says so; it
never quietly makes a new identity over an old one. Deleting the file makes
a new identity, and every returning player then gets the warning.

Clients remember identities in `known_servers.json` in Godot's user data
folder, beside the player's own key.

## Griefing: /inspect and /rollback

The server keeps a journal of who changed what: pieces placed, removed and
changed (text, programs, wiring), ground shaped, plants cleared.

- `/inspect` lists the latest changes within 6 m of where you stand, newest
  first, with who made them and when. `/inspect 20` looks 20 m around (up to
  64). It looks back 14 days.
- `/rollback <name#tag> <how far back>` undoes everything one player did in
  that time: `/rollback bob#0b0b0b 6h`. Times are written `30m`, `6h`, `2d`.
  What they placed is removed, what they removed is put back, what they
  changed is set back, and the ground they dug returns to how it was.
  Nobody else's work is touched, including things built there afterwards.
- Add `near` to only undo what they did within 3 chunks of you:
  `/rollback bob#0b0b0b 2d near`.
- In the server terminal: `rollback <name#tag> <how far back>`.

A rollback is itself written in the journal under whoever ran it, so it can
be reversed: `/rollback <your own name#tag> 10m` (the answer to a rollback
tells you the exact line). Running the same rollback twice does no harm.

Both need a permission: `inspect` and `rollback`. Admins have them; the
`mod` rank has them on a new server (on a server that already has a
`ranks.json`: `rank allow mod inspect`, `rank allow mod rollback`). Nobody
can roll back someone whose rank may do more than their own.

The journal is one text file per day in `data/journal/`, one JSON object
per line, so you can read or search it with ordinary tools. It is kept for
30 days (`-journal-days`; 0 keeps it for ever), which is also how far back
a rollback can reach. A computer restored by a rollback is stopped; press
run to start it again.

## The spawn point

New players appear at the spawn point, and `/spawn` takes anyone there. It
starts in the middle of chunk 0, 0.

- `/setspawn` (admins, or any rank with the `setspawn` permission) makes the
  spot where you are standing the new spawn point, height included, so it
  can be on a platform or inside a building.
- `/setspawn reset` puts it back to chunk 0, 0.
- In the server terminal: `spawn` shows it, `setspawn <chunk x> <chunk z>`
  sets it to the middle of a chunk, `setspawn reset` puts it back.

Players who have been here before still come back where they left. If the
ground at the spawn point is raised later, players appear on top of it, not
inside it. The spawn point is kept in `data/spawn.json`. Moving it does not
move the start of The Long Way: that journey still begins at chunk 0, 0, and
`/spawn` counts as a teleport.

## Ranks and permissions

Every player has a rank. A rank has a **prefix** shown before the name in
chat and above the player's head (`[Admin] kat#5b1300: hello`), a colour for
it, and a list of the things its players may do. The server starts with:

| rank | prefix | may |
|---|---|---|
| `guest` | Guest | chat, press switches, teleport: look but not touch |
| `muted` | Muted | everything a player may, except chat, voice, mail and programming (a computer can speak in chat for its author) |
| `player` | none | the everyday things: chat, voice, mail, use, build, terrain, wire, program, avatar, tp, claim. Everyone starts here |
| `mod` | Mod | a player, plus kick, clearavatar, ban, whitelist |
| `admin` | Admin | `*`: everything |

**Making someone an admin**: start the server, have them join, type `list`
in the server terminal to see their id, then `admin <id>` (short for
`rank set <id> admin`).

Commands, in the server terminal or in chat with a `/` in front:

- `rank` lists the ranks, what each may do and who has them. `rank who <who>`
  shows one person's. Anyone may look.
- `rank set <who> <rank>` gives a rank. `<who>` is a player id, `name#tag` or
  a name, and works for people who are offline.
- `rank create <name> [prefix]`, `rank delete <name>`.
- `rank prefix <name> <text>` (or `none`), `rank color <name> <#rrggbb>`.
  A prefix is up to 16 characters.
- `rank allow <name> <permission>`, `rank deny <name> <permission>`.
  `rank perms` (or `/perms`) lists every permission and what it covers.
- `rank default <name>` chooses the rank new players get. Set it to `guest`
  and newcomers can look around until someone promotes them.

Changing ranks in chat needs the `rank` permission, and nobody can go beyond
their own rank: you cannot give, change or delete a rank that may do
something yours may not, change the rank of someone who has such a rank, or
allow a permission you do not have. The same goes for `/kick` and `/ban`: a
mod cannot remove an admin. The server terminal can do anything, so you
cannot lock yourself out.

Ranks are kept in `data/ranks.json` and take effect at once, without a
restart. If you edit the file by hand and it can no longer be read, the
server starts with the usual ranks and keeps your file as
`ranks.broken-<date>.json` instead of writing over it. A server from before ranks keeps its admins: they get the `admin`
rank the first time it starts.

## Not in yet

- VRM files load as models, without spring bones or facial expressions.
- Voice chat has only been tested with a generated tone, not a microphone.
- A player's first position after joining is not speed-checked.

## Layout

- `server/main.go`     startup, tick loop, console, mods
- `server/conn.go`     login and message handling
- `server/world.go`    terrain brushes, objects, devices, gates, claims
- `server/store.go`    region files
- `server/access.go`   bans and the whitelist
- `server/identity.go` the server's identity and encryption
- `server/journal.go`  the change journal, /inspect and /rollback
- `server/ranks.go`    ranks and permissions
- `server/mail.go`     letters for offline players
- `server/spawn.go`    the spawn point
- `server/settings.go` server.conf, owner keys, the welcome message and rules
- `server/builds.go`   the library of shared builds
- `server/economy.go`  money: accounts, earning, paying, computers that charge
- `server/jobs.go`     the job board
- `server/shop.go`     tills, vendors and radios
- `server/social.go`   friends, parties and the map's markers
- `server/luahints.go` plainer Lua error messages
- `server/deploy/`     start-on-boot service, install script, Dockerfile
- `server/wildlife.go` birds, fish and critters
- `server/explore.go`  landmarks, achievements and the long way
- `server/weather.go`  weather from the server's load
- `server/luavm.go`    Lua on computers: the library and the limits
- `server/luapat.go`   Lua text patterns with a work limit
- `server/machine.go`  a computer's screen, name and inbox
- `server/internal/lua/` the Lua interpreter (GopherLua)
- `server/terrain.go`  terrain generator
- `server/proto.go`    wire format
- `client/main.gd`     player, tools, UI
- `client/lua_examples.gd` the example programs in the editor
- `client/creatures.gd` how the animals are drawn
- `client/landmarks.gd` how the landmarks are drawn
- `client/terrain.gd`, `client/objects.gd`, `client/avatar.gd`, `client/net.gd`

## Licence

TeraVoid is released under the MIT licence: see `LICENSE`.

The Lua interpreter in `server/internal/lua/` is GopherLua, also MIT, with
its own licence file in that folder.

## Making the downloads

`tools/build-release.sh 0.1.0` builds everything on the releases page into
`dist/`: the game for Linux, Windows and macOS and the server for Linux,
Windows and macOS, with a `SHA256SUMS.txt`. The Mac game is signed only
"ad hoc" (nobody's name on it), which is why macOS asks before opening it. It needs Go, zip, tar and Godot 4.8 with
its export templates (`GODOT=/path/to/godot` if it is not called `godot`).
The icon is `client/icon.svg`; `icon.png` and `icon.ico` are made from it.
