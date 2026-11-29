#!/bin/bash
# Installed by the IDEKube sidecar and run as root by the image's startup.sh,
# before supervisord starts. What it reads is written by the sidecar into
# /run/idekube, which this container mounts read-only.
set -u
run=/run/idekube
user=${USERNAME:-root}
home=$(getent passwd "$user" | cut -d: -f6)
home=${home:-/root}

# Variables: services that supervisord starts get them as they are now;
# shells read them afresh whenever one starts.
conf=$run/supervisord.conf
case "$(supervisord --version 2>/dev/null)" in
    # These expand the setting twice.
    [0-3].* | 4.[0-3].*) conf=$run/supervisord-4.3.conf ;;
esac
if [ -s "$conf" ]; then
    cp "$conf" /etc/supervisor/conf.d/zz-idekube.conf
fi
cat > /etc/profile.d/idekube.sh <<'EOF'
if [ "$(id -u)" != 0 ] && [ -r /run/idekube/env.sh ]; then . /run/idekube/env.sh; fi
EOF
grep -qs 'profile.d/idekube.sh' /etc/bash.bashrc ||
    echo '[ -r /etc/profile.d/idekube.sh ] && . /etc/profile.d/idekube.sh' >> /etc/bash.bashrc

# An SSH session that runs a command starts no shell that reads the above;
# PAM gives every session the variables as they are when it opens.
if [ -f /etc/pam.d/sshd ] && ! grep -qs "$run/environment" /etc/pam.d/sshd; then
    echo "session optional pam_env.so readenv=1 envfile=$run/environment" >> /etc/pam.d/sshd
fi

# SSH keys: sshd asks for them at every login, so that they follow the
# user's profile without a restart. Only the workspace's user gets them.
if [ -f /etc/ssh/sshd_config ]; then
    cat > /usr/local/bin/idekube-keys <<EOF
#!/bin/sh
[ "\$1" = "$user" ] && exec cat $run/ssh/authorized_keys
exit 0
EOF
    chmod 0755 /usr/local/bin/idekube-keys
    keys='AuthorizedKeysCommand /usr/local/bin/idekube-keys %u
AuthorizedKeysCommandUser nobody'
    if grep -qs '^Include /etc/ssh/sshd_config.d/' /etc/ssh/sshd_config; then
        mkdir -p /etc/ssh/sshd_config.d
        echo "$keys" > /etc/ssh/sshd_config.d/idekube.conf
    elif ! grep -qs idekube-keys /etc/ssh/sshd_config; then
        # sshd keeps the first value it reads: before any Match block.
        { echo "$keys"; cat /etc/ssh/sshd_config; } > /etc/ssh/sshd_config.idekube &&
            mv /etc/ssh/sshd_config.idekube /etc/ssh/sshd_config
    fi
fi

# The ssh client reaches the workspace's peers, e.g. the other nodes of its
# cluster, as the sidecar's configuration names them; it reads it at every
# connection, so that one written later counts.
if [ -d /etc/ssh ]; then
    include="Include $run/ssh/config"
    if grep -qs '^Include /etc/ssh/ssh_config.d/' /etc/ssh/ssh_config; then
        mkdir -p /etc/ssh/ssh_config.d
        echo "$include" > /etc/ssh/ssh_config.d/idekube.conf
    elif ! grep -qsx "$include" /etc/ssh/ssh_config; then
        # ssh keeps the first value it reads: before any Host block.
        { echo "$include"; cat /etc/ssh/ssh_config 2>/dev/null; } > /etc/ssh/ssh_config.idekube &&
            mv /etc/ssh/ssh_config.idekube /etc/ssh/ssh_config
    fi
fi

# Ensure freshly provisioned writable volume mount points are usable by the
# workspace user (Kubernetes PVCs often arrive owned by root:root 0755). Only
# chown the mount directory itself when owned by root so existing files on
# shared or pre-populated volumes stay untouched; read-only mounts fail EROFS
# and are skipped cleanly.
user_uid=$(id -u "$user" 2>/dev/null || echo 0)
user_gid=$(id -g "$user" 2>/dev/null || echo 0)
if [ "$user_uid" != 0 ] && [ -f "$run/mounts" ]; then
    while IFS= read -r m; do
        [ -n "$m" ] && [ "$m" != "/" ] && [ ! -L "$m" ] && [ -d "$m" ] || continue
        [ "$(stat -c %u "$m" 2>/dev/null)" = "0" ] || continue
        chown -h "$user_uid:$user_gid" "$m" 2>/dev/null || true
    done < "$run/mounts"
fi

# Git asks the sidecar over its Unix domain socket for repo-scoped credentials
# (kept solely in sidecar memory, never written to disk) and includes the
# sidecar's default commit identity.
mkdir -p /usr/local/bin
cat > /usr/local/bin/idekube-git-credential <<EOF
#!/bin/sh
exec env IDEKUBE_GIT_SOCK="$run/git.sock" /bin/bash "$run/git-credential.sh" "\$@"
EOF
chmod 0755 /usr/local/bin/idekube-git-credential

configure_git() {
    local g=$1
    [ -x "$g" ] || return 0
    "$g" config --system --get-all credential.helper 2>/dev/null | grep -qx /usr/local/bin/idekube-git-credential ||
        "$g" config --system --add credential.helper /usr/local/bin/idekube-git-credential
    "$g" config --system credential.useHttpPath true
    "$g" config --system --get-all include.path 2>/dev/null | grep -qx "$run/gitconfig" ||
        "$g" config --system --add include.path "$run/gitconfig"
}
# Configure every git installation (system and conda/opt) so shells on any PATH
# pick up both the credential helper and default commit identity, while user
# ~/.gitconfig and repository .git/config retain higher precedence.
default_git=$(command -v git 2>/dev/null || true)
[ -n "$default_git" ] && configure_git "$default_git"
for g in /usr/bin/git /usr/local/bin/git /opt/conda/bin/git /opt/conda/envs/*/bin/git /opt/*/bin/git; do
    configure_git "$g"
done

# Lock down /run/idekube-tasks with root ownership and the sticky bit so the
# workspace user can manage their own non-root task state in the top level
# while being unable to rename, remove, or symlink /run/idekube-tasks/root.
if [ -d /run/idekube-tasks ]; then
    chown 0:0 /run/idekube-tasks
    chmod 1777 /run/idekube-tasks
    rm -rf /run/idekube-tasks/root
    mkdir -m 0755 /run/idekube-tasks/root
    chown 0:0 /run/idekube-tasks/root
    chmod 0755 /run/idekube-tasks/root
fi
mkdir -p -m 0700 /var/lib/idekube/tasks
chown 0:0 /var/lib/idekube/tasks
chmod 0700 /var/lib/idekube/tasks

# Root init tasks run synchronously in declaration order before supervisord
# starts services. Under normal startup the sidecar startupProbe guarantees
# $run/revision is already present; if the sidecar opened fail-open, wait up
# to 10s before letting supervisord proceed and deferring to run-root-tasks.sh.
if [ ! -s "$run/revision" ]; then
    for _ in 1 2 3 4 5 6 7 8 9 10; do
        [ -s "$run/revision" ] && break
        sleep 1
    done
fi
if [ -s "$run/revision" ]; then
    if [ -s "$run/root-init.sh" ]; then
        /usr/bin/env -i \
            PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin \
            HOME=/root USER=root LOGNAME=root \
            /bin/bash --noprofile --norc "$run/root-init.sh" || true
    fi
    : > /var/lib/idekube/tasks/.boot-init-ran
fi

# Tasks: supervisord runs non-root tasks as the user once the services have
# started, and root command tasks (or deferred root init on a fail-open start)
# in a dedicated root program with a scrubbed environment.
if [ -d /etc/supervisor/conf.d ]; then
    rm -f /etc/supervisor/conf.d/zz-idekube-root-tasks.conf
    if [ ! -s "$run/revision" ] || [ -s "$run/root-tasks.sh" ]; then
        cat > /etc/supervisor/conf.d/zz-idekube-root-tasks.conf <<EOF
[program:idekube-root-tasks]
command=/usr/bin/env -i PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin HOME=/root USER=root LOGNAME=root /bin/bash --noprofile --norc $run/run-root-tasks.sh
user=root
directory=/root
priority=998
autorestart=false
startsecs=0
stdout_logfile=/run/idekube-tasks/root/.supervisor.log
stdout_logfile_maxbytes=4MB
stdout_logfile_backups=1
redirect_stderr=true
EOF
    fi
    cat > /etc/supervisor/conf.d/zz-idekube-tasks.conf <<EOF
[program:idekube-tasks]
command=/bin/bash $run/run-tasks.sh
user=$user
directory=$home
environment=HOME="$home",USER="$user"
priority=999
autorestart=false
startsecs=0
stdout_logfile=/run/idekube-tasks/tasks.log
stdout_logfile_maxbytes=4MB
stdout_logfile_backups=1
redirect_stderr=true
EOF
fi
