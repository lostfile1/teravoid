#!/bin/sh
# Installs TeraVoid as a system service (Linux with systemd). Run it from
# the server folder:   sudo ./deploy/install.sh
# Running it again updates the server to the code in this folder; the world
# in /var/lib/teravoid is left alone.
set -e

cd "$(dirname "$0")/.."

if [ "$(id -u)" != "0" ]; then
	echo "run this with sudo: it writes to /usr/local/bin and /etc/systemd/system" >&2
	exit 1
fi
if ! command -v systemctl >/dev/null 2>&1; then
	echo "this machine has no systemd; see deploy/Dockerfile, or start the server from a terminal" >&2
	exit 1
fi

# build as the person who ran sudo, so the Go cache stays theirs
builder="${SUDO_USER:-root}"
echo "building the server..."
if [ "$builder" != "root" ]; then
	sudo -u "$builder" env "PATH=$PATH" go build -trimpath -o teravoid-server .
else
	go build -trimpath -o teravoid-server .
fi

install -m 0755 teravoid-server /usr/local/bin/teravoid-server
install -m 0644 deploy/teravoid.service /etc/systemd/system/teravoid.service
systemctl daemon-reload
systemctl enable teravoid.service
systemctl restart teravoid.service

echo
echo "TeraVoid is running and will start on every boot."
echo "  what it says:   journalctl -u teravoid -f"
echo "  settings:       sudo nano /var/lib/teravoid/server.conf   then   sudo systemctl restart teravoid"
echo "  stop / start:   sudo systemctl stop teravoid   /   sudo systemctl start teravoid"
echo
echo "To make yourself an admin: join the game, type /key, and put the first 16"
echo "characters after  owner =  in server.conf (remove the # in front of the line)."
