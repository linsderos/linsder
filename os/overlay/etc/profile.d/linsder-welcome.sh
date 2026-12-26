#!/bin/sh
# Launches the Linsder interactive CLI welcome screen on interactive SSH logins,
# and registers short shell aliases (`linsder`, `l`, `menu`) to reopen it anytime.
# Non-interactive commands (scp, rsync, ssh host 'cmd') and LINSDER_NO_MENU=1 skip it.
case "$-" in
	*i*) ;;
	*) return 0 2>/dev/null || exit 0 ;;
esac

if command -v linsder >/dev/null 2>&1; then
	alias l='linsder'
	alias menu='linsder'
elif command -v linsder-cli >/dev/null 2>&1; then
	alias linsder='linsder-cli'
	alias l='linsder-cli'
	alias menu='linsder-cli'
fi

if [ "${LINSDER_NO_MENU:-0}" = "1" ] || [ "${LINSDER_MENU_SHOWN:-0}" = "1" ]; then
	return 0 2>/dev/null || exit 0
fi

if [ -t 0 ] && [ -t 1 ] && [ -n "${SSH_TTY:-}${SSH_CONNECTION:-}" ]; then
	cli=""
	if command -v linsder >/dev/null 2>&1; then
		cli="linsder"
	elif command -v linsder-cli >/dev/null 2>&1; then
		cli="linsder-cli"
	fi
	if [ -n "$cli" ]; then
		LINSDER_MENU_SHOWN=1
		export LINSDER_MENU_SHOWN
		"$cli" -welcome -url "${LINSDER_URL:-http://127.0.0.1:80}"
		stty sane 2>/dev/null || true
	fi
fi
