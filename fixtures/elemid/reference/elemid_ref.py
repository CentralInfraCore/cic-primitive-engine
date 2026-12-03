"""Independent reference of the element identity contract cic-elemid/1 (docs/ELEMENT-IDENTITY.md).

It is neither the Go nor the Rust engine and not the Forms library: a third implementation of the contract, used to check the
shared vectors (fixtures/elemid/vectors.json). Run: python3 elemid_ref.py ../vectors.json
"""

import itertools
import json
import sys

LIMIT = 2**53 - 1
# the check phase of every refusal code: the lowest phase present wins, inside a phase the smaller code, never the list position
PHASE = {
    "PATH_EMPTY_NAME": 2,
    "PATH_KEY_UNSUPPORTED": 2,
    "PATH_SYNTAX": 2,
    "UNSUPPORTED_SYNTAX": 3,
    "PATH_KEY_MISSING": 4,
    "PATH_KEY_TYPE": 6,
    "E_NUMERIC_PROFILE": 7,
    "PATH_DUPLICATE_IDENTITY": 9,
}
ESC = set("\\.[]{}=,")


def name_text(n):
    """The ADR 0006 name: non-empty, no control character, a backslash before every punctuation character."""
    if n == "":
        return None, "PATH_EMPTY_NAME"
    if any(ord(c) < 0x20 or ord(c) == 0x7F for c in n):
        return None, "PATH_SYNTAX"
    return "".join("\\" + c if c in ESC else c for c in n), None


def quote(s):
    """A string value with exactly one spelling (ADR 0006 'Values')."""
    out = ['"']
    for ch in s:
        o = ord(ch)
        if ch == '"':
            out.append('\\"')
        elif ch == "\\":
            out.append("\\\\")
        elif ch == "\b":
            out.append("\\b")
        elif ch == "\f":
            out.append("\\f")
        elif ch == "\n":
            out.append("\\n")
        elif ch == "\r":
            out.append("\\r")
        elif ch == "\t":
            out.append("\\t")
        elif o < 0x20:
            out.append("\\u%04x" % o)
        else:
            out.append(ch)
    out.append('"')
    return "".join(out)


def component(spec, elem):
    """(text, code) for one key component of one element."""
    nm, code = name_text(spec["name"])
    if code:
        return None, code
    if spec["type"] not in ("string", "integer"):
        return None, "PATH_KEY_UNSUPPORTED"
    if not isinstance(elem, dict):
        return None, "UNSUPPORTED_SYNTAX"
    if spec["name"] not in elem:
        return None, "PATH_KEY_MISSING"
    v = elem[spec["name"]]
    if v is None:
        return None, "PATH_KEY_TYPE"
    if spec["type"] == "string":
        if not isinstance(v, str):
            return None, "PATH_KEY_TYPE"
        return nm + "=" + quote(v), None
    if isinstance(v, bool) or not isinstance(v, int):
        return None, "PATH_KEY_TYPE"
    if abs(v) > LIMIT:
        return None, "E_NUMERIC_PROFILE"
    return "%s=%d" % (nm, v), None


def identities(keys, elems):
    """(identity texts, None) or (None, primary code). Errors are collected over the whole list and the lowest phase wins."""
    ids, codes = [], set()
    for e in elems:
        parts = []
        for k in keys:
            t, c = component(k, e)
            if c:
                codes.add(c)
            else:
                parts.append(t)
        ids.append("[{" + ",".join(parts) + "}]" if len(parts) == len(keys) else None)
    good = [i for i in ids if i is not None]
    if len(good) != len(set(good)):
        codes.add("PATH_DUPLICATE_IDENTITY")
    if codes:
        return None, min(codes, key=lambda c: (PHASE[c], c))
    return ids, None


def check(path):
    """Check every vector under every permutation of its elements; the number of mismatches."""
    doc = json.load(open(path, encoding="utf-8"))
    bad = 0
    for c in doc["cases"]:
        for perm in itertools.permutations(range(len(c["elements"]))):
            elems = [c["elements"][i] for i in perm]
            ids, code = identities(c["keys"], elems)
            exp = c["expect"]
            if "identities" in exp:
                ok = ids == [exp["identities"][i] for i in perm]
            else:
                ok = ids is None and code == exp["error"]
            if not ok:
                bad += 1
                print("MISMATCH", c["id"], perm, ids, code, exp)
    print("reference: %d cases, %d mismatches" % (len(doc["cases"]), bad))
    return bad


if __name__ == "__main__":
    sys.exit(1 if check(sys.argv[1]) else 0)
