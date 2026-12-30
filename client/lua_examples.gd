extends RefCounted
## Example programs offered in a computer's editor (Examples menu).
## Each is [title, Lua source]. Keep them free of backslashes.

const LIST := [
	["Hello: a counter", """-- counts once a second
local n = 0
while true do
  n = n + 1
  cls()
  print("hello", n)
  sleep(1)
end
"""],
	["Blink a lamp", """-- Wire a lamp to this computer with the wire tool (key 8), then run.
local lamp = ports()[1]
if not lamp then
  print("wire a lamp to me first")
  stop()
end
while true do
  out(lamp, 1)
  sleep(0.5)
  out(lamp, 0)
  sleep(0.5)
end
"""],
	["Greet when a switch is pressed", """-- Wire a switch to this computer (wire tool, key 8), then press E on the switch.
local switch = port("switch")
if not switch then
  print("wire a switch to me first")
  stop()
end

local function hello()
  say("Hello!")
  beep(660, 0.1)
end

local count = 0
while true do
  local value = wait(switch)   -- sleeps here until the switch is flipped
  count = count + 1
  cls()
  print("the switch is now", value > 0 and "ON" or "OFF")
  print("flipped", count, "times")
  hello()
end
"""],
	["Events: one loop for everything", """-- event() sleeps until something happens and says what it was.
-- Wire a switch or two, place a terminal named: hub   and sit at it (E).
name("hub")
print("waiting for something to happen...")
while true do
  local what, a, b = event()
  if what == "signal" then
    print("channel", a, "is now", b)
  elseif what == "key" then
    print(b, "pressed", a)
  elseif what == "message" then
    print(b, "says:", a)
  end
end
"""],
	["Shop: a door that costs money", """-- A toll door. Wire a switch and a door to this computer (wire tool, key 8).
-- Flipping the switch asks whoever is nearest to pay; if they do, the door opens.
-- The money goes to whoever wrote this program: build shops on your own plot,
-- so nobody else can rewrite them.
local PRICE = 5
local switch, door = port("switch"), port("door")
if not (switch and door) then
  print("wire a switch and a door to me first")
  stop()
end
out(door, 0)
print("TOLL DOOR")
print(PRICE .. " " .. currency() .. " to pass")
while true do
  wait(switch)
  local customer = who()
  if customer then
    print("asking " .. customer .. "...")
    local paid, why = charge(customer, PRICE, "the toll door")
    if paid then
      print("thank you!")
      beep(880, 0.1)
      out(door, 1)
      sleep(4)
      out(door, 0)
    else
      print("not paid: " .. tostring(why))
    end
  end
end
"""],
	["Arcade: guess the number, win a prize", """-- Place a terminal, press E on it and type: arcade
-- Sit at the terminal (E), press Enter and type a number from 1 to 5.
-- A game costs 2; a right guess wins 8. The prizes come out of YOUR money,
-- so set the odds so the machine does not lose: here 1 in 5 wins 8 for 2.
name("arcade")
local COST, PRIZE = 2, 8
print("GUESS 1-5.  " .. COST .. " to play, win " .. PRIZE)
while true do
  local guess, from = recv(1)
  local n = tonumber(guess or "")
  local player = who()
  if n and n >= 1 and n <= 5 and player then
    if balance() < PRIZE then
      print("the machine is out of prize money")
    elseif charge(player, COST, "a guess at the arcade") then
      local secret = math.random(1, 5)
      if n == secret then
        print(player .. " WINS! it was " .. secret)
        payout(player, PRIZE, "arcade prize")
        beep(880, 0.1)
        beep(1175, 0.2)
      else
        print("no: it was " .. secret)
        beep(200, 0.2)
      end
    end
  end
end
"""],
	["Count visitors with a camera", """-- Place a camera here, press E on it and type: counter
-- The camera tells this computer when someone comes within 12 m.
name("counter")
local visits = tonumber(fetch("visits")) or 0
local people = {}
print("visits so far:", visits)
while true do
  local what, text, from = event()
  if what == "message" and from == "camera" and text:sub(1, 6) == "enter:" then
    local who = text:sub(7)
    visits = visits + 1
    people[who] = (people[who] or 0) + 1
    store("visits", visits)
    cls()
    print("VISITS:", visits)
    print("last:", who)
    print(dump(people))
  end
end
"""],
	["Automatic door", """-- Wire a door to this computer. It opens when someone comes close.
local door = ports()[1]
if not door then
  print("wire a door to me first")
  stop()
end
while true do
  local d = near()
  local open = d >= 0 and d < 6
  out(door, open and 1 or 0)
  cls()
  print(open and "open" or "closed")
  if d >= 0 then print(math.floor(d), "m away") end
  sleep(0.2)
end
"""],
	["Draw: a clock", """-- a clock face drawn with line()
local function hand(angle, length)
  local a = angle - math.pi / 2
  line(50, 50, 50 + math.cos(a) * length, 50 + math.sin(a) * length)
end

while true do
  local t = os.date("*t")
  cls()
  color(0)
  for i = 0, 11 do
    local a = i / 12 * 2 * math.pi
    line(50 + math.cos(a) * 40, 50 + math.sin(a) * 40,
         50 + math.cos(a) * 45, 50 + math.sin(a) * 45)
  end
  color(2)
  hand((t.hour % 12 + t.min / 60) / 12 * 2 * math.pi, 22)
  color(3)
  hand(t.min / 60 * 2 * math.pi, 32)
  color(1)
  hand(t.sec / 60 * 2 * math.pi, 38)
  sleep(1)
end
"""],
	["Draw: a bouncing ball", """-- a ball bouncing around the screen
local x, y, dx, dy = 30, 40, 2.3, 1.7
local function ball(cx, cy, r)
  local px, py = cx + r, cy
  for i = 1, 12 do
    local a = i / 12 * 2 * math.pi
    local nx, ny = cx + math.cos(a) * r, cy + math.sin(a) * r
    line(px, py, nx, ny)
    px, py = nx, ny
  end
end

while true do
  x, y = x + dx, y + dy
  if x < 6 or x > 94 then dx = -dx beep(440, 0.03) end
  if y < 6 or y > 94 then dy = -dy beep(330, 0.03) end
  cls()
  color(4)
  line(0, 0, 100, 0) line(100, 0, 100, 100)
  line(100, 100, 0, 100) line(0, 100, 0, 0)
  color(1)
  ball(x, y, 5)
  sleep(0.05)
end
"""],
	["Game: fly a ship from a terminal", """-- Place a terminal, press E on it and type: game
-- Sit at the terminal (E), then steer with the arrow keys. Space fires.
name("game")
local x, y = 50, 80
local shots, score = {}, 0
local target = math.random(10, 90)
while true do
  -- held keys move smoothly; key() catches single presses
  if keydown("left") then x = math.max(5, x - 2) end
  if keydown("right") then x = math.min(95, x + 2) end
  local pressed = key()
  if pressed == "space" then
    shots[#shots + 1] = { x = x, y = y - 4 }
    beep(880, 0.03)
  end
  cls()
  color(0, 255, 255)
  line(x - 4, y + 3, x, y - 4) line(x, y - 4, x + 4, y + 3) line(x + 4, y + 3, x - 4, y + 3)
  color(255, 85, 0)
  circle(target, 12, 4)
  color(255, 255, 0)
  for i = #shots, 1, -1 do
    local s = shots[i]
    s.y = s.y - 4
    line(s.x, s.y, s.x, s.y + 3)
    if s.y < 16 and math.abs(s.x - target) < 5 then
      score = score + 1
      target = math.random(10, 90)
      beep(220, 0.1)
      table.remove(shots, i)
    elseif s.y < 0 then
      table.remove(shots, i)
    end
  end
  color(255, 255, 255)
  text(3, 3, "SCORE " .. score, 6)
  sleep(0.05)
end
"""],
	["Draw: colours, shapes and letters", """-- everything the screen can draw
screen(60, 20)            -- more room for text: 60 columns, 20 rows
print("a 60 x 20 text screen")
local t = 0
while true do
  cls()
  print("colours, shapes and letters")
  for i = 0, 11 do          -- a rainbow of the 64 colours
    local a = i / 12 * 2 * math.pi + t
    color(128 + 127 * math.sin(a), 128 + 127 * math.sin(a + 2.1), 128 + 127 * math.sin(a + 4.2))
    rect(6 + i * 7.4, 22, 6, 10)
  end
  color("#ff2e97")
  circle(25, 60, 14)
  color("#00e5ff")
  circle(25, 60, 9)
  color(255, 255, 0)
  text(48, 48, "TERAVOID", 10)
  color(170, 170, 255)
  text(48, 64, "text(x, y, words, size)", 4)
  t = t + 0.2
  sleep(0.1)
end
"""],
	["Two computers talking", """-- Run this on two computers. Change the two names on the second one
-- so that each sends to the other.
local me, other = "ping", "pong"
name(me)
local n = 0
while true do
  send(other, me .. " " .. n)
  local msg, from = recv(2)
  cls()
  if msg then
    print(from .. " says:")
    print(msg)
  else
    print("nobody is answering")
    print("as '" .. other .. "' yet")
  end
  n = n + 1
  sleep(1)
end
"""],
	["Radio: a price board heard far away", """-- Place a radio within 16 m of this computer, press E on it and write a
-- frequency, like: market
-- Do the same at another computer anywhere in the world, with the same
-- frequency. Run this on both: each one shows what the others say.
-- Anyone standing by a radio hears it in chat too.
local me = "stall " .. math.random(100, 999)
local price = math.random(5, 50)
cls()
print(me, "sells wood at", price)
local said = 0
while true do
  if time() - said > 10 then           -- say our price every ten seconds
    local ok, why = radio(me .. ": wood " .. price)
    if not ok then print(why) end
    said = time()
  end
  local text, from = recv(1)           -- wait up to a second for news
  if text then
    print(from, text)
  end
end
"""],
	["Coroutines: two jobs taking turns", """-- two jobs that take turns, each a coroutine
local function job(label, pause)
  return coroutine.wrap(function()
    local n = 0
    while true do
      n = n + 1
      print(label, n)
      for _ = 1, pause do coroutine.yield() end
    end
  end)
end

local jobs = { job("fast", 1), job("slow", 3) }
while true do
  for _, step in ipairs(jobs) do step() end
  sleep(0.5)
end
"""],
	["Use a module from a disk", """-- Place a disk within 16 m, press E on it and write:
--
--   -- module: greet
--   local M = {}
--   function M.hello(who) return "hello, " .. who end
--   return M
--
-- Then run this.
local ok, greet = pcall(require, "greet")
if not ok then
  print("no disk called greet nearby")
  stop()
end
print(greet.hello("world"))
"""],
	["Wildlife: a feeder that counts visitors", """-- Calls critters and fish over, shows what is near, and beeps for each
-- new arrival. Wire a lamp to light it while animals are close.
local lamp = ports()[1]
local seen = 0
local last = 0
while true do
  lure()
  local n = creatures()
  local dist, kind = creature()
  if n > last then
    seen = seen + (n - last)
    beep(880, 0.05)
  end
  last = n
  cls()
  print("animals near:", n)
  if dist then print("nearest:", kind, math.floor(dist), "m") end
  print("arrivals so far:", seen)
  if lamp then out(lamp, n > 0 and 1 or 0) end
  sleep(1)
end
"""],
	["Weather station", """-- The weather is the server's own load: calm when it is idle, a storm
-- when it is busy. Wire a lamp to warn of storms.
local lamp = ports()[1]
local was = ""
while true do
  local level, word = weather()
  cls()
  print("weather:", word)
  print("server load:", math.floor(level * 100), "%")
  color(level > 0.45 and 1 or 2)
  line(5, 80, 5 + level * 90, 80)   -- a bar that grows with the load
  line(5, 84, 95, 84)
  if word ~= was then
    if was ~= "" then say("The weather turns " .. word .. ".") end
    was = word
  end
  if lamp then out(lamp, level > 0.45 and 1 or 0) end
  sleep(2)
end
"""],
	["Remember things through restarts", """-- store() keeps values when the server restarts
local visits = tonumber(fetch("visits")) or 0
visits = visits + 1
store("visits", visits)
print("this program has been")
print("started " .. visits .. " times")
"""],
]

const DISK_TEMPLATE := """-- module: mylib
-- The first line names this disk. A computer within 16 m loads it with:
--   local mylib = require("mylib")
local M = {}

function M.double(x)
  return x * 2
end

return M
"""
