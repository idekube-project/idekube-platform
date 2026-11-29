#!/bin/bash
# Run by supervisord as root, installed by the IDEKube sidecar's hook.
# Handles deferred root init (when the sidecar started without configuration
# after its startup patience expired) and runs root command tasks while
# keeping /run/idekube-tasks/root/*.log bounded under 4 MiB.
umask 022
run=${IDEKUBE_RUN_DIR:-/run/idekube}
state=${IDEKUBE_ROOT_TASKS_DIR:-/run/idekube-tasks/root}
inited=${IDEKUBE_ROOT_INITED_DIR:-/var/lib/idekube/tasks}
poll=${IDEKUBE_POLL_INTERVAL:-2}
rotate_every=${IDEKUBE_ROOT_ROTATE_INTERVAL:-30}
max_log=${IDEKUBE_ROOT_MAX_LOG:-4194304}

mkdir -p -m 0755 "$state"
mkdir -p -m 0700 "$inited"

until [ -s "$run/revision" ]; do
    sleep "$poll"
done

if [ ! -e "$inited/.boot-init-ran" ]; then
    if [ -s "$run/root-init.sh" ]; then
        /usr/bin/env -i \
            PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin \
            HOME=/root USER=root LOGNAME=root \
            IDEKUBE_ROOT_TASKS_DIR="$state" \
            IDEKUBE_ROOT_INITED_DIR="$inited" \
            IDEKUBE_ROOT_MAX_LOG="$max_log" \
            /bin/bash --noprofile --norc "$run/root-init.sh" || true
    fi
    : > "$inited/.boot-init-ran"
fi

if [ ! -s "$run/root-tasks.sh" ]; then
    exit 0
fi

rotate_logs() {
    local log size
    for log in "$state"/*.log; do
        [ -f "$log" ] && [ ! -L "$log" ] || continue
        size=$(stat -c %s "$log" 2>/dev/null || echo 0)
        if [ "$size" -gt "$max_log" ]; then
            [ ! -L "$log.1" ] || continue
            rm -f "$log.tmp"
            if tail -c "$max_log" "$log" > "$log.tmp" && mv -f "$log.tmp" "$log.1"; then
                : > "$log"
            else
                rm -f "$log.tmp"
            fi
        fi
    done
}

/usr/bin/env -i \
    PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin \
    HOME=/root USER=root LOGNAME=root \
    IDEKUBE_ROOT_TASKS_DIR="$state" \
    IDEKUBE_ROOT_INITED_DIR="$inited" \
    /bin/bash --noprofile --norc "$run/root-tasks.sh" &
tasks_pid=$!

sleep_pid=""
cleanup() {
    if [ -n "$sleep_pid" ]; then
        kill "$sleep_pid" 2>/dev/null || true
        wait "$sleep_pid" 2>/dev/null || true
    fi
    if [ -n "${tasks_pid:-}" ]; then
        kill "$tasks_pid" 2>/dev/null || true
        wait "$tasks_pid" 2>/dev/null || true
    fi
    exit 0
}
trap cleanup TERM INT

task_alive() {
    kill -0 "$tasks_pid" 2>/dev/null || return 1
    if [ -r "/proc/$tasks_pid/stat" ]; then
        local stat_line=""
        IFS= read -r stat_line < "/proc/$tasks_pid/stat" 2>/dev/null || return 1
        case "${stat_line##*) }" in
            Z*|X*|"") return 1 ;;
        esac
    fi
    return 0
}

while task_alive; do
    sleep "$rotate_every" &
    sleep_pid=$!
    wait -n 2>/dev/null || true
    kill "$sleep_pid" 2>/dev/null || true
    wait "$sleep_pid" 2>/dev/null || true
    sleep_pid=""
    rotate_logs
done
wait "$tasks_pid" 2>/dev/null || true
rotate_logs
