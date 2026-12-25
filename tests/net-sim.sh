#!/bin/sh
# Runs the real linsder-net Ethernet logic against a simulated router (under a minute).
#   docker run --rm --privileged -v "$PWD":/work alpine:3.23 sh /work/tests/net-sim.sh [dhcp|nodhcp]
# Without an argument both halves run, one after the other.
set -u
command -v dnsmasq >/dev/null 2>&1 && command -v arping >/dev/null 2>&1 && ip -V 2>&1 | grep -q iproute2 ||
	apk add -q --no-cache dnsmasq iproute2 iputils-arping || exit 1

PART="${1:-all}"
SVC="$(dirname "$0")/../os/overlay/etc/init.d/linsder-net"
T="$(mktemp -d)"
export RUN="$T" ISSUE="$T/issue" RESOLV="$T/resolv.conf" FIRST_PW="$T/first-password" DATA="$T/data"
echo "k7mq-w29x-dp4t" > "$FIRST_PW"
LOG=/var/log/linsder-net.log
: > "$LOG"
: > "$ISSUE"
fails=0

# Full path: "ip" itself is replaced by the busybox version further down.
IP=/sbin/ip
R="$IP netns exec router"
$IP netns add router || { echo "needs --privileged"; exit 1; }
# Take over the names eth0/eth1 even when Docker already created eth0.
$IP link set eth0 down 2>/dev/null && $IP link set eth0 name dummy_docker
$IP link add eth0 type veth peer name lan netns router
$R ip link set lo up
$R ip addr add 1.1.1.1/32 dev lo

# router_up <gateway> <dhcp|nodhcp>
router_up() {
	$R ip addr flush dev lan
	$R ip addr add "$1/24" dev lan
	$R ip link set lan up
	[ "$2" = "dhcp" ] && dhcp_on "$1"
	return 0
}
dhcp_on() {
	$R dnsmasq --conf-file=/dev/null --port=0 --interface=lan --bind-interfaces --no-ping \
		--dhcp-authoritative --dhcp-leasefile="$T/leases" --pid-file="$T/dnsmasq.pid" \
		--dhcp-range="${1%.*}.100,${1%.*}.150,1h" --dhcp-option=3,"$1" --dhcp-option=6,"$1"
}
unplug() {
	[ -f "$T/dnsmasq.pid" ] && kill "$(cat "$T/dnsmasq.pid")"
	rm -f "$T/dnsmasq.pid" "$T/leases"
	$R ip link set lan down
}
# expect <what> <seconds> <shell condition>
expect() {
	n=0
	while [ "$n" -lt "$2" ]; do
		if eval "$3"; then echo "ok    $1 (${n}s)"; return 0; fi
		sleep 1
		n=$((n + 1))
	done
	echo "FAIL  $1"
	fails=$((fails + 1))
	ip -4 addr show dev eth0; ip route
}

# shellcheck disable=SC1090
. "$SVC"
# The ISO ships busybox "ip", not iproute2, so the service must be tested with that one.
ip() { busybox ip "$@"; }
eth_loop >"$T/loop.log" 2>&1 &
LOOP=$!

if [ "$PART" != nodhcp ]; then
echo "== 1. a router with DHCP and internet"
router_up 192.168.2.1 dhcp
expect "gets a DHCP address" 20 'case "$(get_ip eth0)" in 192.168.2.1[0-5]?) true;; *) false;; esac'
expect "announces the web address" 6 'grep -q "http://192.168.2.1[0-5]. (Ethernet)" "$ISSUE"'
expect "shows the first password" 3 'grep -q "First password: k7mq-w29x-dp4t" "$ISSUE"'
mv "$FIRST_PW" "$FIRST_PW.gone"
expect "hides it once the owner has chosen one" 10 '! grep -q "First password" "$ISSUE"'
expect "sees internet, so Wi-Fi stays off" 25 '[ -f "$RUN/linsder-eth-online" ]'

echo "== 2. cable pulled, then plugged into another router"
unplug
expect "drops the old address" 10 '[ -z "$(get_ip eth0)" ]'
router_up 192.168.1.1 dhcp
expect "gets an address from the new router" 20 'case "$(get_ip eth0)" in 192.168.1.1[0-5]?) true;; *) false;; esac'
expect "announces the new address" 6 'grep -q "http://192.168.1.1[0-5]. (Ethernet)" "$ISSUE"'

fi

if [ "$PART" != dhcp ]; then
echo "== 3. router with DHCP off, and .20 already taken"
[ "$PART" = nodhcp ] || unplug
expect "starts without an address" 10 '[ -z "$(get_ip eth0)" ]'
router_up 192.168.2.1 nodhcp
$R ip addr add 192.168.2.20/24 dev lan
expect "falls back to 192.168.2.40" 45 '[ "$(get_ip eth0)" = 192.168.2.40 ]'
expect "routes through the router" 5 'ip route | grep -q "default via 192.168.2.1 dev eth0"'
expect "router can reach it" 5 '$R ping -c1 -W1 192.168.2.40 >/dev/null'

echo "== 4. DHCP comes back later"
dhcp_on 192.168.2.1
expect "swaps the fixed address for the lease" 30 'case "$(get_ip eth0)" in 192.168.2.1[0-5]?) [ ! -f "$RUN/linsder-static.eth0" ];; *) false;; esac'
expect "keeps exactly one default route" 5 '[ "$(ip route | grep -c ^default)" = 1 ]'
fi

kill "$LOOP"

echo "== 5. linsder.conf as different editors save it"
printf '\357\273\277# note\r\nWIFI_SSID="My Net"\r\n  WIFI_PSK = p=a#ss "x" \r\nWIFI_COUNTRY=de\r\nIP_MODE=DHCP' > "$T/linsder.conf"
parse_cfg_file "$T/linsder.conf"
expect "reads quotes, spaces, Windows line ends and a missing last line end" 1 '[ "$USB_WIFI_SSID|$USB_WIFI_PSK|$USB_WIFI_COUNTRY|$USB_IP_MODE" = "My Net|p=a#ss \"x\"|DE|dhcp" ]'
write_wpa_file "$T/wpa.conf" 0
write_wpa_file "$T/wpa3.conf" 3
expect "escapes quotes for wpa_supplicant" 1 'grep -qF "psk=\"p=a#ss \\\"x\\\"\"" "$T/wpa.conf"'
expect "offers WPA3 separately" 1 'grep -q "key_mgmt=SAE" "$T/wpa3.conf" && ! grep -q SAE "$T/wpa.conf"'
echo "== 6. the password from linsder.conf"
root_is() { # does this password open the root account?
	h="$(grep '^root:' /etc/shadow | cut -d: -f2)"
	[ "$(printf '%s\n' "$1" | cryptpw -m sha512 -S "$(echo "$h" | cut -d'$' -f3)" -P 0)" = "$h" ]
}
KEPT="$DATA/config/root.shadow"
apply_root_password 'card: pa$s "1"'
expect "is set at the first start and kept for later" 1 'root_is "card: pa\$s \"1\"" && [ "$(cut -d: -f2 "$KEPT")" = "$(grep ^root: /etc/shadow | cut -d: -f2)" ]'
expect "is readable by root only" 1 '[ "$(stat -c %a "$KEPT")" = 600 ] && [ "$(stat -c %a "$DATA/config/ssh-password-applied")" = 600 ]'
echo 'root:changed in the web page' | chpasswd -c sha512 >/dev/null 2>&1
apply_root_password 'card: pa$s "1"'
expect "does not undo a password that was changed since" 1 'root_is "changed in the web page"'
apply_root_password 'another one'
expect "counts again when it is a new one" 1 'root_is "another one"'

echo "--- messages shown on the screen:"
cat "$LOG"
[ "$fails" -eq 0 ] && echo "ALL PASSED" || echo "$fails FAILED"
exit "$fails"
