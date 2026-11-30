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

## Protocol 2 (WP-3 draft: `cic-path/1` and `cic-elemid/1`)

Status: implemented in Go (`go/evalcli/v2.go`, `go/plan/plan_v2.go`, `go/verdict/v2.go`); **not** fully in Rust (the Rust peer has the identity, the path text and the plan evaluation `engine/src/plan_v2.rs`, checked on the same
seven pairs; it has no verdict v2, no digest projection and no CLI); **not** the Wire V2 freeze (capability, `authored_absent`, `schema_default`, `expected_keys`
are not carried yet and stay under review). The legacy protocol 1 above is unchanged.

Request: `{"protocol":2,"path_scheme":"cic-path/1","identity_scheme":"cic-elemid/1","profile":"cic-poc-numeric/1","intent":{...},
"observed":{...},"observation":[{"path","coverage"}],"plan":{"scalars":[{"path","compare"}],"collections":[{"path","keys":[{"name","type"}],
"elements":[{"path","compare"}]}]}}`. Every path is the strict canonical ADR 0006 text of field segments (`$.cidr_block`, `$.tags`,
`$.value`); a legacy `/a/b` path is refused (`E_PLAN_INVALID`). A key is declared `{name, type}` (`string` or `integer`) in the schema's
order; an element is found by its `cic-elemid/1` identity, and the observation names element paths as `$.tags[{key="env"}].value`.
The three scheme/profile members are required and must be exactly these values; anything else is `E_PROTOCOL` (exit 2), with no
fallback to the legacy.

Numbers: the profile `cic-poc-numeric/1` is checked on the original token before anything is converted: an integer in its one writing
within plus or minus (2^53 - 1); anything else (`1.0`, `1e2`, a larger integer, a decimal) is `E_NUMERIC_PROFILE` on the `intent` or
`observed` side.

Response: `{"protocol":2,"engine","request_digest","path_scheme","identity_scheme","profile","verdict":<canonical verdict>,"verdict_digest"}`;
the verdict has `verdict_schema_version: 2`, `path_scheme`, `object`, `fields` (paths in `cic-path/1`), `conformance_plan_digest` (the
projection carries the scheme names and the keys in their declared order) and `observation_digest`. A refusal carries `error.code`,
`error.message` and, for an identity fault, `error.side` (`intent` or `observed`). An identity fault is found in the whole list before
any comparison and refuses the whole request (exit 3); an element is matched by the byte equality of its identity text.

The seven verdict-level pairs of `fixtures/elemid/verdict-pairs.json` are run on this path (library, command path `Run`, and the built
binary), each under both orders of both lists.
