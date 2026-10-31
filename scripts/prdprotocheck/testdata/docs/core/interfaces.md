# Core fixture

```proto
package idekube.fixture.core.v1;

service CoreService {
  rpc Get(GetRequest) returns (Health);
  rpc Describe(google.protobuf.Empty) returns (Descriptor);
  rpc Validate(...) returns (...);
  rpc Report(stream Report) returns (google.protobuf.Empty);
}
message Health { State state = 1; enum State { UNKNOWN = 0; OK = 1; } Health.State previous = 2; }
message Capacity { int64 cpu = 1; }
message Report { repeated Condition conditions = 1; }
message Condition { string type = 1; Status status = 2; }
message Health { string duplicate = 1; }
```

A block without a package statement belongs to the platform package of the module.

```protobuf
service CoreAdminService {
  rpc ListThings(ListThingsRequest) returns (ListThingsResponse);
  rpc GetThing(GetThingRequest) returns (Thing);
  rpc GetHealth(GetThingRequest) returns (Health);
}
message Thing { string id = 1; optional string name = 2; map<string,string> labels = 3; }
extend google.protobuf.MethodOptions { bool marker = 50001; Thing thing = 50002; }
```
