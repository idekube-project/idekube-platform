#!/usr/bin/env bash
# Issues the certificate of an installation from Let's Encrypt with
# cert-manager and Cloudflare DNS-01: one certificate for $HOST and
# *.$WS_DOMAIN, in the secret $SECRET of the release namespace.
#
#   CLOUDFLARE_API_TOKEN=... ZONE=example.org scripts/cluster/cloudflare-certs.sh up
#   scripts/cluster/cloudflare-certs.sh down
#
# The token needs Zone / Zone / Read and Zone / DNS / Edit on the zone. DNS-01
# needs no inbound connection, so the cluster may be private. Set STAGING=1
# while experimenting: Let's Encrypt limits duplicate certificates to five a week.
set -euo pipefail

CONTEXT=${CONTEXT:-idekube}
NAMESPACE=${NAMESPACE:-idekube}
SECRET=${SECRET:-idekube-tls}
ISSUER=${ISSUER:-letsencrypt-cloudflare}
CERT_MANAGER_VERSION=${CERT_MANAGER_VERSION:-v1.21.3}

k() { kubectl --context "$CONTEXT" "$@"; }

up() {
  : "${CLOUDFLARE_API_TOKEN:?}" "${ZONE:?}"
  local host=${HOST:-idekube.$ZONE} workspaces=${WS_DOMAIN:-$ZONE} server=https://acme-v02.api.letsencrypt.org/directory
  [ "${STAGING:-0}" = 1 ] && server=https://acme-staging-v02.api.letsencrypt.org/directory
  # Let's Encrypt rejects a name that the wildcard already covers.
  local names="\"*.$workspaces\""
  [ "${host#*.}" = "$workspaces" ] || names="\"$host\", $names"

  # Public resolvers for the propagation check: the cluster's own may not see the zone as Cloudflare does.
  helm upgrade --install cert-manager cert-manager --repo https://charts.jetstack.io --version "$CERT_MANAGER_VERSION" \
    --kube-context "$CONTEXT" --namespace cert-manager --create-namespace --set crds.enabled=true \
    --set 'extraArgs={--dns01-recursive-nameservers-only,--dns01-recursive-nameservers=1.1.1.1:53\,8.8.8.8:53}' \
    --wait --timeout 5m >/dev/null

  printf '%s' "$CLOUDFLARE_API_TOKEN" |
    k -n cert-manager create secret generic "$ISSUER" --from-file=api-token=/dev/stdin --dry-run=client -o yaml |
    k apply -f - >/dev/null
  k apply -f - <<EOF
apiVersion: cert-manager.io/v1
kind: ClusterIssuer
metadata:
  name: $ISSUER
spec:
  acme:
    server: $server
    ${EMAIL:+email: $EMAIL}
    privateKeySecretRef: {name: $ISSUER-account}
    solvers:
      - dns01:
          cloudflare:
            apiTokenSecretRef: {name: $ISSUER, key: api-token}
        selector:
          dnsZones: ["$ZONE"]
---
apiVersion: cert-manager.io/v1
kind: Certificate
metadata:
  name: $SECRET
  namespace: $NAMESPACE
spec:
  secretName: $SECRET
  dnsNames: [$names]
  issuerRef: {kind: ClusterIssuer, name: $ISSUER}
EOF
  k -n "$NAMESPACE" wait certificate "$SECRET" --for=condition=Ready --timeout=5m

  cat <<EOF

The certificate is in the secret $NAMESPACE/$SECRET. Serve the release with it:
  --set ingress.host=$host --set ingress.tls.enabled=true --set ingress.tls.secretName=$SECRET \\
  --set workspaces.domain=$workspaces --set workspaces.tlsSecret=$SECRET
EOF
}

down() {
  k -n "$NAMESPACE" delete certificate "$SECRET" --ignore-not-found
  k -n "$NAMESPACE" delete secret "$SECRET" --ignore-not-found
  k delete clusterissuer "$ISSUER" --ignore-not-found
  helm uninstall cert-manager --kube-context "$CONTEXT" --namespace cert-manager --ignore-not-found
  k delete namespace cert-manager --ignore-not-found
}

case ${1:-} in
  up | down) "$1" ;;
  *) echo "usage: $0 up|down" >&2; exit 2 ;;
esac
