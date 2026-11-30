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

## Mutation (3c.4): what was run and what it does not show

`cargo mutants` was run (in a container, before this pass; the untracked `mutants.out/` is its output): 255 mutants, **196 caught, 37
missed, 6 timeout, 16 unviable**. Per file:

| file | caught | missed | timeout | unviable |
|---|---|---|---|---|
| `engine/src/pathtext.rs` | 143 | 18 | 6 | 7 |
| `engine/src/elemid.rs` | 36 | 6 | 0 | 0 |
| `engine/src/plan_v2.rs` | 17 | 4 | 0 | 5 |
| `engine/src/verdict_v2.rs` | **0** | 9 | 0 | 4 |

What the run does **not** cover: `cli/src/eval.rs` and `engine/src/digest_projection.rs` were not mutated at all. The run used the
`cic-primitive-engine` crate's own tests only, so the CLI vectors (the only tests that compare digests and canonical bytes) did not take part.

Measured by hand in this pass (a mutant applied to the source, then `cargo test -p cic-primitive-engine` and the CLI vector test):
the five `verdict_v2.rs` mutants of `conformance_plan_digest_v2` (`Ok(String::new())`, `Ok("xyzzy")`) and `canonical_bytes`
(`Ok(vec![])`, `Ok(vec![0])`, `Ok(vec![1])`) **survive the engine crate's tests and are killed by the CLI vectors**. They are therefore not
"missed" in the sense of an untested rule; they were outside the run's test scope. The remaining 4 `verdict_v2.rs` survivors (lines 128, 135,
136, 142) are the internal-invariant guards of `evaluate_and_build_v2` and are **not classified** (equivalent or a missing test is undecided).
The 18 + 6 + 4 survivors of `pathtext.rs`, `elemid.rs` and `plan_v2.rs` are also **not classified**.

Counts of killed, lived and not covered, as the closing report needs them: killed 196 (in the engine-crate scope) + 5 (shown by hand), lived 37 - 5 = 32
unclassified, timeout 6, unviable 16, not covered: the whole of `cli/src/eval.rs` and `digest_projection.rs`. **3c.4 stays not proven**
until the run is repeated with the workspace tests in scope and the survivors are classified.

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
