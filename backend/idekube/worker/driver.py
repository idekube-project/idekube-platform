from typing import Protocol

from idekube.gen.idekube.worker.v1 import worker_pb2 as pb


class Driver(Protocol):
    """Makes one cluster match the given specs.

    Every method is idempotent and returns what it observes after acting, so
    the caller converges by calling again until the observation is the one it
    wants. apply_* never returns ABSENT; delete_* returns ABSENT once nothing
    is left.
    """

    async def apply_workspace(self, spec: pb.WorkspaceSpec) -> pb.Observation: ...

    async def delete_workspace(self, workspace_id: str) -> pb.Observation: ...

    async def apply_volume(self, spec: pb.VolumeSpec) -> pb.Observation: ...

    async def delete_volume(self, volume_id: str) -> pb.Observation: ...
