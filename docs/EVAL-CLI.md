# Evaluator command line: protocol `cic-engine-eval/1`

`go/cmd/cic-primitive-eval` is the **process boundary** of the Go evaluator, for callers that must not link the engine (the
Relay is the first). It is an **adapter**: it decodes one request and calls the existing `verdict.EvaluateAndBuild`; every
comparison, coverage rule and verdict is the engine's own. There is no second implementation behind the command line.

## Contract

| | |
|---|---|
| Input | one JSON document on stdin, at most `--max-request-bytes` (default 4 MiB); the wire form of `conformance/differential/verdict/*/input.json` plus `"protocol":1` |
| Output | one JSON document on stdout |
| Success | `{"protocol":1,"engine":{name,version,source},"request_digest":"sha256:…","verdict":<canonical verdict>,"verdict_digest":"sha256:…"}` |
| Rejection | the same envelope with `"error":{"code","message"}` instead of the verdict |
| `request_digest` | sha256 of the **exact request bytes**; a caller compares it with the digest of what it sent |
| `verdict_digest` | sha256 of the verdict's canonical bytes, which are embedded unchanged |
| Exit codes | 0 a verdict was written (a `DRIFT` verdict is still 0) · 2 usage or protocol mismatch · 3 request rejected · 4 internal failure |
| `--version` | prints `{name,version,source,protocol}` and exits 0 |

Rejection codes of the adapter: `E_PROTOCOL`, `E_REQUEST_TOO_LARGE` (no `request_digest`: the request was not fully read),
`E_REQUEST_INVALID` (not JSON, unknown field, trailing data, missing `intent`/`observed`, an incomplete object), `E_PLAN_INVALID`
(a malformed plan, which the engine reports by panicking; it is recovered), `E_INTERNAL`. The engine's own codes
(`E_INCONSISTENT_VERDICT`, …) pass through unchanged.

## What this does not claim

* The request wire form is that of the differential vectors: every intent field is *authored with a value* and every observed
  field carries the coverage the `observation` list names. It cannot express a declared-absent intent field, a schema default or a
  derived intent. Those need a richer wire form (a protocol version of their own).
* JSON object keys that repeat are decoded last-wins by the Go decoder; the request digest still binds the exact bytes sent.
* The binary's identity is **not** asserted by the binary: `engine.source` is the VCS revision it was built from, but a caller
  pins the executable by the digest of its bytes.

## Tests

`go/evalcli` replays every untampered differential verdict vector through the boundary and requires the pinned canonical bytes,
the digests, determinism, the byte-binding of the request digest, the limit boundary (exactly at / one over) and each rejection.
