#!/usr/bin/env bash
# The way from the last release, v1.0.0-rc.10, to this code and back, on a disposable machine such as a CI runner.
# rc.10 sets up the server from its own release; this code updates it, which turns connection events on with one
# restart of OpenVPN; Restore previous version goes back to the real rc.10, whose own uninstall then runs; this
# code is installed again. A client connects after every step: no step may refuse one because of the event script.
#   rc10-upgrade-ci.sh --i-know
set -Eeuo pipefail
[[ ${1:-} == --i-know ]] || { echo 'This reconfigures the machine. Usage: rc10-upgrade-ci.sh --i-know' >&2; exit 2; }
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
RC=v1.0.0-rc.10
LOG=$(mktemp -d)
PIDFILE=$LOG/client.pid
UNIT=openvpn-server@server.service
CONF=/etc/openvpn/server/server.conf
EVENT_SCRIPT=/usr/local/libexec/darban-ovpn-event
EVENTS=/run/darban-events
LEDGER=/var/lib/darban/clients
trap 'echo "FAILED at line $LINENO"; journalctl -u "$UNIT" -n 30 --no-pager || true; tail -n 20 "$LOG"/*.log 2>/dev/null || true' ERR

connect() {
    # connect <profile> <log>: 0 when the tunnel comes up within 20 seconds.
    local attempt
    rm -f "$PIDFILE"
    openvpn --config "$1" --route-nopull --dev tun9 --daemon --writepid "$PIDFILE" --log "$2" --verb 3
    for attempt in $(seq 1 20); do
        if grep -q 'Initialization Sequence Completed' "$2"; then return 0; fi
        sleep 1
    done
    return 1
}
disconnect() {
    # A profile with explicit-exit-notify tells the server it leaves first, so wait until the client has ended.
    local pid attempt
    if [[ -s $PIDFILE ]]; then
        pid=$(cat "$PIDFILE"); kill "$pid" 2>/dev/null || true
        for attempt in $(seq 1 100); do kill -0 "$pid" 2>/dev/null || break; sleep 0.1; done
        sleep 0.5
    fi
}
# How many times OpenVPN started since <epoch>.
starts_since() { journalctl -u "$UNIT" --since "@$1" --no-pager | grep -c 'Initialization Sequence Completed' || true; }
link_of() { printf '5\n%s\n1\n1\n0\n' "$1" | darban | grep -oE 'https://[^ ]+/l/[0-9a-f]{64}'; }
gone_within() {
    # gone_within <url> <seconds>: the link answers 410 within that time.
    local attempt
    for attempt in $(seq 1 "$2"); do
        if [[ $(curl -ks -o /dev/null -w '%{http_code}' "$1") == 410 ]]; then return 0; fi
        sleep 1
    done
    return 1
}
unmounted() { local attempt; for attempt in $(seq 1 10); do mountpoint -q "$EVENTS" || return 0; sleep 1; done; return 1; }
last_connect() { awk -F= '$1=="last_connect" {print $2}' "$LEDGER/up1" 2>/dev/null || true; }

# The release itself, checked against its own checksums.
curl -fsSL --retry 5 --retry-all-errors --retry-delay 5 --max-time 120 -o "$LOG/darban-ovpn.tar.gz" "https://github.com/MohZeh/Darban-OVPN/releases/download/$RC/darban-ovpn.tar.gz"
curl -fsSL --retry 5 --retry-all-errors --retry-delay 5 --max-time 120 -o "$LOG/SHA256SUMS" "https://github.com/MohZeh/Darban-OVPN/releases/download/$RC/SHA256SUMS"
(cd "$LOG" && grep ' darban-ovpn.tar.gz$' SHA256SUMS | sha256sum -c -)
mkdir "$LOG/rc"
tar -xzf "$LOG/darban-ovpn.tar.gz" -C "$LOG/rc"
(cd "$LOG/rc" && bash setup/server-setup.sh --yes --host 127.0.0.1 --port 1194) >"$LOG/setup.log" 2>&1
(cd "$LOG/rc" && bash setup/install.sh)
[[ $(darban version) == 1.0.0-rc.10 ]]
if grep -q darban-ovpn-event "$CONF"; then echo 'FAIL: rc.10 wrote event lines.'; exit 1; fi
printf '1\nup1\n0\n' | darban >/dev/null
cp /root/openvpn-clients/up1.ovpn "$LOG/up1.ovpn"
connect "$LOG/up1.ovpn" "$LOG/rc10.log"; disconnect
# A file rc.10 keeps on the server, which knows nothing of records.
printf '1\nup2\n0\n' | darban >/dev/null
cp /root/openvpn-clients/up2.ovpn "$LOG/up2.ovpn"
echo "PASS: $RC from its release sets up the server, and a client connects."

# E11: updating turns connection events on, with one restart of OpenVPN, and a link then ends by the event.
grep 'maxseg size set 1280' /etc/darban/nat.nft >/dev/null
start=$(date +%s); sleep 1
bash setup/install.sh | tee "$LOG/upgrade.log"
# rc.10, like v1.0.1, limits TCP MSS to 1280; the update moves every rule to 1330, the default now.
grep 'TCP MSS for VPN traffic is limited to 1330\.$' "$LOG/upgrade.log" >/dev/null
[[ $(grep -c -F 'tcp option maxseg size > 1330 tcp option maxseg size set 1330' /etc/darban/nat.nft) == 4 ]]
if grep 'maxseg size set 1280' /etc/darban/nat.nft >/dev/null; then echo 'FAIL: the update left a TCP MSS rule of 1280.'; exit 1; fi
nft list chain ip darban forward | grep 'maxseg size set 1330' >/dev/null
grep 'Turning on connection events: OpenVPN restarts once' "$LOG/upgrade.log" >/dev/null
grep 'Connection events are on: a link now ends at the first connection' "$LOG/upgrade.log" >/dev/null
grep -qx "client-connect $EVENT_SCRIPT" "$CONF"
starts=$(starts_since "$start")
echo "OpenVPN started $starts time(s) during the update"
[[ $starts == 1 ]]
url=$(link_of up1)
connect "$LOG/up1.ovpn" "$LOG/updated.log"
gone_within "$url" 30
disconnect
grep -q '^last_connect=' "$LEDGER/up1"
journalctl -t darban --no-pager | grep 'temporary link ended: up1 connected' >/dev/null
echo 'PASS: the update from rc.10 restarts OpenVPN once, turns connection events on, and the event ends the link.'

# L1 and T31: the file rc.10 kept gets a record at the first check, with the whole time from then, and its first
# connection after that deletes it.
systemctl start darban-sweep.service
[[ -s /root/openvpn-clients/up2.share ]]
expires=$(sed -n 's/^expires=//p' /root/openvpn-clients/up2.share)
(( expires > $(date +%s) + 86400 - 600 ))
journalctl -t darban --no-pager | grep 'profile kept on the server from before: /root/openvpn-clients/up2.ovpn' >/dev/null
connect "$LOG/up2.ovpn" "$LOG/up2.log"
for attempt in $(seq 1 15); do
    if [[ ! -e /root/openvpn-clients/up2.ovpn ]]; then break; fi
    sleep 1
done
disconnect
[[ ! -e /root/openvpn-clients/up2.ovpn ]] || { echo 'FAIL: the connection left the file kept from rc.10.'; exit 1; }
echo 'PASS: a file rc.10 kept gets its whole time after the update, and its first connection then deletes it.'

# T34, L11 and C.12.12: Restore previous version goes back to the real rc.10. This code removes the units of
# connection events first; the script and its lines stay; rc.10's link service ends a link by asking OpenVPN.
# B4-01: rc.10 reads data format 1 only, and the update marked the server with the format of this code, so going back
# is refused before anything changes; the stored copy stays.
format=$(awk -F= '$1 == "DARBAN_DATA_FORMAT" {print $2; exit}' lib/common.sh)
[[ $(cat /var/lib/darban/data-format) == "$format" ]]
entry_before=$(sha256sum </usr/local/sbin/darban)
gen_before=$(grep "^DARBAN_GEN='" /usr/local/sbin/darban)
copies_before=$(find /var/backups/darban -mindepth 1 -maxdepth 1 -type d | sort | tr '\n' ' ')
printf '9\n4\n0\n0\n' | darban 2>&1 | tee "$LOG/restore-refused.log"
grep -F 'Going back to v1.0.0-rc.10 is not possible.' "$LOG/restore-refused.log" >/dev/null
grep -F 'would lose the names of clients, and the users and their profiles' "$LOG/restore-refused.log" >/dev/null
if grep -F 'Restored v' "$LOG/restore-refused.log" >/dev/null; then echo 'FAIL: a refused restore said it restored.'; exit 1; fi
# Nothing changed: the version, the manager and its generation, the stored copies, and the marker.
[[ $(darban version) != 1.0.0-rc.10 ]]
[[ $(sha256sum </usr/local/sbin/darban) == "$entry_before" && $(grep "^DARBAN_GEN='" /usr/local/sbin/darban) == "$gen_before" ]] || { echo 'FAIL: a refused restore changed the manager.'; exit 1; }
[[ $(find /var/backups/darban -mindepth 1 -maxdepth 1 -type d | sort | tr '\n' ' ') == "$copies_before" ]] || { echo 'FAIL: a refused restore changed the stored copies.'; exit 1; }
[[ $(cat /var/lib/darban/data-format) == "$format" ]]
echo 'PASS: going back to rc.10, which cannot read the data of this code, is refused, and nothing changed.'
# A restore that is allowed, against real files: this code installed a second time stores itself as the previous
# version, which reads the same data format, so going back to it succeeds, and the copy of rc.10 is still there.
bash setup/install.sh >"$LOG/second-install.log" 2>&1
copies_after_install=$(find /var/backups/darban -mindepth 1 -maxdepth 1 -type d | wc -l)
printf '9\n4\n2\n' | darban 2>&1 | tee "$LOG/restore-same-format.log"
grep -F "Restored v$(cat VERSION)." "$LOG/restore-same-format.log" >/dev/null
[[ $(find /var/backups/darban -mindepth 1 -maxdepth 1 -type d | wc -l) == $((copies_after_install - 1)) ]] || { echo 'FAIL: the copy that was restored is not used up.'; exit 1; }
[[ $(darban version) == "$(cat VERSION)" && $(cat /var/lib/darban/data-format) == "$format" ]]
darban status >/dev/null
echo 'PASS: going back to a version that reads the same data format is allowed, and it works.'
# The rest of this test is about the units and the link service of the version restored, not about its data: the marker
# is taken away, as on a server whose data never left the format rc.10 reads.
rm -f /var/lib/darban/data-format
printf '9\n4\n2\n' | darban | tee "$LOG/restore.log"
[[ $(darban version) == 1.0.0-rc.10 ]]
grep 'does not use connection events' "$LOG/restore.log" >/dev/null
[[ ! -e /etc/systemd/system/darban-events.path && ! -e /etc/systemd/system/darban-sweep.timer ]]
unmounted
[[ -x $EVENT_SCRIPT ]]
grep -qx "client-connect $EVENT_SCRIPT" "$CONF"
url=$(link_of up1)
connect "$LOG/up1.ovpn" "$LOG/restored.log"
gone_within "$url" 40
disconnect
journalctl -u darban-links.service --no-pager | grep 'link ended: up1 connected' >/dev/null
echo 'PASS: back on the real rc.10, every client connects, and its link service ends a link at the connection.'

# T54 and T20: rc.10's own uninstall does not know the event script or its lines, and leaves both.
printf 'uninstall\n' | darban uninstall | tee "$LOG/uninstall.log"
[[ ! -e /usr/local/sbin/darban ]]
[[ -x $EVENT_SCRIPT ]]
grep -qx "client-connect $EVENT_SCRIPT" "$CONF"
systemctl is-active --quiet "$UNIT"
connect "$LOG/up1.ovpn" "$LOG/uninstalled.log"; disconnect
echo "PASS: after rc.10's own uninstall, the script and its lines stay, and a client connects."

# T66: this code installed again finds its lines, needs no restart, and sees connections again.
before=$(last_connect)
start=$(date +%s); sleep 1
bash setup/install.sh | tee "$LOG/reinstall.log"
grep 'Connection events are on\.$' "$LOG/reinstall.log" >/dev/null
[[ $(starts_since "$start") == 0 ]]
systemctl is-active --quiet darban-events.path
connect "$LOG/up1.ovpn" "$LOG/reinstalled.log"
for attempt in $(seq 1 10); do
    if [[ $(last_connect) != "$before" ]]; then break; fi
    sleep 1
done
[[ $(last_connect) != "$before" ]]
disconnect
darban status >/dev/null
echo 'PASS: installed again, it needs no restart, and the connection reaches the client record.'

# N4 (#164): darban started again and again, while updates replace the files and Restore previous version puts the
# last ones back, never runs files of two installs, and no run fails for that. Two copies of this code tell their
# files apart: each file the manager sources adds the letter of its copy to PROBE, and "darban probe" prints the
# letter of the manager, then those.
probe_tree() {
    local dir=$LOG/probe-$1 file
    mkdir "$dir"
    cp -r setup bin lib systemd VERSION "$dir/"
    for file in "$dir"/lib/common.sh "$dir"/lib/ui.sh "$dir"/lib/darban/*.sh "$dir"/lib/darban/screens/*.sh; do
        printf 'PROBE+=%s\n' "$1" >>"$file"
    done
    [[ $(tail -n 1 "$dir/bin/darban") == 'main "$@"' ]]
    sed -i '$d' "$dir/bin/darban"
    printf '%s\n' "if [[ \${1-} == probe ]]; then printf '%s\\n' \"$1\${PROBE-}\"; exit 0; fi" 'main "$@"' >>"$dir/bin/darban"
}
probe_runs() {
    # probe_runs <log>: "darban probe" until $LOG/probe.stop is there; one line per run, its status and what it printed.
    local out rc
    while [[ ! -e $LOG/probe.stop ]]; do
        rc=0; out=$(/usr/local/sbin/darban probe 2>>"$LOG/probe-wait.txt") || rc=$?
        printf '%s %s\n' "$rc" "$out" >>"$1"
    done
}
sourced=$(grep -c '^source /usr/local/lib/darban/' bin/darban)
want_a=A$(printf "%${sourced}s" '' | tr ' ' A)
want_b=B$(printf "%${sourced}s" '' | tr ' ' B)
probe_tree A; probe_tree B
(cd "$LOG/probe-A" && bash setup/install.sh) >"$LOG/probe-install-0.log" 2>&1
[[ $(/usr/local/sbin/darban probe) == "$want_a" ]]
grep -x "DARBAN_GEN='[^':]*:$sourced'" /usr/local/sbin/darban >/dev/null
grep -x "DARBAN_GEN='[^':]*:1'" /usr/local/sbin/darban-crl-maintain >/dev/null
probe_runs "$LOG/probe-runs-1.txt" & runner1=$!
probe_runs "$LOG/probe-runs-2.txt" & runner2=$!
for round in $(seq 1 10); do
    letter=B; if (( round % 2 == 0 )); then letter=A; fi
    (cd "$LOG/probe-$letter" && bash setup/install.sh) >"$LOG/probe-install-$round.log" 2>&1
    /usr/local/sbin/darban-crl-maintain --check >/dev/null
done
# The last update put A in place; the way back goes to B, the version it replaced.
printf '9\n4\n2\n' | /usr/local/sbin/darban >"$LOG/probe-restore.log" 2>&1
grep 'Restored v' "$LOG/probe-restore.log" >/dev/null
sleep 2
touch "$LOG/probe.stop"; wait "$runner1" "$runner2"
[[ $(/usr/local/sbin/darban probe) == "$want_b" ]]
/usr/local/sbin/darban-crl-maintain --check >/dev/null
cat "$LOG"/probe-runs-*.txt >"$LOG/probe-runs.txt"
runs=$(wc -l <"$LOG/probe-runs.txt")
bad=$(grep -cvx -e "0 $want_a" -e "0 $want_b" "$LOG/probe-runs.txt" || true)
waited=$(grep -c '^Darban OVPN is being updated; this command starts again in a moment\.$' "$LOG/probe-wait.txt" || true)
echo "darban probe ran $runs times during 10 updates and a way back; $waited run(s) met files of two installs and started again."
if (( bad )); then
    echo "FAIL: $bad run(s) mixed two installs or failed:"; grep -vx -e "0 $want_a" -e "0 $want_b" "$LOG/probe-runs.txt" | sort | uniq -c | head -n 20
    exit 1
fi
grep -x "0 $want_a" "$LOG/probe-runs.txt" >/dev/null && grep -x "0 $want_b" "$LOG/probe-runs.txt" >/dev/null
(( waited > 0 )) || { echo 'FAIL: no run met an update half way, so this proved nothing.'; exit 1; }
echo 'PASS: runs during updates and a way back each ran the files of one install, and none failed for it.'

# T1 (#116): a UDP server from v1.0.1, the release before TCP, keeps its server.conf byte for byte when this code
# updates it, and its profiles keep connecting.
REL=v1.0.1
bash /usr/local/lib/darban/remove-server.sh --yes >"$LOG/remove.log" 2>&1
curl -fsSL --retry 5 --retry-all-errors --retry-delay 5 --max-time 120 -o "$LOG/rel.tar.gz" "https://github.com/MohZeh/Darban-OVPN/releases/download/$REL/darban-ovpn.tar.gz"
curl -fsSL --retry 5 --retry-all-errors --retry-delay 5 --max-time 120 -o "$LOG/REL-SHA256SUMS" "https://github.com/MohZeh/Darban-OVPN/releases/download/$REL/SHA256SUMS"
(cd "$LOG" && grep ' darban-ovpn.tar.gz$' REL-SHA256SUMS | sed 's/darban-ovpn.tar.gz$/rel.tar.gz/' | sha256sum -c -)
mkdir "$LOG/rel"
tar -xzf "$LOG/rel.tar.gz" -C "$LOG/rel"
(cd "$LOG/rel" && bash setup/server-setup.sh --yes --host 127.0.0.1 --port 1194) >"$LOG/rel-setup.log" 2>&1
(cd "$LOG/rel" && bash setup/install.sh) >"$LOG/rel-install.log" 2>&1
[[ $(darban version) == "${REL#v}" ]]
printf '1\nrel1\n0\n' | darban >/dev/null
cp /root/openvpn-clients/rel1.ovpn "$LOG/rel1.ovpn"
cp "$CONF" "$LOG/rel-server.conf"
bash setup/install.sh | tee "$LOG/rel-update.log"
cmp "$LOG/rel-server.conf" "$CONF" || { echo "FAIL: the update changed server.conf of a UDP server from $REL."; diff "$LOG/rel-server.conf" "$CONF" || true; exit 1; }
darban status >"$LOG/rel-status.log" 2>&1 || true
grep 'Listening on UDP 1194' "$LOG/rel-status.log" >/dev/null
connect "$LOG/rel1.ovpn" "$LOG/rel1.log"; disconnect
echo "PASS: after an update from $REL, server.conf of a UDP server is unchanged, and its profile connects."
echo 'All rc.10 checks passed.'
