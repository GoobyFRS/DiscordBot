#!/usr/bin/env bash
# Pulls the latest code, builds the bot and restarts its service.
# Run as your normal user, not with sudo: ./easy-build.sh
set -euo pipefail

SERVICE=discordbot

fail() {
	echo "Error: $*" >&2
	exit 1
}

# Everything runs from a function so that git pull can safely update this file.
main() {
	cd "$(dirname "${BASH_SOURCE[0]}")"

	[ "$(id -u)" -ne 0 ] || fail "run this without sudo; it asks for your password when needed"
	PATH="$PATH:/usr/local/go/bin" # the default Go install isn't always on PATH
	command -v go >/dev/null || fail "Go is not installed or not on PATH"
	[ -f config.yaml ] || fail "config.yaml is missing; copy config.example.yaml and fill it in"

	echo "==> Pulling latest code ($(git branch --show-current))"
	git pull --ff-only

	# Build to a temporary name so a failed build leaves the current bot in place.
	echo "==> Building"
	trap 'rm -f discordbot.new' EXIT
	go build -o discordbot.new .
	mv -f discordbot.new discordbot

	if ! systemctl cat "$SERVICE" >/dev/null 2>&1; then
		echo "Built, but the $SERVICE service isn't installed. See \"Install as service\" in README.md."
		return
	fi

	echo "==> Restarting $SERVICE"
	sudo systemctl restart "$SERVICE"
	sleep 3 # long enough for a bad config or token to show up
	if ! systemctl is-active --quiet "$SERVICE"; then
		journalctl -u "$SERVICE" -n 20 --no-pager || true
		fail "$SERVICE did not stay running; see the log above"
	fi
	echo "Done. $SERVICE is running $(git log -1 --format='%h %s')"
}

main "$@"
exit
