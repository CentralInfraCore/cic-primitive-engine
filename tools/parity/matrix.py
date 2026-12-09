#!/usr/bin/env python3
"""Go-Rust parity matrix of the protocol 2 evaluator commands.

Generates requests by category (the rows of docs/PARITY-MATRIX.md), runs the Go and the Rust command on each, and compares what
a caller can see: the exit code, the error code and side, or the whole response (verdict bytes, both digests) of a success.

    GO_EVAL=.../cic-primitive-eval RS_EVAL=".../cic-primitive eval" python3 tools/parity/matrix.py [--seed N] [--json out.json]

The only difference that is documented and left out is the answer to another protocol number (docs/EVAL-CLI.md): such a request is
not generated. Nothing here defines the contract; a difference is a finding to settle against the docs, not a failure of the script.
Exit status: 0 when the two commands never differ, 1 otherwise.
"""
import collections, concurrent.futures, itertools, json, os, random, subprocess, sys

P2 = {"protocol": 2, "path_scheme": "cic-path/1", "identity_scheme": "cic-elemid/1", "profile": "cic-poc-numeric/1"}
LISTPLAN = {"scalars": [{"path": "$.n", "compare": "exact"}],
            "collections": [{"path": "$.l", "keys": [{"name": "k", "type": "string"}],
                             "elements": [{"path": "$.v", "compare": "exact"}]}]}
BASE = dict(P2, intent={"n": 1, "l": [{"k": "a", "v": 1}]}, observed={"n": 1, "l": [{"k": "a", "v": 1}]},
            observation=[{"path": "$.n", "coverage": "observed"}, {"path": "$.l", "coverage": "observed"},
                         {"path": '$.l[{k="a"}].v', "coverage": "observed"}], plan=LISTPLAN)


def dumps(o):
    """Compact JSON text of a value, non-ASCII kept as written."""
    return json.dumps(o, separators=(",", ":"), ensure_ascii=False)


def run(cmd, data):
    """Runs a command with the request bytes on stdin and returns its exit code and standard output."""
    p = subprocess.run(cmd, input=data, capture_output=True)
    return p.returncode, p.stdout


def envelope_protocol(out):
    """The `protocol` member of the answer (a refusal of an unreadable request names the protocol the command falls back to)."""
    try:
        return json.loads(out).get("protocol")
    except Exception:
        return None


def outcome(code, out):
    """What a caller sees of one answer, without the engine member."""
    try:
        doc = json.loads(out)
    except Exception:
        return ("NOT-JSON", code, out[:80])
    doc.pop("engine", None)
    e = doc.get("error")
    if e:
        # the digest is the part of the answer a caller binds: present and non-empty, or not
        return ("refused", code, e.get("code"), e.get("side", ""), bool(doc.get("request_digest")))
    return ("verdict", code, json.dumps(doc, sort_keys=True))


class Case:
    """One generated request: its class (the matrix row), a name for the report and its bytes."""
    def __init__(self, cat, name, data):
        self.cat, self.name = cat, name
        self.data = data if isinstance(data, bytes) else data.encode("utf-8", "surrogatepass")


KEY_TYPES = [("string", "a"), ("string", ""), ("string", "\u00e9"), ("string", "a b"), ("string", 'a"b'), ("string", "a\\b"), ("string", "a,b"),
             ("string", "\u0001"), ("integer", 0), ("integer", -1), ("integer", 7), ("integer", 9007199254740991)]
# the 26 spellings of one selector, as functions of the key name `k` and the written value `v`
SELECTOR_SPELLINGS = [
    lambda k, v: "{%s=%s}" % (k, v), lambda k, v: "{ %s=%s}" % (k, v), lambda k, v: "{%s=%s }" % (k, v), lambda k, v: "{%s =%s}" % (k, v),
    lambda k, v: "{%s= %s}" % (k, v), lambda k, v: "{%s=%s}" % (k.upper(), v), lambda k, v: "{%s%s=%s}" % (k, k, v), lambda k, v: "{=%s}" % v,
    lambda k, v: "{%s=}" % k, lambda k, v: "{%s}" % k, lambda k, v: "{}", lambda k, v: "{%s=%s,}" % (k, v), lambda k, v: "{%s=%s,%s=%s}" % (k, v, k, v),
    lambda k, v: "{%s=%s,j=%s}" % (k, v, v), lambda k, v: "{%s=%s" % (k, v), lambda k, v: "%s=%s}" % (k, v), lambda k, v: "{{%s=%s}}" % (k, v),
    lambda k, v: "{%s=%s}}" % (k, v), lambda k, v: "{%s='%s'}" % (k, v.strip('"')), lambda k, v: "{%s=%s}" % (k, v.strip('"')),
    lambda k, v: "{%s=%s}" % (k, v.replace("\\u00", "\\u00").upper()), lambda k, v: "{%s=+%s}" % (k, v), lambda k, v: "{%s=0%s}" % (k, v),
    lambda k, v: "{%s=%s\n}" % (k, v), lambda k, v: "{%s=\t%s}" % (k, v), lambda k, v: "{%s=%s}[0]" % (k, v)]
assert len(KEY_TYPES) == 12 and len(SELECTOR_SPELLINGS) == 26


def selector_corpus():
    """The 624 requests of the selector differential: (name, request) for every key type, selector spelling and ending. Deterministic."""
    out = []
    for ti, (typ, val) in enumerate(KEY_TYPES):
        written = dumps(val)
        keys = [{"name": "k", "type": typ}]
        for si, spell in enumerate(SELECTOR_SPELLINGS):
            for ending in ("", ".v"):
                path = "$.l[" + spell("k", written) + "]" + ending
                r = dict(BASE, intent={"l": [{"k": val, "v": 1}]}, observed={"l": [{"k": val, "v": 1}]},
                         observation=[{"path": "$.l", "coverage": "observed"}, {"path": path, "coverage": "observed"}],
                         plan={"scalars": [], "collections": [{"path": "$.l", "keys": keys, "elements": [{"path": "$.v", "compare": "exact"}]}]})
                out.append(("key %d spelling %d ending %r" % (ti, si, ending), r))
    return out



def array_forms(base):
    """The request `base` with one wire struct at a time replaced by the array of its members (observation entry, plan, scalar, collection, key,
    element field), and the whole request as one array. A request of protocol 2 with a list plan is the model."""
    import copy
    listed = copy.deepcopy(base)
    listed["plan"] = LISTPLAN
    listed["observation"] = [{"path": "$.l", "coverage": "observed"}]
    out = {}
    def with_(f):
        d = copy.deepcopy(listed); f(d); return d
    coll = lambda d: d["plan"]["collections"][0]
    out["observation entry"] = with_(lambda d: d.__setitem__("observation", [[d["observation"][0]["path"], d["observation"][0]["coverage"]]]))
    out["plan"] = with_(lambda d: d.__setitem__("plan", [d["plan"]["scalars"], d["plan"]["collections"]]))
    out["scalar field"] = with_(lambda d: d["plan"].__setitem__("scalars", [["$.n", "exact"]]))
    out["collection"] = with_(lambda d: d["plan"].__setitem__("collections", [[coll(d)["path"], coll(d)["keys"], coll(d)["elements"]]]))
    out["key"] = with_(lambda d: coll(d).__setitem__("keys", [["k", "string"]]))
    out["element field"] = with_(lambda d: coll(d).__setitem__("elements", [["$.v", "exact"]]))
    out["whole request"] = [listed[m] for m in ("protocol", "path_scheme", "identity_scheme", "profile", "intent", "observed", "observation", "plan")]
    return out



def cases(seed):
    """Generates every request of the matrix, class by class, deterministically from the seed."""
    rnd = random.Random(seed)
    out = []

    def add(cat, name, req):
        out.append(Case(cat, name, req if isinstance(req, (bytes, str)) else dumps(req)))

    # 1. structure and types -------------------------------------------------------------------------------------------------
    members = ["protocol", "path_scheme", "identity_scheme", "profile", "intent", "observed", "observation", "plan"]
    wrong = {"string": "x", "number": 5, "array": [], "object": {}, "bool": True, "null": None}
    for m in members[4:]:
        r = dict(BASE); del r[m]; add("1 structure", "missing " + m, r)
    for m in members[1:]:
        r = dict(BASE); del r[m]; add("1 structure", "missing " + m, r)
    for m in members[1:]:
        for t, v in wrong.items():
            r = dict(BASE); r[m] = v; add("1 structure", "%s as %s" % (m, t), r)
    for m in members[1:]:
        s = dumps(BASE); k = '"%s":' % m
        add("1 structure", "repeated " + m, s[:-1] + "," + k + dumps(BASE[m]) + "}")
        add("1 structure", "case " + m, s.replace(k, '"%s":' % m.upper(), 1))
    add("1 structure", "extra member", dict(BASE, extra=1))
    # every wire struct written as an array of its members in the declared order, wherever it stands (r7 B1), and the whole request as one array
    for name, doc in array_forms(BASE).items():
        add("1 structure", "array form: " + name, doc)
    # no protocol member, or a null one, with a body of either protocol (r7 B2)
    legacy = {"intent": {"n": 1}, "observed": {"n": 1}, "observation": [{"path": "/n", "coverage": "observed"}],
              "plan": {"scalars": [{"path": "/n", "compare": "exact"}], "collections": []}}
    for name, doc in (("empty object", {}), ("null protocol only", {"protocol": None}), ("legacy body", legacy), ("legacy body, null protocol", dict(legacy, protocol=None)),
                      ("protocol 2 body", {k: v for k, v in BASE.items() if k != "protocol"})):
        add("1 structure", "no protocol: " + name, doc)
    add("1 structure", "no protocol: document null", "null")
    add("1 structure", "array of the protocol number", "[3]")
    for path, sub in [("plan", {"scalars": [], "collections": [], "x": 1}), ("plan", {"Scalars": [], "collections": []}),
                      ("plan", {"scalars": []}), ("plan", {"collections": []}), ("plan", {})]:
        r = dict(BASE); r[path] = sub; add("1 structure", "plan " + dumps(sub), r)
    for bad in [{"path": "$.n"}, {"coverage": "observed"}, {"path": "$.n", "coverage": "observed", "x": 1}, {"path": 1, "coverage": "observed"},
                {"path": "$.n", "coverage": 1}, {"path": "$.n", "coverage": "x"}, "x", 1, None, [], {"Path": "$.n", "coverage": "observed"}]:
        r = dict(BASE); r["observation"] = [bad]; add("1 structure", "observation entry " + dumps(bad), r)
    for bad in [{"path": "$.n"}, {"compare": "exact"}, {"path": "$.n", "compare": "exact", "x": 1}, {"path": 1, "compare": "exact"},
                {"path": "$.n", "compare": 1}, {"path": "$.n", "compare": "x"}, {"path": "$.n", "compare": "Exact"}, "x", None]:
        r = dict(BASE); r["plan"] = {"scalars": [bad], "collections": []}; add("1 structure", "scalar plan " + dumps(bad), r)
    for kd in [[{"name": "k"}], [{"type": "string"}], [{"name": "k", "type": "string", "x": 1}], [{"name": 1, "type": "string"}],
               [{"name": "k", "type": 1}], ["k"], "k", None, [], [{"name": "k", "type": "string"}, {"name": "k", "type": "string"}],
               [{"name": "k", "type": "float"}], [{"name": "k", "type": ""}], [{"name": "", "type": "string"}],
               [{"name": "a\u0001", "type": "string"}], [{"name": "a.b", "type": "string"}], [{"name": "k", "type": "String"}]]:
        for coll in ({"l": [{"k": "a", "v": 1}]}, {"l": []}, {}):
            p = {"scalars": [], "collections": [{"path": "$.l", "keys": kd, "elements": [{"path": "$.v", "compare": "exact"}]}]}
            add("1 structure", "keys %s with %s" % (dumps(kd), dumps(coll)),
                dict(BASE, intent=coll, observed=coll, observation=[{"path": "$.l", "coverage": "observed"}], plan=p))

    # 2. JSON text and Unicode -----------------------------------------------------------------------------------------------
    good = dumps(BASE)
    for name, data in [("empty", b""), ("whitespace", b" \n"), ("BOM", b"\xef\xbb\xbf" + good.encode()), ("trailing space", (good + " \n").encode()),
                       ("trailing garbage", (good + "x").encode()), ("two documents", (good + good).encode()), ("leading garbage", ("x" + good).encode()),
                       ("trailing comma", good.replace("}}", "},}", 1).encode()), ("invalid utf-8", good.replace('"a"', '"\u0000"', 1).encode().replace(b"\x00", b"\xff", 1)),
                       ("overlong", good.encode().replace(b'"n":1', b'"n":"\xc0\x80"', 1)), ("NUL byte", good.encode().replace(b'"n":1', b'"n":"\x00"', 1)),
                       ("raw control", good.encode().replace(b'"n":1', b'"n":"\x01"', 1)), ("raw newline in string", good.encode().replace(b'"n":1', b'"n":"\n"', 1)),
                       ("raw tab in string", good.encode().replace(b'"n":1', b'"n":"\t"', 1)), ("DEL", good.encode().replace(b'"n":1', b'"n":"\x7f"', 1))]:
        add("2 json/unicode", name, data)
    ws = [(" ", "space"), ("\t", "tab"), ("\n", "lf"), ("\r", "cr"), ("\u000b", "vt"), ("\u000c", "ff"), (" ", "nbsp"), (" ", "ls"), ("﻿", "bom")]
    for w, n in ws:
        s = dumps(BASE)
        for where, text in [("before colon", s.replace('"intent":', '"intent"' + w + ':', 1)), ("after colon", s.replace('"intent":', '"intent":' + w, 1)),
                            ("before comma", s.replace('}},"observed"', '}}' + w + ',"observed"', 1)), ("after comma", s.replace('}},"observed"', '}},' + w + '"observed"', 1)),
                            ("inside object", s.replace('"intent":{', '"intent":{' + w, 1)), ("before value digit", s.replace('"n":1,', '"n":' + w + '1,', 1))]:
            add("2 json/unicode", "%s %s" % (n, where), text)
    strings = ["", "a", "é", "́", "é", "\U0001f600", " ", "퟿", "", "￾", "￿", "\U0010ffff", "\u0000", "\u0001", "\u001f",
               "\u007f", "\u0080", "\\", '"', "/", "\t", "\n", "a b", "<>&", " ", "​", "﻿", "Å", "Å"]
    for st in strings:
        for place in ("value", "key", "member"):
            if place == "value":
                st_req = dict(BASE, intent={"n": st}, observed={"n": st})
                st_req["plan"] = {"scalars": [{"path": "$.n", "compare": "exact"}], "collections": []}
                st_req["observation"] = [{"path": "$.n", "coverage": "observed"}]
            elif place == "key":
                st_req = dict(BASE, intent={"l": [{"k": st, "v": 1}]}, observed={"l": [{"k": st, "v": 1}]})
                st_req["observation"] = [{"path": "$.l", "coverage": "observed"}]
            else:
                st_req = dict(BASE, intent={st: 1}, observed={st: 1}, observation=[], plan={"scalars": [], "collections": []})
            add("2 json/unicode", "string %r as %s" % (st, place), st_req)
    for esc in ["\\ud800", "\\udc00", "\\ud800\\udc00", "\\ud83d\\ude00", "\\udc00\\ud800", "\\ud800\\u0041", "\\u0000", "\\u00e9", "\\/", "\\x", "\\u12", "\\U0041", "\\ud800x"]:
        for place in ("value", "key", "path"):
            s = dumps(BASE)
            if place == "value":
                s = s.replace('"n":1', '"n":"%s"' % esc, 1)
            elif place == "key":
                s = s.replace('"k":"a"', '"k":"%s"' % esc, 2)
            else:
                s = s.replace('"path":"$.n"', '"path":"$%s"' % esc, 1)
            add("2 json/unicode", "escape %s in %s" % (esc, place), s)
    for lit in ["1", "-1", "0", "-0", "1.0", "1e0", "1E0", "01", "+1", ".5", "1.", "0x1", "NaN", "Infinity", "-Infinity", "1_0", "1e", "1e+", "--1", "1.5", "1e2", "0.0",
                "9007199254740991", "9007199254740992", "-9007199254740991", "-9007199254740992", "9223372036854775807", "9223372036854775808",
                "1" + "0" * 4095, "1" + "0" * 4096, "0e5", "-0e5", "1e400", "1e-400", "true", "null", "[]", "{}", '"1"']:
        add("3 numbers", "value " + lit[:30], good.replace('"n":1', '"n":' + lit, 1).replace('"n":1', '"n":' + lit, 1))
        add("3 numbers", "key " + lit[:30], good.replace('"k":"a"', '"k":' + lit).replace('"type":"string"', '"type":"integer"'))
    for lit in ["1", "-1", "0", "9007199254740991", "9007199254740992", "-9007199254740992", "1" + "0" * 30, "1.0", "01", "-0"]:
        keys = [{"name": "k", "type": "integer"}]
        r = dict(BASE, intent={"l": [{"k": 0, "v": 1}]}, observed={"l": [{"k": 0, "v": 1}]}, observation=[{"path": "$.l", "coverage": "observed"}],
                 plan={"scalars": [], "collections": [{"path": "$.l", "keys": keys, "elements": [{"path": "$.v", "compare": "exact"}]}]})
        s = dumps(r).replace('"k":0', '"k":' + lit)
        add("3 numbers", "integer key " + lit[:30], s)
        add("3 numbers", "integer key one side " + lit[:30], dumps(r).replace('"k":0', '"k":' + lit, 1))

    # 4. paths and selectors -------------------------------------------------------------------------------------------------
    paths = ["$", "$.", "$.n", "$.n.m", "$.n[0]", "$..n", "n", "/n", "$/n", "$.n.", "$.é", '$.["n"]', "$['n']", '$.n[{k="a"}]', '$.l[{k="a"}]', '$.l[{k="a"}].v',
             '$.l[{k="a",j="b"}].v', '$.l[{k=a}].v', "$.l[{k=1}].v", '$.l[{k="a"}', '$.l[{k="a"}]]', '$.l[{}]', '$.l[]', '$.l[{k="a"}][{k="b"}]', '$.l[{k="A"}].v',
             '$.l[{k="\\u0061"}].v', '$.l[{k="\\t"}].v', '$.l[{k="\\u0001"}].v', "$.a\\.b", "$.a\\[b", "$.a\\\\b", "$.a\\x", "$.a\\u0041", "$.n ", " $.n", "$.n\n", "$.\u0000",
             "$.n" * 3, "$." + "a" * 100, "$." + "a" * 5000, "$" + ".a" * 70, "$.l[{k=\"a\"}].v.w"]
    for p in paths:
        add("4 paths", "observation " + p[:40], dict(BASE, observation=[{"path": p, "coverage": "absent"}]))
        add("4 paths", "observed-covered " + p[:40], dict(BASE, observation=[{"path": p, "coverage": "observed"}]))
        pl = {"scalars": [{"path": p, "compare": "exact"}], "collections": []}
        add("4 paths", "scalar plan " + p[:40], dict(BASE, plan=pl, observation=[]))
        pc = {"scalars": [], "collections": [{"path": p, "keys": [{"name": "k", "type": "string"}], "elements": [{"path": "$.v", "compare": "exact"}]}]}
        add("4 paths", "collection plan " + p[:40], dict(BASE, plan=pc, observation=[]))
        pe = {"scalars": [], "collections": [{"path": "$.l", "keys": [{"name": "k", "type": "string"}], "elements": [{"path": p, "compare": "exact"}]}]}
        add("4 paths", "element plan " + p[:40], dict(BASE, plan=pe, observation=[]))
    for a, b in itertools.product(["$.n", '$.l[{k="a"}].v', "$.l"], repeat=2):
        for ca, cb in [("observed", "absent"), ("observed", "observed"), ("absent", "unobserved")]:
            add("4 paths", "two entries %s %s %s %s" % (a[:12], ca, b[:12], cb),
                dict(BASE, observation=[{"path": a, "coverage": ca}, {"path": b, "coverage": cb}]))

    # 9. selector corpus: 12 key types x 26 selector spellings x 2 endings = 624 cases (r7 D8, reconstructed; see docs/PARITY-MATRIX.md) ----
    for case in selector_corpus():
        add("9 selector", case[0], case[1])

    # 5. plan validation -----------------------------------------------------------------------------------------------------
    S = lambda p, c="exact": {"path": p, "compare": c}
    C = lambda p, keys=None, els=None: {"path": p, "keys": keys if keys is not None else [{"name": "k", "type": "string"}],
                                        "elements": els if els is not None else [S("$.v")]}
    plans = [("empty", {"scalars": [], "collections": []}), ("scalar twice", {"scalars": [S("$.n"), S("$.n")], "collections": []}),
             ("scalar and coll same path", {"scalars": [S("$.l")], "collections": [C("$.l")]}), ("coll twice", {"scalars": [], "collections": [C("$.l"), C("$.l")]}),
             ("nested scalars", {"scalars": [S("$.n"), S("$.n.m")], "collections": []}), ("scalar in coll", {"scalars": [S("$.l.x")], "collections": [C("$.l")]}),
             ("coll in coll", {"scalars": [], "collections": [C("$.l"), C("$.l.m")]}), ("no keys", {"scalars": [], "collections": [C("$.l", [])]}),
             ("no elements", {"scalars": [], "collections": [C("$.l", None, [])]}), ("element twice", {"scalars": [], "collections": [C("$.l", None, [S("$.v"), S("$.v")])]}),
             ("elements nested", {"scalars": [], "collections": [C("$.l", None, [S("$.v"), S("$.v.w")])]}),
             ("element is item path", {"scalars": [], "collections": [C("$.l", None, [S('$.m[{k="a"}]')])]}),
             ("key names equal", {"scalars": [], "collections": [C("$.l", [{"name": "k", "type": "string"}, {"name": "k", "type": "integer"}])]}),
             ("two keys", {"scalars": [], "collections": [C("$.l", [{"name": "k", "type": "string"}, {"name": "j", "type": "integer"}])]}),
             ("numeric compare", {"scalars": [S("$.n", "numeric")], "collections": [C("$.l", None, [S("$.v", "numeric")])]}),
             ("scalar under root list elem", {"scalars": [S("$.n")], "collections": [C("$.l", None, [S("$.v")]), C("$.m")]})]
    states = [("agree", BASE["intent"], BASE["observed"]), ("empty lists", {"n": 1, "l": []}, {"n": 1, "l": []}), ("missing", {}, {}),
              ("types", {"n": {"m": 1}, "l": {"x": 1}}, {"n": 1, "l": "s"}), ("null list", {"l": None}, {"l": None})]
    for (pn, pl), (sn, i, o) in itertools.product(plans, states):
        add("5 plan", "%s / %s" % (pn, sn), dict(BASE, intent=i, observed=o, plan=pl,
                                                 observation=[{"path": "$.n", "coverage": "observed"}, {"path": "$.l", "coverage": "observed"}]))

    # 6. verdict and digest: the grid ----------------------------------------------------------------------------------------
    covs = ["observed", "absent", "unobserved", "unknown", None]
    states = {"both": ({"n": 1}, {"n": 1}), "differ": ({"n": 1}, {"n": 2}), "intent only": ({"n": 1}, {}), "observed only": ({}, {"n": 1}), "none": ({}, {}),
              "str": ({"n": "1"}, {"n": 1}), "obj": ({"n": {"a": 1}}, {"n": {"a": 1}}), "list": ({"n": [1, 2]}, {"n": [1, 2]}), "null": ({"n": None}, {"n": None}),
              "bool": ({"n": True}, {"n": True}), "deep": ({"n": {"a": {"b": [1, {"c": 2}]}}}, {"n": {"a": {"b": [1, {"c": 2}]}}})}
    for cov, (sn, (i, o)), cmpt in itertools.product(covs, states.items(), ["exact", "numeric"]):
        obs = [] if cov is None else [{"path": "$.n", "coverage": cov}]
        add("6 verdict/digest", "scalar %s %s %s" % (cov, sn, cmpt), dict(BASE, intent=i, observed=o, observation=obs,
                                                                          plan={"scalars": [S("$.n", cmpt)], "collections": []}))
    elems = {"same": ([{"k": "a", "v": 1}], [{"k": "a", "v": 1}]), "differ": ([{"k": "a", "v": 1}], [{"k": "a", "v": 2}]), "extra intent": ([{"k": "a", "v": 1}], []),
             "extra observed": ([], [{"k": "a", "v": 1}]), "two": ([{"k": "a", "v": 1}, {"k": "b", "v": 2}], [{"k": "b", "v": 2}, {"k": "a", "v": 1}]),
             "dup": ([{"k": "a", "v": 1}, {"k": "a", "v": 2}], [{"k": "a", "v": 1}]), "dup obs": ([{"k": "a", "v": 1}], [{"k": "a", "v": 1}, {"k": "a", "v": 1}]),
             "no key": ([{"v": 1}], [{"v": 1}]), "null key": ([{"k": None, "v": 1}], [{"k": None, "v": 1}]), "int key": ([{"k": 1, "v": 1}], [{"k": 1, "v": 1}]),
             "mixed": ([{"k": "a", "v": 1}], [{"k": 1, "v": 1}]), "not obj": (["x"], ["x"]), "missing field": ([{"k": "a"}], [{"k": "a"}]),
             "empty key": ([{"k": "", "v": 1}], [{"k": "", "v": 1}]), "special key": ([{"k": 'a"b\\c', "v": 1}], [{"k": 'a"b\\c', "v": 1}]),
             "unicode key": ([{"k": "é", "v": 1}], [{"k": "é", "v": 1}])}
    for cov, (en, (i, o)), ecov in itertools.product(["observed", "absent", "unobserved", None], elems.items(), ["observed", "absent", "unobserved", None]):
        obs = ([] if cov is None else [{"path": "$.l", "coverage": cov}]) + ([] if ecov is None else [{"path": '$.l[{k="a"}].v', "coverage": ecov}])
        add("6 verdict/digest", "list %s %s elem %s" % (cov, en, ecov),
            dict(BASE, intent={"l": i}, observed={"l": o}, observation=obs, plan={"scalars": [], "collections": [C("$.l")]}))
    # 8. command level: size, protocol member, depth ---------------------------------------------------------------------------
    add("8 command", "oversized request", b'{"x":"' + b"a" * (4 << 20) + b'"}')
    add("8 command", "request of exactly 4 MiB", (dumps(BASE) + " " * ((4 << 20) - len(dumps(BASE)))).encode())
    add("8 command", "request of 4 MiB and one byte", (dumps(BASE) + " " * ((4 << 20) - len(dumps(BASE)) + 1)).encode())
    for m in ("protocol",):
        r = dict(BASE); del r[m]; add("8 command", "no protocol member", r)
        r = dict(BASE); r[m] = None; add("8 command", "protocol null", r)
    for d in (50, 100, 200, 250, 253, 254, 255, 256, 300, 1000, 5000):
        deep = "[" * d + "]" * d
        add("8 command", "nesting %d in intent" % d, dumps(BASE)[:-1].replace('"intent":{"n":1', '"intent":{"n":1,"d":' + deep + ',"z":1', 1) + "}")
        add("8 command", "nesting %d in observation list" % d, dumps(dict(BASE, observation=[])).replace('"observation":[]', '"observation":' + deep, 1))

    # 7. precedence: two defects in one request -----------------------------------------------------------------------------
    def d_null(r): r["intent"] = None
    def d_array(r): r["observed"] = []
    def d_profile(r): r["profile"] = "x"
    def d_scheme(r): r["path_scheme"] = "cic-path/0"
    def d_frac_i(r): r["intent"]["n"] = 1.5
    def d_frac_o(r): r["observed"]["n"] = 2.5
    def d_cov(r): r["observation"].append({"path": "$.n", "coverage": "x"})
    def d_dupobs(r): r["observation"].append(dict(r["observation"][0]))
    def d_badobs(r): r["observation"].append({"path": "n", "coverage": "observed"})
    def d_dupplan(r): r["plan"]["scalars"].append(dict(r["plan"]["scalars"][0]))
    def d_cmp(r): r["plan"]["scalars"][0]["compare"] = "x"
    def d_nest(r): r["plan"]["scalars"].append({"path": "$.n.m", "compare": "exact"})
    def d_nokeys(r): r["plan"]["collections"][0]["keys"] = []
    def d_badkey(r): r["plan"]["collections"][0]["keys"] = [{"name": "k", "type": "float"}]
    def d_badname(r): r["plan"]["collections"][0]["keys"] = [{"name": "", "type": "string"}]
    def d_badplanpath(r): r["plan"]["scalars"][0]["path"] = "/n"
    def d_type(r): r["intent"]["l"] = {"x": 1}
    def d_contra(r): r["observation"][0]["coverage"] = "absent"
    def d_nokey(r): r["intent"]["l"][0].pop("k")
    def d_keytype(r): r["observed"]["l"][0]["k"] = 1
    def d_dupid(r): r["intent"]["l"].append(dict(r["intent"]["l"][0]))
    def d_ovr(r): r["observed"]["n"] = 2 ** 60
    def d_bigint(r): r["intent"]["n"] = 10 ** 30
    defects = [d_null, d_array, d_profile, d_scheme, d_frac_i, d_frac_o, d_cov, d_dupobs, d_badobs, d_dupplan, d_cmp, d_nest, d_nokeys, d_badkey,
               d_badname, d_badplanpath, d_type, d_contra, d_nokey, d_keytype, d_dupid, d_ovr, d_bigint]
    text_defects = {"t_dupmember": lambda s: s.replace('"intent":{"n":1', '"intent":{"n":1,"n":1', 1),
                    "t_surrogate": lambda s: s.replace('"intent":{"n":1', '"intent":{"n":1,"s":"\\ud800"', 1),
                    "t_trailing": lambda s: s + " x", "t_nested_case": lambda s: s.replace('"scalars":', '"Scalars":', 1)}
    import copy
    named = [(f.__name__, f, None) for f in defects] + [(n, None, f) for n, f in text_defects.items()]
    for (an, af, at), (bn, bf, bt) in itertools.combinations(named, 2):
        r = copy.deepcopy(BASE)
        try:
            for f in (af, bf):
                if f:
                    f(r)
        except Exception:
            continue
        txt = dumps(r)
        for f in (at, bt):
            if f:
                txt = f(txt)
        add("7 precedence", "%s + %s" % (an, bn), txt)
    for an, af, at in named:
        r = copy.deepcopy(BASE)
        if af:
            af(r)
        txt = dumps(r)
        if at:
            txt = at(txt)
        add("7 precedence", "alone: " + an, txt)
    return out


# The expectations that docs/EVAL-CLI.md states in words, each with the sentence it comes from. Two programs that agree on a wrong
# answer are not a pass: every program is held to these as well. (name, request or bytes, exit, code, side, has request_digest, doc)
def spec_cases():
    """The expectations the document states in words: (name, request, exit, code, side, has request_digest, the sentence)."""
    S = []
    def e(name, req, exit_, code, side="", digest=True, doc=""):
        S.append((name, req if isinstance(req, (bytes, str)) else dumps(req), exit_, code, side, digest, doc))
    def mut(f):
        import copy
        r = copy.deepcopy(BASE); f(r); return r
    for m in ("path_scheme", "identity_scheme", "profile"):
        e("missing " + m, mut(lambda r, m=m: r.pop(m)), 3, "E_REQUEST_INVALID", doc="a missing scheme/profile member is E_REQUEST_INVALID (exit 3)")
        e("wrong " + m, mut(lambda r, m=m: r.__setitem__(m, "x")), 2, "E_PROTOCOL", doc="a different value is E_PROTOCOL (exit 2)")
    e("repeated member", dumps(BASE)[:-1] + ',"profile":"cic-poc-numeric/1"}', 3, "E_REQUEST_INVALID", doc="a repeated member is refused (E_REQUEST_INVALID)")
    e("member name in another case", dumps(BASE).replace('"intent":', '"Intent":', 1), 3, "E_REQUEST_INVALID", doc="a member name is matched case-exactly")
    e("undeclared member", mut(lambda r: r.__setitem__("extra", 1)), 3, "E_REQUEST_INVALID", doc="an undeclared member is refused")
    e("a declared member missing", mut(lambda r: r.pop("plan")), 3, "E_REQUEST_INVALID", doc="every declared member is required")
    e("legacy path", mut(lambda r: r["plan"].__setitem__("scalars", [{"path": "/n", "compare": "exact"}])), 3, "E_PLAN_INVALID", doc="a legacy /a/b path is refused (E_PLAN_INVALID)")
    e("collection without element field", mut(lambda r: r["plan"]["collections"][0].__setitem__("elements", [])), 3, "E_PLAN_INVALID", doc="a collection without a compared element field is E_PLAN_INVALID")
    for lit, why in (("1.0", "1.0"), ("1e2", "1e2"), ("9007199254740992", "a larger integer"), ("0.5", "a decimal")):
        e("number " + why, dumps(BASE).replace('"n":1', '"n":' + lit, 1), 3, "E_NUMERIC_PROFILE", "intent", doc="1.0, 1e2, a larger integer and a decimal are E_NUMERIC_PROFILE on the intent or observed side")
    e("number on the observed side", dumps(BASE).replace('"n":1', '"n":0.5').replace('"n":0.5', '"n":1', 1), 3, "E_NUMERIC_PROFILE", "observed", doc="E_NUMERIC_PROFILE names the side")
    e("oversized", b'{"x":"' + b"a" * (4 << 20) + b'"}', 3, "E_REQUEST_TOO_LARGE", digest=False, doc="E_REQUEST_TOO_LARGE carries no request_digest: the request was not fully read")
    e("absent but there", mut(lambda r: r["observation"].__setitem__(0, {"path": "$.n", "coverage": "absent"})), 3, "E_COVERAGE_CONTRADICTION", doc="absent needs the value not to be there, else E_COVERAGE_CONTRADICTION")
    e("observed but missing", mut(lambda r: (r["observed"].pop("n"))), 3, "E_COVERAGE_CONTRADICTION", doc="observed needs the value to be there, else E_COVERAGE_CONTRADICTION")
    e("a null state is a missing member", mut(lambda r: r.__setitem__("intent", None)), 3, "E_REQUEST_INVALID", doc="every declared member is required (a null is a missing one)")
    e("an unknown compare type", mut(lambda r: r["plan"]["scalars"][0].__setitem__("compare", "x")), 3, "E_PLAN_INVALID", doc="a plan that is not well formed is E_PLAN_INVALID")
    e("two documents", dumps(BASE) + dumps(BASE), 3, "E_REQUEST_INVALID", doc="one JSON document on stdin")
    e("syntax error", b"{", 3, "E_REQUEST_INVALID", doc="the request document is read first (syntax)")
    e("a tab before a value (valid JSON)", dumps(BASE).replace('"n":1,', '"n":\t1,', 1), 0, "", doc="one JSON document on stdin: every valid JSON text is read (docs/EVAL-CLI.md, 'The request is read strictly')")
    def nested(total):
        """The base request with an array under `intent` that makes the whole document `total` container levels deep (the request is 1)."""
        k = total - 2
        return dumps(BASE)[:-1].replace('"intent":{"n":1', '"intent":{"n":1,"d":' + "[" * k + "]" * k + ',"z":1', 1) + "}"
    for total, ok in ((255, True), (256, True), (257, False), (300, False)):
        e("nesting %d levels in all" % total, nested(total), 0 if ok else 3, "" if ok else "E_REQUEST_INVALID", doc="a document of at most 256 container levels (the request is level 1) is read, a deeper one is E_REQUEST_INVALID")
    e("brackets inside a string do not count", dumps(dict(BASE, intent={"n": 1, "l": [{"k": "a", "v": 1}], "s": "[" * 400})), 0, "", doc="a bracket inside a string is not a container level")
    for why, keys in (("an empty name", [{"name": "", "type": "string"}]), ("an unsupported type", [{"name": "k", "type": "float"}]),
                      ("a repeated name", [{"name": "k", "type": "string"}, {"name": "k", "type": "integer"}]), ("a control character", [{"name": "k\u0001", "type": "string"}])):
        def bad_decl(r, keys=keys):
            r["plan"]["collections"][0]["keys"] = keys
            r["intent"].pop("l"); r["observed"].pop("l")
            r["observation"] = [{"path": "$.n", "coverage": "observed"}]
        e("key declaration with " + why + ", no list", mut(bad_decl), 3, "E_PLAN_INVALID", doc="the validity of a key declaration is judged on the declaration alone: a bad one is E_PLAN_INVALID also when the lists are missing")
    for name, doc in array_forms(BASE).items():
        e("array form: " + name, doc, 3, "E_REQUEST_INVALID", doc="the request is read strictly, in both programs: a struct written as an array, where an object is due, is E_REQUEST_INVALID (exit 3)")
    for name, text in (("empty object", "{}"), ("null document", "null"), ("null protocol only", '{"protocol":null}'), ("array of the number", "[3]")):
        e("no protocol: " + name, text, 3, "E_REQUEST_INVALID", doc="a missing or null protocol member is E_REQUEST_INVALID (exit 3), a present other value E_PROTOCOL")
    e("too deep and another protocol", '{"protocol":3,"x":' + "[" * 300 + "]" * 300 + "}", 3, "E_REQUEST_INVALID", doc="a document deeper than 256 container levels is E_REQUEST_INVALID, whatever protocol it names")
    e("protocol null", mut(lambda r: r.__setitem__("protocol", None)), 3, "E_REQUEST_INVALID", doc="a missing or null protocol member is E_REQUEST_INVALID (exit 3), a present other value E_PROTOCOL")
    e("protocol missing", mut(lambda r: r.pop("protocol")), 3, "E_REQUEST_INVALID", doc="a missing or null protocol member is E_REQUEST_INVALID (exit 3), a present other value E_PROTOCOL")
    e("two spellings of one path", mut(lambda r: r["observation"].append({"path": "$.n", "coverage": "absent"})), 3, "E_REQUEST_INVALID", doc="the observation names a path once: in the command a path named twice is E_REQUEST_INVALID, whatever the coverages")
    return S


def main():
    """Runs the specification checks and the Go-Rust comparison and prints the matrix; exits 1 on any difference."""
    seed, jsonout = 1, None
    argv = sys.argv[1:]
    while argv:
        a = argv.pop(0)
        if a == "--seed":
            seed = int(argv.pop(0))
        elif a == "--json":
            jsonout = argv.pop(0)
        elif a == "--dump":  # write the generated requests as JSON lines of base64 (for mutation replay)
            import base64
            with open(argv.pop(0), "w") as f:
                for c in cases(seed):
                    f.write(json.dumps({"cat": c.cat, "name": c.name, "b64": base64.b64encode(c.data).decode()}) + "\n")
            return
    go, rs = os.environ["GO_EVAL"].split(), os.environ["RS_EVAL"].split()
    cs = cases(seed)

    def one(c):
        (gc, go_out), (rc, rs_out) = run(go, c.data), run(rs, c.data)
        return c, outcome(gc, go_out), outcome(rc, rs_out), (envelope_protocol(go_out), envelope_protocol(rs_out))

    sig = collections.OrderedDict()
    total = collections.Counter()
    differ = collections.Counter()
    envelope = collections.Counter()
    envelope_examples = collections.defaultdict(list)
    with concurrent.futures.ThreadPoolExecutor(max_workers=8) as ex:
        for c, g, r, (gp, rp) in ex.map(one, cs):
            total[c.cat] += 1
            if gp != rp:
                envelope[(gp, rp)] += 1
                envelope_examples[(gp, rp)].append(c.name)
            if g != r:
                differ[c.cat] += 1
                key = (c.cat, g[:5] if g[0] == "refused" else (g[0], g[1]), r[:5] if r[0] == "refused" else (r[0], r[1]))
                sig.setdefault(key, []).append(c)

    # the specification checks: each program against the sentence of the document
    spec_fail = []
    for name, data, exit_, code, side, digest, doc in spec_cases():
        data = data if isinstance(data, bytes) else data.encode("utf-8")
        for who, cmd in (("go", go), ("rust", rs)):
            rc, out = run(cmd, data)
            o = outcome(rc, out)
            if code:
                ok = o[0] == "refused" and o[1] == exit_ and o[2] == code and (not side or o[3] == side) and o[4] == digest
            else:
                ok = o[0] == "verdict" and o[1] == exit_
            total["0 spec"] += 1
            if not ok:
                differ["0 spec"] += 1
                spec_fail.append((who, name, o[:5] if o[0] == "refused" else o[:2], doc))
    for who, name, got, doc in spec_fail:
        print("[spec] %-5s %-40s got %s\n         the document says: %s" % (who, name, got, doc))
    print("%-20s %7s %7s" % ("category", "cases", "differ / spec-fail"))
    for cat in sorted(total):
        print("%-20s %7d %7d" % (cat, total[cat], differ[cat]))
    print("%-20s %7d %7d" % ("all", sum(total.values()), sum(differ.values())))
    report = []
    for (gp, rp), n in envelope.items():
        print("\n[envelope] %d x  the answer names protocol %s (Go) and %s (Rust); e.g. %s" % (n, gp, rp, "; ".join(x[:40] for x in envelope_examples[(gp, rp)][:3])))
    for key, lst in sig.items():
        print("\n[%s] %d x  go=%s  rust=%s\n    e.g. %s" % (key[0], len(lst), key[1], key[2], "; ".join(c.name[:60] for c in lst[:3])))
        report.append({"category": key[0], "go": key[1], "rust": key[2], "count": len(lst), "examples": [c.name for c in lst[:5]]})
    if jsonout:
        json.dump({"total": total, "differ": differ, "signatures": report}, open(jsonout, "w"), indent=1, ensure_ascii=False, default=dict)
    sys.exit(1 if sum(differ.values()) else 0)


if __name__ == "__main__":
    main()
