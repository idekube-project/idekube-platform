import pytest

from idekube.gen.idekube.worker.v1 import worker_pb2 as pb
from idekube.worker.kubernetes import ClusterError, _checked, _pod_state


class _Response:
    def __init__(self, body: dict) -> None:
        self.body = body

    def to_dict(self) -> dict:
        return self.body


def test_a_status_failure_is_an_error_not_an_object() -> None:
    assert _checked(_Response({"kind": "Deployment"})) == {"kind": "Deployment"}
    with pytest.raises(ClusterError) as missing:
        _checked(_Response({"kind": "Status", "status": "Failure", "code": 404, "message": "not found"}))
    assert (missing.value.code, missing.value.rejected, str(missing.value)) == (404, False, "not found")
    with pytest.raises(ClusterError) as invalid:
        _checked(_Response({"kind": "Status", "status": "Failure", "code": 422, "message": "bad quantity"}))
    assert invalid.value.rejected


def test_pod_state_tells_waiting_from_stuck() -> None:
    assert _pod_state({"status": {"phase": "Pending"}}) is None
    unschedulable = {
        "status": {
            "conditions": [
                {"type": "PodScheduled", "status": "False", "reason": "Unschedulable", "message": "0/3 nodes"}
            ]
        }
    }
    seen = _pod_state(unschedulable)
    assert seen is not None and (seen.phase, seen.message) == (pb.PHASE_PENDING, "Unschedulable: 0/3 nodes")
    pulling = {
        "status": {
            "containerStatuses": [{"state": {"waiting": {"reason": "ImagePullBackOff", "message": "denied"}}}]
        }
    }
    seen = _pod_state(pulling)
    assert seen is not None and (seen.phase, seen.message) == (pb.PHASE_FAILED, "ImagePullBackOff: denied")
