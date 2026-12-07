# Measurements

## Embedded module size

Measured from the committed artifact on 2026-11-06 UTC: 1,397,546 bytes uncompressed
and 806,238 bytes with gzip at level 9 and no timestamp.
Reproduce the size check with:

```sh
wc -c < internal/wasm/iceroot_sdk_ffi.wasm
gzip -n -9 -c internal/wasm/iceroot_sdk_ffi.wasm | wc -c
(cd internal/wasm && sha256sum -c SHA256SUMS)
```

The checksum is in `internal/wasm/SHA256SUMS`. The source revision is in `internal/wasm/SOURCE`.

## Signing benchmark method

The previous benchmark notes described x86-64 Linux, 16 cores, Go 1.27.1.
They did not record a measurement date for the current artifact, so no timing figures are retained.
Measure the current module with:

```sh
go test -run '^$' -bench BenchmarkSign -benchtime=3s -count=3 .
```

`BenchmarkSignMessage` measures message signing with an account made from a seed. It reuses the
account and excludes HTTP and account derivation. The calls include the Go/JSON/WebAssembly
boundary, response parsing and call cleanup.

Record the date, platform, Go version, artifact checksum and all three runs when publishing results.
Calls within a runtime are serialized. Measure the application's concurrency and workload separately.

## Validation scope

See [development](development.md) for the test commands and CI configuration.
The repository includes tests for production-artifact signing and sign-in, memory handling,
the transport, keystores and the vote library. Test coverage does not establish that a
particular artifact passed those checks. Record the revision and command output with each run.
