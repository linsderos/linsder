#!/bin/sh
# Launches the Linsder interactive CLI welcome screen on interactive SSH logins.
# Non-interactive commands (scp, rsync, ssh host 'cmd') and LINSDER_NO_MENU=1 skip it.
case "$-" in
	*i*) ;;
	*) return 0 2>/dev/null || exit 0 ;;
esac

if [ "${LINSDER_NO_MENU:-0}" = "1" ] || [ "${LINSDER_MENU_SHOWN:-0}" = "1" ]; then
	return 0 2>/dev/null || exit 0
fi

if [ -t 0 ] && [ -t 1 ] && [ -n "${SSH_TTY:-}${SSH_CONNECTION:-}" ]; then
	if command -v linsder-cli >/dev/null 2>&1; then
		LINSDER_MENU_SHOWN=1
		export LINSDER_MENU_SHOWN
		linsder-cli -welcome -url "${LINSDER_URL:-http://127.0.0.1:80}"
		echo
		echo "Dropped to shell. Type 'linsder-cli' anytime to reopen the menu."
	fi
fi
