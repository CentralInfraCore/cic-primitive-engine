# Element identity vectors (`cic-elemid/1`)

* `vectors.json`: 60 cases (35 positive with 39 element identities, 25 negative). Each case: `keys` (name and type, in the schema's
  order), `elements`, and either the expected `identities` (the canonical ADR 0006 selector text, in element order) or the expected
  refusal `error`. **Every case must hold under every permutation of its elements** (the identities permute with the elements; the
  refusal code is the same).
* `verdict-pairs.json`: 7 verdict-level pairs (an intent and an observed list that differ) with the outcome the contract expects
  and, as data, what the **legacy** protocol 1 engine (`1501043`) returned. They need the protocol 2 evaluation and are not run
  by the identity tests yet.
* `reference/elemid_ref.py`: an independent third implementation; `python3 reference/elemid_ref.py vectors.json`.
* Run by: `go test ./elemid/` (from `go/`), `cargo test -p cic-primitive-engine --test elemid_vectors`.

The vectors are written against the PoC numeric profile `cic-poc-numeric/1` (an integer key beyond plus or minus 2^53-1 is
`E_NUMERIC_PROFILE`); the Go and Rust modules also have the ADR 0006 range (64 bits) without the profile.
