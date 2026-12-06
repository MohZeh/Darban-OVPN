#!/usr/bin/env bash
# Plan, apply, and confirm or roll back a change of settings (G16, #123): darban settings plan|apply|confirm|pending|
# rollback. A plan reads server.conf, the NAT file and the settings, prepares the new files with the code of the menu, and
# keeps them with the hash of every file it read. An apply writes a durable record of the change, arms a timer, and only
# then puts the files in place. Only a person's confirm keeps the change: without it, the timer at the deadline, the boot
# unit after a reboot, or a confirm that comes late puts the old files back, under the CA lock, the same lock a confirm
# takes, so one of the two decides. docs/design/plan-apply-confirm.md says what each step writes and reports.
# A part of bin/darban, which sources it after lib/darban/network.sh.
#
# Exit status of darban settings: 0 done, 1 failed (nothing was changed), 2 usage, 3 done in part (a rollback that did
# not finish: the change still waits, and the timer tries again).

settings_usage() {
    cat <<'EOF2'
Usage: darban settings plan KEY=VALUE... [--json]
       darban settings apply PLAN [--json]
       darban settings confirm PLAN [--json]
       darban settings pending [--json]
       darban settings rollback [PLAN] [--boot] [--json]
KEY is port, routing (full or split), client_dns (one or two IPv4 addresses), vpn_network (a private /24 such as
10.9.0.0), data_ciphers, keepalive ("10 60") or verb (0 to 6). A plan says what changes and is good for 10 minutes;
apply puts it in place, and without confirm within 120 seconds the change is rolled back.
Exit status: 0 done, 1 failed, 2 usage, 3 done in part: the record "partial" says what is left.
EOF2
}
settings_bad() {
    printf 'ERROR: %s\n\n' "$1" >&2
    settings_usage >&2
}

# ---------- the files ----------
change_waiting() { [[ -d $CHANGE_DIR/pending ]]; }
change_held() {
    # For every other writer of server.conf and of the NAT file: a rollback puts back whole files, so nothing else
    # changes them while a change waits for its confirmation.
    change_waiting || return 0
    fail 'A change of settings waits for its confirmation, so nothing else changes them now. See it: sudo darban settings pending'
    return 1
}
change_held_version() {
    # For Restore previous version: an older version may have no "darban settings", and then neither the timer nor the
    # boot unit could roll the change back. So it waits until the change is confirmed or rolled back.
    change_waiting || return 0
    fail 'A change of settings waits for its confirmation. Confirm it, or let it roll back, before going back to an older version. See it: sudo darban settings pending'
    info 'Nothing was changed.'
    return 1
}
change_path() {
    # change_path <name>: where the file of a plan goes.
    case $1 in
        server.conf) printf '%s\n' "$DARBAN_SERVER_CONF" ;;
        nat) printf '%s\n' "$CONFIG_DIR/nat.nft" ;;
        config) printf '%s\n' "$CONFIG_FILE" ;;
        *) return 1 ;;
    esac
}
change_hash() {
    # change_hash <file>: the SHA-256 of its content, or "absent".
    if [[ -e $1 ]]; then sha256sum <"$1" | awk '{print $1}'; else printf 'absent\n'; fi
}
change_field() {
    # change_field <file> <key>: the value of a "key<TAB>value" line.
    awk -F '\t' -v k="$2" '$1 == k {print $2; exit}' "$1" 2>/dev/null
}
change_now() { date -u +%s; }
change_new_id() { od -An -N16 -tx1 /dev/urandom | tr -d ' \n'; }
valid_change_id() { [[ $1 =~ ^[0-9a-f]{32}$ ]]; }
change_dirs() {
    install -d -m 700 "$CHANGE_DIR" "$CHANGE_DIR/plans" || { fail "Could not make $CHANGE_DIR."; return 1; }
}
change_outcome() {
    # change_outcome <plan>: confirmed or rolled_back, when that change has ended; nothing when it has not.
    awk -F '\t' -v p="$1" '$1 == p {o = $2} END {if (o != "") print o}' "$CHANGE_DIR/outcomes" 2>/dev/null || true
}
change_outcome_write() {
    # change_outcome_write <plan> <confirmed|rolled_back>: the final result, kept with the last 19 others; written whole
    # and renamed, so a reader meets the old file or the new one.
    local tmp
    tmp=$(mktemp "$CHANGE_DIR/.outcomes.XXXXXXXX") || return 1
    { if [[ -f $CHANGE_DIR/outcomes ]]; then tail -n 19 "$CHANGE_DIR/outcomes"; fi; printf '%s\t%s\t%s\n' "$1" "$2" "$(change_now)"; } >"$tmp" \
        && chmod 600 "$tmp" && sync && mv -f -- "$tmp" "$CHANGE_DIR/outcomes" || { rm -f -- "$tmp"; return 1; }
}
change_forget() {
    # change_forget <plan>: the pending record goes, and the timer stops. Only after the outcome is written.
    local gone=$CHANGE_DIR/.gone-$1
    if [[ -d $CHANGE_DIR/pending ]]; then mv -f -T -- "$CHANGE_DIR/pending" "$gone" 2>/dev/null && rm -rf -- "$gone"; fi
    change_disarm "$1"
}
change_arm() {
    # change_arm <plan> <seconds> [boot]: the transient timer that runs the rollback then, and again every CHANGE_RETRY
    # seconds after each run, until one finishes and stops it. At boot it is only queued (--no-block): a unit that
    # OpenVPN's start waits for must not wait for systemd's jobs itself.
    local block=()
    if [[ ${3:-} == boot ]]; then block=(--no-block); fi
    change_disarm "$1"
    systemd-run "${block[@]}" --quiet --collect --unit="darban-settings-rollback-$1" --description='Darban rollback of a change of settings' \
        --on-active="$2" --on-unit-inactive="$CHANGE_RETRY" --timer-property=AccuracySec=1s -- \
        "$SBIN_DIR/darban" settings rollback "$1" >/dev/null 2>&1
}
# Only queued: stopping the timer waits for nothing, at boot or while the rollback it started is still running.
change_disarm() { systemctl --no-block stop "darban-settings-rollback-$1.timer" >/dev/null 2>&1 || true; }
change_sessions() {
    # The clients connected now, whom the restart disconnects; "-" when OpenVPN cannot say.
    local out
    engine_sessions_available || { printf -- '-\n'; return 0; }
    out=$(engine_sessions 2>/dev/null) || { printf -- '-\n'; return 0; }
    if [[ -z $out ]]; then printf '0\n'; else wc -l <<<"$out" | tr -d ' '; fi
}

# ---------- a plan: the new files, from the current ones ----------
change_line() {
    # change_line <where> <field> <old> <new>: one line of the difference, when the values differ.
    [[ $3 != "$4" ]] || return 0
    printf '%s\t%s\t%s\t%s\n' "$1" "$2" "${3:--}" "${4:--}" >>"$CHANGE_WORK/changes"
}
change_conf() {
    # change_conf <key> <value>: one directive of the working server.conf, in its old place or at the end.
    conf_set_directive "$1" "$2" "$CHANGE_WORK/.t" "$CHANGE_WORK/server.conf" && mv -f -- "$CHANGE_WORK/.t" "$CHANGE_WORK/server.conf"
}
change_value() { awk -v k="$1" '$1==k {$1=""; sub(/^ /,""); v=$0} END {print v}' "$CHANGE_WORK/server.conf"; }
change_dns_of() {
    awk '$1=="push" && $2=="\"dhcp-option" && $3=="DNS" {gsub(/"/,"",$4); s = s (s == "" ? "" : " ") $4} END {print s}' "$1"
}
change_full_tunnel() { grep -Eq '^[[:space:]]*push[[:space:]]+"redirect-gateway' "$CHANGE_WORK/server.conf"; }
change_key_port() {
    local value=$1 mode udp tcp share='' old problem
    [[ $value =~ ^[0-9]{1,5}$ ]] || { warn 'The port is a number from 1024 to 65535 (443 for TCP).'; return "$ACT_INVALID"; }
    value=$((10#$value))
    mode=$(server_mode "$CHANGE_WORK/server.conf") || { warn 'server.conf has no listener form this tool knows.'; return "$ACT_UNAVAILABLE"; }
    udp=$(listener_port udp "$CHANGE_WORK/server.conf") || udp=''
    tcp=$(listener_port tcp "$CHANGE_WORK/server.conf") || tcp=''
    case $mode in
        udp)
            old=$udp
            valid_port "$value" || { warn 'The UDP port is a number from 1024 to 65535.'; return "$ACT_INVALID"; }
            if [[ $value != "$old" ]] && darban_port_busy udp "$value"; then CHANGE_WHY=port_in_use; warn "UDP $value is in use by another program."; return "$ACT_CONFLICT"; fi
            udp=$value ;;
        tcp)
            old=$tcp
            problem=$(tcp_port_problem "$value" "$old")
            case $problem in
                range) warn 'The TCP port is a number from 1024 to 65535, or 443.'; return "$ACT_INVALID" ;;
                link) warn "TCP $value is the link port."; return "$ACT_INVALID" ;;
                busy) CHANGE_WHY=port_in_use; warn "TCP $value is in use by another program."; return "$ACT_CONFLICT" ;;
            esac
            tcp=$value ;;
        *) warn 'OpenVPN listens on UDP and TCP here: change one of the two ports from the menu (Settings > 2 > 4).'; return "$ACT_INVALID" ;;
    esac
    [[ $value != "$old" ]] || return 0
    if [[ -n $tcp ]]; then share=$(conf_port_share "$CHANGE_WORK/server.conf" 2>/dev/null) || share=''; fi
    conf_listeners_file "$udp" "$tcp" "$share" "$CHANGE_WORK/.t" "$CHANGE_WORK/server.conf" && mv -f -- "$CHANGE_WORK/.t" "$CHANGE_WORK/server.conf" || return 1
    change_line server.conf port "$old" "$value"
    CHANGE_RESEND=true
}
change_key_routing() {
    local value=$1 old=split item dns
    case $value in full|split) ;; *) warn 'routing is full or split.'; return "$ACT_INVALID" ;; esac
    if change_full_tunnel; then old=full; fi
    [[ $value != "$old" ]] || return 0
    dns=$(change_dns_of "$CHANGE_WORK/server.conf")
    if [[ $value == split ]]; then
        if [[ $DNS_SERVER == yes ]]; then warn 'In a split tunnel clients keep their own DNS: turn DNS on this server off first.'; return "$ACT_CONFLICT"; fi
        awk '!($1=="push" && ($2=="\"redirect-gateway" || ($2=="\"dhcp-option" && $3=="DNS")))' "$CHANGE_WORK/server.conf" >"$CHANGE_WORK/.t" \
            && mv -f -- "$CHANGE_WORK/.t" "$CHANGE_WORK/server.conf" || return 1
        change_line server.conf routing full split
        change_line server.conf client_dns "$dns" ''
        return 0
    fi
    engine_push 'redirect-gateway def1 bypass-dhcp' >>"$CHANGE_WORK/server.conf" || return 1
    change_line server.conf routing split full
    if [[ -z $dns ]]; then
        for item in $DEFAULT_CLIENT_DNS; do engine_push "dhcp-option DNS $item" >>"$CHANGE_WORK/server.conf" || return 1; done
        change_line server.conf client_dns '' "$DEFAULT_CLIENT_DNS"
    fi
}
change_key_client_dns() {
    local DNS_LIST='' old item
    valid_dns "$1" || { warn 'client_dns is one or two IPv4 addresses, such as 1.1.1.1 9.9.9.9.'; return "$ACT_INVALID"; }
    if [[ $DNS_SERVER == yes ]]; then warn 'DNS on this server is on: clients ask this server. Its own DNS is set in Settings > DNS on this server.'; return "$ACT_CONFLICT"; fi
    change_full_tunnel || { warn 'In a split tunnel clients keep their own DNS: set routing=full first, or in the same plan before it.'; return "$ACT_CONFLICT"; }
    old=$(change_dns_of "$CHANGE_WORK/server.conf")
    [[ $DNS_LIST != "$old" ]] || return 0
    awk '!($1=="push" && $2=="\"dhcp-option" && $3=="DNS")' "$CHANGE_WORK/server.conf" >"$CHANGE_WORK/.t" && mv -f -- "$CHANGE_WORK/.t" "$CHANGE_WORK/server.conf" || return 1
    for item in $DNS_LIST; do engine_push "dhcp-option DNS $item" >>"$CHANGE_WORK/server.conf" || return 1; done
    change_line server.conf client_dns "$old" "$DNS_LIST"
}
change_key_vpn_network() {
    local candidate=$1 current mask clash
    valid_subnet "$candidate" || { warn 'vpn_network is a private network ending in .0, such as 10.9.0.0.'; return "$ACT_INVALID"; }
    read -r current mask < <(awk '$1=="server" {print $2, $3; exit}' "$CHANGE_WORK/server.conf") || true
    if ! valid_ipv4 "${current:-}" || [[ ${mask:-} != 255.255.255.0 ]]; then
        warn "This works with a single 'server A.B.C.0 255.255.255.0' line in server.conf; this server has another layout."
        return "$ACT_UNAVAILABLE"
    fi
    [[ -f $CHANGE_WORK/nat ]] || { warn 'NAT on this server was not set up by this tool, so it cannot follow a new network.'; return "$ACT_UNAVAILABLE"; }
    [[ $candidate != "$current" ]] || return 0
    if clash=$(subnet_conflict "$candidate"); then warn "$candidate/24 overlaps the existing route $clash."; return "$ACT_CONFLICT"; fi
    change_conf server "$candidate 255.255.255.0" || return 1
    if [[ $DNS_SERVER == yes ]]; then
        sed -i "s#^push \"dhcp-option DNS ${current%.0}\.1\"\$#push \"dhcp-option DNS ${candidate%.0}.1\"#" "$CHANGE_WORK/server.conf" || return 1
        change_line server.conf client_dns "${current%.0}.1" "${candidate%.0}.1"
    fi
    sed -i -e "s#$current/24#$candidate/24#g" -e "s#dnat to ${current%.0}\.1\$#dnat to ${candidate%.0}.1#" -e "s#!= ${current%.0}\.1 #!= ${candidate%.0}.1 #" "$CHANGE_WORK/nat" || return 1
    change_line server.conf server "$current 255.255.255.0" "$candidate 255.255.255.0"
    change_line nat vpn_network "$current/24" "$candidate/24"
}
change_key_data_ciphers() {
    local old
    valid_ciphers "$1" || { warn 'data_ciphers is AES-256-GCM, AES-128-GCM and CHACHA20-POLY1305, separated by colons.'; return "$ACT_INVALID"; }
    old=$(change_value data-ciphers)
    [[ $1 != "$old" ]] || return 0
    change_conf data-ciphers "$1" || return 1
    change_line server.conf data-ciphers "$old" "$1"
    CHANGE_RESEND=true
}
change_key_keepalive() {
    local value old
    valid_keepalive "$1" || { warn 'keepalive is two numbers such as "10 60", the second at least twice the first.'; return "$ACT_INVALID"; }
    value=$(awk '{print $1, $2}' <<<"$1")
    old=$(change_value keepalive)
    [[ $value != "$old" ]] || return 0
    change_conf keepalive "$value" || return 1
    change_line server.conf keepalive "$old" "$value"
}
change_key_verb() {
    local old
    valid_verb "$1" || { warn 'verb is a number from 0 to 6.'; return "$ACT_INVALID"; }
    old=$(change_value verb)
    [[ $1 != "$old" ]] || return 0
    change_conf verb "$1" || return 1
    change_line server.conf verb "$old" "$1"
}
change_prepare() {
    # change_prepare <folder> <key=value>...: the current files and their hashes, then each key in its order on the
    # copies. Sets CHANGE_RESEND. Returns what the first key that is refused returns, with its reason said.
    local pair key value name rc=0
    CHANGE_WORK=$1
    shift
    CHANGE_RESEND=false
    : >"$CHANGE_WORK/changes"
    : >"$CHANGE_WORK/reads"
    for name in server.conf nat config; do
        printf '%s\t%s\n' "$name" "$(change_hash "$(change_path "$name")")" >>"$CHANGE_WORK/reads"
    done
    cp -- "$DARBAN_SERVER_CONF" "$CHANGE_WORK/server.conf" || return 1
    if [[ -f $CONFIG_DIR/nat.nft ]]; then cp -- "$CONFIG_DIR/nat.nft" "$CHANGE_WORK/nat" || return 1; fi
    for pair in "$@"; do
        key=${pair%%=*} value=${pair#*=}
        case " $CHANGE_KEYS " in *" $key "*) ;; *) warn "No such key: $(safe_text "$key")."; return "$ACT_INVALID" ;; esac
        "change_key_$key" "$value" || { rc=$?; return "$rc"; }
    done
    install -d -m 700 "$CHANGE_WORK/files" || return 1
    if ! cmp -s -- "$CHANGE_WORK/server.conf" "$DARBAN_SERVER_CONF"; then
        server_listeners "$CHANGE_WORK/server.conf" >/dev/null || { warn 'The prepared server.conf is not in a form this tool knows.'; return 1; }
        mv -f -- "$CHANGE_WORK/server.conf" "$CHANGE_WORK/files/server.conf" || return 1
    fi
    if [[ -f $CHANGE_WORK/nat ]] && ! cmp -s -- "$CHANGE_WORK/nat" "$CONFIG_DIR/nat.nft"; then
        nft -c -f "$CHANGE_WORK/nat" >/dev/null 2>&1 || { warn 'nft refused the prepared NAT rules.'; return 1; }
        mv -f -- "$CHANGE_WORK/nat" "$CHANGE_WORK/files/nat" || return 1
    fi
    rm -f -- "$CHANGE_WORK/server.conf" "$CHANGE_WORK/nat"
}
change_where() { case $1 in nat) printf 'NAT' ;; *) printf '%s' "$1" ;; esac; }
change_say() {
    # change_say <changes file>: the difference, for a person.
    local where field old new
    while IFS=$'\t' read -r where field old new; do
        if [[ $old == - ]]; then old=none; fi
        if [[ $new == - ]]; then new=none; fi
        bullet "$(change_where "$where"): $field, $(safe_text "$old") to $(safe_text "$new")"
    done <"$1"
}
change_show() {
    # change_show <key=value>...: what the menu's change would change, from the same code as a plan, before the
    # menu asks. Nothing is kept and no lock is taken; the action checks everything again under the lock.
    local work CHANGE_WHY='' rc=0
    work=$(mktemp -d) || return 0
    change_prepare "$work" "$@" >/dev/null 2>&1 || rc=$?
    if (( rc == 0 )) && [[ -s $work/changes ]]; then
        printf '%sWhat changes:%s\n' "$C_BOLD" "$C_RESET" || true
        change_say "$work/changes"
        say
    fi
    rm -rf -- "$work"
}
change_prune_plans() {
    local dir now expires
    now=$(change_now)
    for dir in "$CHANGE_DIR"/plans/*/ "$CHANGE_DIR"/plans/.new-*/; do
        [[ -d $dir ]] || continue
        expires=$(change_field "$dir/plan" expires)
        if [[ ! $expires =~ ^[0-9]+$ ]] || (( expires <= now )); then rm -rf -- "$dir"; fi
    done
}

# ---------- putting files in place ----------
change_put_file() {
    # change_put_file <source> <target>: a copy beside the target, with its mode and owner, synced, then one rename.
    local tmp
    tmp=$(mktemp "${2%/*}/.darban-change.XXXXXXXX") || return 1
    if ! cat -- "$1" >"$tmp" || ! chmod --reference="$2" "$tmp" || ! chown --reference="$2" "$tmp" || ! sync || ! mv -f -- "$tmp" "$2"; then
        rm -f -- "$tmp"
        return 1
    fi
}
change_unbound_file() {
    # change_unbound_file: Unbound's file of this tool, from the settings and the gateway of server.conf, checked and
    # put in place by a rename, without starting Unbound: at boot, unbound.service starts after this and reads it.
    local gateway new
    gateway=$(dns_gateway) || { DNS_WHY='server.conf has no single /24 VPN network'; return 1; }
    new=$(mktemp "$UNBOUND_DIR/.darban.XXXXXXXX") || { DNS_WHY="could not write in $UNBOUND_DIR"; return 1; }
    darban_tmp_register "$new"
    if ! unbound_conf_text "$gateway" >"$new" || ! chmod 644 "$new"; then DNS_WHY='could not write its file'; return 1; fi
    if ! unbound-checkconf "$new" >/dev/null 2>&1; then DNS_WHY='unbound-checkconf refused the file'; return 1; fi
    mv -f -- "$new" "$UNBOUND_CONF" || { DNS_WHY='could not put its file in place'; return 1; }
}
change_put() {
    # change_put <folder of files> <yes when the VPN network moved> [boot]: those files in place, the NAT rules
    # loaded, OpenVPN restarted on its listeners, and Unbound on the gateway of the VPN network when it moved.
    # CHANGE_STEP says what failed. At boot (darban-settings-boot.service, ordered before OpenVPN, darban-nat and
    # Unbound) nothing is restarted or waited for: OpenVPN's start waits for this unit, so a restart here would wait
    # for that start, which waits for it (a deadlock until the unit's timeout). The services start after it, with the
    # files as they are now; one that is somehow running already is only queued to restart (--no-block).
    local dir=$1 file name target moved=$2 boot=${3:-}
    for file in "$dir"/*; do
        [[ -f $file ]] || continue
        name=${file##*/}
        target=$(change_path "$name") || { CHANGE_STEP="an unknown file $name"; return 1; }
        if darban_failpoint "change_put_$name" || ! change_put_file "$file" "$target"; then CHANGE_STEP="writing $target"; return 1; fi
    done
    # The NAT file replaces its own table whole (darban_nat_rules), so loading it again is harmless.
    if [[ -f $dir/nat ]] && { darban_failpoint change_nft || ! nft -f "$CONFIG_DIR/nat.nft" >/dev/null 2>&1; }; then CHANGE_STEP='loading the NAT rules'; return 1; fi
    if [[ $boot == boot ]]; then
        if systemctl is-active --quiet "$DARBAN_UNIT" && ! systemctl --no-block restart "$DARBAN_UNIT"; then CHANGE_STEP='queueing a restart of OpenVPN'; return 1; fi
        if [[ $moved == yes && $DNS_SERVER == yes ]]; then
            change_unbound_file || { CHANGE_STEP="DNS on this server moving back: $DNS_WHY"; return 1; }
            if systemctl is-active --quiet unbound.service; then systemctl --no-block restart unbound.service >/dev/null 2>&1 || true; fi
        fi
        return 0
    fi
    if ! systemctl restart "$DARBAN_UNIT" || ! wait_for_listeners; then CHANGE_STEP="OpenVPN coming back on $(listeners_label)"; return 1; fi
    if [[ $moved == yes && $DNS_SERVER == yes ]] && ! unbound_apply; then CHANGE_STEP="DNS on this server moving: $DNS_WHY"; return 1; fi
}
change_moved() { if awk -F '\t' '$2 == "vpn_network" {f = 1} END {exit !f}' "$1" 2>/dev/null; then printf 'yes'; else printf 'no'; fi; }
change_rollback_locked() {
    # change_rollback_locked [plan] [boot]: under the CA lock, the pending change, or only that plan's, is rolled back:
    # its old files put back and checked as an apply is, or at boot only put back, for the services to start with them
    # (change_put). Only when every step worked is the outcome written and the record removed. ACT_PARTIAL: a step
    # failed, the record stays and the timer tries again; nothing says the settings are back.
    local want=${1:-} boot=${2:-} plan known pending=$CHANGE_DIR/pending CHANGE_STEP=''
    change_waiting || return 0
    plan=$(change_field "$pending/record" plan)
    valid_change_id "$plan" || { fail "The record of the waiting change, $pending/record, cannot be read."; return 1; }
    # The timer of a change that has ended stops, so it does not run again every CHANGE_RETRY seconds.
    [[ -z $want || $want == "$plan" ]] || { change_disarm "$want"; return 0; }
    known=$(change_outcome "$plan")
    if [[ -n $known ]]; then
        # An outcome written just before a crash: the change ended, and only its record was left.
        change_forget "$plan"
        info "The change $plan had ended already: $known."
        return 0
    fi
    critical_begin
    if ! change_put "$pending/old" "$(change_moved "$pending/changes")" "$boot"; then
        critical_end
        urgent "The previous settings are NOT all back: $CHANGE_STEP failed. The change still waits, and the rollback is tried again in $CHANGE_RETRY seconds. See: sudo darban status"
        audit "settings change $plan: rollback did not finish ($CHANGE_STEP)"
        record partial settings "$plan" "rollback did not finish: $CHANGE_STEP" || true
        return "$ACT_PARTIAL"
    fi
    critical_end
    change_outcome_write "$plan" rolled_back || { urgent "The previous settings are back, but $CHANGE_DIR/outcomes could not be written."; record partial settings "$plan" 'the outcome could not be written' || true; return "$ACT_PARTIAL"; }
    change_forget "$plan"
    audit "settings change $plan was not confirmed and was rolled back"
    eventlog_add settings_rolled_back '' "$plan"
    if [[ $boot == boot ]]; then
        ok "Rolled back: the settings are as they were before the change $plan; OpenVPN starts with them."
    else
        ok "Rolled back: the settings are as they were before the change $plan. OpenVPN is listening on $(listeners_label)."
    fi
    record rolled_back "$plan"
}

# ---------- the actions ----------
act_settings_plan() {
    # act_settings_plan <key=value>...: a plan of the change, kept 10 minutes. Records: plan <ID> <expires>
    # <sessions cut or -> <resend profiles>, then change <where> <field> <old or -> <new or -> for each line.
    # ACT_INVALID: a key or value refused, or nothing changes; ACT_CONFLICT: a change waits, or the value clashes
    # (CHANGE_WHY port_in_use for a port in use); ACT_UNAVAILABLE: this server's files are not in a form for it.
    local id work now expires sessions where field old new rc=0
    change_dirs || return 1
    ca_lock || return 1
    if change_waiting; then fail 'A change waits for its confirmation; confirm it or let it roll back first. See it: sudo darban settings pending'; return "$ACT_CONFLICT"; fi
    server_listeners >/dev/null || { fail "server.conf has no listener form this tool knows."; return "$ACT_UNAVAILABLE"; }
    change_prune_plans
    id=$(change_new_id)
    valid_change_id "$id" || return 1
    work=$CHANGE_DIR/plans/.new-$id
    install -d -m 700 "$work" || return 1
    change_prepare "$work" "$@" || rc=$?
    if (( rc == 0 )) && [[ ! -s $work/changes ]]; then info 'Each value is the current one already; there is nothing to change.'; rc=$ACT_INVALID; fi
    if (( rc != 0 )); then rm -rf -- "$work"; return "$rc"; fi
    now=$(change_now)
    expires=$((now + CHANGE_PLAN_LIFE))
    sessions=$(change_sessions)
    printf 'id\t%s\nmade\t%s\nexpires\t%s\nsessions\t%s\nresend\t%s\n' "$id" "$now" "$expires" "$sessions" "$CHANGE_RESEND" >"$work/plan" \
        && sync && mv -f -T -- "$work" "$CHANGE_DIR/plans/$id" || { rm -rf -- "$work"; fail 'The plan could not be written.'; return 1; }
    ok "Plan $id, good for $((CHANGE_PLAN_LIFE / 60)) minutes:"
    change_say "$CHANGE_DIR/plans/$id/changes"
    bullet "OpenVPN restarts: ${sessions/#-/the} connected clients are disconnected for a few seconds"
    if [[ $CHANGE_RESEND == true ]]; then bullet 'profiles must be shared again, since they carry this setting'; fi
    info "Apply it: sudo darban settings apply $id"
    record plan "$id" "$expires" "$sessions" "$CHANGE_RESEND"
    while IFS=$'\t' read -r where field old new; do record change "$where" "$field" "$old" "$new"; done <"$CHANGE_DIR/plans/$id/changes"
}
act_settings_apply() {
    # act_settings_apply <plan>: the plan in place, after the pending record and the timer. Record: applied <plan>
    # <deadline>. ACT_NOT_FOUND: no such plan, or expired; ACT_CONFLICT: a change waits, or (CHANGE_WHY plan_stale) a
    # file the plan read has changed; ACT_UNAVAILABLE: OpenVPN is not running, or the timer could not be armed; 1: OpenVPN
    # did not come back and the change was rolled back; ACT_PARTIAL: and the rollback did not finish.
    local id=$1 plan pending new_dir file name target now expires deadline actor=root CHANGE_STEP='' rc=0
    valid_change_id "$id" || { fail 'A plan ID is 32 hexadecimal digits.'; return "$ACT_NOT_FOUND"; }
    change_dirs || return 1
    ca_lock || return 1
    plan=$CHANGE_DIR/plans/$id pending=$CHANGE_DIR/pending new_dir=$CHANGE_DIR/pending.new
    [[ -f $plan/plan ]] || { fail 'No plan has this ID: it may have expired. Make it again: sudo darban settings plan'; return "$ACT_NOT_FOUND"; }
    now=$(change_now)
    expires=$(change_field "$plan/plan" expires)
    if [[ ! $expires =~ ^[0-9]+$ ]] || (( expires <= now )); then
        rm -rf -- "$plan"
        fail 'This plan has expired. Make it again: sudo darban settings plan'
        return "$ACT_NOT_FOUND"
    fi
    if change_waiting; then fail 'Another change waits for its confirmation. See it: sudo darban settings pending'; return "$ACT_CONFLICT"; fi
    while IFS=$'\t' read -r name file; do
        target=$(change_path "$name") || return 1
        if [[ $(change_hash "$target") != "$file" ]]; then
            CHANGE_WHY=plan_stale
            fail "The settings changed since this plan was made ($target). Nothing was changed; make the plan again."
            return "$ACT_CONFLICT"
        fi
    done <"$plan/reads"
    systemctl is-active --quiet "$DARBAN_UNIT" || { fail 'OpenVPN is not running; fix that first (sudo darban status). Nothing was changed.'; return "$ACT_UNAVAILABLE"; }
    if [[ ${SUDO_USER:-} =~ ^[A-Za-z_][A-Za-z0-9_.-]{0,31}$ ]]; then actor=$SUDO_USER; fi
    # The durable record first: the old files, the new ones and the deadline, synced, then one rename.
    rm -rf -- "$new_dir"
    install -d -m 700 "$new_dir" "$new_dir/old" "$new_dir/new" || return 1
    for file in "$plan"/files/*; do
        [[ -f $file ]] || continue
        name=${file##*/}
        target=$(change_path "$name") || return 1
        cp -a -- "$target" "$new_dir/old/$name" && cp -- "$file" "$new_dir/new/$name" || { rm -rf -- "$new_dir"; fail 'The record of the change could not be written. Nothing was changed.'; return 1; }
    done
    deadline=$((now + CHANGE_WAIT))
    cp -- "$plan/changes" "$new_dir/changes" \
        && printf 'plan\t%s\napplied\t%s\ndeadline\t%s\nactor\t%s\n' "$id" "$now" "$deadline" "$actor" >"$new_dir/record" \
        && sync && mv -T -- "$new_dir" "$pending" && sync \
        || { rm -rf -- "$new_dir"; fail 'The record of the change could not be written. Nothing was changed.'; return 1; }
    # Then the timer, which rolls it back whatever happens to this process, the panel or the VPN.
    if darban_failpoint change_arm || ! change_arm "$id" "$CHANGE_WAIT"; then
        rm -rf -- "$pending"
        fail 'The timer that would roll the change back could not be armed (systemd-run). Nothing was changed.'
        return "$ACT_UNAVAILABLE"
    fi
    rm -rf -- "$plan"
    critical_begin
    if ! change_put "$pending/new" "$(change_moved "$pending/changes")"; then
        critical_end
        warn "The change did not work: $CHANGE_STEP failed. Putting the previous settings back${S_ELL}"
        change_rollback_locked "$id" || rc=$?
        if (( rc != 0 )); then return "$ACT_PARTIAL"; fi
        fail 'Nothing was changed: the previous settings are back.'
        return 1
    fi
    critical_end
    audit "settings change $id applied; it is rolled back unless confirmed by $(date -u -d "@$deadline" '+%H:%M:%S UTC')"
    ok "Applied. OpenVPN is listening on $(listeners_label)."
    warn "Check that clients still connect, then confirm within $CHANGE_WAIT seconds, or it is rolled back: sudo darban settings confirm $id"
    record applied "$id" "$deadline"
}
act_settings_confirm() {
    # act_settings_confirm <plan>: a person keeps the change. Only this writes "confirmed", and nothing in this tool
    # calls it by itself. Record: confirmed <plan>. ACT_NOT_FOUND: no such change; ACT_CONFLICT with CHANGE_WHY
    # confirm_expired: too late, and the change is rolled back (here, when the timer has not yet); ACT_PARTIAL: that
    # rollback did not finish.
    local id=$1 plan deadline known rc=0
    valid_change_id "$id" || { fail 'A plan ID is 32 hexadecimal digits.'; return "$ACT_NOT_FOUND"; }
    change_dirs || return 1
    ca_lock || return 1
    plan=$(change_field "$CHANGE_DIR/pending/record" plan)
    known=$(change_outcome "$id")
    if change_waiting && [[ $plan == "$id" && -z $known ]]; then
        deadline=$(change_field "$CHANGE_DIR/pending/record" deadline)
        if [[ ! $deadline =~ ^[0-9]+$ ]] || (( $(change_now) >= deadline )); then
            warn "Too late: the change $id was to be confirmed by $(date -u -d "@${deadline:-0}" '+%H:%M:%S UTC'). Putting the previous settings back${S_ELL}"
            change_rollback_locked "$id" || rc=$?
            if (( rc != 0 )); then return "$ACT_PARTIAL"; fi
            CHANGE_WHY=confirm_expired
            fail 'The change was not confirmed in time, so it was rolled back.'
            return "$ACT_CONFLICT"
        fi
        change_outcome_write "$id" confirmed || { fail "The confirmation could not be written to $CHANGE_DIR/outcomes."; return 1; }
        change_forget "$id"
        audit "settings change $id confirmed"
        ok 'Confirmed: the change stays.'
        record confirmed "$id"
        return 0
    fi
    if change_waiting && [[ $plan == "$id" ]]; then change_forget "$id"; fi
    case $known in
        confirmed) info 'This change was confirmed already; it stays.'; record confirmed "$id" ;;
        rolled_back) CHANGE_WHY=confirm_expired; fail 'The change was not confirmed in time, so it was rolled back.'; return "$ACT_CONFLICT" ;;
        *) fail 'No change with this ID waits for its confirmation. See: sudo darban settings pending'; return "$ACT_NOT_FOUND" ;;
    esac
}
act_settings_pending() {
    # act_settings_pending: the change that waits, and the seconds left. Records: waiting <plan> <deadline> <seconds
    # left>, then change <where> <field> <old or -> <new or -> for each line; none when nothing waits.
    local plan deadline left where field old new
    if ! change_waiting; then info 'No change waits for its confirmation.'; return 0; fi
    plan=$(change_field "$CHANGE_DIR/pending/record" plan)
    deadline=$(change_field "$CHANGE_DIR/pending/record" deadline)
    valid_change_id "$plan" && [[ $deadline =~ ^[0-9]+$ ]] || { fail "The record of the waiting change cannot be read."; return 1; }
    left=$((deadline - $(change_now)))
    if (( left < 0 )); then left=0; fi
    kv Change "$plan"
    kv Left "$left seconds"
    change_say "$CHANGE_DIR/pending/changes"
    info "Keep it: sudo darban settings confirm $plan"
    record waiting "$plan" "$deadline" "$left"
    while IFS=$'\t' read -r where field old new; do record change "$where" "$field" "$old" "$new"; done <"$CHANGE_DIR/pending/changes"
}
act_settings_rollback() {
    # act_settings_rollback [plan] [boot]: the timer's and the boot unit's, and root's to give up a change early. Record:
    # rolled_back <plan>. ACT_PARTIAL: it did not finish, the change still waits; at boot, the timer is armed to try again.
    local want=${1:-} boot=${2:-} plan rc=0
    if [[ -n $want ]] && ! valid_change_id "$want"; then fail 'A plan ID is 32 hexadecimal digits.'; return "$ACT_NOT_FOUND"; fi
    if ! change_waiting; then info 'No change waits; there is nothing to roll back.'; if [[ -n $want ]]; then change_disarm "$want"; fi; return 0; fi
    plan=$(change_field "$CHANGE_DIR/pending/record" plan)
    if ! ca_lock; then
        if [[ -n $boot ]] && valid_change_id "$plan"; then change_arm "$plan" "$CHANGE_RETRY" boot || true; fi
        return 1
    fi
    change_rollback_locked "$want" "$boot" || rc=$?
    if (( rc != 0 )) && [[ -n $boot ]] && valid_change_id "$plan"; then change_arm "$plan" "$CHANGE_RETRY" boot || true; fi
    return "$rc"
}

# ---------- the command ----------
settings_report() {
    # settings_report <status> <records>: with --json, the document of darban-core cli result on the real standard
    # output (fd 5), with CHANGE_WHY as the reason when an action set one.
    local rc=$1 data=$2 status=ok exit=0 reason=''
    case $rc in
        0) ;;
        "$ACT_PARTIAL") status=partial exit=3 reason=error ;;
        *)
            status=failed exit=1
            case $rc in
                "$ACT_INVALID") reason=invalid ;;
                "$ACT_CONFLICT") reason=conflict ;;
                "$ACT_NOT_FOUND") reason=not_found ;;
                "$ACT_UNAVAILABLE") reason=unavailable ;;
                *) reason=error ;;
            esac
            if [[ -n ${CHANGE_WHY:-} ]]; then reason=$CHANGE_WHY; fi ;;
    esac
    if [[ $status == partial && $'\n'$data != *$'\npartial\t'* ]]; then
        data+=${data:+$'\n'}$'partial\tsettings\t-\tit stopped half way: see the messages above'
    fi
    if (( SETTINGS_JSON )); then
        { if [[ -n $data ]]; then printf '%s\n' "$data"; fi; } \
            | "$DARBAN_CORE" cli result --command "$SETTINGS_COMMAND" --status "$status" --exit "$exit" ${reason:+--reason "$reason"} >&5 \
            || darban_error 'The result could not be written as JSON.'
    elif [[ $status == partial ]]; then
        warn 'Done in part (exit code 3): the lines above say what is left.'
    fi
}
settings_exec() {
    # settings_exec <verb> [argument]...: in the subshell of run_action.
    local verb=$1 data='' rc=0
    shift
    if (( SETTINGS_JSON )); then exec 5>&1 1>&2; fi
    CHANGE_WHY=''
    capture_records data "act_settings_$verb" "$@" || rc=$?
    settings_report "$rc" "$data"
    return "$rc"
}
settings_command() {
    # settings_command plan|apply|confirm|pending|rollback [argument]...: darban settings.
    local verb=${1:-} arg boot='' key
    local -a words=()
    case $verb in -h|--help|help|'') settings_usage; if [[ -z $verb ]]; then return 2; fi; return 0 ;; esac
    shift
    SETTINGS_JSON=0
    while (( $# )); do
        arg=$1
        shift
        case $arg in
            --json) SETTINGS_JSON=1 ;;
            --boot) [[ $verb == rollback ]] || { settings_bad '--boot is for settings rollback.'; return 2; }; boot=boot ;;
            *) words+=("$arg") ;;
        esac
    done
    case $verb in
        plan)
            (( ${#words[@]} >= 1 )) || { settings_bad 'settings plan takes at least one KEY=VALUE.'; return 2; }
            for arg in "${words[@]}"; do
                key=${arg%%=*}
                [[ $arg == *=* ]] && [[ " $CHANGE_KEYS " == *" $key "* ]] || { settings_bad "$(safe_text "$arg") is not KEY=VALUE with a key of: $CHANGE_KEYS."; return 2; }
            done ;;
        apply|confirm) (( ${#words[@]} == 1 )) || { settings_bad "settings $verb takes the ID of a plan."; return 2; } ;;
        pending) (( ${#words[@]} == 0 )) || { settings_bad 'settings pending takes no argument.'; return 2; } ;;
        rollback)
            (( ${#words[@]} <= 1 )) || { settings_bad 'settings rollback takes the ID of a plan, or none.'; return 2; }
            words=("${words[0]:-}" "$boot") ;;
        *) settings_bad "No such command: settings $(safe_text "$verb")"; return 2 ;;
    esac
    SETTINGS_COMMAND="settings $verb"
    run_action settings_exec "$verb" "${words[@]}"
    case $ACTION_RAW_RC in
        0) return 0 ;;
        "$ACT_PARTIAL") return 3 ;;
    esac
    return 1
}
