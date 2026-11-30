# WP-3 acceptance matrix (protocol 2: Engine side)

Status of every WP-3 requirement, one row each, against four separate levels:

* **SPEC**: a normative text states it.
* **CODE**: the implementation exists.
* **WIRED**: it is reachable from the entry point a consumer uses (the built binary), not only from a unit test.
* **PROVEN**: a check that can fail, and was seen to run, covers it.

A level is `yes`, `partial` or `no`; `partial` says what is missing. Nothing here is closed on the strength of "the symbol exists and a
test passes". Where a number was measured in this pass, the command is named; where it is only claimed elsewhere, it says so.

Measured on the Engine branch `feature/wp3b-paths` (PR #70, base `feature/wp3-elemid`). CI evidence is per head SHA and is kept in the
pull request description, because a file cannot contain the SHA of the commit that contains it.

## WP-3c: protocol 2 Engine parity (Go and Rust)

| Id | Requirement | SPEC | CODE | WIRED | PROVEN | Evidence and gap |
|---|---|---|---|---|---|---|
| 3c.1 | Rust verdict v2 equals the Go verdict | yes (`docs/EVAL-CLI.md`, corrected in this pass: it still said the Rust side had none) | yes `engine/src/verdict_v2.rs` | yes `cli/src/eval.rs` | yes for the corpus | `cli/tests/eval_vectors.rs` replays the 58 vectors of `fixtures/verdict-v2/vectors.json` through the built `cic-primitive eval`; a success must equal the Go response (without `engine`). Beyond the corpus: not shown. |
| 3c.2 | Rust plan digest and verdict digest v2: byte and digest parity | yes | yes (`digest_projection.rs`, `verdict_v2.rs`) | yes | yes for the corpus | the digests are members of the compared response. The vector note names an independent Python digest reference; **that reference is not in this repository, so it is not counted** here. |
| 3c.3 | Rust protocol 2 command, accepted on the built binary | yes | yes | yes | yes | `the_shared_protocol_2_vectors` spawns `CARGO_BIN_EXE_cic-primitive` per vector; the seven asymmetric pairs in all four list orders are V01..V07 x {00,01,10,11}. The Go side replays the same file through `Run` (in process); the PR text claims a run through the built Go binary (28/28), **not re-measured in this pass**. |
| 3c.4 | Rust targeted mutation tests | n/a | harness run exists | n/a | **no** | see "Mutation" below. |
| 3c.5 | Contract identities bound: a changed scheme, profile or protocol is refused | yes | yes | yes | yes | vectors `scheme-path`, `scheme-identity`, `scheme-profile` (a different value, `E_PROTOCOL`); `contract-missing-*` (a missing member, `E_REQUEST_INVALID`); the protocol number is pinned per side (`TestAnotherProtocolNumberIsRefusedWithoutAVerdict`, `another_protocol_number_is_refused_without_a_verdict`) because the two programs differ on the code by design. |
| 3c.5a | Strict request reading, identical in Go and Rust | yes (added in this pass) | yes, Go `go/evalcli/strict.go` (858eb22), Rust by `serde(deny_unknown_fields)` | yes | yes | 9 `strict-*` / `contract-*` shared vectors, replayed by both. Measured that they can fail: with the Go `checkShape` call removed, the case, repeated, nested-repeated and missing-observation vectors fail. The Rust refusals were measured on the built binary (6 of 6 refused) before the vectors were added. |
| 3c.5b | A response bound to another request, or with a wrong verdict digest, is refused | partial | **no, not in the Engine** | no | no | the Engine only emits `request_digest` and `verdict_digest`; checking them is the consumer's job (Relay, WP-3d). No Engine-side verifier of a protocol 2 response exists. |
| 3c.6 | Numeric profile: positive and negative vectors, both sides | yes | yes | yes | yes | vectors `decimal`, `exp`, `big-observed`, `limit-ok`, `minus-zero` (shared); Go also pins both boundary values `+-(2^53-1)` and `0` in `TestProtocol2Refusals`. |

## Mutation (3c.4): workspace-level, measured

`cargo mutants` over the six files of the protocol 2 evaluator code (`engine/src/{pathtext,elemid,plan_v2,verdict_v2,digest_projection}.rs`,
`cli/src/eval.rs`), each mutant tested against the **whole workspace** test suite (the engine crate and the CLI vectors), the unmutated baseline
passing. The earlier run (255 mutants, engine crate tests only) did not mutate `cli/src/eval.rs` and `digest_projection.rs` and ran no CLI vector.

**First measurement (the Engine head `ba41861`, PR #71, CI and a local run agree on every mutant): 355 mutants, 280 killed, 34 survived, 13 timeout,
28 non-viable.** Classification, then tests for what was a gap (PR #72; the production code is unchanged, only tests and fixtures were added):

| Group | Survivors / timeouts | Classification | Test added |
|---|---|---|---|
| numeric profile (`profile_ok`, 2 survivors, 4 timeouts of loop steps) | gap | the profile was only tested through whole requests | `fixtures/numeric-profile/vectors.json` (original tokens, limits and their neighbours), `profile_ok` called directly under a deadline |
| `elemid.rs` (6 survivors) | 5 gaps | the order between two different problems in one list; the one spelling of a string value | `engine/tests/elemid_phases.rs` |
| | 1 equivalent | `delete match arm (_, Value::Null)` in `component`: the arm is subsumed by the final `_ => KEY_TYPE` arm | |
| `plan_v2.rs` (3 survivors) | 3 gaps | each rule of `validate` was never broken alone; the observed root's evidence over the observation list was never put against a disagreeing list | `engine/tests/plan_v2_validate.rs`, `engine/tests/plan_v2_evidence.rs` |
| `pathtext.rs` (18 survivors, 10 timeouts) | 27 gaps | U+0020 and the control-character boundary, the escapes b f r t, the `\u00xx` escape, the end of the text, an escaped name character | `engine/tests/pathtext_edges.rs` (every call under a deadline) |
| | 1 equivalent | `match guard ... with true` in `value`: for any other first character the numeric branch returns PATH_SYNTAX at `start`, which is `i`: the same code and offset as the arm `Some(_)` | |
| `eval.rs` (6 survivors, 3 timeouts of `profile_ok`) | 6 gaps | the request size limit was never tested at the limit | `the_request_size_limit_is_exact` (4 MiB - 1, 4 MiB, 4 MiB + 1, twice the limit) |
| `verdict_v2.rs` (1 survivor) | 1 equivalent | `|| to &&` in the internal guard of `evaluate_and_build_v2`: the only writer of `fields` and `consumed` is `plan_v2::classify`, which inserts both under one key, so both sides of the guard are false together; the guard is a defence against a later refactor and cannot be reached by any input | |

**After (PR #72 head `bb772cc`): 355 mutants, 324 killed, 28 non-viable, 3 survived, 0 timeout.** The three survivors are the three equivalents
above. A timeout is not counted as killed: the loop-step mutants that ended in the harness timeout are now failed assertions (the calls run under a
deadline). Not shown: whether the Go program of the Engine, which is not mutated here, holds its peer's invariants to the same degree.

## WP-3d: Relay cross-repository acceptance

State read from `CentralInfraCore/CIC_Relay` `main` at `86ea1ab` (a fresh shallow clone):

| Id | Requirement | SPEC | CODE | WIRED | PROVEN | Evidence and gap |
|---|---|---|---|---|---|---|
| 3d.1 | A separate protocol 2 cross-repository workflow, pinned to an exact Engine SHA | partial | **no** | no | no | the model exists on the Engine side; the bridge breaks on the Relay side: no workflow of `CIC_Relay` (`docgate`, `gate-selftest`, `manifest-check`, `mutation*`, `nightly`, `object-evidence`, `renovate`, `verify`) refers to the Engine binary, and no file other than documentation mentions `cic-primitive-eval`. |
| 3d.2 | Legacy regression: protocol 1 unchanged | yes | yes (Go legacy reader untouched) | yes | yes in the Engine | `TestProtocol1StaysLegacy`; the legacy reader was not edited in this pass. **A "previous protocol 1 cross-repository gate" was not found** in the Relay `main`, in this repository or in the session transcripts; it is not assumed to exist. |
| 3d.3 | Downgrade protection: every protocol change not allowed is refused | partial | partial | n/a | partial | Engine side: no fallback (a request naming another protocol never yields a verdict; pinned per side). The consumer-side rule (accept only protocol 2 in PoC mode, refuse a response of another protocol) is Relay code that does not exist yet. |

## WP-3e: closing evidence

Not closed. Open: 3c.4 (mutation), 3d.1 to 3d.3 (the Relay bridge), and the CI of the final head (kept in the PR description).
The Wire V2 evidence kinds, the Relay client admission and the Wire V2 freeze are outside WP-3.
