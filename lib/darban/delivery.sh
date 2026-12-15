#!/usr/bin/env bash
# Sending the encrypted backups elsewhere: Telegram, email and rclone. The sending is bin/darban-backup-send, installed as
# $BACKUP_SEND; this file keeps its settings and its three stubs in the hooks folder, and has the screen of Maintenance 5.
# A part of bin/darban, which sources it after lib/darban/paths.sh and lib/darban/config.sh.

delivery_label() {
    case $1 in
        telegram) printf 'Telegram' ;;
        email) printf 'Email' ;;
        rclone) printf 'Cloud storage (rclone)' ;;
    esac
}
delivery_get() {
    # delivery_get <KEY>: its value in the settings, or nothing. The file is read as data, never as shell.
    [[ -f $BACKUP_SEND_CONF && ! -L $BACKUP_SEND_CONF ]] || return 1
    awk -v k="$1" 'index($0, k "=") == 1 {print substr($0, length(k) + 2); found = 1; exit} END {exit !found}' "$BACKUP_SEND_CONF"
}
delivery_on() { [[ $(delivery_get "${1^^}_ON" 2>/dev/null) == yes ]]; }
delivery_put() {
    # delivery_put <KEY=value>...: the settings with these keys set and every other key as it was. One file, mode 600, put
    # in place by one rename; a value holds no control character.
    local pair key temp keep
    for pair in "$@"; do
        [[ $pair =~ ^[A-Z_]+= && $pair != *[[:cntrl:]]* ]] || { darban_error 'A setting holds a character that cannot be saved.'; return 1; }
    done
    install -d -o root -g root -m 700 "$CONFIG_DIR" || return 1
    temp=$(mktemp "$CONFIG_DIR/.backup-send.XXXXXXXX") || return 1
    darban_tmp_register "$temp"
    keep=$(printf '%s\n' "${@%%=*}")
    {
        if [[ -f $BACKUP_SEND_CONF && ! -L $BACKUP_SEND_CONF ]]; then
            while IFS= read -r line || [[ -n $line ]]; do
                key=${line%%=*}
                grep -qxF -- "$key" <<<"$keep" || printf '%s\n' "$line"
            done <"$BACKUP_SEND_CONF"
        fi
        printf '%s\n' "$@"
    } >"$temp" && chmod 600 "$temp" && mv -f -- "$temp" "$BACKUP_SEND_CONF"
}
delivery_drop() {
    # delivery_drop <sender>: every setting of the sender, secrets included, is deleted.
    local prefix=${1^^}_ temp line
    [[ -f $BACKUP_SEND_CONF ]] || return 0
    temp=$(mktemp "$CONFIG_DIR/.backup-send.XXXXXXXX") || return 1
    darban_tmp_register "$temp"
    while IFS= read -r line || [[ -n $line ]]; do
        [[ $line == "$prefix"* ]] || printf '%s\n' "$line"
    done <"$BACKUP_SEND_CONF" >"$temp" && chmod 600 "$temp" && mv -f -- "$temp" "$BACKUP_SEND_CONF"
}
delivery_stub_text() {
    printf '#!/bin/sh\n# Made by Darban: sends the newest backup to %s. Settings: Maintenance > Send backups elsewhere.\nexec %s %s "$@"\n' "$1" "$BACKUP_SEND" "$1"
}
delivery_stub_put() {
    # delivery_stub_put <sender>: the stub of the sender in the hooks folder: root's, mode 700, and it only starts the
    # installed script. A hook the owner wrote under that name, a link, or a folder that is not root's with mode 700 is
    # never touched; it is said, and 1 is returned.
    local stub=$BACKUP_HOOKS/darban-send-$1 temp
    if [[ ! -e $BACKUP_HOOKS && ! -L $BACKUP_HOOKS ]]; then install -d -o root -g root "$BACKUP_HOOKS" && chmod 700 "$BACKUP_HOOKS" || return 1; fi
    if [[ -L $BACKUP_HOOKS || ! -d $BACKUP_HOOKS || ! -O $BACKUP_HOOKS || $(stat -c %a "$BACKUP_HOOKS" 2>/dev/null) != 700 ]]; then
        fail "$BACKUP_HOOKS is not a folder of root's with mode 700, so no hook in it runs. Fix that first, or remove it."; return 1
    fi
    if [[ -L $stub ]] || [[ -e $stub && $(head -c 40 -- "$stub" 2>/dev/null | sed -n 2p) != '# Made by Darban: sends the newest' ]]; then
        fail "$stub is not ours, so it was left as it is. Move it away, or choose another name for your own hook."; return 1
    fi
    temp=$(mktemp "$BACKUP_HOOKS/.darban-send.XXXXXXXX") || return 1
    darban_tmp_register "$temp"
    delivery_stub_text "$1" >"$temp" && chmod 700 "$temp" && mv -f -- "$temp" "$stub"
}
delivery_stub_drop() {
    # Only a stub of ours goes; a hook of the owner's under the same name stays.
    local stub=$BACKUP_HOOKS/darban-send-$1
    if [[ -f $stub && ! -L $stub && $(sed -n 2p -- "$stub" 2>/dev/null | head -c 40) == '# Made by Darban: sends the newest' ]]; then rm -f -- "$stub"; fi
}
delivery_run() {
    # delivery_run <seconds> <args of the sender>: the sender as a hook runs it: no environment, no input.
    local seconds=$1
    shift
    [[ -x $BACKUP_SEND ]] || { fail "$BACKUP_SEND is missing. Install the tool again: sudo darban update"; return 1; }
    timeout -k 5 "$seconds" env -i PATH="$BACKUP_HOOK_PATH" "$BACKUP_SEND" "$@" </dev/null 2>&1
}
act_delivery_save() {
    # act_delivery_save <sender> <KEY=value>...: the sender's settings, its stub, and a real test send. A sender that fails
    # the test stays off, and its settings are deleted. Record: delivery <sender>. 1: it was not turned on.
    local sender=$1 out
    shift
    delivery_put "$@" "${sender^^}_ON=no" || { fail 'The settings could not be saved.'; return 1; }
    info 'Sending a small test file, to see that it arrives...'
    if ! out=$(delivery_run 130 --test "$sender"); then
        fail "$(safe_text "${out:-The test did not finish.}")"
        delivery_stub_drop "$sender"; delivery_drop "$sender"
        info 'Nothing was kept. Check the values, and try again.'
        return 1
    fi
    delivery_stub_put "$sender" || { delivery_drop "$sender"; return 1; }
    delivery_put "${sender^^}_ON=yes" || return 1
    audit "backup delivery on: $sender"
    record delivery "$sender"
    ok "$(delivery_label "$sender") is on. The test file arrived; look for it, and delete it."
    info 'Each new backup is sent there after it is made. Only the encrypted file leaves this server.'
}
act_delivery_test() {
    # act_delivery_test <sender>: a test send, with the settings as they are.
    local out
    if out=$(delivery_run 130 --test "$1"); then ok "$(delivery_label "$1"): $(safe_text "$out")"; else fail "$(safe_text "${out:-The test did not finish.}")"; return 1; fi
}
act_delivery_off() {
    # act_delivery_off <sender>: the sender is off: its stub goes, and its settings with the secret are deleted.
    delivery_stub_drop "$1"
    delivery_drop "$1" || { fail 'The settings could not be deleted.'; return 1; }
    audit "backup delivery off: $1"
    record delivery_off "$1"
    ok "$(delivery_label "$1") is off, and its settings, the secret too, are deleted from this server."
}
act_delivery_send_now() {
    # act_delivery_send_now: the newest backup, to every sender that is on. Record: delivery_sent. 1: none was sent.
    local archive sender sent=0 failed=0 out
    archive=$(readlink "$PKI_BACKUP_DIR/latest.tar.age" 2>/dev/null) || { fail 'There is no backup to send yet. Make one first: Maintenance 4.'; return 1; }
    archive=$PKI_BACKUP_DIR/${archive##*/}
    for sender in "${DELIVERY_SENDERS[@]}"; do
        delivery_on "$sender" || continue
        if out=$(delivery_run 130 "$sender" "$archive"); then ok "Sent to $(delivery_label "$sender")."; sent=$((sent + 1)); else fail "$(delivery_label "$sender"): $(safe_text "${out:-not sent}")"; failed=$((failed + 1)); fi
    done
    if (( sent + failed == 0 )); then info 'No sender is on. Turn one on: Maintenance 5.'; return 1; fi
    record delivery_sent "$sent"
    (( failed == 0 ))
}
delivery_command() {
    # darban backup-send: the newest backup, now, to the senders that are on.
    act_delivery_send_now
}
delivery_ask_secret() {
    # delivery_ask_secret <prompt>: REPLY is what was typed, which the terminal does not show. 1: cancelled.
    local value=''
    REPLY=''
    printf '%s' "$1" || true
    if ! read -rs -t "$IDLE_TIMEOUT" value; then printf '\n' || true; cancelled; return 1; fi
    printf '\n' || true
    if [[ -z $value ]]; then cancelled; return 1; fi
    REPLY=$value
}
delivery_valid_telegram_token() { [[ $1 =~ ^[0-9]{5,15}:[A-Za-z0-9_-]{20,80}$ ]]; }
delivery_valid_chat() { [[ $1 =~ ^(-?[0-9]{1,20}|@[A-Za-z0-9_]{4,64})$ ]]; }
delivery_valid_host() { [[ $1 =~ ^[A-Za-z0-9.-]{1,253}$ ]]; }
delivery_valid_port() { [[ $1 =~ ^[0-9]{1,5}$ ]] && (( 10#$1 >= 1 && 10#$1 <= 65535 )); }
delivery_valid_user() { [[ $1 =~ ^[^[:cntrl:]]{1,200}$ ]]; }
delivery_valid_address() { [[ $1 =~ ^[A-Za-z0-9._%+-]{1,64}@[A-Za-z0-9.-]{1,200}\.[A-Za-z]{2,}$ ]]; }
delivery_valid_remote() { [[ $1 =~ ^[A-Za-z0-9_.-]{1,64}:[A-Za-z0-9_./-]{0,200}$ ]]; }
delivery_valid_path() { [[ $1 =~ ^/[A-Za-z0-9_./-]{1,200}$ ]]; }
scr_delivery_telegram() {
    local token chat
    say '  1. In Telegram, talk to @BotFather, send /newbot, and follow it. It gives you a token like 123456789:ABC...'
    say '  2. Open your new bot and press Start, or add it to a group or channel and make it an admin.'
    say '  3. Your chat id: send any message to the bot, then open https://api.telegram.org/bot<token>/getUpdates on your own computer and read "chat":{"id":...}. A channel can be @name.'
    delivery_ask_secret 'Bot token (not shown; Enter = cancel): ' || return 0
    token=$REPLY
    delivery_valid_telegram_token "$token" || { warn 'That is not a bot token: digits, a colon, then letters and digits.'; return 0; }
    prompt_valid 'Chat id (a number, or @channel; Enter = cancel): ' delivery_valid_chat 'A number such as 123456789 or -1001234567890, or @name of a channel.' || return 0
    chat=$REPLY
    act_delivery_save telegram "TELEGRAM_TOKEN=$token" "TELEGRAM_CHAT=$chat" || true
}
scr_delivery_email() {
    local host port tls user pass from to
    warn 'Use an email account made only for this, not your main one: its password is kept on this server.'
    info 'Ask your email provider for the SMTP settings; many want an "app password", not your usual one.'
    prompt_valid 'SMTP server, such as smtp.example.com (Enter = cancel): ' delivery_valid_host 'A server name: letters, digits, dots and dashes.' || return 0
    host=$REPLY
    choose_one 'How does the server want the connection protected?' 'TLS from the start, usually port 465' 'STARTTLS, usually port 587' || { cancelled; return 0; }
    if (( CHOSEN == 1 )); then tls=tls port=465; else tls=starttls port=587; fi
    prompt_valid "Port (Enter = cancel; the usual one is $port): " delivery_valid_port 'A number from 1 to 65535.' || return 0
    port=$((10#$REPLY))
    prompt_valid 'User name, often the whole address (Enter = cancel): ' delivery_valid_user 'The user name your provider gave.' || return 0
    user=$REPLY
    delivery_ask_secret 'Password (not shown; Enter = cancel): ' || return 0
    pass=$REPLY
    prompt_valid 'Send from this address (Enter = cancel): ' delivery_valid_address 'An address such as backups@example.com.' || return 0
    from=$REPLY
    prompt_valid 'Send to this address (Enter = cancel): ' delivery_valid_address 'An address such as me@example.com.' || return 0
    to=$REPLY
    act_delivery_save email "EMAIL_HOST=$host" "EMAIL_PORT=$port" "EMAIL_TLS=$tls" "EMAIL_USER=$user" "EMAIL_PASS=$pass" "EMAIL_FROM=$from" "EMAIL_TO=$to" || true
}
scr_delivery_rclone() {
    local remote conf
    if ! command -v rclone >/dev/null; then
        warn 'rclone is not installed, and this tool does not install it for you.'
        info 'Install it: sudo apt install rclone'
        info 'Then connect a storage service, on this server: sudo rclone config. It names the connection, for example "drive".'
        return 0
    fi
    info 'rclone is installed. Name a connection you made with: sudo rclone config'
    prompt_valid 'Where to put the backups, as connection:folder, such as drive:darban (Enter = cancel): ' delivery_valid_remote 'The connection name, a colon, then a folder, such as drive:darban.' || return 0
    remote=$REPLY
    info 'rclone keeps its connections in a file. As root it is usually /root/.config/rclone/rclone.conf'
    prompt_valid 'That file (Enter = cancel): ' delivery_valid_path 'A full path that starts with /.' || return 0
    conf=$REPLY
    act_delivery_save rclone "RCLONE_REMOTE=$remote" "RCLONE_CONF=$conf" || true
}
scr_delivery_one() {
    # scr_delivery_one <sender>
    local sender=$1
    if delivery_on "$sender"; then
        choose_one "$(delivery_label "$sender") is on." 'Send a test file' 'Change the settings' 'Turn it off' || { cancelled; return 0; }
        case $CHOSEN in
            1) act_delivery_test "$sender" || true ;;
            2) "scr_delivery_$sender" ;;
            3) confirm_choice "Turn off $(delivery_label "$sender") and delete its settings?" 'No, keep it' 'Turn it off' normal || { cancelled; return 0; }
               act_delivery_off "$sender" || true ;;
        esac
    else
        "scr_delivery_$sender"
    fi
}
draw_delivery() {
    local sender state
    clear_screen
    title_bar 'Send backups elsewhere'
    printf ' %sEach new backup is sent after it is made. Only the encrypted file leaves this server; the message holds the server name, the time and a checksum, no client names.%s\n' "$C_DIM" "$C_RESET" || true
    for sender in "${DELIVERY_SENDERS[@]}"; do
        if delivery_on "$sender"; then state=on; else state=off; fi
        say "    $(printf '%-24s %s' "$(delivery_label "$sender")" "$state")"
    done
    menu_item 1 'Telegram'
    menu_item 2 'Email'
    menu_item 3 'Cloud storage (rclone)'
    menu_item 4 'Send the newest backup now'
    menu_item 0 'Back'
    hr
}
delivery_menu() {
    local redraw=1
    while :; do
        if (( redraw )); then draw_delivery || true; fi
        redraw=1
        ask 'Choose [0-4, Enter = back]: ' || return 0
        case $REPLY in
            1) menu_action 'Telegram' scr_delivery_one telegram ;;
            2) menu_action 'Email' scr_delivery_one email ;;
            3) menu_action 'Cloud storage (rclone)' scr_delivery_one rclone ;;
            4) menu_action 'Send the newest backup now' act_delivery_send_now ;;
            0|'') return 0 ;;
            *) warn "Unknown option \"$REPLY\". Enter a number from 0 to 4."; redraw=0 ;;
        esac
    done
}
