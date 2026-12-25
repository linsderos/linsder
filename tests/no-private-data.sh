#!/bin/sh
# Fails if something personal or secret is about to be published: settings files, keys, tokens,
# real Wi-Fi hardware addresses, or positions with house-number precision.
set -u
cd "$(dirname "$0")/.." || exit 1
bad=0
hit() { echo "FAIL  $1"; echo "$2" | cut -c1-160 | head -5; bad=1; }

files="$(git ls-files)"
r="$(echo "$files" | grep -E '(^|/)(linsder\.conf|secrets\.env|\.env|root\.shadow|wpa_supplicant\.conf|.*\.(pem|key|token|pass|rsa))$')" && hit "a private file is in the repository" "$r"

look() { git grep -nIE "$2" -- . ':!server/web/static/geo' ':!server/internal/demo/elements.txt' ':!tests/no-private-data.sh' ':!server/go.sum'; }
check() { r="$(look "$1" "$2")" && hit "$1" "$r"; }

check "private key" 'BEGIN [A-Z ]*PRIVATE KEY'
check "GitHub, cloud or tunnel token" '(ghp|gho|ghs|github_pat)_[A-Za-z0-9_]{20,}|AKIA[0-9A-Z]{16}|eyJ[A-Za-z0-9_-]{40,}'
check "password hash" '\$(2[aby]|6|5|y)\$[A-Za-z0-9./$]{20,}'
check "filled-in setting" '^(WIFI_SSID|WIFI_PSK|WIFI_BSSID|ADMIN_PASSWORD|TUNNEL_TOKEN|STATIC_IPS)=[^[:space:]]'
# 00:11:22:33:44:55 is the usual example address.
r="$(look mac '(^|[^0-9A-Fa-f:])([0-9A-Fa-f]{2}:){5}[0-9A-Fa-f]{2}([^0-9A-Fa-f:]|$)' | grep -v '00:11:22:33:44:55')" && hit "hardware address" "$r"
# Five or more decimals point at one building. Constants of the orbit mathematics are longer than ten.
r="$(git grep -nIE '(lat|lon|Lat|Lon)[a-zA-Z"]*[=:][[:space:]]*-?[0-9]{1,3}\.[0-9]{5,9}([^0-9]|$)' -- . ':!server/web/static/geo' ':!tests/no-private-data.sh')" && hit "exact position" "$r"

[ "$bad" -eq 0 ] && echo "ok    nothing private found in $(echo "$files" | wc -l | tr -d ' ') files"
exit "$bad"
