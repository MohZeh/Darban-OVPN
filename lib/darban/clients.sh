#!/usr/bin/env bash
# The clients: the CA index, profiles and downloads, the list, and creating a client.
# A part of bin/darban, which sources it after lib/darban/paths.sh and lib/darban/config.sh.

# ---------- CA index ----------
core_index() {
    # core_index <view> [options]: what darban-core reads from the CA index, its certificates and the CRL, as
    # tab-separated records (cmd/darban-core). It fails, and says why, on an index it cannot read whole.
    [[ -x $DARBAN_CORE ]] || { darban_error "$DARBAN_CORE is missing. Install this version again: sudo bash -c 'curl -fsSL $DARBAN_URL/releases/download/v$DARBAN_VERSION/get.sh | bash -s -- --version v$DARBAN_VERSION'"; return 1; }
    "$DARBAN_CORE" index --pki "$DARBAN_PKI" --view "$@"
}
client_index_rows() {
    # Never parse tab-separated CA records with shell read: empty fields cause shifts.
    awk -F '\t' 'NF>=6 && $6 ~ /\/CN=/ {
        cn=$6; sub(/^.*\/CN=/,"",cn); sub(/\/.*/,"",cn);
        printf "%s\t%s\t%s\t%s\n",cn,$1,$2,$4
    }' "$DARBAN_PKI/index.txt"
}
client_effective_rows() {
    # One row per name, sorted: the single valid record of a reissued name, otherwise its newest record.
    client_index_rows | awk -F '\t' '
        !($1 in seen) {seen[$1]=1; order[++n]=$1}
        $2=="V" {valid[$1]=1; row[$1]=$0}
        $2!="V" && !($1 in valid) {row[$1]=$0}
        END {for (i=1; i<=n; i++) print row[order[i]]}' | sort -t $'\t' -k1,1
}
client_index_count() {
    DARBAN_TARGET=$1 awk -F '\t' 'NF>=6 {cn=$6; sub(/^.*\/CN=/,"",cn); sub(/\/.*/,"",cn); if($6 ~ /\/CN=/ && cn==ENVIRON["DARBAN_TARGET"]) n++} END {print n+0}' "$DARBAN_PKI/index.txt"
}
client_index_lookup() {
    # "state<TAB>serial" for a name. Revoked and expired history of a reissued name does not make it
    # ambiguous: only more than one VALID record does, and then the output is just "AMBIGUOUS".
    DARBAN_TARGET=$1 awk -F '\t' '
        NF>=6 && $6 ~ /\/CN=/ {
            cn=$6; sub(/^.*\/CN=/,"",cn); sub(/\/.*/,"",cn)
            if (cn==ENVIRON["DARBAN_TARGET"]) {
                n++; state=$1; serial=$4
                if ($1=="V") {valid++; valid_serial=$4}
            }
        }
        END {
            if (valid>1) print "AMBIGUOUS"
            else if (valid==1) printf "V\t%s\n", valid_serial
            else if (n>0) printf "%s\t%s\n", state, serial
        }' "$DARBAN_PKI/index.txt"
}
client_index_status() { local row; row=$(client_index_lookup "$1"); printf '%s\n' "${row%%$'\t'*}"; }
client_index_serial() { local row; row=$(client_index_lookup "$1"); [[ $row != *$'\t'* ]] || printf '%s\n' "${row#*$'\t'}"; }
index_state_of_serial() {
    # State of one exact certificate, which a reissued name's status cannot tell: the first record with that serial.
    # Fails when the index cannot be read or does not have it.
    local data kind place state
    data=$(core_index serials -- "$1") || return 1
    IFS=$'\t' read -r kind place state <<<"$data"
    [[ $kind == serial && -n $state ]] || return 1
    printf '%s\n' "$state"
}
is_server_serial() { [[ $(darban_norm_serial "$1" 2>/dev/null) == "$SERVER_SERIAL" ]]; }
safe_text() { printf '%s' "${1//[^[:print:]]/?}"; }
join_lines() { sort -u | awk '{s = s (s == "" ? "" : ", ") $0} END {print s}'; }
client_cert_safe() {
    # The server's own certificate (whatever its CN) and any server-capable certificate
    # must never be exported into a client profile or revoked from this menu.
    local crt=$DARBAN_PKI/issued/$1.crt serial
    serial=$(openssl x509 -in "$crt" -noout -serial 2>/dev/null) || return 1
    ! is_server_serial "${serial#serial=}" && darban_cert_is_client_only "$crt"
}
revoke_block_reason() {
    # Why a certificate the CA still counts as valid cannot be revoked here. Empty when it can be,
    # and for names with no valid certificate, where the question does not arise.
    local name=$1 state serial file_serial crt=$DARBAN_PKI/issued/$1.crt
    state=$(client_index_status "$name")
    case $state in
        V) ;;
        AMBIGUOUS) revoke_reason_text ambiguous; return 0 ;;
        *) return 0 ;;
    esac
    if ! valid_existing_name "$name"; then revoke_reason_text name; return 0; fi
    serial=$(client_index_serial "$name")
    if [[ ! -s $crt ]]; then revoke_reason_text missing "$name" "$serial"; return 0; fi
    if ! file_serial=$(openssl x509 -in "$crt" -noout -serial 2>/dev/null); then revoke_reason_text unreadable "$name"; return 0; fi
    if [[ $(darban_norm_serial "${file_serial#serial=}") != "$(darban_norm_serial "$serial")" ]]; then
        revoke_reason_text mismatch "$name" "$serial"; return 0
    fi
    if ! client_cert_safe "$name"; then revoke_reason_text server; fi
}
revoke_reason_text() {
    # revoke_reason_text <reason> [name] [serial]: the words for a reason of revoke_block_reason. darban-core gives
    # the list the same reasons by these names.
    case $1 in
        ambiguous) printf 'several valid certificates share this name; this tool will not guess which one to revoke\n' ;;
        name) printf 'this tool cannot manage this name safely\n' ;;
        missing) printf 'pki/issued/%s.crt is missing; restore it from pki/certs_by_serial/%s.pem\n' "$2" "$3" ;;
        unreadable) printf 'pki/issued/%s.crt is unreadable\n' "$2" ;;
        mismatch) printf 'pki/issued/%s.crt is not the certificate the CA lists as valid (serial %s)\n' "$2" "$3" ;;
        server) printf 'this certificate can act as a server, so this menu will not touch it\n' ;;
    esac
}
export_block_reason() {
    # Why a valid certificate cannot be put into a profile; empty when it can be.
    local name=$1 reason key=$DARBAN_PKI/private/$1.key crt=$DARBAN_PKI/issued/$1.crt key_hash cert_hash
    reason=$(revoke_block_reason "$name")
    if [[ -n $reason ]]; then printf '%s\n' "$reason"; return 0; fi
    [[ $(client_index_status "$name") == V ]] || return 0
    if ! openssl x509 -in "$crt" -noout -checkend 0 >/dev/null 2>&1; then printf 'the certificate has expired\n'; return 0; fi
    if [[ ! -s $key ]]; then printf 'its private key pki/private/%s.key is missing\n' "$name"; return 0; fi
    key_hash=$(openssl pkey -in "$key" -passin pass: -pubout -outform DER 2>/dev/null | openssl dgst -sha256) || key_hash=''
    cert_hash=$(openssl x509 -in "$crt" -pubkey -noout 2>/dev/null | openssl pkey -pubin -outform DER 2>/dev/null | openssl dgst -sha256) || cert_hash=''
    if [[ -z $key_hash || $key_hash != "$cert_hash" ]]; then printf 'its private key does not match the certificate\n'; fi
}
client_valid() { [[ $(client_index_status "$1") == V && -z $(export_block_reason "$1") ]]; }
# A client's ID is the common name of its certificate, and names its files and its record. A client made before
# v1.1 has its name as its ID. A new one gets a random ID (darban-core ledger client new-id), and its name, in any
# language, lives only in its record, so it can change without a new certificate. Everything that asks for a client
# takes either: its ID, or its name.
# A name of digits only would be read as a number of a list. This first check needs no darban-core: no control
# character, no space at either end, not over 256 bytes. darban-core checks it whole, 64 characters at most in any
# locale (client name-check, client new).
valid_client_name() {
    [[ -n $1 && ! $1 =~ ^[0-9]+$ && ! $1 =~ [[:cntrl:]] && $1 != [[:space:]]* && $1 != *[[:space:]] && ${#1} -le 256 ]]
}
client_label() {
    # client_label <ID>: how a person calls the client: the name in its record, or its ID.
    local name
    if [[ -n $MADE_ID && $1 == "$MADE_ID" ]]; then printf '%s\n' "$MADE_NAME"; return 0; fi
    if name=$(ledger_value "$1" name); then printf '%s\n' "$name"; else printf '%s\n' "$1"; fi
}
client_labels_load() {
    # client_labels_load: the name of every client with one in its record, into the caller's CLIENT_LABELS, by ID,
    # in one call: local -A CLIENT_LABELS=().
    local out kind id name
    out=$("$DARBAN_CORE" ledger client names --dir "$LEDGER_DIR" 2>/dev/null) || return 1
    while IFS=$'\t' read -r kind id name; do
        if [[ $kind == name && -n $id ]]; then CLIENT_LABELS[$id]=$name; fi
    done <<<"$out"
}
client_name_check() {
    # client_name_check <name>: what a new client's name meets, in one read of the records and the PKI:
    # "name valid|invalid in-use|free used|new", then "similar NAME" for each valid client whose name differs only
    # in letter case (darban-core ledger client name-check).
    "$DARBAN_CORE" ledger client name-check --dir "$LEDGER_DIR" --pki "$DARBAN_PKI" --out "$OUT_DIR" --name "$1" 2>/dev/null
}
client_offered_name() {
    # client_offered_name <ID>: the name, with .ovpn, its profile is offered to its user under: its name in Latin
    # letters, digits, - and _, or its ID for a client made before v1.1 (darban-core ledger client offer).
    local offered
    if [[ -n $MADE_ID && $1 == "$MADE_ID" ]]; then printf '%s.ovpn\n' "$MADE_OFFERED"; return 0; fi
    offered=$("$DARBAN_CORE" ledger client offer --dir "$LEDGER_DIR" --pki "$DARBAN_PKI" --id "$1" 2>/dev/null) || offered=$1
    printf '%s.ovpn\n' "$offered"
}
revocation_pending_names() {
    # Revoked, unexpired clients the active CRL does not list: revoked in the CA, not yet blocked by OpenVPN. Only a
    # CRL this CA signed counts as evidence; without one, every such client is pending. An unreadable date counts as
    # not expired. darban-core reads the index and the CRL once.
    local data kind name
    local -a crl=()
    if darban_crl_signature_ok "$DARBAN_CRL"; then crl=(--crl "$DARBAN_CRL"); fi
    data=$(core_index pending --now "$(date -u +%s)" "${crl[@]}") || return 1
    while IFS=$'\t' read -r kind name; do
        if [[ $kind == pending ]]; then printf '%s\n' "$name"; fi
    done <<<"$data"
}
client_stats() {
    # Prints: valid revoked expired expiring-soon. An index darban-core cannot read counts nothing; it says why.
    local data kind valid=0 revoked=0 expired=0 soon=0
    if data=$(core_index stats --now "$(date -u +%s)" --server-serial "$SERVER_SERIAL" --warn-days "$EXPIRY_WARN_DAYS"); then
        IFS=$'\t' read -r kind valid revoked expired soon <<<"$data"
    fi
    printf '%d %d %d %d\n' "$valid" "$revoked" "$expired" "$soon"
}
profile_path() {
    local name=$1
    [[ -s $OUT_DIR/$name.ovpn ]] || return 1
    printf '%s\n' "$OUT_DIR/$name.ovpn"
}
# Predicates deciding which clients each picker offers.
can_reexport() { client_valid "$1"; }
can_delete_export() { profile_path "$1" >/dev/null; }
show_blocked() {
    # show_blocked "<name>: <reason>"...: certificates this action cannot use, and why.
    local line
    (( $# > 0 )) || return 0
    say
    say 'Valid, but not available for this action:'
    for line in "$@"; do bullet "$line"; done
}
can_revoke() { [[ $(client_index_status "$1") == V && -z $(revoke_block_reason "$1") ]]; }
pick_client() {
    # pick_client <question> <predicate> [reason-function]: numbered list of matching clients, by name; sets PICKED
    # to the ID of the one chosen by its number, its name or its ID. Returns 1 when cancelled or when nothing matches.
    # Clients the reason function explains are listed apart, so a valid certificate never just vanishes.
    local question=$1 predicate=$2 explain=${3:-} cn status expiry serial e i extra reason
    local -a names=() labels=() notes=() blocked=()
    local -A CLIENT_LABELS=()
    client_labels_load || true
    while IFS=$'\t' read -r cn status expiry serial; do
        if is_server_serial "$serial"; then continue; fi
        if ! "$predicate" "$cn"; then
            reason=''
            if [[ -n $explain ]]; then reason=$("$explain" "$cn") || reason=''; fi
            if [[ -n $reason ]]; then blocked+=("$(safe_text "${CLIENT_LABELS[$cn]-$cn}"): $reason"); fi
            continue
        fi
        e=$(darban_index_expiry_epoch "$expiry" 2>/dev/null || echo 0)
        extra=''
        if (( e > 0 )); then extra="expires $(describe_expiry "$e")"; fi
        if profile_path "$cn" >/dev/null; then extra+=" $S_SEP profile on server"; fi
        names+=("$cn"); labels+=("${CLIENT_LABELS[$cn]-$cn}"); notes+=("$extra")
    done < <(client_effective_rows)
    if (( ${#names[@]} == 0 )); then
        info 'No clients are available for this action.'
        show_blocked "${blocked[@]}"
        return 1
    fi
    say "$question"
    for i in "${!names[@]}"; do
        printf '  %s%3d%s  %-24s %s%s%s\n' "$C_KEY" $((i + 1)) "$C_RESET" "${labels[i]}" "$C_HINT" "${notes[i]}" "$C_RESET"
    done
    show_blocked "${blocked[@]}"
    say
    while :; do
        if ! ask 'Number or name (Enter = cancel): ' || [[ -z $REPLY ]]; then cancelled; return 1; fi
        # The exact name or ID first: an older client may be called just "2".
        for i in "${!names[@]}"; do
            if [[ ${labels[i]} == "$REPLY" || ${names[i]} == "$REPLY" ]]; then PICKED=${names[i]}; return 0; fi
        done
        if [[ $REPLY =~ ^[0-9]+$ ]] && (( 10#$REPLY >= 1 && 10#$REPLY <= ${#names[@]} )); then
            PICKED=${names[10#$REPLY - 1]}; return 0
        fi
        warn "\"$REPLY\" is not in the list above. Enter its number or exact name."
    done
}

# ---------- profiles and downloads ----------
endpoint_list() {
    # endpoint_list <host>: the endpoints of the server, one row a line, "ORDER KIND ADDRESS PORT udp|tcp", by order.
    # KIND is direct, the server itself, or relay, a host that passes connections on to it, whose public port may
    # differ from the server's. From $ENDPOINTS_FILE when it is there; without it, one direct row for each listener
    # of server.conf, at <host>, UDP first. A row that is malformed, or a second row of the same order, fails the
    # whole list, and nothing is printed.
    local rows='' line order kind address port proto listeners seen=' ' count=0
    if [[ -e $ENDPOINTS_FILE ]]; then
        while IFS= read -r line || [[ -n $line ]]; do
            if [[ -z $line || $line == '#'* ]]; then continue; fi
            [[ $line =~ $ENDPOINT_ROW_RE ]] || return 1
            read -r order kind address port proto <<<"$line"
            valid_endpoint "$address" && (( 10#$port >= 1 && 10#$port <= 65535 )) || return 1
            [[ $seen != *" $((10#$order)) "* ]] || return 1
            seen+="$((10#$order)) "
            count=$((count + 1))
            rows+="$((10#$order)) $kind $address $((10#$port)) $proto"$'\n'
        done <"$ENDPOINTS_FILE" || return 1
        (( count >= 1 && count <= ENDPOINT_MAX )) || return 1
        sort -s -n -k1,1 <<<"${rows%$'\n'}"
        return
    fi
    listeners=$(server_listeners) || return 1
    while read -r proto port; do
        count=$((count + 1))
        printf '%s direct %s %s %s\n' "$count" "$1" "$port" "$proto"
    done <<<"$listeners"
}
server_endpoints() {
    # server_endpoints <host> [udp|tcp]: where a new profile points, one "HOST PORT udp|tcp" a line, in the order a
    # client tries them. The only place the remotes of a profile come from: the endpoint list. With a protocol, only
    # the endpoints that use it, in the same order; without one, all of them.
    local rows order kind address port proto only=${2:-}
    rows=$(endpoint_list "$1") || return 1
    while read -r order kind address port proto; do
        if [[ -n $only && $proto != "$only" ]]; then continue; fi
        printf '%s %s %s\n' "$address" "$port" "$proto"
    done <<<"$rows"
}
endpoints_current() {
    # endpoints_current <endpoints of a profile> <endpoints of the server now> [udp|tcp]: the profile points where the
    # server listens: at all of it, or, for a profile shared for UDP only or TCP only (the protocol its record
    # names), at all of what that protocol of it gives.
    local expected=$2
    if [[ ${3:-} == udp || ${3:-} == tcp ]]; then expected=$(awk -v p="$3" '$3 == p' <<<"$2"); fi
    [[ $1 == "$expected" ]]
}
endpoints_record() {
    # endpoints_record <endpoints>: the "remote" field of a share record, "remote HOST PORT udp|tcp" joined by ";".
    awk 'NF == 3 {printf "%sremote %s %s %s", (n++ ? ";" : ""), $1, $2, $3} END {print ""}' <<<"$1"
}
record_endpoints() {
    # record_endpoints <remote field>: the endpoints of a record. A record from before TCP has "remote HOST PORT",
    # which is UDP.
    awk -v RS=';' '{sub(/\n$/, "")} $1 == "remote" && (NF == 3 || NF == 4) {
            p = (NF == 4 ? $4 : "udp"); sub(/4$/, "", p); sub(/-client$/, "", p)
            if (p == "udp" || p == "tcp") print $2, $3 + 0, p }' <<<"$1"
}
endpoints_label() {
    # endpoints_label <endpoints>: "host:1543/UDP", or "host:1543/UDP + 443/TCP".
    awk '{printf "%s%s%s/%s", (NR > 1 ? " + " : ""), ($1 != h ? $1 ":" : ""), $2, toupper($3); h = $1} END {print ""}' <<<"$1"
}
write_profile() {
    # write_profile <name> [replace] [auto|udp|tcp]: under the CA lock. The file is a new share, kept on the server
    # until its time is up or the client connects, and its record says so. udp or tcp: only the endpoints of that
    # protocol; auto, or nothing: all of them, as always.
    local name=$1 replace=${2:-no} only=${3:-auto} host endpoints ciphers outfile tmp share serial uv='' old=''
    # A name with a line break or a control character never reaches the file, nor its name.
    engine_profile_name "$name" || return 1
    client_valid "$name" || { warn 'The client certificate/key is missing, expired, server-capable or does not match.'; return 1; }
    profile_preconditions || return 1
    host=$(domain)
    case $only in auto) only='' ;; udp|tcp) ;; *) warn "Unknown protocol for a profile: $only"; return 1 ;; esac
    endpoints=$(server_endpoints "$host" "$only") || return 1
    if [[ -n $only && -z $endpoints ]]; then warn "The server has no ${only^^} endpoint, so there is no profile for it."; return 1; fi
    ciphers=$(server_data_ciphers) || return 1
    outfile="$OUT_DIR/$name.ovpn"
    if [[ -e $outfile && $replace != yes ]]; then warn "Profile exists and will not be replaced: $outfile"; return 1; fi
    share=$(openssl rand -hex 8) || return 1
    serial=$(openssl x509 -in "$DARBAN_PKI/issued/$name.crt" -noout -serial 2>/dev/null | sed 's/^serial=//')
    serial=$(darban_norm_serial "$serial") || serial=''
    if [[ $SHARE_ID_IN_PROFILE == yes ]]; then uv=$share; fi
    # Every value is checked before any file is made, so a refused one leaves nothing behind.
    engine_profile_check "$name" "$endpoints" "$ciphers" "$uv" || return 1
    tmp=$(mktemp "$OUT_DIR/.profile.XXXXXXXX") || return 1
    darban_tmp_register "$tmp"
    # The name the OpenVPN app shows for it is the one the file is offered under (client_offered_name).
    PROFILE_FRIENDLY=$(client_offered_name "$name")
    PROFILE_FRIENDLY=${PROFILE_FRIENDLY%.ovpn}
    if ! engine_profile_write "$tmp" "$name" "$endpoints" "$ciphers" "$uv"; then
        PROFILE_FRIENDLY=''
        rm -f -- "$tmp"; warn 'Could not assemble profile.'; return 1
    fi
    PROFILE_FRIENDLY=''
    chmod 600 "$tmp" || return 1
    if share_record_read "$outfile"; then old=$SR_ID; fi
    if (( SR_DAMAGED )); then
        rm -f -- "$tmp"
        warn "The record of $outfile cannot be read, so it was left as it is, and nothing was written. Delete $OUT_DIR/$name.share, then try again."
        return 1
    fi
    # The old record goes first: for a moment the file has none, which can only make it last longer.
    rm -f -- "$OUT_DIR/$name.share"
    if ! mv -f -- "$tmp" "$outfile"; then rm -f -- "$tmp"; return 1; fi
    # A file written again is a new share: the copy of the one before ends with it.
    home_copy_end_share "$old" 'shared again' || true
    home_copy_report
    share_record_write "$name" "$share" "$serial" "$(endpoints_record "$endpoints")" '' "$only" || { warn "Could not record when $outfile is deleted; the five-minute check gives it $(hours_label "$(link_hours)")."; return 0; }
    expire_schedule || warn "The timer that deletes $outfile on time could not be set; the five-minute check deletes it once its time is up."
}
security_note() {
    printf '%s%s This file contains a private key; do not share or publish it.%s\n' "$C_YELLOW" "$S_WARN" "$C_RESET" || true
}
download_panel() {
    # download_panel <file> <title> [windows|unix|sftp]. Commands are printed uncolored, unindented and one
    # per line, so copying them from the terminal never picks up escape codes or frame characters.
    local file=$1 title=$2 only=${3:-all} name filename current_remote='' shared_for='' expected cert_exp fetch=${DOWNLOAD_FILE:-$1}
    filename=${file##*/}
    name=${filename%.ovpn}
    ok "$title"
    hr
    # From the record of the file, never from the file itself: a read is what "file read" shows. Without a record,
    # where it points is not known.
    if share_record_read "$file"; then current_remote=$(record_endpoints "$SR_REMOTE"); shared_for=$SR_PROTOCOL; fi
    kv File "$fetch"
    if [[ -n $current_remote ]]; then
        kv Server "$(endpoints_label "$current_remote")"
    else
        kv Server unknown
    fi
    if cert_exp=$(cert_end_epoch "$DARBAN_PKI/issued/$name.crt"); then kv 'Valid to' "$(describe_expiry "$cert_exp")"; fi
    # Every remote is compared, in order: a file that lacks the TCP remote of a server with both is old too.
    expected=$(server_endpoints "$(domain)" 2>/dev/null) || expected=''
    if [[ -n $current_remote ]] && ! endpoints_current "$current_remote" "$expected" "$shared_for"; then
        warn "This file points to $(endpoints_label "$current_remote") but the server is now $(if [[ -n $expected ]]; then endpoints_label "$expected"; else printf 'in a form this tool cannot read'; fi). Share it again (menu 5) first."
    fi
    say
    if [[ -z $DOWNLOAD_SSH_HOST ]]; then
        warn "Download commands unavailable: set DOWNLOAD_SSH_HOST (and DOWNLOAD_SSH_PORT/USER) in $CONFIG_FILE."
    else
        if [[ $only == all || $only == windows ]]; then
            say '  Windows (PowerShell):'
            printf '%s%s%s\n' "$C_CMD" "$(download_command windows "$file")" "$C_RESET" || true
            say
        fi
        if [[ $only == all || $only == unix ]]; then
            say '  macOS / Linux:'
            printf '%s%s%s\n' "$C_CMD" "$(download_command unix "$file")" "$C_RESET" || true
            say
        fi
        if [[ $only == all || $only == sftp ]]; then
            say '  WinSCP / FileZilla (SFTP):'
            printf '%s%s%s\n' "$C_LINK" "$(download_command sftp "$file")" "$C_RESET" || true
            say
        fi
    fi
    security_note
    hr
}
download_command() {
    # download_command <windows|unix|sftp> <file>: the plain text of one way to fetch the file, for the panel
    # and for the clipboard alike. The file on the server is named by the client's ID; the copy on the computer gets
    # the name it is offered under (client_offered_name).
    local fetch=${DOWNLOAD_FILE:-$2} target=$DOWNLOAD_SSH_USER@$DOWNLOAD_SSH_HOST id offered
    id=${2##*/}; id=${id%.ovpn}
    offered=$(client_offered_name "$id")
    case $1 in
        windows) printf 'scp -P %s %s:%s "$env:USERPROFILE\\Downloads\\%s"' "$DOWNLOAD_SSH_PORT" "$target" "$fetch" "$offered" ;;
        unix) printf 'scp -P %s %s:%s ~/Downloads/%s' "$DOWNLOAD_SSH_PORT" "$target" "$fetch" "$offered" ;;
        sftp) printf 'sftp://%s:%s%s' "$target" "$DOWNLOAD_SSH_PORT" "$fetch" ;;
    esac
}
act_client_table() {
    # act_client_table: the table of darban list, laid out by darban-core in one call (index --view table) from
    # the index, the certificates, the records of when each client was seen and the profiles kept on the server,
    # with who is connected now: its records on fd 3. When setup left the CA key for later, the first record says
    # whether darban-core found it is the CA's key, "cakey ok", or openssl must tell, "cakey unknown".
    local online='' now key probe=$'\xc3\xa9'
    local -a options=()
    printf -v now '%(%s)T' -1
    # Who is connected now, when the server can say: one look, not one per client.
    if engine_sessions_available; then
        online=$'\n'$(engine_sessions 2>/dev/null | cut -f1)$'\n' || return
        options+=(--online -)
    fi
    # When each was last seen, from its connection events; never means not since they were turned on.
    if events_lines_on; then options+=(--events); fi
    # The revoked clients not blocked yet come in the same call, as revocation_pending_names gives them: only a CRL
    # this CA signed counts, and one darban-core cannot read gives none.
    options+=(--now "$now" --server-serial "$SERVER_SERIAL" --ledger "$LEDGER_DIR" --pending --profiles "$OUT_DIR"
        --warn-days "$EXPIRY_WARN_DAYS")
    if darban_crl_signature_ok "$DARBAN_CRL"; then options+=(--crl "$DARBAN_CRL"); fi
    if (( LIST_ALL )); then options+=(--all); fi
    # A name is counted as Bash counts it here: in bytes when the locale is not UTF-8.
    if (( ${#probe} != 1 )); then options+=(--bytes); fi
    for key in C_BOLD C_RESET C_GREEN C_DIM C_RED C_YELLOW S_SEP S_ELL S_OK S_DOT; do options+=(--style "$key=${!key}"); done
    if (( SERVER_CHECK_LATER )); then options+=(--ca-key "$DARBAN_PKI/private/ca.key" --ca-cert "$DARBAN_PKI/ca.crt"); fi
    core_index table "${options[@]}" <<<"$online" >&3
}
# A CA's ID, ca_id, is the SHA-256 of its certificate (darban-core ca). Every client record says which CA issued its
# certificate; there is one today, so the CRL and revocation have one too.
ca_id_tool() { "$DARBAN_CORE" ca id --file "$DARBAN_PKI/ca.crt" 2>/dev/null; }
# The users and their profiles (internal/users): a client of the menu is a user with one profile, its certificate.
# Only darban-core users reads and writes them. The store needs a migration while its index of the profiles is not
# there: before it was ever made, and after a restore.
users_core() { "$DARBAN_CORE" users "$@" --dir "$USERS_DIR" --identity "$IDENTITY_FILE"; }
users_migrate() {
    # users_migrate: each client of the CA that no user holds becomes a user with one profile, and nothing changes for
    # its certificate, its file or its record. Safe to run again. Quiet: what it cannot do now, a later run does.
    [[ -n $SERVER_SERIAL ]] || return 1
    users_core migrate --pki "$DARBAN_PKI" --ledger "$LEDGER_DIR" --server-serial "$SERVER_SERIAL" >/dev/null 2>&1
}
users_ready() { [[ -e $USERS_DIR/profiles.index ]] || users_migrate; }
users_add_client() {
    # users_add_client <ID> <name>: the new client, whose certificate is issued, a user with that one profile. Without
    # a store ready, the migration makes it a user with the others.
    if [[ -e $USERS_DIR/profiles.index ]]; then
        users_core create --name "$2" --profile "$1" --ledger "$LEDGER_DIR" >/dev/null 2>&1 && return 0
    fi
    users_migrate
}
users_say_refusal() {
    # users_say_refusal <what darban-core users said>: why it refused, or why it could not read or write, in a sentence.
    local said=${1%%$'\n'*}
    case $said in
        'REFUSED: not_found'*) warn 'Not changed: this user or profile is not there any more.' ;;
        'REFUSED: no_store'*) warn 'The users are not ready yet. Open the menu again.' ;;
        'REFUSED: in_use'*) warn 'Not changed: another user holds this profile.' ;;
        'REFUSED: invalid: '*) warn "Not changed: $(safe_text "${said#REFUSED: invalid: }")." ;;
        'REFUSED: '*) warn "Not changed: $(safe_text "${said#REFUSED: }")." ;;
        'ERROR: damaged: '*) fail "A record of the users cannot be read, and is left as it was: $(safe_text "${said#ERROR: damaged: }")" ;;
        *) fail "The users could not be read or changed: $(safe_text "$said")" ;;
    esac
}
act_users_change() {
    # act_users_change <command of darban-core users> <option>...: a change of a user or of a profile, and why it was
    # refused. ACT_NOT_FOUND: the user or the profile is not there any more; ACT_INVALID: another refusal of the rules,
    # as a name with a line break; 1: the store could not be read or written.
    local out rc=0
    out=$(users_core "$@" 2>&1 >/dev/null) || rc=$?
    if (( rc == 0 )); then return 0; fi
    users_say_refusal "$out"
    case $out in
        'REFUSED: not_found'*) return "$ACT_NOT_FOUND" ;;
        REFUSED:*) return "$ACT_INVALID" ;;
    esac
    return 1
}
act_client_create() {
    # act_client_create <name> <1 when the name was used before, else 0> [<user> <profile name>]: makes the record of
    # a new client under a random ID, with its name and the CA that issues it, then the certificate and the profile,
    # under the CA lock. The client becomes a user with this one profile, or, given a user, one more profile of that
    # user, under the profile name profile-name gave. Sets CREATED_ID. Record: client <ID> created|created-again.
    # ACT_INVALID: a name valid_client_name refuses; ACT_CONFLICT: another session gave a valid client this name
    # meanwhile; 1: no certificate was issued; ACT_PARTIAL: it was, but its profile was not written.
    local name=$1 reused=$2 user=${3:-} profile=${4:-} rc=0 id offered row
    CREATED_ID=''
    valid_client_name "$name" || { warn "\"$(safe_text "$name")\" is not a name for a new client."; return "$ACT_INVALID"; }
    ca_lock || return 1
    # One call: the name checked again under the lock, a free random ID, and the record (darban-core ledger client new).
    row=$("$DARBAN_CORE" ledger client new --dir "$LEDGER_DIR" --pki "$DARBAN_PKI" --name "$name" --ca "$DARBAN_PKI/ca.crt" 2>/dev/null) || rc=$?
    if (( rc == 4 )); then warn "\"$name\" was created by another session just now. Choose another name."; return "$ACT_CONFLICT"; fi
    if (( rc == 5 )); then warn "\"$(safe_text "$name")\" is not a name for a new client."; return "$ACT_INVALID"; fi
    if (( rc != 0 )) || [[ $row != new$'\t'* ]]; then fail 'No record could be made for the new client. Nothing was issued.'; return 1; fi
    IFS=$'\t' read -r _ id offered <<<"$row"
    MADE_ID=$id MADE_NAME=$name MADE_OFFERED=$offered
    info "Issuing a certificate and unencrypted private key for $name${S_ELL}"
    critical_begin
    engine_issue "$id" "$CLIENT_CERT_DAYS" || rc=$?
    critical_end
    if (( rc != 0 )); then
        rm -f -- "$LEDGER_DIR/$id"
        MADE_ID=''
        fail 'Certificate issuance failed. Inspect the PKI state before trying again.'; return 1
    fi
    if [[ -n $user ]]; then
        users_core profile-add --id "$user" --profile "$id" --ledger "$LEDGER_DIR" --name "$profile" >/dev/null 2>&1 \
            || warn "The certificate of $name is issued, but it could not be added to its user. It connects all the same; revoke it from menu 4 if it is not wanted."
        audit "profile added: $name ($id) to user $user"
    else
        users_add_client "$id" "$name" || warn "$name is not among the users yet: the menu adds it the next time it opens."
        if (( reused )); then audit "client created again with a used name: $name ($id)"; else audit "client created: $name ($id)"; fi
    fi
    CREATED_ID=$id
    info "Building the .ovpn profile${S_ELL}"
    if ! write_profile "$id" no; then
        fail 'The certificate was issued but the .ovpn export failed. Use Share (menu 5) instead of creating it again.'; return "$ACT_PARTIAL"
    fi
    if (( reused )); then record client "$id" created-again; else record client "$id" created; fi
    backup_auto "client created: $name ($id)"
    ca_unlock
    backup_hooks_start
}
act_client_revoke() {
    # act_client_revoke <name> <serial of its certificate file> <serial the CA index lists>: revokes it, under the CA
    # lock, ends its links, files and session. Records: revoked <name> <serial>, and open_session <name> when only a
    # restart of OpenVPN would end its session now. ACT_CONFLICT: the client changed since the serials were read, and
    # nothing was revoked; 1: the revocation failed; ACT_PARTIAL: it is revoked, but some of its links are still
    # open, and the repair of Maintenance removes them.
    local name=$1 client_serial=$2 db_serial=$3 path rc=0 links_left=0 issuer mine
    ca_lock || return 1
    # Checked again under the lock: another session may have changed this client during the question.
    if [[ $(client_index_status "$name") != V || $(client_index_serial "$name") != "$db_serial" ]]; then
        warn "$name changed while this question was open. Nothing was revoked."
        return "$ACT_CONFLICT"
    fi
    # Revocation goes by the CA that issued the certificate: the CRL of this tool's CA can revoke only what it
    # issued. A record from before v1.1 names no CA: the one this tool has.
    if issuer=$(ledger_value "$name" ca_id) && mine=$(ca_id_tool) && [[ $issuer != "$mine" ]]; then
        warn "$name was issued by another CA ($issuer), not by this tool's ($mine), so its CRL cannot revoke it. Nothing was revoked."
        return 1
    fi
    say
    critical_begin
    engine_revoke "$name" "$client_serial" || rc=$?
    critical_end
    # The CA has revoked it either way, so its links go now. If the link service holds their files, everything
    # else still happens, and the repair removes the links later.
    remove_links_for "$name" || links_left=1
    if (( rc != 0 )); then
        if (( links_left )); then warn 'Its open links could not be removed either; the same repair removes them.'; fi
        return 1
    fi
    record revoked "$name" "$(darban_norm_serial "$client_serial")"
    if path=$(profile_path "$name"); then
        if rm -f -- "$path" "${path%.ovpn}.share"; then ok "Server copy deleted: $path"; else warn 'Could not delete the server copy; the revocation still succeeded.'; fi
    fi
    # Found now, under the lock, by the record of each copy and by the certificate, and checked again just before
    # each deletion.
    home_copy_revoked "$name" "$(darban_norm_serial "$client_serial")" || warn "A copy for the SSH user could not be deleted; the revocation still succeeded."
    home_copy_report
    ca_unlock
    rc=0
    act_session_end "$name" || rc=$?
    if (( rc == ACT_PARTIAL )); then record open_session "$name"; fi
    if (( links_left )); then
        audit "revocation cleanup unfinished, links still open: $name"
        return "$ACT_PARTIAL"
    fi
}
act_profile_write() {
    # act_profile_write <name> [what the audit log says] [auto|udp|tcp]: builds the profile of a valid client again,
    # under the CA lock, as a new share, with all the endpoints of the server or those of one protocol. Record:
    # profile <name> <path>. 1: it was not written.
    ca_lock || return 1
    write_profile "$1" yes "${3:-auto}" || return 1
    ca_unlock
    record profile "$1" "$OUT_DIR/$1.ovpn"
    if [[ -n ${2:-} ]]; then audit "$2: $1"; fi
}
act_file_delete() {
    # act_file_delete <name>: the profile kept on the server for <name>, and the copy made for the SSH user, under the
    # CA lock. Record: deleted <name> <path>.
    local name=$1 path=$OUT_DIR/$1.ovpn share=''
    ca_lock || return 1
    # Read again under the lock: the share may have changed while the question was open.
    if share_record_read "$path"; then share=$SR_ID; fi
    rm -f -- "$path" "$OUT_DIR/$name.share"
    record deleted "$name" "$path"
    audit "profile deleted from server: $path"
    ok "Deleted: $path"
    home_copy_end_share "$share" 'deleted in Links and files' || true
    home_copy_report
    expire_schedule || true
}
act_files_sweep() {
    # act_files_sweep: a file made before this version gets its record, and one whose time is up goes, as the
    # five-minute check would do. Nothing is said when the CA lock is held elsewhere.
    if ca_lock; then sweep_files 2>/dev/null || true; expire_schedule 2>/dev/null || true; ca_unlock; fi
}
act_shares_list() {
    # act_shares_list <now>: the links still open, and the profile files kept on the server, as records:
    #   link <name> <meta file> <expires> <downloads or ->, in the order of their files
    #   file <name> <path> <expires or -> <read|unread or ->, by name, the time and the read state from its record
    # A link whose time is up at <now> is removed here, under the CA lock, and not listed.
    local now=$1 meta name expires downloads cn serial path label SR_LISTED=0
    local -A SR_LIST=()
    share_records_load || true
    if [[ -d $LINK_DIR ]]; then
        for meta in "$LINK_DIR"/*.meta; do
            [[ -e $meta ]] || continue
            expires=$(awk -F= '$1=="expires" {print $2}' "$meta")
            if [[ ! $expires =~ ^[0-9]+$ ]] || (( expires <= now )); then
                if ca_lock; then links_locked rm -f -- "$meta" "${meta%.meta}.ovpn" "${meta%.meta}.url" || true; ca_unlock; fi
                continue
            fi
            name=$(awk -F= '$1=="name" {print $2}' "$meta")
            downloads=$(awk -F= '$1=="downloads" {print $2}' "$meta")
            record link "$name" "$meta" "$expires" "$downloads"
        done
    fi
    while IFS=$'\t' read -r cn _ _ serial; do
        if is_server_serial "$serial"; then continue; fi
        path=$(profile_path "$cn") || continue
        if share_record_read "$path"; then
            label=$(kept_read_label "$cn")
            case $label in 'file read') label='read' ;; 'not read yet') label='unread' ;; *) label='' ;; esac
            record file "$cn" "$path" "$SR_EXPIRES" "$label"
        else
            record file "$cn" "$path" '' ''
        fi
    done < <(client_effective_rows)
}
act_link_cancel() {
    # act_link_cancel <meta file> <name>: ends the open link of <name>. Record: cancelled <name>. ACT_NOT_FOUND: it
    # had already ended, at its time or at its client's first connection.
    local meta=$1 name=$2
    # The CA lock first, then the lock of the link files, which a download holds while it claims the link: in
    # that order everywhere, so the cancel waits for a download in progress and never meets half of it.
    ca_lock || return 1
    # Checked again under the lock: the link may have ended meanwhile, at its client's first connection.
    if [[ ! -e $meta ]]; then ca_unlock; info "The link for \"$(safe_text "$name")\" has already ended."; return "$ACT_NOT_FOUND"; fi
    links_locked rm -f -- "$meta" "${meta%.meta}.ovpn" "${meta%.meta}.url" || return 1
    ca_unlock
    record cancelled "$name"
    audit "temporary link cancelled: $name"
    ok "Link for \"$(safe_text "$name")\" cancelled."
}
act_sessions() {
    # act_sessions: the clients connected now, as the server counts them: session <name> <address> <connected since>
    # <since as epoch> <bytes received> <bytes sent> <udp|tcp>. ACT_UNAVAILABLE: this server cannot say; 1: it did
    # not answer.
    local rows name address since epoch received sent transport
    engine_sessions_available || return "$ACT_UNAVAILABLE"
    rows=$(engine_sessions) || return 1
    [[ -n $rows ]] || return 0
    while IFS=$'\t' read -r name address since epoch received sent transport; do
        record session "$name" "$address" "$since" "$epoch" "$received" "$sent" "$transport"
    done <<<"$rows"
}
