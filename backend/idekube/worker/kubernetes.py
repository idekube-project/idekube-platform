"""Driver for the cluster the control plane can reach directly."""

from pathlib import Path
from typing import Any

from kubernetes_asyncio import config
from kubernetes_asyncio.client import ApiClient
from kubernetes_asyncio.dynamic import DynamicClient

from idekube.core import settings
from idekube.gen.idekube.worker.v1 import worker_pb2 as pb

from .manifests import (
    WORKSPACE_LABEL,
    ClusterSettings,
    volume_name,
    volume_object,
    workspace_name,
    workspace_objects,
)

FIELD_MANAGER = "idekube"
_NAMESPACE_FILE = Path("/var/run/secrets/kubernetes.io/serviceaccount/namespace")
_DEPLOYMENT = ("apps/v1", "Deployment")
_SERVICE = ("v1", "Service")
_INGRESS = ("networking.k8s.io/v1", "Ingress")
_CLAIM = ("v1", "PersistentVolumeClaim")
_POD = ("v1", "Pod")
# Waiting reasons that do not resolve by waiting.
_FATAL = {
    "ImagePullBackOff",
    "ErrImagePull",
    "InvalidImageName",
    "CrashLoopBackOff",
    "CreateContainerConfigError",
    "RunContainerError",
}


class ClusterError(Exception):
    def __init__(self, status: dict[str, Any]):
        super().__init__(status.get("message", "request failed"))
        self.code: int = status.get("code", 0)

    @property
    def rejected(self) -> bool:
        """The cluster refused the object itself; repeating the request will not help."""
        return self.code in (400, 403, 422)


def _checked(response: Any) -> dict[str, Any]:
    # The dynamic client hands back the API's Status object instead of raising.
    body = response.to_dict()
    if body.get("kind") == "Status" and body.get("status") == "Failure":
        raise ClusterError(body)
    return body


def _seen(phase: pb.Phase, message: str = "") -> pb.Observation:
    return pb.Observation(phase=phase, message=message[:500])


def _pod_state(pod: dict[str, Any]) -> pb.Observation | None:
    status = pod.get("status", {})
    for container in status.get("containerStatuses", []):
        waiting = container.get("state", {}).get("waiting") or {}
        if waiting.get("reason") in _FATAL:
            return _seen(pb.PHASE_FAILED, f"{waiting['reason']}: {waiting.get('message', '')}")
    for condition in status.get("conditions", []):
        if condition["type"] == "PodScheduled" and condition["status"] == "False":
            return _seen(pb.PHASE_PENDING, f"{condition.get('reason', '')}: {condition.get('message', '')}")
    return None


class KubernetesDriver:
    def __init__(self) -> None:
        self._client: DynamicClient | None = None

    async def _api(self) -> DynamicClient:
        if self._client is None:
            try:
                config.load_incluster_config()
            except config.ConfigException:
                await config.load_kube_config()
            self._client = await DynamicClient(ApiClient())
        return self._client

    @property
    def _cfg(self) -> ClusterSettings:
        return settings.get(ClusterSettings)

    @property
    def _namespace(self) -> str:
        if self._cfg.namespace:
            return self._cfg.namespace
        return _NAMESPACE_FILE.read_text().strip() if _NAMESPACE_FILE.exists() else "default"

    async def _apply(self, obj: dict[str, Any]) -> dict[str, Any]:
        api = await self._api()
        resource = await api.resources.get(api_version=obj["apiVersion"], kind=obj["kind"])
        return _checked(
            await api.server_side_apply(
                resource, obj, namespace=self._namespace, field_manager=FIELD_MANAGER, force_conflicts=True
            )
        )

    async def _delete(self, kind: tuple[str, str], name: str) -> None:
        api = await self._api()
        resource = await api.resources.get(api_version=kind[0], kind=kind[1])
        try:
            _checked(await api.delete(resource, name=name, namespace=self._namespace))
        except ClusterError as exc:
            if exc.code != 404:
                raise

    async def _get(self, kind: tuple[str, str], name: str) -> dict[str, Any] | None:
        api = await self._api()
        resource = await api.resources.get(api_version=kind[0], kind=kind[1])
        try:
            return _checked(await api.get(resource, name=name, namespace=self._namespace))
        except ClusterError as exc:
            if exc.code != 404:
                raise
            return None

    async def _pods(self, workspace_id: str) -> list[dict[str, Any]]:
        api = await self._api()
        resource = await api.resources.get(api_version=_POD[0], kind=_POD[1])
        found = await api.get(
            resource, namespace=self._namespace, label_selector=f"{WORKSPACE_LABEL}={workspace_id}"
        )
        return _checked(found).get("items", [])

    async def apply_workspace(self, spec: pb.WorkspaceSpec) -> pb.Observation:
        name = workspace_name(spec.id)
        objects = workspace_objects(spec, self._cfg)
        try:
            applied = [await self._apply(obj) for obj in objects]
        except ClusterError as exc:
            if not exc.rejected:
                raise
            return _seen(pb.PHASE_FAILED, str(exc))
        # Exposure objects the current spec no longer produces.
        produced = {(o["kind"], o["metadata"]["name"]) for o in objects}
        for ingress in (name, f"{name}-public"):
            if ("Ingress", ingress) not in produced:
                await self._delete(_INGRESS, ingress)

        pods = await self._pods(spec.id)
        if not spec.running:
            return _seen(pb.PHASE_STOPPED) if not pods else _seen(pb.PHASE_PENDING)
        deployment = applied[0]
        status = deployment.get("status") or {}
        rolled_out = status.get("observedGeneration", 0) >= deployment["metadata"]["generation"]
        if rolled_out and status.get("updatedReplicas", 0) >= 1 and status.get("readyReplicas", 0) >= 1:
            return _seen(pb.PHASE_READY)
        return next((s for s in map(_pod_state, pods) if s), _seen(pb.PHASE_PENDING))

    async def delete_workspace(self, workspace_id: str) -> pb.Observation:
        name = workspace_name(workspace_id)
        for kind, target in (
            (_INGRESS, f"{name}-public"),
            (_INGRESS, name),
            (_SERVICE, name),
            (_DEPLOYMENT, name),
        ):
            await self._delete(kind, target)
        gone = not await self._pods(workspace_id) and await self._get(_DEPLOYMENT, name) is None
        return _seen(pb.PHASE_ABSENT if gone else pb.PHASE_PENDING)

    async def apply_volume(self, spec: pb.VolumeSpec) -> pb.Observation:
        try:
            claim = await self._apply(volume_object(spec, self._cfg))
        except ClusterError as exc:
            if not exc.rejected:
                raise
            return _seen(pb.PHASE_FAILED, str(exc))
        phase = (claim.get("status") or {}).get("phase")
        if phase == "Lost":
            return _seen(pb.PHASE_FAILED, "the underlying volume was lost")
        return _seen(pb.PHASE_READY if phase == "Bound" else pb.PHASE_PENDING)

    async def delete_volume(self, volume_id: str) -> pb.Observation:
        name = volume_name(volume_id)
        await self._delete(_CLAIM, name)
        gone = await self._get(_CLAIM, name) is None
        return _seen(pb.PHASE_ABSENT if gone else pb.PHASE_PENDING)
