# Selector fuzz corpus (r5)

`r5-fz.json` holds 624 requests (`{"cases":[{"name","request"}]}`): 12 key types x 26 selector variants x 2 endings. They are **protocol 1**
requests (paths like `/l/{k=1}/v`). `r5-go-answers.json` holds the answer class the Go command gave to each of them at the r5 review (`INCOMPLETE`
or `REFUSAL <code>`).

**Origin.** The file was produced by an independent reviewer during the r5 review of this engine, as a differential probe of selectors. It was
checked before publication: the requests are synthetic test inputs (short keys, values and paths, no environment data, no credentials, no
reproduction of a real system), and the answers are the evaluator's own result classes. The generator is not part of the file, so the list of the
26 variants is known only through the requests themselves.

**Use.** `tools/parity/replay_fz.py` replays the corpus through the Go command and compares the answer classes with the recorded ones
(`GO_EVAL=... python3 tools/parity/replay_fz.py`). It is Go only: the Rust command speaks protocol 2 and answers a protocol 1 request
`E_PROTOCOL`, so the Go-Rust differential of this corpus is class 9 of `tools/parity/matrix.py`, a protocol 2 rebuild with the same shape that is
**not** the same set of requests (see docs/PARITY-MATRIX.md).
