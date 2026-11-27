#!/bin/bash
# Run by supervisord as the workspace's user, installed by the IDEKube
# sidecar's hook. Provisioning steps and tasks start once the sidecar has
# written the configuration, which may come after the workspace started,
# e.g. when the control plane was out of reach then. Watching revision
# re-runs provision.sh when repositories are added while the workspace
# runs, without re-running template tasks or deleting removed repositories.
run=${IDEKUBE_RUN_DIR:-/run/idekube}
state=${IDEKUBE_TASKS_DIR:-/run/idekube-tasks}
poll=${IDEKUBE_POLL_INTERVAL:-2}
# What an earlier start of the container left says nothing of this one.
rm -f "$state"/*.exit
for log in "$state"/*.log; do
    [ -f "$log" ] && : > "$log"
done
until [ -s "$run/revision" ]; do sleep "$poll"; done
rev=$(cat "$run/revision")
if [ -s "$run/provision.sh" ]; then
    IDEKUBE_TASKS_DIR="$state" /bin/bash "$run/provision.sh"
fi
tasks_pid=""
if [ -s "$run/tasks.sh" ]; then
    IDEKUBE_SKIP_PROVISION=1 IDEKUBE_TASKS_DIR="$state" /bin/bash "$run/tasks.sh" &
    tasks_pid=$!
fi
reap_tasks() {
    [ -n "$tasks_pid" ] || return 0
    if [ ! -r "/proc/$tasks_pid/stat" ]; then
        wait "$tasks_pid" 2>/dev/null || true
        tasks_pid=""
        return 0
    fi
    local stat_line=""
    IFS= read -r stat_line < "/proc/$tasks_pid/stat" 2>/dev/null || true
    case "${stat_line##*) }" in
        Z*|X*|"")
            wait "$tasks_pid" 2>/dev/null || true
            tasks_pid=""
            ;;
    esac
}
cleanup() {
    if [ -n "$tasks_pid" ]; then
        kill "$tasks_pid" 2>/dev/null || true
        wait "$tasks_pid" 2>/dev/null || true
    fi
    exit 0
}
trap cleanup TERM INT
while true; do
    sleep "$poll" &
    wait $! 2>/dev/null || true
    reap_tasks
    cur=$(cat "$run/revision" 2>/dev/null || true)
    if [ -n "$cur" ] && [ "$cur" != "$rev" ]; then
        rev=$cur
        if [ -s "$run/provision.sh" ]; then
            IDEKUBE_TASKS_DIR="$state" /bin/bash "$run/provision.sh"
        fi
    fi
done
