# Element identity of a keyed list: `cic-elemid/1`

Status: **library level implemented** (`go/elemid`, `engine/src/elemid.rs`, shared vectors `fixtures/elemid/`); **the Go evaluation path
is implemented** (protocol 2, `docs/EVAL-CLI.md`: `plan.EvaluateV2`, verdict v2, the CLI); **the Rust peer is implemented as well: the plan evaluation (`engine/src/plan_v2.rs`), verdict v2 and the digest projections (`engine/src/verdict_v2.rs`) and the command `cic-primitive eval`, held to the Go program by the shared vectors `fixtures/verdict-v2/`.** The legacy
identity text (`collection::ElementKey`, protocol 1) reads numbers by their value since `0.3.0` (`docs/EVAL-CLI.md`,
"Numbers"). Which protocol 1 requests are accepted changed with `0.2.0` and `0.3.0`: a historical request may now be refused or
answered otherwise, and its field paths may be spelled otherwise.

## Why
The legacy identity is the text `k=v` in the manner of Go's `fmt %v` (numbers: see `docs/EVAL-CLI.md`, "Numbers"). Measured on the real binary: `100`, `"100"` and `100.0` are one identity;
`true` and `"true"` are one; a missing key, a null key and the string `<nil>` are one; two composite keys can collide
(`name="a",zone="b,zone=c"` and `name="a,zone=b",zone="c"` both give `name=a,zone=b,zone=c`); two elements with one identity are not
refused and the verdict depends on the order of the list.

## The identity
The canonical **ADR 0006 selector text** of the typed key components, in the **schema's** order: `[{key="env"}]`, `[{vlan_id=100}]`,
`[{name="nic-0",zone="eu"}]`. A string value has exactly one spelling (`\"`, `\\`, `\b \f \n \r \t`, lowercase `\u00xx` (two hexadecimal digits of `[0-9a-f]`, no sign, no capital) for the
other control characters, everything else literal UTF-8, no normalization); an integer is `0` or `-?[1-9][0-9]*`; a key name is
non-empty, has no control character and carries a backslash before each of `\ . [ ] { } = ,`. The Engine takes the key declaration
as `[{name, type}]` (`type` is `string` or `integer`), in the schema's order.

## Checks: phases over the whole list
The lowest phase present anywhere in the list decides the code; inside a phase the smaller code; **never the position of an element**.
| Phase | Check | Code |
|---|---|---|
| 1 | protocol and contract version | `E_PROTOCOL` (the CLI) |
| 2 | key declaration | `PATH_EMPTY_NAME`, `PATH_SYNTAX`, `PATH_KEY_UNSUPPORTED` |
| 3 | element is an object | `UNSUPPORTED_SYNTAX` |
| 4 | key present | `PATH_KEY_MISSING` |
| 5, 6 | key null, key type | `PATH_KEY_TYPE` |
| 7 | numeric profile / range | `E_NUMERIC_PROFILE` (PoC), `PATH_INTEGER_RANGE` (64 bits, without the profile) |
| 8 | identity construction | (no refusal) |
| 9 | two elements with one identity, on the intent side and on the observed side separately | `PATH_DUPLICATE_IDENTITY` |
| 10 | matching and conformance | the verdict |
An empty string key is valid (quoted, unambiguous); `null` and a missing key are refused; the string `<nil>` is an ordinary string. The
types never merge. A refused list yields no verdict.

## Versions
`protocol` (the envelope), `verdict_schema_version` (the verdict document and its digest projections) and `path_scheme` (the path and
identity grammar) are separate fields. Protocol 1 means `engine-path/0` and `engine-elemkey/0` (legacy, not eligible for the PoC; a
historical result is reproduced with the executable that made it); protocol 2 means `cic-path/1` and `cic-elemid/1`. Any other combination and any unknown version
is refused; there is no fallback to the legacy.

## Not covered
`item_choice` (a key per case), `set` and `atomic` topologies; the Wire V2 evidence kinds. The integer range of the general identity model is not fixed here: `cic-poc-numeric/1` is a restriction of the PoC.
