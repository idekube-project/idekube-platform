# A fully defined protocol

```protobuf
package idekube.fixture.gateway.v1;
service RelayService {
  rpc Watch(WatchRequest) returns (stream RouteEvent);
}
message WatchRequest { string resume_token = 1; }
message RouteEvent { oneof body { Route upsert = 1; string deleted_id = 2; } google.protobuf.Timestamp at = 3; }
message Route { string id = 1; repeated int32 ports = 2; idekube.plugin.core.v1.HealthStatus.State state = 3; }
```
