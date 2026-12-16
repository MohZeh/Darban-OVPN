#!/usr/bin/env bash
# Long-running jobs (G15, #122): refreshing the lists of countries and of names, a backup, a restore, getting a
# certificate, an update. "darban job start KIND" makes the job in /var/lib/darban/jobs (darban-core job, internal/jobs),
# has systemd-run start it as the transient unit darban-job-<ID>, and prints its ID; the unit runs "darban job run",
# which runs the act_ function of the kind, as it runs from the menu, and writes the steps, the last lines of its
# output and how it ended into the job's file. "darban job get ID" and "darban job list" read it, whoever started the
# job and whatever has restarted since. One job runs at a time: a second is refused as busy.
# docs/design/jobs.md says what the contract is and in which order the locks are taken. A part of bin/darban, which
# sources it after lib/darban/restore.sh.
#
# Exit status of darban job: 0 done, 1 failed (a second job: busy), 2 usage, 3 a job run that did part of its work.
#
# "job start --actor WHO --gen GENERATION" is the machine interface's (darban-core api): who the request was accepted
# from (root, person:ID or service:NAME) and the install it was accepted under. A job of the command line is the user
# that ran sudo's, under the generation of the process that starts it.

job_usage() {
    cat <<'EOF2'
Usage: darban job start KIND [ARGUMENT]... [--json]
       darban job get ID [--json]
       darban job list [--state queued|running|done|failed|partial|interrupted] [--json]
KIND is geo.refresh (the lists of countries), dns.refresh (the lists of names), backup.now, cert.get (gets or renews
this tool's Let's Encrypt certificate for the link page and keeps it ready; the links keep theirs until
link_cert=letsencrypt), update.run [VERSION], update.rollback (the version the latest update replaced, put back),
restore.run FILE --ca-fingerprint SHA256 [--accept-unverified], restore.resume or restore.rollback. Only one job runs at
a time; a second is refused as "busy".
EOF2
}
job_bad() {
    # job_bad <what is wrong>: says so and how the command is used, on standard error.
    printf 'ERROR: %s\n\n' "$1" >&2
    job_usage >&2
}
job_core() {
    # job_core <command> [option]...: darban-core job, on the folder of the jobs.
    "$DARBAN_CORE" job "$1" --dir "$JOBS_DIR" "${@:2}"
}
job_kind_steps() {
    # job_kind_steps <kind>: how many steps a job of the kind starts with (an action says more, job_step); fails for a
    # name that is not a kind.
    case $1 in
        restore.run) printf '4' ;;
        cert.get) printf '3' ;;
        geo.refresh|dns.refresh|backup.now|update.run|update.rollback|restore.resume|restore.rollback) printf '1' ;;
        *) return 1 ;;
    esac
}
job_step() {
    # job_step <n> <of>: the job this action runs in is at step n of "of"; the percent is what is done before it. It
    # does nothing for an action that runs anywhere else, and never fails the action.
    local percent=''
    [[ -n ${DARBAN_JOB_ID:-} ]] || return 0
    if (( $2 > 1 )); then percent=$(( ($1 - 1) * 100 / $2 )); fi
    job_core step --id "$DARBAN_JOB_ID" --n "$1" --steps "$2" ${percent:+--percent "$percent"} >/dev/null 2>&1 || true
}
job_fact() {
    # job_fact <name> <value>: what the job this action runs in found, by name (docs/design/jobs.md), for the outcomes its
    # result and code do not tell apart. It does nothing anywhere else, and never fails the action.
    [[ -n ${DARBAN_JOB_ID:-} ]] || return 0
    job_core fact --id "$DARBAN_JOB_ID" --name "$1" --text "$2" >/dev/null 2>&1 || true
}
job_args_ok() {
    # job_args_ok <kind> [argument]...: the arguments of the kind, or says what is wrong and returns 2.
    local kind=$1 file='' fingerprint=''
    shift
    case $kind in
        update.run)
            # The machine interface names the version its person saw offered (job_update).
            if [[ ${1:-} == --offered ]]; then shift; if (( ! $# )); then job_bad '--offered takes a version.'; return 2; fi; fi
            (( $# <= 1 )) || { job_bad 'update.run takes a version, or none for the latest.'; return 2; }
            if (( $# == 1 )) && ! valid_version "$1"; then job_bad "$1 is not a version."; return 2; fi ;;
        restore.run)
            file=${1:-}
            if (( $# )); then shift; fi
            # The machine interface names a file it uploaded, by its ID.
            if [[ $file == --upload ]]; then
                [[ ${1:-} =~ ^[0-9a-f]{32}$ ]] || { job_bad '--upload takes the ID of an uploaded backup.'; return 2; }
                file=$RESTORE_UPLOADS/$1.tar
                shift
            fi
            while (( $# )); do
                case $1 in
                    --ca-fingerprint) fingerprint=${2:-}; shift 2 || shift ;;
                    --accept-unverified) shift ;;
                    *) job_bad "restore.run does not take $(safe_text "$1")."; return 2 ;;
                esac
            done
            valid_abs_path "$file" || { job_bad 'restore.run takes the opened backup, as a full path that starts with /.'; return 2; }
            fingerprint_hex "$fingerprint" >/dev/null || { job_bad 'restore.run needs --ca-fingerprint, the SHA-256 fingerprint of the CA the backup must hold.'; return 2; } ;;
        restore.resume|restore.rollback)
            # The machine interface says which restore it asks for, so no other is finished or undone.
            if (( $# )) && [[ $# != 2 || $1 != --restore || ! $2 =~ ^[0-9A-Za-z]{1,40}$ ]]; then job_bad "$kind takes no argument."; return 2; fi ;;
        *) (( $# == 0 )) || { job_bad "$kind takes no argument."; return 2; } ;;
    esac
}
job_why_not() {
    # job_why_not <kind> [argument]...: for the machine interface only, why a job of the kind could not do anything now: the
    # reason of its refusal and one word; nothing when it may, and while another job runs, which is "busy". The menu and
    # the command line start the job, whose output says it.
    local stored
    [[ ${DARBAN_CALLER:-} == api && ( $1 == backup.now || $1 == restore.* || $1 == update.* ) ]] || return 0
    [[ -z $(job_core list --state running 2>/dev/null) ]] || return 0
    case $1 in
        update.run)
            # An unfinished restore is no reason: the install finishes it, as that of the menu does.
            update_known
            if [[ ${2:-} == --offered && $UPDATE_OFFERED != "$3" ]]; then printf 'not_found not_offered'; fi ;;
        update.rollback)
            stored=$(previous_stored_version)
            if [[ -f $DARBAN_RESTORE_JOURNAL ]]; then printf 'unavailable restore_unfinished'
            elif [[ -z $stored ]]; then printf 'not_found no_previous'
            elif ! stored_reads_data "$stored"; then printf 'data_format_newer previous_version'
            elif change_waiting; then printf 'conflict change_waiting'; fi ;;
        backup.now)
            if [[ -f $DARBAN_RESTORE_JOURNAL ]]; then printf 'unavailable restore_unfinished'
            elif ! backup_recipient >/dev/null; then printf 'unavailable no_key'
            elif ! command -v age >/dev/null; then printf 'unavailable no_age'; fi ;;
        restore.run)
            if [[ -f $DARBAN_RESTORE_JOURNAL ]]; then printf 'unavailable restore_unfinished'
            elif [[ ${2:-} == --upload ]] && ! restore_upload_file "$3" >/dev/null; then printf 'not_found upload_gone'; fi ;;
        restore.resume|restore.rollback)
            if [[ ! -f $DARBAN_RESTORE_JOURNAL || $(journal_value id) != "${3:-}" ]]; then printf 'not_found no_such_restore'
            elif [[ $1 == restore.resume && $(restore_state) == undoing ]]; then printf 'conflict undoing'
            elif [[ $1 == restore.rollback && $(restore_state) == committed ]]; then printf 'conflict committed'; fi ;;
    esac
}
job_start() {
    # job_start <kind> [argument]...: the job is made and started; its ID is JOB_ID. 1: it was not started, and JOB_WHY
    # says why: busy (another job runs), a reason of job_why_not, with its word in JOB_WORD, or error. 2: usage. The job lock is held
    # by darban-core only while the job is made, never here: the process of the job takes its own locks after this has returned. JOB_FOR and JOB_GEN are the
    # options --actor and --gen; darban-core checks the generation under the job lock, as ca_lock checks it (N30-08).
    local kind=$1 steps actor=root out rc=0
    shift
    steps=$(job_kind_steps "$kind") || { job_bad "No such kind of job: $(safe_text "$kind")"; return 2; }
    job_args_ok "$kind" "$@" || return 2
    if [[ -n ${JOB_FOR:-} ]]; then
        actor=$JOB_FOR
    elif [[ ${SUDO_USER:-} =~ ^[A-Za-z_][A-Za-z0-9_.-]{0,31}$ ]]; then
        actor=$SUDO_USER
    fi
    JOB_ID='' JOB_WHY=error JOB_WORD=$(job_why_not "$kind" "$@")
    if [[ -n $JOB_WORD ]]; then JOB_WHY=${JOB_WORD% *} JOB_WORD=${JOB_WORD#* }; fail "The job $kind cannot run now: $JOB_WORD."; return 1; fi
    out=$(job_core new --kind "$kind" --actor "$actor" --gen "${JOB_GEN:-${DARBAN_GEN-}}" --installed "$SBIN_DIR/darban" --steps "$steps" 2>&1) || rc=$?
    if (( rc != 0 )); then
        case $out in
            'REFUSED: busy'*) JOB_WHY=busy; fail 'Another job is running; only one runs at a time. See it: sudo darban job list --state running' ;;
            'REFUSED: stale'*) fail 'Darban was updated. Quit and run it again.' ;;
            *) fail "The job could not be made: $(safe_text "${out##*ERROR: }")" ;;
        esac
        return 1
    fi
    JOB_ID=$out
    if ! systemd-run --quiet --collect --unit="darban-job-$JOB_ID" --description="Darban job $kind" -- \
        "$SBIN_DIR/darban" job run "$JOB_ID" "$kind" "$@" >/dev/null 2>&1; then
        job_core fail --id "$JOB_ID" --text 'The job could not be started: systemd-run failed.' --code unavailable >/dev/null 2>&1 || true
        fail 'The job could not be started: systemd-run failed.'
        return 1
    fi
}
job_body() {
    # job_body <act_ function or screen> [argument]...: runs in the subshell of run_action. The records it wrote are
    # the result of the job, kept in JOB_RESULT_FILE, since a subshell sets nothing in the process of the job.
    local data='' rc=0
    capture_records data "$@" || rc=$?
    printf '%s' "$data" >"$JOB_RESULT_FILE"
    return "$rc"
}
job_update() {
    # job_update [version]: the update the job is for, or the latest release. job_update --offered <version>: that version
    # only while it is the one the official release offers, looked up again now: another was not what the person saw.
    local version=${1:-} offered=''
    if [[ $version == --offered ]]; then offered=$2 version=''; fi
    if [[ -z $version ]]; then
        check_release || true
        if [[ -n $offered && $RELEASE_STATE == new && $RELEASE_LATEST != "$offered" ]]; then
            fail "The release offered now is v$RELEASE_LATEST, not v$offered. Nothing was changed."
            return "$ACT_CONFLICT"
        elif [[ -n $offered && ( $RELEASE_STATE == current || $RELEASE_STATE == none ) ]]; then
            fail "v$offered is not offered any more. Nothing was changed."
            return "$ACT_NOT_FOUND"
        fi
        case $RELEASE_STATE in
            new) version=$RELEASE_LATEST ;;
            current|none) info "v$DARBAN_VERSION is the latest version; nothing was changed."; return 0 ;;
            *) fail 'The latest release cannot be known now: GitHub did not answer, or its answer is not a version.'; return "$ACT_UNAVAILABLE" ;;
        esac
    fi
    job_body act_update_install "$version"
}
job_do() {
    # job_do <kind> [argument]...: the action the kind stands for. It is the action of the menu and of the commands,
    # not a copy of it; a restore is the restore of "darban restore", with its journal.
    local kind=$1 file
    shift
    if [[ $kind == restore.run && ${1:-} == --upload ]]; then
        file=$(restore_upload_file "${2:-}") || { fail 'The uploaded backup is not there any more: upload it again. Nothing was changed.'; return "$ACT_NOT_FOUND"; }
        shift 2
        set -- "$file" "$@"
    fi
    case $kind in
        geo.refresh) job_body act_update_lists ;;
        dns.refresh) job_body act_update_name_lists ;;
        backup.now) job_body act_backup_now ;;
        restore.run) job_body scr_restore_from "$@" --confirmed ;;
        restore.resume) job_body act_restore_resume "${2:-}" ;;
        restore.rollback) job_body act_restore_rollback "${2:-}" ;;
        # Gets it only: the links keep theirs until link_cert=letsencrypt (act_cert_get).
        cert.get) job_body act_cert_get ;;
        update.run) job_update "$@" ;;
        update.rollback) job_body act_update_rollback ;;
    esac
}
job_run() {
    # job_run <ID> <kind> [argument]...: the process of a job, which systemd-run starts (darban job start). It holds the
    # run file of the job for as long as it lives, so a reader knows by it that the job is still going. A boot, a kill or
    # a crash lets it go, and the next read marks a job that did not end as interrupted. The output goes to the job's file
    # as it comes, cleaned; how it ended is written last, by darban-core and no other part of this tool: an update has
    # replaced the files of this tool by then, and nothing after it takes the CA lock, whose check of the generation
    # (ca_lock, N30-08) would refuse. Nothing here holds a lock while a person is asked: the job asks nobody.
    local id=$1 kind=$2 rc=0 state out result why code
    shift 2
    if [[ ! $id =~ ^[0-9a-f]{32}$ ]] || ! job_kind_steps "$kind" >/dev/null; then job_bad 'job run takes the ID and the kind of a job that was started.'; return 2; fi
    exec {JOB_RUN_FD}>>"$JOBS_DIR/$id.run" || { fail 'The run file of the job cannot be opened.'; return 1; }
    # The flock of the system, whatever else is first in PATH: a reader decides from this lock that the job is alive.
    command -p flock -n "$JOB_RUN_FD" || { fail 'This job is run by another process.'; return 1; }
    out=$(job_core get --id "$id" 2>/dev/null) || out=''
    state=$(awk -F '\t' '$1 == "state" {print $2}' <<<"$out")
    [[ $state == queued ]] || { fail "This job is not waiting to run: it is ${state:-not there}."; return 1; }
    [[ $(awk -F '\t' '$1 == "kind" {print $2}' <<<"$out") == "$kind" ]] || { fail 'This is a job of another kind.'; return 1; }
    # The unit of a job has no SUDO_USER: the audit names who the job is for (audit, lib/ui.sh).
    DARBAN_JOB_ACTOR=$(awk -F '\t' '$1 == "actor" {print $2}' <<<"$out")
    job_core begin --id "$id" || return 1
    DARBAN_JOB_ID=$id
    # Not registered with darban_tmp_register: the subshell of run_action removes what is, when it ends, and these are
    # read after it.
    JOB_RESULT_FILE=$(mktemp) && JOB_RC_FILE=$(mktemp) && JOB_OUT_FILE=$(mktemp) || { job_core fail --id "$id" --text 'No temporary file could be made.' --code internal; return 1; }
    # An uploaded backup holds the CA key in the clear: it goes however the restore ends, before the end is written.
    JOB_UPLOAD_FILE=''
    if [[ $kind == restore.run && ${1:-} == --upload && ${2:-} =~ ^[0-9a-f]{32}$ ]]; then JOB_UPLOAD_FILE=$RESTORE_UPLOADS/$2.tar; fi
    trap 'rm -f -- "$JOB_RESULT_FILE" "$JOB_RC_FILE" "$JOB_OUT_FILE" ${JOB_UPLOAD_FILE:+"$JOB_UPLOAD_FILE"}' EXIT
    { run_action job_do "$kind" "$@"; printf '%s' "$ACTION_RAW_RC" >"$JOB_RC_FILE"; } 2>&1 \
        | tee -- "$JOB_OUT_FILE" | job_core pump --id "$id" || true
    if [[ -n $JOB_UPLOAD_FILE ]]; then rm -f -- "$JOB_UPLOAD_FILE"; fi
    rc=$(<"$JOB_RC_FILE") || rc=1
    [[ $rc =~ ^[0-9]{1,3}$ ]] || rc=1
    result=$(tr '\t\n' ' ;' <"$JOB_RESULT_FILE")
    if (( rc == 0 )); then
        job_core finish --id "$id" --text "$result" || rc=1
    elif (( rc == ACT_PARTIAL )); then
        # Part was done and part was not: never "failed", which says nothing changed (N30-13). An update may have put
        # back an older darban-core, which has no "partial".
        why=$(grep -v '^[[:space:]]*$' "$JOB_OUT_FILE" | tail -n 1) || why=''
        why=${why:-Part of the job was not done: see its output.}
        job_core partial --id "$id" --result "$result" --text "$why" 2>/dev/null \
            || job_core fail --id "$id" --text "Done in part: $why" || true
        return 3
    else
        why=$(grep -v '^[[:space:]]*$' "$JOB_OUT_FILE" | tail -n 1) || why=''
        case $rc in
            "$ACT_INVALID") code=invalid ;;
            "$ACT_CONFLICT") code=conflict ;;
            "$ACT_NOT_FOUND") code=not_found ;;
            "$ACT_UNAVAILABLE") code=unavailable ;;
            *) code=internal ;;
        esac
        job_core fail --id "$id" --text "${why:-The job failed.}" ${code:+--code "$code"} || true
    fi
    if (( rc != 0 )); then return 1; fi
}
job_show() {
    # job_show <ID>: a job for a person, from what darban-core job get says.
    local key value
    while IFS=$'\t' read -r key value; do
        case $key in
            job) kv Job "$value" ;;
            kind) kv Kind "$value" ;;
            state) kv State "$value" ;;
            step) kv Step "$value" ;;
            percent) if [[ $value != - ]]; then kv Percent "$value%"; fi ;;
            actor) kv Actor "$value" ;;
            started) kv Started "$value" ;;
            ended) kv Ended "$value" ;;
            result) kv Result "$value" ;;
            error) kv Error "$value" ;;
            code) kv Code "$value" ;;
            fact) kv "${value%%$'\t'*}" "${value#*$'\t'}" ;;
            output) say "    $value" ;;
        esac
    done
}
job_command() {
    # job_command start|get|list|run [argument]...: darban job.
    local verb=${1:-} json=0 state="" arg out rc=0 id kind jstate step steps percent
    JOB_FOR='' JOB_GEN=''
    local -a words=()
    case $verb in -h|--help|help|'') job_usage; if [[ -z $verb ]]; then return 2; fi; return 0 ;; esac
    shift
    if [[ $verb == run ]]; then job_run "$@"; return; fi
    while (( $# )); do
        arg=$1
        shift
        case $arg in
            --json) json=1 ;;
            --actor)
                [[ $verb == start && ${1:-} =~ ^(root|person:[A-Za-z0-9_-]{1,64}|service:[a-z]{1,16})$ ]] \
                    || { job_bad '--actor is for job start, and takes root, person:ID or service:NAME.'; return 2; }
                JOB_FOR=$1
                shift ;;
            --gen)
                [[ $verb == start && ${1:-} =~ ^[A-Za-z0-9:._-]{1,64}$ ]] || { job_bad '--gen is for job start, and takes a generation.'; return 2; }
                JOB_GEN=$1
                shift ;;
            --state)
                [[ $verb == list && -n ${1:-} ]] || { job_bad '--state is for job list, and takes a state.'; return 2; }
                state=$1
                shift ;;
            # What follows is words, never options: the machine interface passes its words after it.
            --) words+=("$@"); break ;;
            *) words+=("$arg") ;;
        esac
    done
    case $verb in
        start)
            (( ${#words[@]} >= 1 )) || { job_bad 'job start takes the kind of the job.'; return 2; }
            job_start "${words[@]}" || rc=$?
            if (( json )); then
                if (( rc == 0 )); then
                    printf 'job\t%s\t%s\n' "$JOB_ID" "${words[0]}" | "$DARBAN_CORE" cli result --command 'job start' --status ok --exit 0
                elif (( rc == 1 )); then
                    { if [[ -n ${JOB_WORD:-} ]]; then printf 'why\t%s\n' "$JOB_WORD"; fi; } \
                        | "$DARBAN_CORE" cli result --command 'job start' --status failed --exit 1 --reason "${JOB_WHY:-error}"
                fi
            elif (( rc == 0 )); then
                ok "Started job $JOB_ID (${words[0]}). Follow it: sudo darban job get $JOB_ID"
            fi
            return "$rc" ;;
        get)
            (( ${#words[@]} == 1 )) || { job_bad 'job get takes the ID of a job.'; return 2; }
            if (( json )); then
                job_core get --id "${words[0]}" --json && return 0
                "$DARBAN_CORE" cli result --command 'job get' --status failed --exit 1 --reason not_found </dev/null
                return 1
            fi
            out=$(job_core get --id "${words[0]}" 2>&1) || { fail "No job has the ID $(safe_text "${words[0]}")."; return 1; }
            job_show <<<"$out" ;;
        list)
            (( ${#words[@]} == 0 )) || { job_bad 'job list takes no argument.'; return 2; }
            case $state in ''|queued|running|done|failed|partial|interrupted) ;; *) job_bad "$(safe_text "$state") is not a state of a job."; return 2 ;; esac
            if (( json )); then job_core list ${state:+--state "$state"} --json; return; fi
            out=$(job_core list ${state:+--state "$state"}) || return 1
            if [[ -z $out ]]; then info 'No job.'; return 0; fi
            while IFS=$'\t' read -r id kind jstate step steps percent _; do
                if [[ $percent == - ]]; then percent=''; fi
                say "$id  $kind  $jstate  step $step of $steps${percent:+ ($percent%)}"
            done <<<"$out" ;;
        *) job_bad "No such command: job $(safe_text "$verb")"; return 2 ;;
    esac
}
