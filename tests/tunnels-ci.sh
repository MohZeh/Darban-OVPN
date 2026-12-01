#!/usr/bin/env bash
# Many real tunnels at once, for a disposable Ubuntu 24.04 or 26.04 machine ONLY, such as a CI runner: it runs the
# real setup, creates real clients with the tool, and connects all of them at the same time from this machine, each
# in a network namespace of its own with a real OpenVPN client. Run as root; it refuses without --i-know.
#   tunnels-ci.sh --i-know <tunnels> [folder for the results]
# Every client then sends short traffic through its own tunnel at the same moment: pings and a small TCP download,
# both to the server's VPN address. It records, in the CI summary and in the results folder: how long every tunnel
# took to connect (median and slowest), the packet loss, the CPU and memory of the OpenVPN server during the
# traffic, and what darban status and Connected now say while all are connected.
# It fails when a tunnel does not connect, when a transfer does not finish, when more than MAX_LOSS_PERCENT of the
# pings are lost, or when Connected now does not list every tunnel. A slow time or a high CPU fails nothing.
set -Eeuo pipefail
# shellcheck source=tests/lib-ids.sh
. "$(dirname "${BASH_SOURCE[0]}")/lib-ids.sh"
[[ ${1:-} == --i-know && ${2:-} =~ ^[0-9]+$ ]] || { echo 'This reconfigures the machine. Use only on a disposable one: tunnels-ci.sh --i-know <tunnels> [results folder]' >&2; exit 2; }
COUNT=$2
(( COUNT >= 2 && COUNT <= 200 )) || { echo 'From 2 to 200 tunnels.' >&2; exit 2; }
[[ $EUID == 0 ]] || { echo 'Run as root.' >&2; exit 2; }
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
RESULTS=${3:-$(mktemp -d)}
mkdir -p "$RESULTS"
WORK=$(mktemp -d)
WWW=$(mktemp -d)
chmod 755 "$WWW"
UNIT=openvpn-server@server.service
BRIDGE=dtbr
NSP=dtun
# Every tunnel must come up in this many seconds, and every transfer must end in this many.
CONNECT_LIMIT=120
TRANSFER_LIMIT=90
# The pings each tunnel sends, and the share of them that may be lost over all tunnels.
PINGS=40
MAX_LOSS_PERCENT=2
TRANSFER_BYTES=2097152
HTTP_PORT=8080
. /etc/os-release
TSV=$RESULTS/tunnels.tsv
SAMPLER_PID=''
HTTP_PID=''
TEXT=''

now_us() { printf '%s\n' "${EPOCHREALTIME//[!0-9]/}"; }
seconds() { printf '%d.%03d' $(( $1 / 1000000 )) $(( $1 / 1000 % 1000 )); }
median() { printf '%s\n' "$@" | sort -n | awk '{v[NR]=$1} END {print v[int((NR + 1) / 2)]}'; }
note() {
    # note <markdown line>: shown now, and kept for the summary.
    printf '%s\n' "$1"
    TEXT+="$1"$'\n'
}
summary() {
    if [[ -n ${GITHUB_STEP_SUMMARY:-} && -n $TEXT ]]; then
        printf '### Tunnels: Ubuntu %s, %s clients at once\n\n%s\n' "${VERSION_ID:-?}" "$COUNT" "$TEXT" >>"$GITHUB_STEP_SUMMARY"
    fi
}
cleanup() {
    local i pid
    if [[ -n $SAMPLER_PID ]]; then kill "$SAMPLER_PID" 2>/dev/null || true; fi
    if [[ -n $HTTP_PID ]]; then kill "$HTTP_PID" 2>/dev/null || true; fi
    for pid in "$WORK"/client-*.pid; do
        [[ -s $pid ]] && kill "$(cat "$pid")" 2>/dev/null || true
    done
    sleep 1
    for (( i = 1; i <= COUNT; i++ )); do
        ip netns del "$NSP$i" 2>/dev/null || true
        ip link del "dv$i" 2>/dev/null || true
    done
    ip link del "$BRIDGE" 2>/dev/null || true
}
dump() {
    journalctl -u "$UNIT" -n 40 --no-pager || true
    tail -n 40 /var/log/darban-setup.log 2>/dev/null || true
    local log
    for log in "$WORK"/client-*.log; do
        [[ -e $log ]] || continue
        grep -q 'Initialization Sequence Completed' "$log" || { echo "--- $log"; tail -n 15 "$log"; }
    done
}
trap 'echo "FAILED at line $LINENO"; dump' ERR
trap 'summary; cleanup; rm -rf -- "$WORK" "$WWW"' EXIT
fail() { note "**FAIL: $1**"; exit 1; }

# ---------- the real setup ----------
echo "Ubuntu $VERSION_ID, kernel $(uname -r), $(nproc) CPUs: setup, then $COUNT tunnels"
start=$(now_us)
bash setup/server-setup.sh --yes --host 127.0.0.1 --port 1194
bash setup/install.sh
echo "Setup took $(seconds $(( $(now_us) - start ))) s"
sed -i '/^UPDATE_CHECK=/d' /etc/darban/config
printf 'UPDATE_CHECK=no\n' >>/etc/darban/config
darban status >/dev/null
systemctl is-active --quiet "$UNIT"
note "Ubuntu $VERSION_ID, kernel $(uname -r), $(nproc) CPUs, OpenVPN $(openvpn --version | awk 'NR == 1 {print $2}')."

# ---------- the clients, made with the tool ----------
names=()
for (( i = 1; i <= COUNT; i++ )); do
    name=$(printf 'tunnel-%03d' "$i")
    printf '1\n%s\n0\n' "$name" | darban >"$WORK/create-$i.log" 2>&1 || { cat "$WORK/create-$i.log"; fail "the tool could not create $name"; }
    # Its files are named by its ID, which is random (#110).
    id=$(cn_of "$name") || fail "$name has no ID"
    [[ -s /root/openvpn-clients/$id.ovpn ]] || fail "$name has no profile"
    # The profile is kept on the server only until its first connection, so each is copied now.
    cp -- "/root/openvpn-clients/$id.ovpn" "$WORK/$name.ovpn"
    names+=("$name")
done
echo "PASS: $COUNT clients were created with the tool."

# ---------- one network namespace per client, on one bridge with the server's address ----------
ip link add "$BRIDGE" type bridge
ip addr add 198.18.0.1/16 dev "$BRIDGE"
ip link set "$BRIDGE" up
for (( i = 1; i <= COUNT; i++ )); do
    ns=$NSP$i
    ip netns add "$ns"
    ip link add "dv$i" type veth peer name "dp$i"
    ip link set "dp$i" netns "$ns"
    ip link set "dv$i" master "$BRIDGE"
    ip link set "dv$i" up
    ip netns exec "$ns" ip link set lo up
    ip netns exec "$ns" ip addr add "198.18.$(( i / 250 + 1 )).$(( i % 250 + 1 ))/16" dev "dp$i"
    ip netns exec "$ns" ip link set "dp$i" up
    sed 's/^remote 127\.0\.0\.1 /remote 198.18.0.1 /' "$WORK/${names[i - 1]}.ovpn" >"$WORK/client-$i.ovpn"
    grep -q '^remote 198\.18\.0\.1 ' "$WORK/client-$i.ovpn" || fail "the profile of ${names[i - 1]} has no remote line to change"
done

server_pid() { systemctl show -p MainPID --value "$UNIT"; }
SPID=$(server_pid)
[[ $SPID =~ ^[1-9][0-9]*$ ]] || fail 'OpenVPN is not running'
rss_kb() { awk '/^VmRSS:/ {print $2}' "/proc/$1/status"; }
idle_rss=$(rss_kb "$SPID")

# ---------- all tunnels at once ----------
declare -a done_us=()
begin=$(now_us)
# Each client is started, and watched for its own connection every 20 ms, by a subshell of its own, so a time is the
# client's own and does not wait for the others to be started.
for (( i = 1; i <= COUNT; i++ )); do
    (
        ip netns exec "$NSP$i" openvpn --config "$WORK/client-$i.ovpn" --route-nopull --dev tun0 --daemon \
            --writepid "$WORK/client-$i.pid" --log "$WORK/client-$i.log" --verb 3
        while ! grep -q 'Initialization Sequence Completed' "$WORK/client-$i.log" 2>/dev/null; do
            (( $(now_us) - begin < CONNECT_LIMIT * 1000000 )) || exit 0
            sleep 0.02
        done
        echo $(( $(now_us) - begin )) >"$WORK/up-$i"
    ) &
done
wait
remaining=0
for (( i = 1; i <= COUNT; i++ )); do
    if [[ -s $WORK/up-$i ]]; then
        done_us[i]=$(<"$WORK/up-$i")
    else
        echo "Not connected: ${names[i - 1]}"
        remaining=$(( remaining + 1 ))
    fi
done
if (( remaining > 0 )); then
    fail "$remaining of $COUNT tunnels did not connect in $CONNECT_LIMIT s"
fi
printf 'key\tclient\tconnect seconds\tpings sent\tpings received\ttransfer bytes\ttransfer seconds\n' >"$TSV"
times=("${done_us[@]:1}")
slowest=$(printf '%s\n' "${times[@]}" | sort -n | tail -n 1)
note "- **All $COUNT tunnels connected.** Time to connect, all started at once: median $(seconds "$(median "${times[@]}")") s, slowest $(seconds "$slowest") s."
echo 'PASS: every tunnel came up.'

# The server's own address inside the tunnel.
SRV=$(ip -4 -o addr show dev tun0 | awk '{split($4, a, "/"); print a[1]; exit}')
[[ $SRV =~ ^10\.[0-9]+\.[0-9]+\.[0-9]+$ ]] || fail "the server has no VPN address: $SRV"

# A small web server on that address, for the TCP transfer.
head -c "$TRANSFER_BYTES" /dev/urandom >"$WWW/blob"
chmod 644 "$WWW/blob"
runuser -u nobody -- python3 -m http.server "$HTTP_PORT" --bind "$SRV" --directory "$WWW" >"$WORK/http.log" 2>&1 &
HTTP_PID=$!
for attempt in $(seq 1 50); do
    if ss -H -ltn "sport = :$HTTP_PORT" | grep -q LISTEN; then break; fi
    sleep 0.1
done
ss -H -ltn "sport = :$HTTP_PORT" | grep -q LISTEN || fail "the web server on $SRV did not start"

# ---------- the traffic, from every tunnel at once, while the server is sampled twice a second ----------
bash -c '
    while :; do
        printf "%s %s %s\n" "${EPOCHREALTIME//[!0-9]/}" "$(awk "{print \$14 + \$15}" "/proc/$1/stat")" "$(awk "/^VmRSS:/ {print \$2}" "/proc/$1/status")"
        sleep 0.5
    done' _ "$SPID" >"$WORK/samples" 2>/dev/null &
SAMPLER_PID=$!
traffic_begin=$(now_us)
for (( i = 1; i <= COUNT; i++ )); do
    (
        ip netns exec "$NSP$i" ping -q -c "$PINGS" -i 0.2 -W 2 "$SRV" >"$WORK/ping-$i.txt" 2>&1 || true
    ) &
    (
        ip netns exec "$NSP$i" curl -sS --max-time "$TRANSFER_LIMIT" -o /dev/null -w '%{size_download} %{time_total}' "http://$SRV:$HTTP_PORT/blob" >"$WORK/curl-$i.txt" 2>"$WORK/curl-$i.err" || true
    ) &
done
# What the tool says while every tunnel is connected and busy.
sleep 3
darban status >"$RESULTS/status.txt" 2>&1 || true
darban connected >"$RESULTS/connected.txt" 2>&1 || true
wait_pids=$(jobs -p | grep -vxF -e "$SAMPLER_PID" -e "$HTTP_PID" || true)
# shellcheck disable=SC2086
if [[ -n $wait_pids ]]; then wait $wait_pids; fi
traffic_end=$(now_us)
kill "$SAMPLER_PID" 2>/dev/null || true
SAMPLER_PID=''
darban connected >"$RESULTS/connected-after.txt" 2>&1 || true

# ---------- the numbers ----------
sent=0
received=0
bad=''
for (( i = 1; i <= COUNT; i++ )); do
    line=$(grep -E 'packets transmitted' "$WORK/ping-$i.txt" || true)
    s=0
    r=0
    if [[ $line =~ ^([0-9]+)\ packets\ transmitted,\ ([0-9]+)\ (packets\ )?received ]]; then s=${BASH_REMATCH[1]}; r=${BASH_REMATCH[2]}; fi
    # A tunnel that sent fewer pings than asked, or whose summary is missing, is a failed tunnel, not a quiet one.
    if (( s < PINGS )); then bad+="tunnel $i sent $s of $PINGS pings; "; fi
    sent=$(( sent + s ))
    received=$(( received + r ))
    bytes=''
    took=''
    # The file has no final newline, so read ends with 1 on a good line.
    read -r bytes took <"$WORK/curl-$i.txt" || true
    [[ $bytes =~ ^[0-9]+$ ]] || { bytes=0; took=0; }
    if (( bytes != TRANSFER_BYTES )); then bad+=" ${names[i - 1]}(got $bytes bytes; $(tr '\n' ' ' <"$WORK/curl-$i.err"))"; fi
    printf 'tunnel\t%s\t%s\t%s\t%s\t%s\t%s\n' "${names[i - 1]}" "$(seconds "${done_us[i]}")" "$s" "$r" "$bytes" "$took" >>"$TSV"
done
lost=$(( sent - received ))
loss_x100=$(( sent > 0 ? lost * 10000 / sent : 10000 ))
loss_text=$(printf '%d.%02d' $(( loss_x100 / 100 )) $(( loss_x100 % 100 )))
note "- Packet loss: $lost of $sent pings lost ($loss_text%). Limit for this test: $MAX_LOSS_PERCENT%."
if [[ -z $bad ]]; then
    note "- Every tunnel downloaded $TRANSFER_BYTES bytes over TCP from $SRV."
else
    note "- **Transfers that did not finish:$bad**"
fi

# The server: CPU as the time its process used over the window, and the busiest half second; memory at its highest.
cpu=$(awk -v hz="$(getconf CLK_TCK)" '
    NR > 1 {
        dt = ($1 - pt) / 1000000
        if (dt > 0) { c = ($2 - pc) / hz / dt * 100; if (c > peak) peak = c }
    }
    { if (NR == 1) { first_t = $1; first_c = $2 } last_t = $1; last_c = $2; pt = $1; pc = $2; if ($3 > rss) rss = $3 }
    END {
        span = (last_t - first_t) / 1000000
        avg = span > 0 ? (last_c - first_c) / hz / span * 100 : 0
        printf "%.1f %.1f %d %d", avg, peak, rss, NR
    }' "$WORK/samples")
read -r cpu_avg cpu_peak rss_peak samples <<<"$cpu"
note "- OpenVPN server during the traffic ($(seconds $(( traffic_end - traffic_begin ))) s, $samples samples): CPU $cpu_avg% on average, $cpu_peak% in the busiest half second (one core is 100%); memory $((rss_peak / 1024)) MB at most (idle before the tunnels: $((idle_rss / 1024)) MB)."
printf 'server\tcpu average percent\t%s\ncpu peak percent\t%s\nrss peak kb\t%s\nidle rss kb\t%s\nloss percent\t%s\n' "$cpu_avg" "$cpu_peak" "$rss_peak" "$idle_rss" "$loss_text" >>"$TSV"

# What the tool said, with every tunnel connected.
listed=$(grep -cE '^  tunnel-[0-9]+ ' "$RESULTS/connected.txt" || true)
listed_after=$(grep -cE '^  tunnel-[0-9]+ ' "$RESULTS/connected-after.txt" || true)
note "- Connected now listed $listed of $COUNT tunnels during the traffic and $listed_after of $COUNT after it."
{
    printf '\n<details><summary>darban status, while all are connected</summary>\n\n```\n'
    sed 's/\x1b\[[0-9;]*m//g' "$RESULTS/status.txt" | head -n 80
    printf '```\n\n</details>\n\n<details><summary>Connected now, first rows</summary>\n\n```\n'
    sed 's/\x1b\[[0-9;]*m//g' "$RESULTS/connected.txt" | head -n 8
    printf '```\n\n</details>\n'
} >"$WORK/details.md"
TEXT+=$(cat "$WORK/details.md")$'\n'
grep -i 'client\|connect\|session' "$RESULTS/status.txt" | head -n 10 || true

# ---------- the checks ----------
[[ -z $bad ]] || fail "not every transfer finished:$bad"
(( loss_x100 <= MAX_LOSS_PERCENT * 100 )) || fail "$loss_text% of the pings were lost, more than $MAX_LOSS_PERCENT%"
(( listed == COUNT )) || fail "Connected now listed $listed of $COUNT tunnels during the traffic"
(( listed_after == COUNT )) || fail "Connected now listed $listed_after of $COUNT tunnels after the traffic"
echo "PASS: $COUNT tunnels connected at once, carried traffic with $loss_text% loss, and Connected now counted all of them."
