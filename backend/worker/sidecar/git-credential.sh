#!/bin/bash
# Answers git credential queries from the sidecar's read-only credentials file.
# Never stores or erases credentials: the control plane owns them.
[ "${1:-}" = "get" ] || exit 0
creds=${IDEKUBE_GIT_CREDENTIALS:-/run/idekube/git/credentials}
[ -r "$creds" ] || exit 0

input=$(cat)
# First try an exact match so path- or username-specific entries win when present.
out=$(printf '%s\n\n' "$input" | git credential-store --file "$creds" get 2>/dev/null)
case "$out" in
    *password=*)
        printf '%s\n' "$out"
        exit 0
        ;;
esac

# Fallback: match by lower-cased protocol and host, stripping default ports
# and ignoring path= (e.g. credential.useHttpPath=true) or a mismatched username
# embedded in a remote URL (e.g. https://alice@gitlab.example.org/... when
# OAuth authenticates as oauth2).
proto=""
host=""
while IFS='=' read -r k v; do
    case "$k" in
        protocol) proto=${v,,} ;;
        host) host=${v,,} ;;
    esac
done <<EOF
$input
EOF
[ -n "$proto" ] && [ -n "$host" ] || exit 0
case "$proto:$host" in
    https:*:443) host=${host%:443} ;;
    http:*:80) host=${host%:80} ;;
esac
out=$(printf 'protocol=%s\nhost=%s\n\n' "$proto" "$host" | git credential-store --file "$creds" get 2>/dev/null)
case "$out" in
    *password=*)
        printf '%s\n' "$out"
        ;;
esac
exit 0
