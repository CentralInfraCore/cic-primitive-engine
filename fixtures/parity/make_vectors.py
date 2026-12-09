#!/usr/bin/env python3
"""Writes vectors.json: requests the Go and the Rust command must answer the same way (protocol 2).

A refusal is written by hand (exit, code, side). A success is recorded from the Go command: run this script with GO_EVAL set
to the Go evaluator, and with RECORD=1 it fills the `response` of each success (without the engine member); the Rust command has
to reproduce the same bytes. Without RECORD the recorded responses already in vectors.json are kept.
"""
import json, os, subprocess, sys

HERE = os.path.dirname(os.path.abspath(__file__))
OUT = os.path.join(HERE, "vectors.json")
P2 = {"protocol": 2, "path_scheme": "cic-path/1", "identity_scheme": "cic-elemid/1", "profile": "cic-poc-numeric/1"}


def req(intent, observed, observation, plan, **over):
    """One protocol 2 request, member order fixed; `over` replaces a header member."""
    r = dict(P2)
    r.update(over)
    r.update({"intent": intent, "observed": observed, "observation": observation, "plan": plan})
    return json.dumps(r, separators=(",", ":"), ensure_ascii=False)


def raw(intent_text, observed_text, observation, plan, **over):
    """A request whose intent and observed are written as given text (a repeated member, a surrogate escape)."""
    h = dict(P2)
    h.update(over)
    head = json.dumps(h, separators=(",", ":"))[:-1]
    return (head + ',"intent":' + intent_text + ',"observed":' + observed_text + ',"observation":'
            + json.dumps(observation, separators=(",", ":")) + ',"plan":' + json.dumps(plan, separators=(",", ":")) + "}")


OK = {"scalars": [{"path": "$.a", "compare": "exact"}], "collections": []}
BAD = {"scalars": [{"path": "/a", "compare": "exact"}], "collections": []}
SEEN = [{"path": "$.a", "coverage": "observed"}]
ABSENT = [{"path": "$.a", "coverage": "absent"}]

cases = []


def refuse(name, request, code, exit_=3, side=""):
    """A case the command must refuse with this exit code, error code and side."""
    cases.append({"name": name, "request": request, "expect": {"exit": exit_, "code": code, "side": side}})


def succeed(name, request):
    """A case the command must answer with a verdict (the Go response is recorded when RECORD=1)."""
    cases.append({"name": name, "request": request, "expect": {"exit": 0}})


# the state is an object: a null is none, whatever the document reader makes of an empty document
refuse("intent-null", req(None, {}, ABSENT, OK), "E_REQUEST_INVALID")
refuse("observed-null", req({}, None, ABSENT, OK), "E_REQUEST_INVALID")
refuse("intent-array", req([], {}, ABSENT, OK), "E_REQUEST_INVALID")
refuse("observed-string", req({}, "x", ABSENT, OK), "E_REQUEST_INVALID")

# the request document first: its shape and text, before the protocol, the numbers and the plan
refuse("repeated-member-and-bad-plan", raw('{"a":1,"a":1}', '{"a":1}', [], BAD), "E_REQUEST_INVALID")
refuse("array-intent-and-bad-plan", raw("[]", '{"a":1}', [], BAD), "E_REQUEST_INVALID")
refuse("lone-surrogate-and-bad-plan", raw('{"a":"\\ud800"}', '{"a":1}', [], BAD), "E_REQUEST_INVALID")
refuse("repeated-member-and-fraction", raw('{"a":1,"a":1,"b":1.5}', '{"a":1}', [], OK), "E_REQUEST_INVALID")
refuse("array-intent-and-fraction", raw("[1.5]", '{"a":1}', [], OK), "E_REQUEST_INVALID")
refuse("lone-surrogate-and-fraction", raw('{"a":"\\ud800","b":1.5}', '{"a":1}', [], OK), "E_REQUEST_INVALID")
refuse("repeated-member-and-wrong-profile", raw('{"a":1,"a":1}', '{"a":1}', [], OK, profile="x"), "E_REQUEST_INVALID")
refuse("lone-surrogate-and-wrong-scheme", raw('{"a":"\\ud800"}', '{"a":1}', [], OK, path_scheme="x"), "E_REQUEST_INVALID")
refuse("null-state-and-wrong-profile", req(None, {"a": 1}, SEEN, OK, profile="x"), "E_PROTOCOL", 2)
refuse("underflow-literal-and-wrong-profile", raw('{"a":1e-400}', '{"a":1}', SEEN, OK, profile="x"), "E_PROTOCOL", 2)
refuse("underflow-literal-alone", raw('{"a":1e-400}', '{"a":1}', SEEN, OK), "E_NUMERIC_PROFILE", 3, "intent")
refuse("null-state-and-fraction", req(None, {"a": 1.5}, SEEN, OK), "E_REQUEST_INVALID")
refuse("wrong-profile-alone", req({"a": 1}, {"a": 1}, SEEN, OK, profile="x"), "E_PROTOCOL", 2)
refuse("fraction-alone", req({"a": 1.5}, {"a": 1}, SEEN, OK), "E_NUMERIC_PROFILE", 3, "intent")
refuse("fraction-and-bad-plan", req({"a": 1.5}, {"a": 1}, [], BAD), "E_NUMERIC_PROFILE", 3, "intent")

# a compare type other than exact and numeric is a plan that is not well formed, named where the plan is validated
unknown = {"scalars": [{"path": "$.a", "compare": "x"}], "collections": []}
unknown_el = {"scalars": [], "collections": [{"path": "$.l", "keys": [{"name": "k", "type": "string"}],
                                              "elements": [{"path": "$.v", "compare": "x"}]}]}
refuse("unknown-compare-scalar", req({"a": 1}, {"a": 1}, [], unknown), "E_PLAN_INVALID")
refuse("unknown-compare-element", req({"l": []}, {"l": []}, [], unknown_el), "E_PLAN_INVALID")
refuse("unknown-coverage-before-unknown-compare", req({"a": 1}, {"a": 1}, [{"path": "$.a", "coverage": "x"}], unknown),
       "E_REQUEST_INVALID")
refuse("unknown-compare-after-the-states", req({"a": 1.5}, {"a": 1}, [], unknown), "E_NUMERIC_PROFILE", 3, "intent")

# the \u escape of a path is two lowercase hexadecimal digits, and only for a control character without a short escape
LIST = {"scalars": [], "collections": [{"path": "$.l", "keys": [{"name": "k", "type": "string"}],
                                        "elements": [{"path": "$.v", "compare": "exact"}]}]}
ELEM = {"l": [{"k": "\u0001", "v": 1}]}
for name, text in [("sign", "\\u00+1"), ("upper", "\\u001F"), ("minus", "\\u00-1"), ("space", "\\u0020"), ("short", "\\u0009")]:
    entries = [{"path": "$.l", "coverage": "observed"}, {"path": '$.l[{k="\\u0001"}].v', "coverage": "observed"},
               {"path": '$.l[{k="' + text + '"}]', "coverage": "absent"}]
    refuse("path-escape-" + name, req(ELEM, ELEM, entries, LIST), "E_REQUEST_INVALID")

# a key declaration is valid or not whatever the lists hold: an invalid one is E_PLAN_INVALID with a list, with an empty list and with
# no list at all (the type text is still bound in the plan digest by the library; a request with such a plan has no verdict)
def decl_plan(keys):
    """The plan of one collection `$.l` with the given key declaration and one compared element field `$.v`."""
    return {"scalars": [], "collections": [{"path": "$.l", "keys": keys, "elements": [{"path": "$.v", "compare": "exact"}]}]}


for t in ["float", "boolean", "Integer", ""]:
    for where, state in (("empty-list", {"l": []}), ("missing-list", {}), ("one-element", {"l": [{"k": "a", "v": 1}]})):
        refuse("bad-key-type-" + (t.lower() or "empty") + "-" + where, req(state, state, [], decl_plan([{"name": "k", "type": t}])), "E_PLAN_INVALID")
for name, nm in (("empty-name", ""), ("control-name", "a\u0001b"), ("del-name", "a\u007fb")):
    for where, state in (("empty-list", {"l": []}), ("missing-list", {})):
        refuse("bad-key-" + name + "-" + where, req(state, state, [], decl_plan([{"name": nm, "type": "string"}])), "E_PLAN_INVALID")
for where, state in (("empty-list", {"l": []}), ("missing-list", {}), ("one-element", {"l": [{"k": "a", "v": 1}]})):
    refuse("duplicate-key-name-" + where, req(state, state, [], decl_plan([{"name": "k", "type": "string"}, {"name": "k", "type": "integer"}])), "E_PLAN_INVALID")
    two = {"l": [{"k": "a", "j": 1, "v": 1}]} if state.get("l") else state
    succeed("valid-two-keys-" + where, req(two, two, [{"path": "$.l", "coverage": "observed"}] if "l" in two else [],
                                          decl_plan([{"name": "k", "type": "string"}, {"name": "j", "type": "integer"}])))


# the nesting limit is 256 container levels counted from the root (the request is level 1); a bracket or an escaped quote inside a string is not a level
def nested(total, string="a"):
    """A request whose document is `total` container levels deep: an array under `intent`, after a string member."""
    k = total - 2
    return req({"s": string, "d": json.loads("[" * k + "]" * k)}, {"s": string}, [], {"scalars": [], "collections": []})


succeed("nesting-256", nested(256))
refuse("nesting-257", nested(257), "E_REQUEST_INVALID")
refuse("nesting-257-after-an-escaped-quote", nested(257, 'a\\"b'), "E_REQUEST_INVALID")
succeed("brackets-in-a-string-are-no-levels", req({"s": "[" * 400}, {"s": "["}, [], {"scalars": [], "collections": []}))


# every wire struct is an object: an array in its place (read member by member in the declared order by a derived decoder) is E_REQUEST_INVALID, in both
# programs, wherever it stands in the request (r7 B1)
def as_arrays():
    """The request of a list collection with its parts, each replaced in turn by the array form of the same members."""
    full = json.loads(req(ELEM, ELEM, [{"path": "$.l", "coverage": "observed"}], LIST))
    keys = full["plan"]["collections"][0]["keys"]
    elements = full["plan"]["collections"][0]["elements"]
    entry = full["observation"][0]
    out = {}
    d = json.loads(json.dumps(full)); d["observation"] = [[entry["path"], entry["coverage"]]]; out["observation-entry"] = d
    d = json.loads(json.dumps(full)); d["plan"]["collections"][0]["keys"] = [[keys[0]["name"], keys[0]["type"]]]; out["key"] = d
    d = json.loads(json.dumps(full)); d["plan"]["collections"][0]["elements"] = [[elements[0]["path"], elements[0]["compare"]]]; out["element-field"] = d
    d = json.loads(json.dumps(full)); c = d["plan"]["collections"][0]; d["plan"]["collections"] = [[c["path"], c["keys"], c["elements"]]]; out["collection"] = d
    d = json.loads(json.dumps(full)); d["plan"]["scalars"] = [["$.n", "exact"]]; out["scalar-field"] = d
    d = json.loads(json.dumps(full)); d["plan"] = [d["plan"]["scalars"], d["plan"]["collections"]]; out["plan"] = d
    return out, full


arrays, full_request = as_arrays()
for name, doc in arrays.items():
    refuse("array-for-object-" + name, json.dumps(doc, separators=(",", ":")), "E_REQUEST_INVALID")
refuse("array-for-object-whole-request", json.dumps([2, "cic-path/1", "cic-elemid/1", "cic-poc-numeric/1", ELEM, ELEM,
       [["$.l", "observed"]], [[], [["$.l", [["k", "string"]], [["$.v", "exact"]]]]]], separators=(",", ":")), "E_REQUEST_INVALID")
refuse("array-for-object-protocol-number-alone", "[3]", "E_REQUEST_INVALID")

# a missing or null protocol is a malformed request, not another protocol: E_REQUEST_INVALID whatever the rest holds (r7 B2)
for text in ("{}", "null", '{"protocol":null}'):
    refuse("protocol-" + {"{}": "missing-empty", "null": "null-document", '{"protocol":null}': "null"}[text], text, "E_REQUEST_INVALID")
no_protocol = {k: v for k, v in json.loads(req({"a": 1}, {"a": 1}, SEEN, OK)).items() if k != "protocol"}
refuse("protocol-missing-protocol-2-body", json.dumps(no_protocol, separators=(",", ":")), "E_REQUEST_INVALID")
refuse("protocol-null-protocol-2-body", json.dumps(dict(no_protocol, protocol=None), separators=(",", ":")), "E_REQUEST_INVALID")

# the depth limit comes before the protocol number: a request of another protocol that nests too deep is E_REQUEST_INVALID, not E_PROTOCOL (r7, the depth guard)
deep = "[" * 300 + "]" * 300
refuse("too-deep-and-another-protocol", '{"protocol":3,"x":' + deep + "}", "E_REQUEST_INVALID")
refuse("too-deep-and-protocol-1", '{"protocol":1,"x":' + deep + "}", "E_REQUEST_INVALID")


def run_go(request):
    """The recorded answer of the Go command (the engine member removed) for a request, parsed."""
    out = subprocess.run([os.environ["GO_EVAL"]], input=request.encode(), capture_output=True).stdout
    doc = json.loads(out)
    doc.pop("engine", None)
    return doc


old = {}
if os.path.exists(OUT):
    old = {c["name"]: c["expect"].get("response") for c in json.load(open(OUT))["cases"]}
for c in cases:
    if c["expect"]["exit"] == 0:
        if os.environ.get("RECORD"):
            c["expect"]["response"] = run_go(c["request"])
        else:
            c["expect"]["response"] = old[c["name"]]
json.dump({"note": "Requests both commands answer the same way (protocol 2); make_vectors.py", "cases": cases},
          open(OUT, "w"), indent=1, ensure_ascii=False)
open(OUT, "a").write("\n")
print(len(cases), "cases")
