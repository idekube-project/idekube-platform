# Agent protocol fixture

The services of idekube.fixture.agent.v1 are a wire protocol: every type they reach is a protocol frame.

```protobuf
syntax = "proto3";
package idekube.fixture.agent.v1;

service AgentService {   // option (idekube.service_authz).principal = AGENT
  rpc Connect(stream AgentFrame) returns (stream ControlFrame) { option (idekube.plugin.core.v1.long_lived_stream) = true; option (idekube.plugin.core.v1.keepalive_interval) = { seconds: 10 }; }
  rpc Register(RegisterRequest) returns (RegisterResponse);   // wrappers are outside the criterion
}
message AgentFrame { string id = 1; oneof body { Hello hello = 2; Heartbeat heartbeat = 3; } }
message Hello { string agent_id = 1; /* inline comment */ reserved 2; map<string, Capacity> capacity = 3; }
message Heartbeat {
  idekube.fixture.core.v1.Health health = 1;   // qualified: resolves
  google.protobuf.Timestamp sent_at = 2;
  Phase phase = 3;
  ...
}
enum Phase { PHASE_UNSPECIFIED = 0; READY = 1; reserved "OLD"; }
message ControlFrame { Command command = 1; idekube.plugin.core.v1.PluginDescriptor plugin = 2 [deprecated = true]; }
```

```go
// Not a proto block: type Command struct{}
```
