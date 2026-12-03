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

### CI-measured on the unified acceptance head, and the check of the three equivalents (2026-12-02)

**Measured.** Head `109d3e2b57b7b21bef3c5e29e2f2335e422b9860` (`integration/wp3-acceptance`: #70 `ba41861`, plus #71 `205ee0a` and #72 `c9a30c5` as ordinary merges; `engine/src` is byte-identical to #70). The `mutation` workflow, two successful runs on that exact head (46958422021 by dispatch, 46958056292 by pull_request; check-runs `headSha` equal to the head): **355 of 355 mutants tested, 324 caught, 3 missed, 0 timeout, 28 unviable.** The missed and timeout lists are identical across the two runs. The `gate` (46958413540) and `docgate` (46958056368) are green on the same head. The figure above (`bb772cc`) was a local measurement; this one is the CI measurement, on one head that carries both the workflow and the corrected tests. Commits after `109d3e2` on this branch change documents only.

**The three survivors, checked against the code (not against this document).**

| Survivor | Result of the check |
|---|---|
| `elemid.rs:136` delete `(_, Value::Null)` in `component` | Equivalent. After the early returns, the arms are `(String, Str)`, `(Integer, Int)`, `(Integer, BigInt)` and `_ => KEY_TYPE`. A `Null` matches no arm but the wildcard, which returns the same code `KEY_TYPE`. Same result for every input. |
| `pathtext.rs:211` guard `*c == '+' \|\| *c == '-' \|\| digit(*c)` replaced by `true` in `value` | Equivalent. For a first character outside the guard, the numeric branch sets `start = i`, reads no sign, advances over no digit (`digit(r[i])` is false), and returns `SYNTAX` at `start`; the arm `Some(_)` returns `SYNTAX` at `i`. Same code, same offset, for every input. |
| `verdict_v2.rs:136` `\|\|` to `&&` in the consistency guard of `evaluate_and_build_v2` | **Not equivalent in the strict sense; unreachable by construction.** `fields` and `consumed` are written only in `plan_v2::classify`, under the same key (`path.to_string()`), and are never removed from. Their key sets are therefore always equal, so neither operand of the guard can be true and the two operators give the same result on every reachable state. The guard is a defence against a later refactor; no input of the public function can reach it. A test that kills this mutant needs the check separated into a function that takes an inconsistent result (a refactor, not made here). |

This verifies the classification written above; it does not change it. It is a reading of the code, not an exhaustive differential run over the mutants.

## WP-3d: Relay cross-repository acceptance

**Correction.** The first version of this section read `CentralInfraCore/CIC_Relay` `main` at `86ea1ab`, which predates the integration; the work lives on
`integration/o1` (CIC_Relay PR #236, verified head `44ec7c6`). Read there, the bridge exists in large part. State below: CIC_Relay PR #240 (a protocol 2
gate and the response-binding acceptance, stacked on `integration/o1`), head `9365c1c0dcde0f0312e6532b0dc88a7a0ea46371`, and this repository's PR #70
head `ba41861884c3efe37643ae68e2c49e57ce401979` as the pinned Engine.

| Id | Requirement | SPEC | CODE | WIRED | PROVEN | Evidence |
|---|---|---|---|---|---|---|
| 3d.1 | A separate protocol 2 cross-repository workflow, pinned to an exact Engine SHA | yes | yes (`engine-cross-repo-v2.yml`, the 40-hex SHA of #70) | yes | yes | the job `evaluator-boundary-v2` is green on #240 `9365c1c`; the unmerged Engine commit is pinned by owner decision (the integration acceptance is a precondition of the merge) |
| 3d.2 | Legacy regression: protocol 1 unchanged | yes | yes (the legacy gate and its `1501043` pin untouched) | yes | yes | the job `evaluator-boundary` is green on the same head |
| 3d.3 | Downgrade protection and response binding, on the real Engine | yes | yes (`pkg/enginecli`, a client that speaks protocol 2 only) | yes | yes | `TestRealEngineV2ResponseBinding`: the unchanged answer accepted; the answer of another request refused; request digest, verdict digest, verdict content, path scheme, identity scheme, numeric profile, verdict schema version and a protocol downgrade each refused (13 cases, each measured to change the answer). 16 of 16 local, and the whole check list of #240 green: 16 successful, 1 skipped (the Rust shard placeholder) |

A finding of this work: the Relay protocol 2 acceptance did not pass against `ba41861` at first (the key declaration was serialised as `Name`/`Type`, the
Engine reads `name`/`type` case-exactly); fixed in #240. Not shown: that a verdict whose content and digest are both rewritten consistently is refused
(by design the client proves integrity and binding, the semantics stay the Engine's).

## WP-3e: closing evidence

Open: the final CI of the Engine PRs #71 and #72 (kept in their descriptions), and the Wire V2 evidence kinds, the Relay client admission and the Wire V2
freeze, which are outside WP-3. Closed in this document: 3c.4 (the workspace-level mutation acceptance, above), and 3d.1 to 3d.3.
