#!/bin/bash
# Run by supervisord as the workspace's user, installed by the IDEKube
# sidecar's hook. The tasks start once the sidecar has written the
# configuration, which may come after the workspace started, e.g. when the
# control plane was out of reach then.
run=/run/idekube
state=/run/idekube-tasks
# What an earlier start of the container left says nothing of this one.
rm -f "$state"/*.exit
for log in "$state"/*.log; do
    [ -f "$log" ] && : > "$log"
done
until [ -s "$run/revision" ]; do sleep 2; done
if [ -s "$run/tasks.sh" ]; then
    exec /bin/bash "$run/tasks.sh"
fi
