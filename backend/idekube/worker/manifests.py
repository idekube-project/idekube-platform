"""Pure translation of worker specs into Kubernetes objects."""

from typing import Any, Literal

from idekube.core.settings import Section
from idekube.gen.idekube.worker.v1 import worker_pb2 as pb

MANAGED_BY = {"app.kubernetes.io/managed-by": "idekube"}
WORKSPACE_LABEL = "idekube.io/workspace"
SESSION_COOKIE = "idekube_ws"
TICKET_PARAM = "idekube_ticket"
_NGINX = "nginx.ingress.kubernetes.io/"


class ClusterSettings(Section):
    name = "cluster"
    title = "Cluster"

    namespace: str = ""
    """Namespace workspaces run in; empty means the control plane's own."""
    ingress_class: str = "nginx"
    tls_secret: str = ""
    """TLS secret covering the workspace wildcard domain; empty serves plain HTTP."""
    auth_url: str = ""
    """In-cluster URL of this API, called by the ingress to authorize each request.
    Use the fully qualified service name: the ingress does not apply search domains."""
    storage_class: str = ""
    """Default storage class; empty defers to the cluster default."""
    image_pull_policy: Literal["Always", "IfNotPresent"] = "IfNotPresent"
    image_pull_secrets: list[str] = []
    registry_mirrors: dict[str, str] = {}
    """Registry host -> mirror prefix, for air-gapped clusters."""
    cpu_request_percent: int = 10
    """Share of a workspace's CPU limit that is requested from the scheduler."""
    memory_request_percent: int = 25
    """Same, for memory."""
    node_selector: dict[str, str] = {}


def workspace_name(workspace_id: str) -> str:
    return f"ws-{workspace_id}"


def volume_name(volume_id: str) -> str:
    return f"vol-{volume_id}"


def mirrored(image: str, mirrors: dict[str, str]) -> str:
    head, _, rest = image.partition("/")
    if not rest or not ("." in head or ":" in head or head == "localhost"):
        head, rest = "docker.io", image if "/" in image else f"library/{image}"
    return f"{mirrors[head].rstrip('/')}/{rest}" if head in mirrors else image


def _ingress(
    name: str,
    labels: dict[str, str],
    annotations: dict[str, str],
    host: str,
    paths: list[str],
    cfg: ClusterSettings,
) -> dict[str, Any]:
    backend = {"service": {"name": name.removesuffix("-public"), "port": {"name": "http"}}}
    spec: dict[str, Any] = {
        "ingressClassName": cfg.ingress_class,
        "rules": [
            {
                "host": host,
                "http": {"paths": [{"path": p, "pathType": "Prefix", "backend": backend} for p in paths]},
            }
        ],
    }
    if cfg.tls_secret:
        spec["tls"] = [{"hosts": [host], "secretName": cfg.tls_secret}]
    return {
        "apiVersion": "networking.k8s.io/v1",
        "kind": "Ingress",
        "metadata": {"name": name, "labels": labels, "annotations": annotations},
        "spec": spec,
    }


def workspace_objects(spec: pb.WorkspaceSpec, cfg: ClusterSettings) -> list[dict[str, Any]]:
    name = workspace_name(spec.id)
    selector = {WORKSPACE_LABEL: spec.id}
    labels = {**spec.labels, **MANAGED_BY, **selector}

    limits = {"cpu": f"{spec.cpu_m}m", "memory": f"{spec.memory_mb}Mi"}
    requests = {
        "cpu": f"{max(1, spec.cpu_m * cfg.cpu_request_percent // 100)}m",
        "memory": f"{max(1, spec.memory_mb * cfg.memory_request_percent // 100)}Mi",
    }
    if spec.gpu:
        limits[spec.gpu_resource] = str(spec.gpu)

    container: dict[str, Any] = {
        "name": "workspace",
        "image": mirrored(spec.image, cfg.registry_mirrors),
        "imagePullPolicy": cfg.image_pull_policy,
        "ports": [{"name": "http", "containerPort": spec.port}],
        "env": [{"name": k, "value": v} for k, v in sorted(spec.env.items())],
        "resources": {"limits": limits, "requests": requests},
        "readinessProbe": {"tcpSocket": {"port": "http"}, "periodSeconds": 5},
        "volumeMounts": [{"name": volume_name(m.volume_id), "mountPath": m.path} for m in spec.mounts],
    }
    if spec.command:
        container["command"] = list(spec.command)
    if spec.args:
        container["args"] = list(spec.args)

    pod: dict[str, Any] = {
        "containers": [container],
        "volumes": [
            {
                "name": volume_name(m.volume_id),
                "persistentVolumeClaim": {"claimName": volume_name(m.volume_id)},
            }
            for m in spec.mounts
        ],
        "enableServiceLinks": False,
        "automountServiceAccountToken": False,
        "imagePullSecrets": [{"name": s} for s in cfg.image_pull_secrets],
        "nodeSelector": cfg.node_selector,
    }
    if spec.runtime_class:
        pod["runtimeClassName"] = spec.runtime_class

    objects: list[dict[str, Any]] = [
        {
            "apiVersion": "apps/v1",
            "kind": "Deployment",
            "metadata": {"name": name, "labels": labels},
            "spec": {
                "replicas": 1 if spec.running else 0,
                # Volumes are ReadWriteOnce: the old pod must be gone before the new one starts.
                "strategy": {"type": "Recreate"},
                "selector": {"matchLabels": selector},
                "template": {"metadata": {"labels": labels}, "spec": pod},
            },
        },
        {
            "apiVersion": "v1",
            "kind": "Service",
            "metadata": {"name": name, "labels": labels},
            "spec": {"selector": selector, "ports": [{"name": "http", "port": 80, "targetPort": "http"}]},
        },
    ]
    if not spec.host:
        return objects

    proxy = {
        _NGINX + "proxy-body-size": "0",
        _NGINX + "proxy-read-timeout": "3600",
        _NGINX + "proxy-send-timeout": "3600",
    }
    auth = dict(proxy)
    if cfg.auth_url:
        auth |= {
            _NGINX + "auth-url": f"{cfg.auth_url.rstrip('/')}/v1/auth/workspace",
            _NGINX + "auth-always-set-cookie": "true",
            # The key must hold every credential the decision depends on.
            _NGINX + "auth-cache-key": f"$host$cookie_{SESSION_COOKIE}$arg_{TICKET_PARAM}",
            _NGINX + "auth-cache-duration": "200 1m",
        }
        if spec.signin_url:
            auth[_NGINX + "auth-signin"] = spec.signin_url
    objects.append(_ingress(name, labels, auth, spec.host, ["/"], cfg))
    if spec.public_paths:
        objects.append(_ingress(f"{name}-public", labels, proxy, spec.host, list(spec.public_paths), cfg))
    return objects


def volume_object(spec: pb.VolumeSpec, cfg: ClusterSettings) -> dict[str, Any]:
    claim: dict[str, Any] = {
        "accessModes": ["ReadWriteOnce"],
        "resources": {"requests": {"storage": f"{spec.size_mb}Mi"}},
    }
    if storage_class := spec.storage_class or cfg.storage_class:
        claim["storageClassName"] = storage_class
    return {
        "apiVersion": "v1",
        "kind": "PersistentVolumeClaim",
        "metadata": {"name": volume_name(spec.id), "labels": {**MANAGED_BY, "idekube.io/volume": spec.id}},
        "spec": claim,
    }
