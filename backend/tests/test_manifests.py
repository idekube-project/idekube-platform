from idekube.gen.idekube.worker.v1 import worker_pb2 as pb
from idekube.worker.manifests import ClusterSettings, mirrored, volume_object, workspace_objects

SPEC = pb.WorkspaceSpec(
    id="abc123",
    running=True,
    image="ghcr.io/idekube-project/idekube-container-coder:latest",
    port=80,
    env={"B": "2", "A": "1"},
    cpu_m=2000,
    memory_mb=4096,
    gpu=1,
    gpu_resource="nvidia.com/gpu",
    runtime_class="nvidia",
    mounts=[pb.Mount(volume_id="v1", path="/home/idekube")],
    host="abc123.ws.example.org",
    signin_url="https://idekube.example.org/workspaces/abc123/open",
    public_paths=["/ssh"],
)


def _by_name(objects: list[dict]) -> dict[tuple[str, str], dict]:
    return {(o["kind"], o["metadata"]["name"]): o for o in objects}


def test_mirrors_rewrite_only_the_configured_registry() -> None:
    mirrors = {"docker.io": "registry.local/hub", "ghcr.io": "registry.local/ghcr/"}
    assert mirrored("ubuntu:24.04", mirrors) == "registry.local/hub/library/ubuntu:24.04"
    assert mirrored("valkey/valkey:8", mirrors) == "registry.local/hub/valkey/valkey:8"
    assert mirrored("ghcr.io/org/image@sha256:abc", mirrors) == "registry.local/ghcr/org/image@sha256:abc"
    assert mirrored("localhost:5000/image", mirrors) == "localhost:5000/image"
    assert mirrored("quay.io/org/image", mirrors) == "quay.io/org/image"


def test_workspace_objects() -> None:
    cfg = ClusterSettings(
        auth_url="http://idekube.idekube.svc",
        tls_secret="ws-tls",
        registry_mirrors={"ghcr.io": "mirror.local"},
    )
    objects = _by_name(workspace_objects(SPEC, cfg))
    assert set(objects) == {
        ("Deployment", "ws-abc123"),
        ("Service", "ws-abc123"),
        ("Ingress", "ws-abc123"),
        ("Ingress", "ws-abc123-public"),
    }

    deployment = objects["Deployment", "ws-abc123"]["spec"]
    container = deployment["template"]["spec"]["containers"][0]
    assert deployment["replicas"] == 1 and deployment["strategy"] == {"type": "Recreate"}
    assert container["image"] == "mirror.local/idekube-project/idekube-container-coder:latest"
    assert container["env"] == [{"name": "A", "value": "1"}, {"name": "B", "value": "2"}]
    assert container["resources"] == {
        "limits": {"cpu": "2000m", "memory": "4096Mi", "nvidia.com/gpu": "1"},
        "requests": {"cpu": "200m", "memory": "1024Mi"},
    }
    assert container["volumeMounts"] == [{"name": "vol-v1", "mountPath": "/home/idekube"}]
    assert deployment["template"]["spec"]["runtimeClassName"] == "nvidia"

    private, public = objects["Ingress", "ws-abc123"], objects["Ingress", "ws-abc123-public"]
    annotations = private["metadata"]["annotations"]
    assert (
        annotations["nginx.ingress.kubernetes.io/auth-url"] == "http://idekube.idekube.svc/v1/auth/workspace"
    )
    assert annotations["nginx.ingress.kubernetes.io/auth-signin"] == SPEC.signin_url
    # Every credential the auth decision reads must be part of the cache key.
    key = annotations["nginx.ingress.kubernetes.io/auth-cache-key"]
    assert all(part in key for part in ("$host", "$cookie_idekube_ws", "$arg_idekube_ticket"))
    assert private["spec"]["tls"] == [{"hosts": ["abc123.ws.example.org"], "secretName": "ws-tls"}]
    assert not any("auth" in name for name in public["metadata"]["annotations"])
    assert [p["path"] for p in public["spec"]["rules"][0]["http"]["paths"]] == ["/ssh"]
    assert public["spec"]["rules"][0]["http"]["paths"][0]["backend"]["service"]["name"] == "ws-abc123"


def test_stopped_and_unexposed_workspace() -> None:
    spec = pb.WorkspaceSpec()
    spec.CopyFrom(SPEC)
    spec.running, spec.host, spec.gpu = False, "", 0
    objects = _by_name(workspace_objects(spec, ClusterSettings()))
    assert set(objects) == {("Deployment", "ws-abc123"), ("Service", "ws-abc123")}
    deployment = objects["Deployment", "ws-abc123"]["spec"]
    assert deployment["replicas"] == 0
    assert "nvidia.com/gpu" not in deployment["template"]["spec"]["containers"][0]["resources"]["limits"]


def test_volume_object_storage_class_precedence() -> None:
    claim = volume_object(pb.VolumeSpec(id="v1", size_mb=2048), ClusterSettings())
    assert claim["metadata"]["name"] == "vol-v1"
    assert claim["spec"]["resources"]["requests"]["storage"] == "2048Mi"
    assert "storageClassName" not in claim["spec"]
    cfg = ClusterSettings(storage_class="fast")
    assert volume_object(pb.VolumeSpec(id="v1", size_mb=1), cfg)["spec"]["storageClassName"] == "fast"
    chosen = pb.VolumeSpec(id="v1", size_mb=1, storage_class="slow")
    assert volume_object(chosen, cfg)["spec"]["storageClassName"] == "slow"
