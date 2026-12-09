#!/usr/bin/env python3
"""Replays the r5 selector corpus (fixtures/selector-fuzz/r5-fz.json, 624 protocol 1 requests) through the Go command and compares the class
of every answer with the one the r5 review recorded (fixtures/selector-fuzz/r5-go-answers.json).

    GO_EVAL=.../cic-primitive-eval python3 tools/parity/replay_fz.py

Exit status: 0 when all 624 answers are as recorded, 1 otherwise. Go only: the Rust command speaks protocol 2 and answers a protocol 1
request E_PROTOCOL, so the Go-Rust differential of this corpus is class 9 of tools/parity/matrix.py (a protocol 2 rebuild).
"""
import json, os, subprocess, sys

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.join(HERE, "..", "..", "fixtures", "selector-fuzz")


def answer_class(out):
    """The class of one response: the refusal code, or the object verdict."""
    try:
        d = json.loads(out)
    except ValueError:
        return "NOJSON"
    if "error" in d:
        return "REFUSAL " + d["error"]["code"]
    return d.get("verdict", {}).get("object", "VERDICT")


def main():
    """Runs the 624 requests and prints the number that differ from the recorded answer."""
    go = os.environ["GO_EVAL"].split()
    cases = json.load(open(os.path.join(ROOT, "r5-fz.json")))["cases"]
    recorded = json.load(open(os.path.join(ROOT, "r5-go-answers.json")))
    assert len(cases) == 624 and len(recorded) == 624, "the corpus is not the 624 cases"
    bad = [c["name"] for c in cases
           if answer_class(subprocess.run(go, input=c["request"].encode(), capture_output=True).stdout) != recorded[c["name"]]]
    print("replayed %d, differing from the recorded answer: %d %s" % (len(cases), len(bad), bad[:10]))
    return 1 if bad else 0


if __name__ == "__main__":
    sys.exit(main())
