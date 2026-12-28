# E2B bridge schemas

The [process](process/process.proto) and [filesystem](filesystem/filesystem.proto)
schemas are exact copies from E2B runtime at
[`17530141eaf09b873dd3fe0707398891fb44c063`][runtime]. Copyright 2023
FoundryLabs, Inc. The schemas and their derived bindings and descriptors use
the [Apache License 2.0](LICENSE).

| File in the E2B repository | SHA-256 |
| --- | --- |
| [`packages/envd/spec/process/process.proto`][process] | `8edd9358c7dbfcad96796b3f0ed8d14c262b8b14d6bc7d5e84d468941511b8e0` |
| [`packages/envd/spec/filesystem/filesystem.proto`][filesystem] | `5024f6f6c9a62cab94e29a209389313fd259c8eaa847b5093356308dc2f711b9` |

`make proto` sets their Go import paths without changing the source files.
The [transfer schema](transfer/transfer.proto) is an ARIES extension under the
[MIT License](../../../../LICENSE-CODE). The [grant listener](../../../../docs/implementation/grpc-bridge.md#grant-services)
registers all three services and rejects unsupported operations before dispatch.

The [test descriptor set](testdata/upstream.pb) comes from the two original
schemas, not the generated Go files. To reproduce it, verify both source
hashes. Then run this command from this directory with `protoc` 29.3:

```sh
protoc -I . --include_imports --descriptor_set_out=testdata/upstream.pb \
    process/process.proto filesystem/filesystem.proto
```

The tests use the set offline to compare descriptors and call all upstream
paths with dynamic Protobuf messages. They also call the three transfer paths
without generated client stubs. The local fixture checks the wire contract,
not sandbox behavior.

[runtime]: https://github.com/e2b-dev/runtime/commit/17530141eaf09b873dd3fe0707398891fb44c063
[process]: https://github.com/e2b-dev/runtime/blob/17530141eaf09b873dd3fe0707398891fb44c063/packages/envd/spec/process/process.proto
[filesystem]: https://github.com/e2b-dev/runtime/blob/17530141eaf09b873dd3fe0707398891fb44c063/packages/envd/spec/filesystem/filesystem.proto
