#!/bin/sh
# Builds the ready-made downloads into dist/:
#   the game for Linux and Windows, and the server for Linux, Windows and macOS.
#
#   tools/build-release.sh 0.1.0
#
# Needs: Go 1.23+, Godot 4.8 with its export templates installed (set GODOT
# to the Godot program if it is not called "godot"), zip and tar.
set -e

VERSION="${1:?usage: tools/build-release.sh <version, like 0.1.0>}"
GODOT="${GODOT:-godot}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
DIST="$ROOT/dist"
BUILD="$ROOT/build"

rm -rf "$DIST" "$BUILD"
mkdir -p "$DIST" "$BUILD/linux" "$BUILD/windows"

echo "== the game"
cd "$ROOT/client"
# the version shown by the game and written into the Windows file is the one being built
sed -i -E "s|^config/version=.*|config/version=\"$VERSION\"|" project.godot
sed -i -E "s|^(application/(file\|product)_version)=.*|\\1=\"$VERSION.0\"|" export_presets.cfg
"$GODOT" --headless --path . --import >/dev/null 2>&1 || true
"$GODOT" --headless --path . --export-release "Linux" >/dev/null 2>&1
"$GODOT" --headless --path . --export-release "Windows" >/dev/null 2>&1
test -s "$BUILD/linux/TeraVoid.x86_64" || { echo "the Linux export failed" >&2; exit 1; }
test -s "$BUILD/windows/TeraVoid.exe" || { echo "the Windows export failed" >&2; exit 1; }

pack_game() { # folder name, files...
	name="$1"; shift
	stage="$BUILD/stage/$name"
	rm -rf "$stage"; mkdir -p "$stage"
	cp "$@" "$stage/"
	cp "$ROOT/LICENSE" "$stage/LICENSE.txt"
}

pack_game "TeraVoid-$VERSION-linux-x86_64" "$BUILD/linux/TeraVoid.x86_64" "$ROOT/client/icon.png"
cat > "$BUILD/stage/TeraVoid-$VERSION-linux-x86_64/README.txt" <<TXT
TeraVoid $VERSION for Linux (64-bit)

To play:   ./TeraVoid.x86_64
(if it will not start:   chmod +x TeraVoid.x86_64)

You need a server to join: a friend's address, one from the server list in
the game, or your own (download the server from the same page).

Your identity key and settings are kept in ~/.local/share/godot/app_userdata/TeraVoid

https://github.com/lostfile1/teravoid
TXT
(cd "$BUILD/stage" && tar -czf "$DIST/TeraVoid-$VERSION-linux-x86_64.tar.gz" "TeraVoid-$VERSION-linux-x86_64")

pack_game "TeraVoid-$VERSION-windows-x86_64" "$BUILD/windows/TeraVoid.exe"
cat > "$BUILD/stage/TeraVoid-$VERSION-windows-x86_64/README.txt" <<TXT
TeraVoid $VERSION for Windows (64-bit)

To play: double-click TeraVoid.exe

Windows may say it "protected your PC", because the program is not signed
by a company. Choose "More info", then "Run anyway".

You need a server to join: a friend's address, one from the server list in
the game, or your own (download the server from the same page).

Your identity key and settings are kept in %APPDATA%\\Godot\\app_userdata\\TeraVoid

https://github.com/lostfile1/teravoid
TXT
(cd "$BUILD/stage" && zip -qr "$DIST/TeraVoid-$VERSION-windows-x86_64.zip" "TeraVoid-$VERSION-windows-x86_64")

echo "== the server"
cd "$ROOT/server"
build_server() { # GOOS GOARCH label program-name
	name="teravoid-server-$VERSION-$3"
	stage="$BUILD/stage/$name"
	rm -rf "$stage"; mkdir -p "$stage"
	CGO_ENABLED=0 GOOS="$1" GOARCH="$2" go build -trimpath -ldflags="-s -w" -o "$stage/$4" .
	cp "$ROOT/LICENSE" "$stage/LICENSE.txt"
	cp "$ROOT/server/internal/lua/LICENSE" "$stage/LICENSE-gopher-lua.txt"
	start="./$4"
	[ "$1" = "windows" ] && start="$4   (in a Command Prompt or PowerShell window, from this folder)"
	cat > "$stage/README.txt" <<TXT
TeraVoid server $VERSION ($3)

To start it:   $start

It listens on port 7777 and keeps the world in a folder called "data" next
to it. The first start writes data/server.conf, which lists every setting.
Players join with your address, like  203.0.113.5:7777  (open or forward
port 7777, TCP, if they are outside your network).

To make yourself an admin: join, type "list" in the server's window to see
your number, then "admin <number>". Or, with no window to type in: type /key
in the game and put the first 16 characters after  owner =  in server.conf.

Back up the "data" folder. data/identity.pem is the server's identity:
keep it private, and keep it when you move the server.

The full manual: https://github.com/lostfile1/teravoid
TXT
	if [ "$1" = "linux" ]; then
		mkdir -p "$stage/deploy"
		# the service file expects the program in /usr/local/bin under this name
		cp "$ROOT/server/deploy/teravoid.service" "$stage/deploy/"
		cat >> "$stage/README.txt" <<TXT

To run it as a service that starts on boot (Linux with systemd):
  sudo install -m 0755 teravoid-server /usr/local/bin/teravoid-server
  sudo install -m 0644 deploy/teravoid.service /etc/systemd/system/teravoid.service
  sudo systemctl daemon-reload && sudo systemctl enable --now teravoid
The world is then kept in /var/lib/teravoid.
TXT
	fi
	if [ "$1" = "windows" ]; then
		(cd "$BUILD/stage" && zip -qr "$DIST/$name.zip" "$name")
	else
		(cd "$BUILD/stage" && tar -czf "$DIST/$name.tar.gz" "$name")
	fi
}
build_server linux amd64 linux-x86_64 teravoid-server
build_server linux arm64 linux-arm64 teravoid-server
build_server windows amd64 windows-x86_64 teravoid-server.exe
build_server darwin arm64 macos-arm64 teravoid-server
build_server darwin amd64 macos-x86_64 teravoid-server

cd "$DIST"
sha256sum * > SHA256SUMS.txt
echo "== done"
ls -la "$DIST"
