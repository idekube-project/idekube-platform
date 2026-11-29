// Package sidecar runs next to every workspace. Its worker's agent pushes it
// what may change while the workspace runs (environment variables, SSH keys
// and peers, provisioning steps, tasks); it writes that where the
// workspace's startup hook and shells read it, and serves the workspace's
// files and tasks. It makes no request of its own.
package sidecar

import (
	_ "embed"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

// Hook is the startup script the image's startup.sh runs before its services.
//
//go:embed hook.sh
var Hook string

// RunTasks starts the workspace's tasks once the configuration is written.
//
//go:embed run-tasks.sh
var RunTasks string

// RunRootTasks runs root template tasks (and deferred root init on fail-open
// starts) under supervisord as root while keeping their logs rotated.
//
//go:embed run-root-tasks.sh
var RunRootTasks string

// GitCredentialHelper answers git credential lookups from the sidecar over
// its Unix domain socket without writing credentials to disk.
//
//go:embed git-credential.sh
var GitCredentialHelper string

// quote is a word the shell reads back as s, whatever s holds.
func quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// Env is the script shells source for the variables.
func Env(env map[string]string) string {
	var b strings.Builder
	b.WriteString("# The workspace's variables, written by the IDEKube sidecar.\n")
	for _, name := range slices.Sorted(maps.Keys(env)) {
		fmt.Fprintf(&b, "export %s=%s\n", name, quote(env[name]))
	}
	return b.String()
}

// Session is the variables as PAM's pam_env reads them for every SSH
// session, commands included, which start no login shell. pam_env drops the
// quotes around a value and joins a line ending in a backslash with the
// next, so such a value is left to the shells.
func Session(env map[string]string) string {
	var b strings.Builder
	for _, name := range slices.Sorted(maps.Keys(env)) {
		if value := env[name]; !strings.HasSuffix(value, `\`) {
			fmt.Fprintf(&b, "%s=\"%s\"\n", name, value)
		}
	}
	return b.String()
}

// What supervisord's configuration parser cuts off as a comment.
var inlineComment = regexp.MustCompile(`\s[#;]`)

// Supervisor is the supervisord section that gives the variables to every
// service it starts, and the variables it cannot express. How a value is
// written depends on the release: up to 4.3, supervisord expands %(...)s in
// this setting twice and splits it with a shlex that knows no escapes and
// strips quotes from both ends of a value; later releases expand it once and
// split it like a POSIX shell. A value the older format cannot express, with
// both kinds of quotes or a quote at either end, is left to the shells, and
// so is one that any release's configuration parser takes for a comment.
func Supervisor(env map[string]string, upTo43 bool) (section string, left []string) {
	percent, quote := "%%", strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace
	if upTo43 {
		percent = "%%%%"
	}
	pairs := make([]string, 0, len(env))
	for _, name := range slices.Sorted(maps.Keys(env)) {
		value := strings.ReplaceAll(env[name], "%", percent)
		if inlineComment.MatchString(value) {
			left = append(left, name)
			continue
		}
		mark := `"`
		if upTo43 {
			if strings.HasPrefix(value, `"`) || strings.HasPrefix(value, "'") ||
				strings.HasSuffix(value, `"`) || strings.HasSuffix(value, "'") ||
				strings.Contains(value, `"`) && strings.Contains(value, "'") {
				left = append(left, name)
				continue
			}
			if strings.Contains(value, `"`) {
				mark = "'"
			}
		} else {
			value = quote(value)
		}
		pairs = append(pairs, name+"="+mark+value+mark)
	}
	if len(pairs) == 0 {
		return "", left
	}
	return "[supervisord]\nenvironment=" + strings.Join(pairs, ",") + "\n", left
}

const provisionFunctions = `state=${IDEKUBE_TASKS_DIR:-/run/idekube-tasks}
# Logs are appended to, so that the sidecar may rotate them under a task.
# A step fetches into a sibling of its directory and moves it in place, so
# that a directory that exists is done and a failed step leaves none.
# Removing a step from the configuration stops syncing it and never deletes
# existing files on disk.
provision() {
    local id=$1 dir=$2
    shift 2
    case $dir in /*) ;; *) dir=$HOME/$dir ;; esac
    if [ -e "$dir" ]; then
        echo 0 > "$state/$id.exit"
        return
    fi
    rm -f "$state/$id.exit"
    (
        set -eo pipefail
        parent=$(dirname "$dir")
        first_new=""
        if [ "$(id -u)" = 0 ]; then
            probe=$parent
            while [ "$probe" != "/" ] && [ "$probe" != "." ] && [ ! -e "$probe" ]; do
                first_new=$probe
                probe=$(dirname "$probe")
            done
        fi
        mkdir -p "$parent"
        tmp=$(mktemp -d "$parent/.idekube.XXXXXX")
        trap 'rm -rf "$tmp"' EXIT
        "$@" "$tmp/files"
        if [ "$(id -u)" = 0 ]; then
            owner=$(stat -c '%u:%g' "$HOME" 2>/dev/null || true)
            if [ -n "$owner" ] && [ "$owner" != "0:0" ]; then
                chown -R "$owner" "$tmp/files"
                if [ -n "$first_new" ]; then
                    walk=$parent
                    while true; do
                        chown "$owner" "$walk"
                        [ "$walk" = "$first_new" ] && break
                        walk=$(dirname "$walk")
                    done
                fi
            fi
        fi
        mv -T "$tmp/files" "$dir"
    ) >> "$state/$id.log" 2>&1
    echo $? > "$state/$id.exit"
}
git_clone() {
    local id=$1 url=$2 ref=$3 mode=$4 shallow=$5 dest=$6
    local args=()
    if [ -n "$ref" ]; then
        args+=(--branch "$ref")
    fi
    if [ "$shallow" = "1" ]; then
        args+=(--depth 1)
        if [ -n "$ref" ]; then
            args+=(--single-branch)
        fi
    fi
    GIT_TERMINAL_PROMPT=0 git -c credential.useHttpPath=true clone "${args[@]}" -- "$url" "$dest"
    if [ "$mode" = "ro" ]; then
        git -C "$dest" remote set-url --push origin no_push
    fi
}
# The agent says where to read the blob, which only a pod of the workspace may ask.
fetch_blob() {
    local url
    url=$(curl -fsS --connect-timeout 10 --max-time 30 --retry 3 --retry-delay 2 \
        --get -H "Authorization: Bearer $IDEKUBE_ACCESS_TOKEN" \
        --data-urlencode "workspace=$workspace" --data-urlencode "blob=$1" "$agent/v1/sidecar/blobs")
    mkdir -p "$2"
    curl -fsSL --connect-timeout 10 --max-time 120 --retry 3 --retry-delay 2 "$url" | tar -xz -C "$2"
}
`

func workspaceProvisionSteps(provision []*workerv1.Provision) []*workerv1.Provision {
	var out []*workerv1.Provision
	for _, p := range provision {
		// clone_only repositories are cloned inside the trusted sidecar
		// container itself so their credentials never cross into the workspace.
		if g := p.GetGit(); g != nil && g.Mode == "clone_only" {
			continue
		}
		out = append(out, p)
	}
	return out
}

// SidecarStepsList formats the step IDs executed by the sidecar itself (such as
// clone_only repositories), one per line, so run-tasks.sh preserves their
// state files and waits for them before launching template tasks.
func SidecarStepsList(provision []*workerv1.Provision) string {
	var b strings.Builder
	for _, p := range provision {
		if g := p.GetGit(); g != nil && g.Mode == "clone_only" && p.Id != "" && !strings.ContainsAny(p.Id, "\r\n") {
			b.WriteString(p.Id + "\n")
		}
	}
	return b.String()
}

func writeProvisionCalls(b *strings.Builder, provision []*workerv1.Provision) {
	for _, p := range provision {
		switch source := p.Source.(type) {
		case *workerv1.Provision_Git:
			mode := source.Git.Mode
			if mode == "clone_only" {
				continue
			}
			if mode == "" {
				mode = "rw"
			}
			shallow := "0"
			if source.Git.Shallow {
				shallow = "1"
			}
			fmt.Fprintf(b, "provision %s %s git_clone %s %s %s %s %s\n",
				quote(p.Id), quote(p.Dir), quote(p.Id), quote(source.Git.Url), quote(source.Git.Ref), quote(mode), quote(shallow))
		case *workerv1.Provision_Fetch:
			fmt.Fprintf(b, "provision %s %s fetch_blob %s\n", quote(p.Id), quote(p.Dir), quote(source.Fetch.Blob))
		}
	}
}

// Provision is the script run at startup and whenever the sidecar revision
// changes to clone new repositories or fetch blobs into the workspace's home.
// Steps whose target directory already exists are skipped, and steps removed
// from the list leave existing files on disk untouched.
func Provision(provision []*workerv1.Provision, agent, workspace string) string {
	steps := workspaceProvisionSteps(provision)
	if len(steps) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, `#!/bin/bash
# The workspace's provisioning steps, written by the IDEKube sidecar.
agent=%s
workspace=%s
`, quote(agent), quote(workspace))
	b.WriteString(provisionFunctions)
	writeProvisionCalls(&b, steps)
	return b.String()
}

// Tasks is the script supervisord runs as the user to put files in place,
// one step after the other, then run the template's non-root tasks, each in
// the background: its init once per home, then its command. Each step and task
// leaves its output in <name>.log and, once done, its status in <name>.exit.
// Steps that fetch ask the agent at agent, as the workspace with its token.
func Tasks(provision []*workerv1.Provision, tasks []*workerv1.Task, agent, workspace string) string {
	steps := workspaceProvisionSteps(provision)
	var nonRoot []*workerv1.Task
	for _, t := range tasks {
		if !t.GetRoot() {
			nonRoot = append(nonRoot, t)
		}
	}
	if len(steps) == 0 && len(nonRoot) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, `#!/bin/bash
# The workspace's tasks, written by the IDEKube sidecar.
agent=%s
workspace=%s
`, quote(agent), quote(workspace))
	b.WriteString(provisionFunctions)
	b.WriteString(`inited=$HOME/.cache/idekube/tasks
mkdir -p "$inited"
task() {
    local name=$1 init=$2 command=$3
    (
        if [ -n "$init" ] && [ ! -e "$inited/$name" ]; then
            bash -lc "$init" || exit
            touch "$inited/$name"
        fi
        if [ -n "$command" ]; then
            exec bash -lc "$command"
        fi
    ) >> "$state/$name.log" 2>&1
    echo $? > "$state/$name.exit"
}
`)
	if len(steps) > 0 {
		b.WriteString("if [ -z \"${IDEKUBE_SKIP_PROVISION:-}\" ]; then\n")
		writeProvisionCalls(&b, steps)
		b.WriteString("fi\n")
	}
	for _, t := range nonRoot {
		fmt.Fprintf(&b, "task %s %s %s &\n", quote(t.Name), quote(t.Init), quote(t.Command))
	}
	b.WriteString("wait\n")
	return b.String()
}

// RootInitTasks renders the script run synchronously as root by 50-idekube.sh
// before supervisord starts services. Each init runs once per container rootfs
// in template declaration order with a scrubbed environment and a 4 MiB
// non-SIGPIPE output cap.
func RootInitTasks(tasks []*workerv1.Task) string {
	var inits []*workerv1.Task
	for _, t := range tasks {
		if t.GetRoot() && t.GetInit() != "" {
			inits = append(inits, t)
		}
	}
	if len(inits) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(`#!/bin/bash
# Root init tasks, run synchronously as root before supervisord starts.
umask 022
state=${IDEKUBE_ROOT_TASKS_DIR:-/run/idekube-tasks/root}
inited=${IDEKUBE_ROOT_INITED_DIR:-/var/lib/idekube/tasks}
max_log=${IDEKUBE_ROOT_MAX_LOG:-4194304}
mkdir -p -m 0755 "$state"
mkdir -p -m 0700 "$inited"
root_init_task() {
    local name=$1 init=$2 has_cmd=$3
    if [ -e "$inited/$name" ]; then
        [ "$has_cmd" = "0" ] && echo 0 > "$state/$name.exit"
        return 0
    fi
    rm -f "$state/$name.exit"
    (
        env -i \
            PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin \
            HOME=/root USER=root LOGNAME=root \
            /bin/bash --noprofile --norc -c "$init"
    ) 2>&1 | { head -c "$max_log" >> "$state/$name.log"; cat > /dev/null; }
    local rc=${PIPESTATUS[0]}
    if [ "$rc" = "0" ]; then
        : > "$inited/$name"
        [ "$has_cmd" = "0" ] && echo 0 > "$state/$name.exit"
    else
        echo "$rc" > "$state/$name.exit"
    fi
}
`)
	for _, t := range inits {
		hasCmd := "0"
		if t.GetCommand() != "" {
			hasCmd = "1"
		}
		fmt.Fprintf(&b, "root_init_task %s %s %s\n", quote(t.Name), quote(t.Init), hasCmd)
	}
	return b.String()
}

// RootCommandTasks renders the script run by supervisord (user=root) after root
// init tasks. Tasks with an init only run their command when the container-rootfs
// init sentinel exists.
func RootCommandTasks(tasks []*workerv1.Task) string {
	var cmds []*workerv1.Task
	for _, t := range tasks {
		if t.GetRoot() && t.GetCommand() != "" {
			cmds = append(cmds, t)
		}
	}
	if len(cmds) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(`#!/bin/bash
# Root command tasks, run by supervisord (user=root) after root init tasks.
umask 022
state=${IDEKUBE_ROOT_TASKS_DIR:-/run/idekube-tasks/root}
inited=${IDEKUBE_ROOT_INITED_DIR:-/var/lib/idekube/tasks}
mkdir -p -m 0755 "$state"
root_command_task() {
    local name=$1 has_init=$2 command=$3
    if [ "$has_init" = "1" ] && [ ! -e "$inited/$name" ]; then
        return 0
    fi
    rm -f "$state/$name.exit"
    (
        exec env -i \
            PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin \
            HOME=/root USER=root LOGNAME=root \
            /bin/bash --noprofile --norc -c "$command"
    ) >> "$state/$name.log" 2>&1
    echo $? > "$state/$name.exit"
}
`)
	for _, t := range cmds {
		hasInit := "0"
		if t.GetInit() != "" {
			hasInit = "1"
		}
		fmt.Fprintf(&b, "root_command_task %s %s %s &\n", quote(t.Name), hasInit, quote(t.Command))
	}
	b.WriteString("wait\n")
	return b.String()
}

// Hosts lists the peers by their aliases, one per line, as MPI's hostfiles
// do.
func Hosts(client *workerv1.SshClient) string {
	var b strings.Builder
	for _, host := range client.GetHosts() {
		b.WriteString(host.Alias + "\n")
	}
	return b.String()
}

// SSHConfig is the ssh client's configuration for reaching the workspace's
// peers by their aliases with the identity at key. Their host keys are not
// checked: a peer's pod, and with it its key, is made anew at every start,
// and its name resolves only within the workspaces' namespace.
func SSHConfig(client *workerv1.SshClient, key string) string {
	var b strings.Builder
	for _, host := range client.GetHosts() {
		fmt.Fprintf(&b, "Host %s\n  HostName %s\n  IdentityFile %s\n  StrictHostKeyChecking no\n"+
			"  UserKnownHostsFile /dev/null\n  LogLevel ERROR\n", host.Alias, host.Hostname, key)
	}
	return b.String()
}

// GitConfig renders a git configuration snippet setting the default author
// identity when present. Included from the system gitconfig so user-level
// ~/.gitconfig and repository .git/config always take precedence.
func GitConfig(id *workerv1.GitIdentity) string {
	if id == nil {
		return ""
	}
	clean := func(s string) string {
		return strings.TrimSpace(strings.Map(func(r rune) rune {
			if r < 0x20 || r == 0x7f {
				return -1
			}
			return r
		}, s))
	}
	quoteGit := func(s string) string {
		r := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
		return `"` + r.Replace(s) + `"`
	}
	name, email := clean(id.GetName()), clean(id.GetEmail())
	if name == "" && email == "" {
		return ""
	}
	var b strings.Builder
	b.WriteString("# The workspace's default git identity, written by the IDEKube sidecar.\n[user]\n")
	if name != "" {
		fmt.Fprintf(&b, "\tname = %s\n", quoteGit(name))
	}
	if email != "" {
		fmt.Fprintf(&b, "\temail = %s\n", quoteGit(email))
	}
	return b.String()
}

// MountsList formats the workspace's volume mount paths, one per line, for the
// startup hook to inspect.
func MountsList(mounts []string) string {
	var b strings.Builder
	for _, m := range mounts {
		if m != "" && !strings.ContainsAny(m, "\r\n") {
			b.WriteString(m + "\n")
		}
	}
	return b.String()
}
