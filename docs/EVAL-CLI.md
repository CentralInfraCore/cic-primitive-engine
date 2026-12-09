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
`E_REQUEST_INVALID` (not JSON, unknown field, trailing data, missing `intent`/`observed`, an incomplete object, a document nested deeper than 256 container levels), `E_PLAN_INVALID`
(a malformed plan, which the engine reports by panicking; it is recovered), `E_INTERNAL`. The engine's own codes
(`E_INCONSISTENT_VERDICT`, …) pass through unchanged.

## What this does not claim

* The request wire form is that of the differential vectors: every intent field is *authored with a value* and every observed
  field carries the coverage the `observation` list names. It cannot express a declared-absent intent field, a schema default or a
  derived intent. Those need a richer wire form (a protocol version of their own).
* A repeated JSON member name is refused (`E_REQUEST_INVALID`, "Names written once"); the request digest binds the exact bytes sent.
* The binary's identity is **not** asserted by the binary: `engine.source` is the VCS revision it was built from, but a caller
  pins the executable by the digest of its bytes.

## Tests

`go/evalcli` replays every untampered differential verdict vector through the boundary and requires the pinned canonical bytes,
the digests, determinism, the byte-binding of the request digest, the limit boundary (exactly at / one over) and each rejection.

## Versions

`engine.version` names the behaviour of the evaluator: it changes when the same request bytes can get another answer. The
executable's identity for a caller stays the digest of its bytes.

| Version | Behaviour |
|---|---|
| `0.1.0` | as pinned by the 2026-12-05 baseline |
| `0.2.0` | planned collections are judged by their own coverage; an entry binds what lies below its path. A list verdict is recorded where the elements cannot say it; requests that `0.1.0` answered may now be refused (`E_COVERAGE_CONTRADICTION`, `E_VALUE_TYPE`, `E_ELEMENT_IDENTITY`, `E_PLAN_INVALID`, `E_REQUEST_INVALID`) or get another object verdict (`INCOMPLETE`, `DRIFT`, `OBSERVED_ABSENT`). One change goes towards agreement: a nested scalar with an observed entry of its own, below a parent without one, was `NOT_COMPARABLE` (object `DRIFT`) in `0.1.0` and is compared in `0.2.0`, so it can be `CONFORMANT`. The rules are in the next section |

| `0.3.0` | one name per protocol 1 path; a coverage and the observed value may not contradict each other; a selector must name one element; observation paths and request text are checked. `verdict_schema_version` is raised. See "Since `0.3.0`" below |

**Compatibility.** The members of requests and responses are those of `0.1.0`; their meaning, the set of accepted requests and
`verdict_schema_version` are not. `0.1.0` and `0.2.0` wrote version `1` (protocol 1) and `2` (protocol 2); `0.3.0` writes `3` and
`4`, as `docs/VERDICT-SCHEMA.md` requires. A caller that checks the version refuses the new verdicts until it is changed to accept
them. A stored verdict is not re-evaluated, re-signed or relabelled: verdicts of two evaluator versions for the same request are
two different measurements. A caller that pins the executable has to pin the new bytes, and a producer that plans a list has to
name its coverage. This applies to the legacy protocol 1 too.

### Since `0.3.0`

* **One name per path (protocol 1).** A path is looked up without its leading `/`, in planned paths and observation entries
  alike. A path the observation names twice, in either spelling, is `E_REQUEST_INVALID` in the command whatever the coverages are,
  because the command checks the list before it judges coverage; the library (`plan.Observation`) answers the same two entries with
  `E_COVERAGE_CONTRADICTION` when it is called without the command. An entry that names no path is `E_REQUEST_INVALID`.
* **Coverage and value agree (both protocols).** For a compared path, and for every recorded entry of an element or object on the
  way to it: `observed` needs the value to be there and `absent` needs it not to be there, else `E_COVERAGE_CONTRADICTION`. An
  element that is in the intent only is therefore `absent` (or not covered), never `observed`. The command also refuses a planned
  top level field that is covered `absent` and carried in `observed`.
* **Numbers (protocol 1 and the library).** See "Numbers" below.
* **A selector names one element (protocol 1).** A `{...}` segment of a planned path that matches more than one element of a
  side, or elements whose keys differ in JSON type between the sides, is `E_ELEMENT_IDENTITY`; this holds for scalar paths, list
  paths and element field paths.
* **An element entry is spelled as the element is (protocol 1).** An observation entry below a planned collection whose next
  segment is a `{...}` has to name an element of one of the two sides in the spelling the identities are written in: the key
  names in sorted order, each value as Go prints it (`{a=1,b=2}`, `{k=1}`). `{k=1.0}` for the element `{k=1}`, `{b=2,a=1}`
  for `{a=1,b=2}`, or an element neither side holds is `E_REQUEST_INVALID`: such an entry binds nothing, so its coverage used to be
  dropped without a word (an `absent` or `observed` claim about an element then had no effect). A string key `"1.0"` is the
  identity `{k=1.0}` and is spelled so. This is a breaking change of the accepted requests; the library refuses the same way
  (`E_REQUEST_INVALID`, side `observed`) in both languages, and `Observation` gains a `Paths` / `paths` accessor.
* **Observation paths (protocol 2).** Every entry has to be a `cic-path/1` path (`E_REQUEST_INVALID`), also one that no planned
  path uses.
* **Text (both protocols).** A request that is not UTF-8, or holds a surrogate escape without its pair, is `E_REQUEST_INVALID`.
  A paired surrogate escape means the character it names.
* **Entries above a list (both protocols).** The agreement of coverage and value also holds for a recorded entry above a planned
  list that has no element.

## Names written once (protocol 1, since `0.3.0`)

A request that repeats a member name in any object, or names a declared member in another case, is `E_REQUEST_INVALID`: the
decoder would otherwise keep one of the values and drop the other unseen, while `request_digest` covers both. Protocol 2 and the
Rust reader refused this already.

## Numbers (since `0.3.0`)

**Refused before evaluation** (`E_REQUEST_INVALID`; the command exits 3 and the message names the side, the place and the
reason): **a number of more than 4096 digits** (every digit of its text counts: integer part, fraction and exponent), `NaN`, an infinity, a literal with a fraction or an exponent outside the range of a 64-bit float (`1e400`), and a literal that is not zero and reads
as zero (`1e-400`, `2e-324`). The command checks every number of `intent` and `observed` as sent, planned or not, whatever its
coverage. The Go and Rust libraries return a `Refusal` with the same code and the side, in both protocols' evaluation
functions, for every value the materialized objects hold; an observed value under another coverage than `observed` is not held
and so not seen by them. The Rust value tree
has no value for an underflow, so there it is refused by the reader (`E_MALFORMED_DOCUMENT`, `R-READ-NUMBER-UNDERFLOW`) before a
value exists; a caller that builds values itself has to make this check itself.

**Order of refusals.** The request document (syntax, shape, protocol, text) comes first, then the numbers, then the plan, the
observation and the coverage, and element identity last. A request with an unacceptable number and a missing key is
`E_REQUEST_INVALID`.

For protocol 2 the command reads `intent` and `observed` as documents before it looks at the protocol, the numbers or the plan: a value that
is not an object (an array, a string, a number), a repeated member name at any depth and an unpaired surrogate escape are
`E_REQUEST_INVALID` first, in both programs. A `null` is a missing member, named after the protocol: a request with a wrong scheme or profile
and a null state is `E_PROTOCOL`, one with a null state alone `E_REQUEST_INVALID`. A compare type that is neither `exact` nor `numeric` is
`E_PLAN_INVALID` in both programs (a plan that is not well formed), named where the plan is validated, after the observation entries and
the states have been read. `fixtures/parity/vectors.json` pins these orders for the Go and the Rust command alike.

**Identity text (protocol 1, `{...}` selectors included).** An integer literal stays exact, however large. Any other number is
a 64-bit float: a whole one within ±(2^53 − 1) is written as that integer (`1`, `1.0`, `1e0` are `1`; `1000000.0` is
`1000000`; `-0.0` is `0`); a whole one beyond that range has no identity (`E_ELEMENT_IDENTITY`: the float does not say which
integer was written), so `1e23` and `9007199254740993.0` cannot be keys, while the integer literal `9007199254740993` can; a
number with a fraction is written as the shortest text of its float. As a compared value, not a key, such a number is accepted.

**A key is never rounded.** A literal with a fraction or an exponent can be a key only if its decimal value is that of the
shortest text of the float it reads as: `0.1`, `0.10` and `15e-1` can, `1.00000000000000001` and `0.1000000000000000000001`
cannot (`E_ELEMENT_IDENTITY`). The binary value of the float plays no part.

**Compared values.** Comparison is not identity. `numeric` compares **decimal values**, the same in Go and Rust: a number as
written; a float a library caller built as the decimal of its shortest text (`0.1` is one tenth, not its binary value; a `float32` is widened to a float64 first, so `float32(0.1)` is `0.10000000149011612`); a
string by what it spells. So `0.1` equals `"0.1"` and `"1/10"`, and `1.0` differs from `1.00000000000000001`. `exact` writes
both values in the canonical form first: an integer literal stays exact, **any other number is rounded to a 64-bit float**, so
`1.00000000000000001` and `1` are `exact`-equal. This is the limit of the model: lossless decimal `exact` comparison does not
exist.

**Reading a literal.** A number literal of a request is converted from its exact decimal value (Go: `math/big`, `canonical.ReadFloat`), never
through `strconv.ParseFloat`, whose slow path reads an integer part of more than 800 digits at the wrong place value in Go 1.25 and 1.26
(fixed in 1.27): the range of a float is the contract's, not a toolchain's. A literal whose mantissa is zero is zero whatever its exponent
(`0e9223372036854775808`), and is not converted.

**Resource limit.** 4096 digits for a number, checked before any conversion; an integer within it stays exact, also beyond the
range of a float. A string is not read as a number, and is `NOT_COMPARABLE` under `numeric` also against itself, if it has more
digits than that (in a text with a `0x` prefix the letters `a`-`f` are digits too, and so is the prefix's `0`), or if it ends in `e`, `E`, `p` or `P`, an optional sign and digits whose
value is over 8192 (a `_` between the digits is read past: `"1e1_8193"` is over it), or if it is a fraction `a/b` with a side that has a leading zero followed by a digit or an underscore
(`"12/014"`: Go would read an octal 12, another reader a decimal 14; `"0/5"` and `"0x1/3"` are read) (so `"1e8192"` is read and `"1e8193"`, `"0e9999999"` and `"1p10000001"` are not); a hexadecimal text whose
last digit run follows an `e` is read that way too. Under `exact` a string is an ordinary string. A number literal of the request
has no such limit: its mantissa is zero, or its exponent is bounded by the range of a float.

The library function `Compare` (Go) / `compare` (Rust) is not the request check: for a literal outside the range of a float (`37E8192` as
a string, for instance) the two may answer differently when called directly. The evaluator and both commands refuse such a number
(`E_REQUEST_INVALID`) before any comparison, so a verdict is never built on it. A caller of `Compare` alone has to check the number first.

**Library changes (breaking, `0.3.0`).** The Rust `elemid::KeyKind::Other` carries the declared type as written (`Other(String)`), so the
type loses `Copy`: the plan digest binds the text of a key type that has no encoding, as the Go library does (it wrote `other`). The Rust
`reader::Value` has a new variant, `Decimal`, for a literal its `f64` does not
hold (and for one over the digit limit): a caller matching the enum has to handle it, and such a value is not `==` the `Float`
it reads as. In both libraries `numeric` no longer compares the binary value of a float: a float and the string of its binary
expansion, equal before, differ now, and `0.1` and `"0.1"`, different before, are equal.

The protocol 2 command is unchanged: integers within ±(2^53 − 1) in one writing (`E_NUMERIC_PROFILE`).

**Historical reproduction.** Field paths of protocol 1 verdicts can differ from those of `0.1.0` (`/l/{k=1e+06}/v` is now
`/l/{k=1000000}/v`), and so does `verdict_digest`. A historical result is reproduced with the executable that made it, not with
this one.

## Lists and their observation (both protocols)

A planned collection is a keyed list with at least one compared element field (protocol 1: the `map` topology with at least one key);
no planned path is repeated or lies inside another planned path, and the same holds for the element paths of one collection.
A planned path is at most 4096 bytes and 64 segments. Protocol 1: a path has at most one leading `/`, no empty segment (the
root and a trailing `/` are no planned paths), `a` and `/a` are one path, and a key name holds none of `/ , = { }`. Anything
else is `E_PLAN_INVALID`. Protocol 2 paths are read by the grammar of `cic-path/1`: an escaped separator is part of a name.

The observation list names a path once (protocol 1: in either spelling) with one of the four coverages; anything else is
`E_REQUEST_INVALID`.

Refused, whatever the coverage says, where the value is readable: a list path holding anything but a list, `null` included, and a
planned path whose parent is present and is not an object (`E_VALUE_TYPE`); an element without an identity (protocol 2: the
`cic-elemid/1` codes; protocol 1: `E_ELEMENT_IDENTITY`, which also covers a key that is missing, `null`, composite, holds `,` or `/`,
is repeated, or differs in type between the two sides). The value of a planned list, and the parent of a nested planned scalar,
stay readable whatever their coverage; every other observed value, arrays included, is read only when covered `observed`.

The list itself is covered by the observation entry of the list path (none: `unobserved`). Its own verdict, under the list path:

| coverage | observed side | list verdict |
|---|---|---|
| `unobserved`, `unknown`, none | any | `UNOBSERVED` |
| `absent` | missing | `DRIFT` if the intent holds the list, else `OBSERVED_ABSENT` |
| `absent` | present | refused, `E_COVERAGE_CONTRADICTION` |
| `observed` | missing | refused, `E_COVERAGE_CONTRADICTION` |
| `observed` | no element on either side | `CONFORMANT` if the intent holds the list, else `DRIFT` |
| `observed` | an element on one side only whose element fields show no difference | `DRIFT` |
| `observed` | otherwise | none: the element verdicts say it |

An entry binds what lies below its path (and, since `0.3.0`, has to agree with the observed value): under a path recorded `absent`, `unobserved` or `unknown` no compared path may be
covered `observed`, and under `unobserved` or `unknown` none `absent` (`E_COVERAGE_CONTRADICTION`). The root (`$`; protocol 1: the empty path or `/`) lies above every path. A path without an
entry says nothing about what lies below it.

Where a list verdict is recorded, the consumed observation of that path is the sorted identities of the observed list. Outcomes written
by hand are in `fixtures/lists/vectors.json`, checked by `fixtures/lists/reference/semantics_ref.py` (no engine code), the Go
command and the Rust command and library.

**Compatibility:** a request that plans a list and does not name it `observed` now gives `INCOMPLETE`; a producer has to add that entry.

## Protocol 2 (WP-3 draft: `cic-path/1` and `cic-elemid/1`)

Status: implemented in Go (`go/evalcli/v2.go`, `go/plan/plan_v2.go`, `go/verdict/v2.go`) and in Rust (`engine/src/plan_v2.rs`, `engine/src/verdict_v2.rs`,
the command `cic-primitive eval` in `cli/src/eval.rs`); the two are held to the same bytes by `fixtures/verdict-v2/vectors.json` (the seven asymmetric pairs in
all four list orders, the refusals, the numeric profile, the strict reading below), which the Go library and the built Rust command both replay and
which must agree on the whole response, digests included, and by `fixtures/parity/vectors.json` (the order of the refusals, the null state, the compare type,
the `\u00` escape, the digest of an undeclared key type) and the generated matrix `tools/parity/matrix.py` (`docs/PARITY-MATRIX.md`). **Not** the Wire V2 freeze (capability, `authored_absent`, `schema_default`, `expected_keys`
are not carried yet and stay under review). Protocol 1 and protocol 2 share the checks of the section above.

Request: `{"protocol":2,"path_scheme":"cic-path/1","identity_scheme":"cic-elemid/1","profile":"cic-poc-numeric/1","intent":{...},
"observed":{...},"observation":[{"path","coverage"}],"plan":{"scalars":[{"path","compare"}],"collections":[{"path","keys":[{"name","type"}],
"elements":[{"path","compare"}]}]}}`. Every path is the strict canonical ADR 0006 text of field segments (`$.cidr_block`, `$.tags`,
`$.value`); a legacy `/a/b` path is refused (`E_PLAN_INVALID`), and so is a collection without a compared element field. An object
verdict without any field verdict is `INCOMPLETE`: a comparison that did not happen shows no conformance. A key is declared `{name, type}` (`string` or `integer`) in the schema's
order; an element is found by its `cic-elemid/1` identity, and the observation names element paths as `$.tags[{key="env"}].value`.
**Whitespace and depth.** Every JSON whitespace (space, tab, line feed, carriage return) is read between tokens, in both programs. A
document may nest at most **256 container levels**, counted from the root: the request object is level 1, a member object or array of it
level 2, and so on; brackets inside a string do not count. A deeper document is `E_REQUEST_INVALID` (exit 3) in both programs, decided on the bytes
before a decoder sees them, so the limit belongs to the contract and not to a library. Pinned at 255, 256 and 257 levels.

**Too large.** A request over the size limit is `E_REQUEST_TOO_LARGE` and carries **no** `request_digest`: the request was not read to
its end, so a digest of the bytes read would look like the digest of the request.

**Protocol and scheme members.** A missing or `null` `protocol` member, like a missing or `null` scheme or profile member, is
`E_REQUEST_INVALID` (exit 3). Only a member that is present with another value is `E_PROTOCOL` (exit 2).

**Key declaration.** The validity of a collection's key declaration (a non-empty name without control characters, the type `string` or
`integer`, no name declared twice) is judged on the declaration alone, whatever the lists hold: a bad declaration is `E_PLAN_INVALID` also when
both lists are empty or missing, so no verdict can come out of it.

The three scheme/profile members are required and must be exactly these values; a different value is `E_PROTOCOL` (exit 2), a missing one is
`E_REQUEST_INVALID` (exit 3), with no fallback to the legacy.

The request is read strictly, and the Go program and the Rust command read it alike: a member name is matched case-exactly, a repeated member (at any
depth) and an undeclared member are refused, and every declared member is required, so the same bytes cannot mean two things for a request that is
bound to a digest. All of these are `E_REQUEST_INVALID` (exit 3), pinned by the `strict-*` and `contract-*` vectors.
A struct written as an array of its members, where an object is due (an observation entry, the plan, a planned field, a collection, a key, an element
field, or the whole request), is `E_REQUEST_INVALID` (exit 3) in both programs, pinned by the `array-for-object-*` vectors. A request that nests deeper than
256 container levels is `E_REQUEST_INVALID` whatever protocol number it names: the limit comes before the protocol number (`too-deep-*` vectors).

Another protocol number never yields a verdict and never falls back to an evaluation under a protocol the request did not name. The two programs
differ on the code, by design: the Rust command speaks protocol 2 only and answers `E_PROTOCOL` (exit 2); the Go program speaks 1 and 2, so a request
with protocol 3 (or protocol 1 with a protocol 2 body) reaches the legacy reader and is refused there as `E_REQUEST_INVALID` (exit 3). Each side
pins its own behaviour in a test, because it is not a shared vector.

Numbers: the profile `cic-poc-numeric/1` is checked on the original token before anything is converted: an integer in its one writing
within plus or minus (2^53 - 1); anything else (`1.0`, `1e2`, a larger integer, a decimal) is `E_NUMERIC_PROFILE` on the `intent` or
`observed` side.

Response: `{"protocol":2,"engine","request_digest","path_scheme","identity_scheme","profile","verdict":<canonical verdict>,"verdict_digest"}`;
the verdict has `verdict_schema_version: 4`, `path_scheme`, `object`, `fields` (paths in `cic-path/1`), `conformance_plan_digest` (the
projection carries the scheme names and the keys in their declared order) and `observation_digest`. A refusal carries `error.code`,
`error.message` and, for an identity fault, `error.side` (`intent` or `observed`). An identity fault is found in the whole list before
any comparison and refuses the whole request (exit 3); an element is matched by the byte equality of its identity text.

The seven verdict-level pairs of `fixtures/elemid/verdict-pairs.json` are run on this path (library, command path `Run`, and the built
binary), each under both orders of both lists.
