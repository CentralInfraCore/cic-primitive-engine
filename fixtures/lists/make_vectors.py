#!/usr/bin/env python3
"""Writes vectors.json: requests about lists, types and coverage with the expected outcome written out BY HAND here.

No engine code is involved. `make_vectors.py` writes the file, `--check` fails if it differs. The independent semantic reference
(reference/semantics_ref.py), the Go command and library and the Rust command and library each have to reproduce every outcome.
"""
import json
import pathlib
import sys

C, D, I, U, OA, NC = "CONFORMANT", "DRIFT", "INCOMPLETE", "UNOBSERVED", "OBSERVED_ABSENT", "NOT_COMPARABLE"
GONE = object()
KEY = [{"name": "k", "type": "string"}]
E = '$.l[{k="a"}].v'


def dumps(o):
    """The request bytes: compact JSON."""
    return json.dumps(o, separators=(",", ":"), ensure_ascii=False)


def p2(intent_l, observed_l, cov=None, elem=None, elements=("$.v",), observed_extra=None, intent_extra=None,
       scalars=("$.n",), obs_extra=()):
    """A protocol 2 request around one planned list `$.l`; GONE leaves the key out."""
    intent, observed = {"n": "same"}, {"n": "same"}
    if intent_l is not GONE:
        intent["l"] = intent_l
    if observed_l is not GONE:
        observed["l"] = observed_l
    intent.update(intent_extra or {})
    observed.update(observed_extra or {})
    obs = [{"path": "$.n", "coverage": "observed"}]
    if cov:
        obs.append({"path": "$.l", "coverage": cov})
    if elem:
        obs.append({"path": E, "coverage": elem})
    obs += [{"path": p, "coverage": c} for p, c in obs_extra]
    return dumps({"protocol": 2, "path_scheme": "cic-path/1", "identity_scheme": "cic-elemid/1", "profile": "cic-poc-numeric/1",
                  "intent": intent, "observed": observed, "observation": obs,
                  "plan": {"scalars": [{"path": p, "compare": "exact"} for p in scalars],
                           "collections": [{"path": "$.l", "keys": KEY,
                                            "elements": [{"path": p, "compare": "exact"} for p in elements]}]}})


def p1(intent_l, observed_l, cov=None, topology="map", keys=("k",), elements=("v",), scalars=(), obs_extra=(),
       intent_extra=None, observed_extra=None):
    """A protocol 1 request around one planned list `/l`; GONE leaves the key out."""
    intent, observed = {"n": "same"}, {"n": "same"}
    intent.update(intent_extra or {})
    observed.update(observed_extra or {})
    if intent_l is not GONE:
        intent["l"] = intent_l
    if observed_l is not GONE:
        observed["l"] = observed_l
    obs = [{"path": "/n", "coverage": "observed"}]
    if cov:
        obs.append({"path": "/l", "coverage": cov})
    obs += [{"path": p, "coverage": c} for p, c in obs_extra]
    return dumps({"protocol": 1, "intent": intent, "observed": observed, "observation": obs,
                  "plan": {"scalars": [{"path": p, "compare": "exact"} for p in ("/n",) + tuple(scalars)],
                           "collections": [{"path": "/l", "topology": topology, "keys": list(keys),
                                            "elements": [{"path": p, "compare": "exact"} for p in elements]}]}})


def ok(obj, **fields):
    """An expected verdict."""
    return {"object": obj, "fields": fields}


def no(code, side=""):
    """An expected refusal."""
    return {"code": code, "side": side} if side else {"code": code}


def v2(obj, lst=None, element=None):
    """The expected protocol 2 verdict, with the matching scalar `$.n`."""
    f = {"$.n": C}
    if lst:
        f["$.l"] = lst
    if element:
        f[E] = element
    return {"object": obj, "fields": f}


def raw1(intent, observed, scalars, lists=(), seen=()):
    """A protocol 1 request written out: scalar paths, (path, topology, keys, element fields) lists, observed paths."""
    return dumps({"protocol": 1, "intent": intent, "observed": observed,
                  "observation": [{"path": p, "coverage": "observed"} for p in seen],
                  "plan": {"scalars": [{"path": p, "compare": "exact"} for p in scalars],
                           "collections": [{"path": p, "topology": t, "keys": list(k),
                                            "elements": [{"path": e, "compare": "exact"} for e in els]} for p, t, k, els in lists]}})


def raw2(intent, observed, scalars, lists=(), seen=()):
    """A protocol 2 request written out: scalar paths, (path, element fields) lists keyed by `k`, observed paths."""
    return dumps({"protocol": 2, "path_scheme": "cic-path/1", "identity_scheme": "cic-elemid/1", "profile": "cic-poc-numeric/1",
                  "intent": intent, "observed": observed, "observation": [{"path": p, "coverage": "observed"} for p in seen],
                  "plan": {"scalars": [{"path": p, "compare": "exact"} for p in scalars],
                           "collections": [{"path": p, "keys": KEY,
                                            "elements": [{"path": e, "compare": "exact"} for e in els]} for p, els in lists]}})


A = {"k": "a", "v": "x"}
CASES = [
    # the list itself: observed empty, not observed, proven absent
    ("observed-empty", p2([], [], "observed"), v2(C, C)),
    ("empty-but-unnamed", p2([], []), v2(I, U)),
    ("empty-but-unobserved", p2([], [], "unobserved"), v2(I, U)),
    ("missing-unnamed", p2([], GONE), v2(I, U)),
    ("missing-unobserved", p2([A], GONE, "unobserved", "unobserved"), v2(I, U, U)),
    ("missing-unknown", p2([], GONE, "unknown"), v2(I, U)),
    ("proven-absent-wanted-empty", p2([], GONE, "absent"), v2(D, D)),
    ("proven-absent-not-wanted", p2(GONE, GONE, "absent"), v2(C, OA)),
    ("observed-empty-not-wanted", p2(GONE, [], "observed"), v2(D, D)),
    ("observed-empty-element-unnamed", p2([A], [], "observed"), v2(D, D, U)),
    ("observed-empty-element-observed", p2([A], [], "observed", "observed"), no("E_COVERAGE_CONTRADICTION", "observed")),
    ("observed-empty-element-absent", p2([A], [], "observed", "absent"), v2(D, None, D)),
    # membership that the element fields do not show
    ("extra-element-without-the-field", p2([], [{"k": "a"}], "observed", "observed"),
     no("E_COVERAGE_CONTRADICTION", "observed")),
    ("extra-element-with-the-field-absent", p2([], [{"k": "a"}], "observed", "absent"), v2(D, D, OA)),
    ("extra-element-unnamed", p2([], [{"k": "a"}], "observed"), v2(D, D, U)),
    ("matching", p2([A], [A], "observed", "observed"), v2(C, None, C)),
    ("matching-but-list-unnamed", p2([A], [A], None, "observed"), v2(I, U, C)),
    # observation that contradicts the observed side
    ("observed-but-missing", p2([], GONE, "observed"), no("E_COVERAGE_CONTRADICTION", "observed")),
    ("absent-but-there", p2([], [], "absent"), no("E_COVERAGE_CONTRADICTION", "observed")),
    # wrong types
    ("observed-list-is-text", p2([], "zzz", "observed"), no("E_VALUE_TYPE", "observed")),
    ("observed-list-is-text-unnamed", p2([], "zzz"), no("E_VALUE_TYPE", "observed")),
    ("observed-list-is-null", p2([], None, "absent"), no("E_VALUE_TYPE", "observed")),
    ("intent-list-is-text", p2("zzz", [], "observed"), no("E_VALUE_TYPE", "intent")),
    ("element-is-text", p2([], ["junk"], "observed"), no("UNSUPPORTED_SYNTAX", "observed")),
    ("duplicate-element", p2([A, A], [A], "observed"), no("PATH_DUPLICATE_IDENTITY", "intent")),
    ("element-parent-is-text", p2([{"k": "a", "s": {"v": 1}}], [{"k": "a", "s": "t"}], "observed", elements=("$.s.v",)),
     no("E_VALUE_TYPE", "observed")),
    ("scalar-parent-is-text-unnamed", p2([], [], "observed", intent_extra={"o": {"p": "x"}}, observed_extra={"o": "t"},
                                         scalars=("$.n", "$.o.p")), no("E_VALUE_TYPE", "observed")),
    # an array compared as one value follows the observation like any value
    ("array-scalar-unnamed", p2([], [], "observed", intent_extra={"s": [1]}, observed_extra={"s": [1]}, scalars=("$.n", "$.s")),
     {"object": I, "fields": {"$.n": C, "$.s": U, "$.l": C}}),
    # plans
    ("list-without-element-plan", p2([], [], "observed", elements=()), no("E_PLAN_INVALID")),
    ("list-inside-a-scalar", p2([], [], "observed", scalars=("$.n", "$.l.x")), no("E_PLAN_INVALID")),
    # protocol 1
    ("v1-observed-empty", p1([], [], "observed"), ok(C, **{"/n": C, "/l": C})),
    ("v1-empty-but-unnamed", p1([], []), ok(I, **{"/n": C, "/l": U})),
    ("v1-proven-absent-wanted-empty", p1([], GONE, "absent"), ok(D, **{"/n": C, "/l": D})),
    ("v1-matching", p1([A], [A], "observed"), ok(I, **{"/n": C, "/l/{k=a}/v": U})),
    ("v1-observed-but-missing", p1([], GONE, "observed"), no("E_COVERAGE_CONTRADICTION")),
    ("v1-observed-list-is-text", p1([], "zzz"), no("E_VALUE_TYPE")),
    ("v1-element-is-text", p1([], ["junk"], "observed"), no("E_ELEMENT_IDENTITY")),
    ("v1-key-missing", p1([], [{"v": "x"}], "observed"), no("E_ELEMENT_IDENTITY")),
    ("v1-key-is-null", p1([], [{"k": None}], "observed"), no("E_ELEMENT_IDENTITY")),
    ("v1-key-is-composite", p1([], [{"k": [1]}], "observed"), no("E_ELEMENT_IDENTITY")),
    ("v1-key-holds-a-separator", p1([], [{"k": "a,b"}], "observed"), no("E_ELEMENT_IDENTITY")),
    ("v1-duplicate", p1([A, A], [], "observed"), no("E_ELEMENT_IDENTITY")),
    ("v1-key-types-differ", p1([{"k": 100}], [{"k": "100"}], "observed"), no("E_ELEMENT_IDENTITY")),
    ("v1-atomic-with-element-plan", p1([A], [], "observed", topology="atomic", keys=()), no("E_PLAN_INVALID")),
    ("v1-bool-key-against-text", p1([{"k": True}], [{"k": "true"}], "observed"), no("E_ELEMENT_IDENTITY")),
    ("v1-extra-element-without-the-field", p1([], [{"k": "a"}], "observed"),
     ok(D, **{"/n": C, "/l": D, "/l/{k=a}/v": U})),
    ("v1-scalar-parent-is-text", p1([], [], "observed", scalars=("/o/p",), intent_extra={"o": {"p": "x"}},
                                    observed_extra={"o": "t"}), no("E_VALUE_TYPE")),
    ("v1-selector-meets-no-list", p1([], [], "observed", scalars=("/q/{k=a}/v",), intent_extra={"q": [A]},
                                     observed_extra={"q": "t"}), no("E_VALUE_TYPE")),
    ("v1-selected-element-parent-is-text",
     p1([], [], "observed", scalars=("/q/{k=a}/s/v",), intent_extra={"q": [{"k": "a", "s": {"v": 1}}]},
        observed_extra={"q": [{"k": "a", "s": "t"}]}), no("E_VALUE_TYPE")),
    ("v1-two-part-selector-parent-is-text",
     p1([], [], "observed", scalars=("/q/{k=a,j=b}/s/v",), intent_extra={"q": [{"k": "a", "j": "b", "s": {"v": 1}}]},
        observed_extra={"q": [{"k": "a", "j": "b", "s": "t"}]}), no("E_VALUE_TYPE")),
    ("v1-selector-passes-other-elements",
     p1([], [], "observed", scalars=("/q/{k=a}/s/v",),
        intent_extra={"q": [{"s": "t"}, {"k": "b", "s": "t"}, {"k": "a", "s": {"v": 1}}]},
        observed_extra={"q": [{"s": "t"}, {"k": "b", "s": "t"}, {"k": "a", "s": {"v": 1}}]},
        obs_extra=(("/q/{k=a}/s/v", "observed"),)), ok(C, **{"/n": C, "/l": C, "/q/{k=a}/s/v": C})),
    # plans that would let a comparison be skipped or counted twice
    ("v1-scalar-twice", raw1({"n": 1}, {"n": 1}, ("/n", "/n")), no("E_PLAN_INVALID")),
    ("v1-list-twice", raw1({"n": 1, "l": []}, {"n": 1, "l": []}, ("/n",),
                           (("/l", "map", ("k",), ("v",)), ("/l", "map", ("k",), ("v",)))), no("E_PLAN_INVALID")),
    ("v1-atomic-with-key", p1([A], [], "observed", topology="atomic"), no("E_PLAN_INVALID")),
    ("v1-empty-key-name", p1([], [], "observed", keys=("k", "")), no("E_PLAN_INVALID")),
    ("v1-second-scalar-inside-the-list", p1([], [], "observed", scalars=("/l/x",)), no("E_PLAN_INVALID")),
    ("v1-list-inside-a-second-scalar", raw1({"n": 1}, {"n": 1}, ("/n", "/w"), (("/w/l", "map", ("k",), ("v",)),)),
     no("E_PLAN_INVALID")),
    ("list-inside-a-second-scalar", raw2({"n": 1}, {"n": 1}, ("$.n", "$.w"), (("$.w.l", ("$.v",)),)), no("E_PLAN_INVALID")),
    # nested lists and missing parents
    ("v1-parent-of-the-list-is-text", raw1({"w": {"l": []}}, {"w": "t"}, (), (("/w/l", "map", ("k",), ("v",)),)),
     no("E_VALUE_TYPE")),
    ("v1-element-field-parent-is-text",
     raw1({"l": [{"k": "a", "s": {"v": 1}}]}, {"l": [{"k": "a", "s": "t"}]}, (), (("/l", "map", ("k",), ("s/v",)),), ("/l",)),
     no("E_VALUE_TYPE")),
    ("v1-selected-element-absent",
     raw1({"q": []}, {"q": []}, ("/q/{k=zz}/v",), (), ("/q/{k=zz}/v",)), no("E_COVERAGE_CONTRADICTION")),
    ("v1-missing-middle-parent", raw1({"o": {}}, {"o": {}}, ("/o/p/r",), (), ("/o/p/r",)), no("E_COVERAGE_CONTRADICTION")),
    ("v1-missing-root", raw1({}, {}, ("/z/y",), (), ("/z/y",)), no("E_COVERAGE_CONTRADICTION")),
    # one side only
    ("v1-extra-element-with-the-field-unnamed", p1([], [A], "observed"), ok(D, **{"/n": C, "/l": D, "/l/{k=a}/v": U})),
    ("v1-extra-element-differing",
     raw1({"l": []}, {"l": [A]}, (), (("/l", "map", ("k",), ("v",)),), ("/l", "/l/{k=a}/v")), ok(D, **{"/l/{k=a}/v": NC})),
    ("v1-missing-element-field-proven-absent",
     raw1({"l": [A]}, {"l": []}, (), (("/l", "map", ("k",), ("v",)),), ("/l",)).replace(
         '"observation":[', '"observation":[{"path":"/l/{k=a}/v","coverage":"absent"},'), ok(D, **{"/l/{k=a}/v": D})),
    ("v1-braces-in-a-name-are-no-selector",
     raw1({"o": {"a}": 1, "{b": 2}}, {"o": {"a}": 1, "{b": 2}}, ("/o/a}", "/o/{b"), (), ("/o/a}", "/o/{b")),
     ok(C, **{"/o/a}": C, "/o/{b": C})),
    # an entry below a list names an element in the spelling the elements are written in, or the request is refused
    ("v1-selector-for-a-number-key-in-another-spelling",
     raw1({"l": [{"k": 1, "v": "a"}]}, {"l": [{"k": 1, "v": "a"}]}, (), (("/l", "map", ("k",), ("v",)),), ("/l", "/l/{k=1.0}/v")),
     no("E_REQUEST_INVALID")),
    ("v1-selector-for-a-number-key-in-its-own-spelling",
     raw1({"l": [{"k": 1, "v": "a"}]}, {"l": [{"k": 1, "v": "a"}]}, (), (("/l", "map", ("k",), ("v",)),), ("/l", "/l/{k=1}/v")),
     ok(C, **{"/l/{k=1}/v": C})),
    ("v1-selector-for-a-string-key-that-looks-like-a-float",
     raw1({"l": [{"k": "1.0", "v": "a"}]}, {"l": [{"k": "1.0", "v": "a"}]}, (), (("/l", "map", ("k",), ("v",)),), ("/l", "/l/{k=1.0}/v")),
     ok(C, **{"/l/{k=1.0}/v": C})),
    ("v1-selector-with-the-keys-in-another-order",
     raw1({"l": [{"a": 1, "b": 2, "v": "x"}]}, {"l": [{"a": 1, "b": 2, "v": "x"}]}, (), (("/l", "map", ("a", "b"), ("v",)),), ("/l", "/l/{b=2,a=1}/v")),
     no("E_REQUEST_INVALID")),
    ("v1-selector-for-an-element-neither-side-holds",
     raw1({"l": [{"k": "a", "v": "a"}]}, {"l": [{"k": "a", "v": "a"}]}, (), (("/l", "map", ("k",), ("v",)),), ("/l", "/l/{k=zz}/v")),
     no("E_REQUEST_INVALID")),
    ("v1-selector-for-the-element-itself-in-another-spelling",
     raw1({"l": [{"k": 1, "v": "a"}]}, {"l": [{"k": 1, "v": "a"}]}, (), (("/l", "map", ("k",), ("v",)),), ("/l", "/l/{k=1.0}")),
     no("E_REQUEST_INVALID")),
    ("v1-selector-an-entry-below-a-list-that-is-no-selector-is-left-alone",
     raw1({"l": [{"k": 1, "v": "a"}]}, {"l": [{"k": 1, "v": "a"}]}, (), (("/l", "map", ("k",), ("v",)),), ("/l", "/l/x", "/l/{k=1}/v")),
     ok(C, **{"/l/{k=1}/v": C})),
    ("v1-selector-a-nested-list-entry-is-spelled-as-well",
     raw1({"o": {"l": [{"k": 1, "v": "a"}]}}, {"o": {"l": [{"k": 1, "v": "a"}]}}, (), (("/o/l", "map", ("k",), ("v",)),), ("/o/l", "/o/l/{k=1.0}/v")),
     no("E_REQUEST_INVALID")),
    ("v1-missing-element-unnamed", p1([A], [], "observed"), ok(D, **{"/n": C, "/l": D, "/l/{k=a}/v": U})),
    # a scalar around another planned scalar: one observation entry could contradict the other
    ("v1-scalar-around-a-scalar", raw1({"o": {"p": 1}}, {"o": {"p": 1}}, ("/o/p", "/o"), (), ("/o/p",)), no("E_PLAN_INVALID")),
    ("scalar-around-a-scalar", raw2({"o": {"p": "1"}}, {"o": {"p": "1"}}, ("$.o.p", "$.o"), (), ("$.o.p",)), no("E_PLAN_INVALID")),
    ("v1-list-around-a-list", raw1({}, {}, (), (("/w", "map", ("k",), ("v",)), ("/w/l", "map", ("k",), ("v",)))),
     no("E_PLAN_INVALID")),
    # an entry for an enclosing path binds what lies below it
    *[("v1-observed-below-" + c, raw1({"o": {"p": 1}}, {"o": {"p": 1}}, ("/o/p",), (), ("/o/p",)).replace(
        '"observation":[', '"observation":[{"path":"/o","coverage":"%s"},' % c), no("E_COVERAGE_CONTRADICTION"))
      for c in ("absent", "unobserved", "unknown")],
    *[("observed-below-" + c, raw2({"o": {"p": "1"}}, {"o": {"p": "1"}}, ("$.o.p",), (), ("$.o.p",)).replace(
        '"observation":[', '"observation":[{"path":"$.o","coverage":"%s"},' % c), no("E_COVERAGE_CONTRADICTION", "observed"))
      for c in ("absent", "unobserved", "unknown")],
    ("element-observed-below-an-unobserved-list", p2([A], [A], "unobserved", "observed"), no("E_COVERAGE_CONTRADICTION", "observed")),
    ("absent-below-unobserved", raw2({"o": {"p": "1"}}, {}, ("$.o.p",)).replace(
        '"observation":[]', '"observation":[{"path":"$.o","coverage":"unobserved"},{"path":"$.o.p","coverage":"absent"}]'),
     no("E_COVERAGE_CONTRADICTION", "observed")),
    ("absent-below-absent", raw2({"o": {"p": "1"}}, {}, ("$.o.p",)).replace(
        '"observation":[]', '"observation":[{"path":"$.o","coverage":"absent"},{"path":"$.o.p","coverage":"absent"}]'),
     {"object": D, "fields": {"$.o.p": D}}),
    ("observed-below-observed", raw2({"o": {"p": "1"}}, {"o": {"p": "1"}}, ("$.o.p",), (), ("$.o", "$.o.p")),
     {"object": C, "fields": {"$.o.p": C}}),
    ("v1-element-observed-below-an-unobserved-list", p1([A], [A], "unobserved", obs_extra=(("/l/{k=a}/v", "observed"),)),
     no("E_COVERAGE_CONTRADICTION")),
    ("v1-list-observed-below-an-unobserved-parent",
     raw1({"o": {"l": []}}, {"o": {"l": []}}, (), (("/o/l", "map", ("k",), ("v",)),), ("/o/l",)).replace(
         '"observation":[', '"observation":[{"path":"/o","coverage":"unobserved"},'), no("E_COVERAGE_CONTRADICTION")),
    ("list-observed-below-an-unobserved-parent",
     raw2({"o": {"l": []}}, {"o": {"l": []}}, (), (("$.o.l", ("$.v",)),), ("$.o.l",)).replace(
         '"observation":[', '"observation":[{"path":"$.o","coverage":"unobserved"},'), no("E_COVERAGE_CONTRADICTION", "observed")),
    # the nearest parent may say nothing or "observed": a farther one still binds
    ("v1-observed-below-a-farther-unobserved",
     raw1({"a": {"b": {"c": 1}}}, {"a": {"b": {"c": 1}}}, ("/a/b/c",), (), ("/a/b", "/a/b/c")).replace(
         '"observation":[', '"observation":[{"path":"/a","coverage":"unobserved"},'), no("E_COVERAGE_CONTRADICTION")),
    ("observed-below-a-farther-unobserved",
     raw2({"a": {"b": {"c": "1"}}}, {"a": {"b": {"c": "1"}}}, ("$.a.b.c",), (), ("$.a.b", "$.a.b.c")).replace(
         '"observation":[', '"observation":[{"path":"$.a","coverage":"unobserved"},'), no("E_COVERAGE_CONTRADICTION", "observed")),
    ("v1-path-without-a-leading-slash-below-unobserved",
     raw1({"o": {"p": 1}}, {"o": {"p": 1}}, ("o/p",), (), ("o/p",)).replace(
         '"observation":[', '"observation":[{"path":"o","coverage":"unobserved"},'), no("E_COVERAGE_CONTRADICTION")),
    # the root encloses every path
    *[("v1-observed-below-the-root-" + n, raw1({"o": {"p": 1}}, {"o": {"p": 1}}, ("/o/p",), (), ("/o/p",)).replace(
        '"observation":[', '"observation":[{"path":"%s","coverage":"unobserved"},' % r), no("E_COVERAGE_CONTRADICTION"))
      for n, r in (("empty", ""), ("slash", "/"))],
    ("observed-below-the-root", raw2({"o": {"p": "1"}}, {"o": {"p": "1"}}, ("$.o.p",), (), ("$.o.p",)).replace(
        '"observation":[', '"observation":[{"path":"$","coverage":"unobserved"},'), no("E_COVERAGE_CONTRADICTION", "observed")),
    # paths are read by their grammar: an escaped separator is part of a name
    ("escaped-backslash-name-is-not-a-parent",
     raw2({"a\\": 1, "a.b": 2}, {"a\\": 1, "a.b": 2}, ("$.a\\\\", "$.a\\.b"), (), ("$.a\\.b", "$.a.b")),
     {"object": I, "fields": {"$.a\\\\": U, "$.a\\.b": C}}),
    ("unescaped-entry-says-nothing-of-an-escaped-name",
     raw2({"a.b": 1}, {"a.b": 1}, ("$.a\\.b",), (), ("$.a.b",)), {"object": I, "fields": {"$.a\\.b": U}}),
    ("list-under-a-dotted-name",
     raw2({"a.b": [{"k": "1", "v": 1}]}, {"a.b": [{"k": "1", "v": 1}]}, (), (("$.a\\.b", ("$.v",)),),
          ("$.a\\.b", '$.a\\.b[{k="1"}].v')), {"object": C, "fields": {'$.a\\.b[{k="1"}].v': C}}),
    ("nested-scalar-under-a-dotted-name",
     raw2({"a.b": {"x": "1"}}, {"a.b": {"x": "2"}}, ("$.a\\.b.x",), (), ("$.a\\.b.x",)), {"object": D, "fields": {"$.a\\.b.x": D}}),
    # protocol 1 paths have one form: one leading "/" at most, no empty segment, and are compared in it
    *[("v1-path-refused-" + n, raw1({"a": {"b": 1}}, {"a": {"b": 1}}, paths, (), ()), no("E_PLAN_INVALID"))
      for n, paths in (("root-empty", ("",)), ("root-slash", ("/",)), ("trailing-slash", ("/a/",)), ("empty-segment", ("a//b",)),
                       ("double-leading-slash", ("//a",)), ("two-spellings", ("/a", "a")), ("nested-across-spellings", ("/a", "a/b")),
                       ("too-deep", ("/" + "/".join(["a"] * 65),)), ("too-long", ("/" + "a" * 4096,)))],
    *[("path-refused-" + n, raw2({"a": "1"}, {"a": "1"}, paths, (), ()), no("E_PLAN_INVALID"))
      for n, paths in (("too-deep", ("$" + ".a" * 65,)), ("too-long", ("$." + "a" * 4096,)))],
    *[("v1-key-name-refused-" + n, raw1({"t": []}, {"t": []}, (), (("t", "map", (k,), ("v",)),), ("t",)), no("E_PLAN_INVALID"))
      for n, k in (("slash", "a/b"), ("equals", "a=b"), ("comma", "a,b"), ("brace", "a}"))],
    ("v1-element-path-planned-twice", raw1({"t": []}, {"t": []}, (), (("t", "map", ("k",), ("v", "/v")),), ("t",)), no("E_PLAN_INVALID")),
    ("v1-element-path-nested", raw1({"t": []}, {"t": []}, (), (("t", "map", ("k",), ("v", "v/w")),), ("t",)), no("E_PLAN_INVALID")),
    ("element-path-nested", raw2({"t": []}, {"t": []}, (), (("$.t", ("$.v", "$.v.w")),), ("$.t",)), no("E_PLAN_INVALID")),
    # one entry per path, with one of the four coverages
    ("v1-entry-repeated", raw1({"a": 1}, {"a": 1}, ("a",), (), ("a", "a")), no("E_REQUEST_INVALID")),
    ("v1-entry-in-two-spellings", raw1({"a": 1}, {"a": 1}, ("a",), (), ("a", "/a")), no("E_REQUEST_INVALID")),
    ("entry-repeated", raw2({"a": "1"}, {"a": "1"}, ("$.a",), (), ("$.a", "$.a")), no("E_REQUEST_INVALID")),
    ("v1-unknown-coverage-word", raw1({"a": 1}, {"a": 1}, ("a",), (), ("a",)).replace('"coverage":"observed"', '"coverage":"seen"'),
     no("E_REQUEST_INVALID")),
    ("unknown-coverage-word", raw2({"a": "1"}, {"a": "1"}, ("$.a",), (), ("$.a",)).replace('"coverage":"observed"', '"coverage":"seen"'),
     no("E_REQUEST_INVALID")),
    # the bounds themselves are allowed: 64 segments and 4096 bytes
    *[(n, raw1({"b": 1}, {"b": 1}, (path,)), {"object": I, "fields": {path: U}})
      for n, path in (("v1-path-at-the-depth-bound", "/" + "/".join(["a"] * 64)), ("v1-path-at-the-length-bound", "a" * 4096),
                      ("v1-slashed-path-at-the-length-bound", "/" + "a" * 4095))],
    *[(n, raw2({"b": "1"}, {"b": "1"}, (path,)), {"object": I, "fields": {path: U}})
      for n, path in (("path-at-the-depth-bound", "$" + ".a" * 64), ("path-at-the-length-bound", "$." + "a" * 4094))],
    # the root is no planned path, and the element paths of a collection are checked like every other
    ("path-refused-root", raw2({"a": "1"}, {"a": "1"}, ("$",)), no("E_PLAN_INVALID")),
    ("element-path-planned-twice", raw2({"t": []}, {"t": []}, (), (("$.t", ("$.v", "$.v")),), ("$.t",)), no("E_PLAN_INVALID")),
    ("element-path-not-canonical", raw2({"t": []}, {"t": []}, (), (("$.t", ("v",)),), ("$.t",)), no("E_PLAN_INVALID")),
    # an element path written with a leading "/" keeps it in the field path; its element still encloses it, the doubled "/" adds no path
    ("v1-element-of-a-slashed-element-path-encloses", p1([A], [A], "observed", elements=("/v",),
     obs_extra=(("/l/{k=a}//v", "observed"), ("/l/{k=a}", "unobserved"))), no("E_COVERAGE_CONTRADICTION")),
    ("v1-trailing-slash-entry-is-refused", p1([A], [A], "observed", elements=("/v",),
     obs_extra=(("/l/{k=a}//v", "observed"), ("/l/{k=a}/", "unobserved"))), no("E_REQUEST_INVALID")),
    ("v1-a-prefix-of-a-name-is-no-parent", raw1({"o": {"ab": 1}}, {"o": {"ab": 1}}, ("o/ab",), (), ("o/ab",)).replace(
     '"observation":[', '"observation":[{"path":"o/a","coverage":"unobserved"},'), {"object": C, "fields": {"o/ab": C}}),
    ("v1-set-with-element-plan", p1([A], [], "observed", topology="set", keys=()), no("E_PLAN_INVALID")),
    ("v1-map-without-key", p1([A], [], "observed", keys=()), no("E_PLAN_INVALID")),
    ("v1-map-without-element-plan", p1([A], [], "observed", elements=()), no("E_PLAN_INVALID")),
]


def entries(request, *pairs):
    """The request with these observation entries in place of the ones it has."""
    q = json.loads(request)
    q["observation"] = [{"path": p, "coverage": c} for p, c in pairs]
    return dumps(q)


V1N = raw1({"n": 1}, {"n": 1}, ("n",))
BS = chr(92)
SURROGATE = raw2({"n": "A"}, {"n": "B"}, ("$.n",), (), ("$.n",))
TWICE = {"t": [{"k": "a", "v": "x"}, {"k": "a", "v": "y"}]}
ONCE = {"t": [{"k": "a", "v": "x"}]}
CASES += [
    # one path, one name: the spelling of a plan or of an entry cannot step around an entry above it
    ("v1-slashless-plan-below-an-absent-root", entries(V1N, ("/", "absent"), ("/n", "observed")), no("E_COVERAGE_CONTRADICTION")),
    ("v1-slashless-plan-below-an-unobserved-root", entries(V1N, ("", "unobserved"), ("n", "observed")), no("E_COVERAGE_CONTRADICTION")),
    ("v1-slashless-plan-and-entry", entries(V1N, ("n", "observed")), ok(C, n=C)),
    ("v1-slashless-plan-slashed-entry", entries(V1N, ("/n", "observed")), ok(C, n=C)),
    ("entry-that-is-no-path", entries(raw2({"n": "1"}, {"n": "1"}, ("$.n",)), ("$.n", "observed"), ("$.", "absent")),
     no("E_REQUEST_INVALID")),
    # coverage and the observed value have to say the same
    ("absent-scalar-that-is-there", entries(raw2({}, {"n": "5"}, ("$.n",)), ("$.n", "absent")),
     no("E_COVERAGE_CONTRADICTION", "observed")),
    ("absent-nested-scalar-that-is-there", entries(raw2({}, {"a": {"b": "5"}}, ("$.a.b",)), ("$.a.b", "absent")),
     no("E_COVERAGE_CONTRADICTION", "observed")),
    ("absent-parent-that-is-there", entries(raw2({}, {"a": {}}, ("$.a.b",)), ("$.a", "absent")),
     no("E_COVERAGE_CONTRADICTION", "observed")),
    ("v1-absent-scalar-that-is-there", entries(raw1({}, {"n": 5}, ("/n",)), ("/n", "absent")), no("E_COVERAGE_CONTRADICTION")),
    ("absent-element-field-that-is-there", p2([A], [A], "observed", "absent"), no("E_COVERAGE_CONTRADICTION", "observed")),
    ("absent-element-that-is-there", p2([A], [A], "observed", None, obs_extra=(('$.l[{k="a"}]', "absent"),)),
     no("E_COVERAGE_CONTRADICTION", "observed")),
    ("observed-scalar-on-neither-side", entries(raw2({}, {}, ("$.n",)), ("$.n", "observed")),
     no("E_COVERAGE_CONTRADICTION", "observed")),
    ("observed-scalar-only-in-the-intent", entries(raw2({"n": "1"}, {}, ("$.n",)), ("$.n", "observed")),
     no("E_COVERAGE_CONTRADICTION", "observed")),
    ("v1-observed-scalar-on-neither-side", entries(raw1({}, {}, ("/n",)), ("/n", "observed")), no("E_COVERAGE_CONTRADICTION")),
    ("observed-element-field-on-neither-side", p2([{"k": "a"}], [{"k": "a"}], "observed", "observed"),
     no("E_COVERAGE_CONTRADICTION", "observed")),
    ("unobserved-scalar-that-is-there", entries(raw2({"n": "1"}, {"n": "2"}, ("$.n",)), ("$.n", "unobserved")),
     {"object": I, "fields": {"$.n": U}}),
    # a selector names one element, with keys of one type on both sides
    ("v1-selector-names-two-elements", raw1(ONCE, TWICE, ("/t/{k=a}/v",), (), ("/t/{k=a}/v",)), no("E_ELEMENT_IDENTITY")),
    ("v1-selector-key-types-differ", raw1({"t": [{"k": 1, "v": "x"}]}, {"t": [{"k": "1", "v": "x"}]}, ("/t/{k=1}/v",), (),
                                           ("/t/{k=1}/v",)), no("E_ELEMENT_IDENTITY")),
    # text the JSON decoder would rewrite is refused, so that two values never become one
    ("lone-high-surrogates", SURROGATE.replace('"A"', '"' + BS + 'ud83d"').replace('"B"', '"' + BS + 'ud83e"'),
     no("E_REQUEST_INVALID")),
    ("lone-surrogate-against-the-replacement-character",
     SURROGATE.replace('"A"', '"' + BS + 'ud800"').replace('"B"', '"' + BS + 'ufffd"'), no("E_REQUEST_INVALID")),
    ("lone-low-surrogate", SURROGATE.replace('"A"', '"' + BS + 'udc00"'), no("E_REQUEST_INVALID")),
    ("paired-surrogates", SURROGATE.replace('"A"', '"' + BS + 'ud83d' + BS + 'ude00"').replace('"B"', '"' + chr(0x1F600) + '"'),
     {"object": C, "fields": {"$.n": C}}),
    ("escaped-backslash-before-u", SURROGATE.replace('"A"', '"' + BS + BS + 'ud800"').replace('"B"', '"' + BS + BS + 'ud800"'),
     {"object": C, "fields": {"$.n": C}}),
]

X, Y = {"k": "a", "v": "x"}, {"k": "a", "v": "y"}


def p1_scalar(intent, observed, path, *pairs):
    """A protocol 1 request about one scalar path with these observation entries."""
    return entries(raw1(intent, observed, (path,)), *pairs)


def two(path, wrap):
    """One protocol 1 scalar behind a selector that two elements match, on both sides."""
    state = wrap([X, Y])
    return p1_scalar(state, state, path, (path, "observed"))


CASES += [
    # a selector is held to one element wherever it stands in a path
    ("v1-selector-below-a-field", two("o/t/{k=a}/v", lambda t: {"o": {"t": t}}), no("E_ELEMENT_IDENTITY")),
    ("v1-selector-below-a-field-named-with-a-closing-brace", two("o/a}/{k=a}/v", lambda t: {"o": {"a}": t}}),
     no("E_ELEMENT_IDENTITY")),
    ("v1-selector-below-a-field-named-with-an-opening-brace", two("o/{x/{k=a}/v", lambda t: {"o": {"{x": t}}),
     no("E_ELEMENT_IDENTITY")),
    ("v1-selector-behind-another-element", two("t/{k=a}/v", lambda t: {"t": [{"k": "b"}] + t}), no("E_ELEMENT_IDENTITY")),
    ("v1-selector-ambiguous-on-the-observed-side-only",
     p1_scalar({"o": {"t": [X]}}, {"o": {"t": [X, Y]}}, "o/t/{k=a}/v", ("o/t/{k=a}/v", "observed")), no("E_ELEMENT_IDENTITY")),
    ("v1-selector-below-a-selected-element",
     two("t/{k=a}/u/{j=b}/v", lambda u: {"t": [{"k": "a", "u": [{"j": "b"}, {"j": "b"}]}]}), no("E_ELEMENT_IDENTITY")),
    ("v1-selected-element-in-the-intent-only", p1_scalar({"t": [X]}, {"t": []}, "t/{k=a}/v"),
     {"object": I, "fields": {"t/{k=a}/v": U}}),
    ("v1-selected-element-in-the-observed-only", p1_scalar({"t": []}, {"t": [X]}, "t/{k=a}/v", ("t/{k=a}/v", "observed")),
     {"object": D, "fields": {"t/{k=a}/v": NC}}),
    ("v1-selector-in-a-list-path", raw1({"t": [X, Y]}, {"t": [X, Y]}, (), (("t/{k=a}/l", "map", ("k",), ("v",)),)),
     no("E_ELEMENT_IDENTITY")),
    ("v1-wrong-type-comes-before-an-ambiguous-selector",
     raw1({"t": [X, Y]}, {"t": "zzz"}, (), (("t/{k=a}/l", "map", ("k",), ("v",)),)), no("E_VALUE_TYPE")),
    ("v1-selector-in-an-element-field-path",
     p1([{"k": "a", "s": [{"j": "b"}, {"j": "b"}]}], [{"k": "a", "s": [{"j": "b"}, {"j": "b"}]}], "observed",
        elements=("s/{j=b}/v",)), no("E_ELEMENT_IDENTITY")),
    # protocol 1: entries of parents, elements and element fields agree with the observed value
    ("v1-absent-parent-that-is-there", p1_scalar({}, {"a": {}}, "a/b", ("a", "absent")), no("E_COVERAGE_CONTRADICTION")),
    ("v1-absent-element-that-is-there", p1([A], [A], "observed", obs_extra=(("/l/{k=a}", "absent"),)),
     no("E_COVERAGE_CONTRADICTION")),
    ("v1-absent-element-field-that-is-there", p1([A], [A], "observed", obs_extra=(("/l/{k=a}/v", "absent"),)),
     no("E_COVERAGE_CONTRADICTION")),
    # protocol 1: an entry that names no path
    ("v1-entry-with-two-leading-separators", p1_scalar({"n": 1}, {"n": 1}, "n", ("//n", "observed")), no("E_REQUEST_INVALID")),
    ("v1-entry-with-a-trailing-separator", p1_scalar({"n": 1}, {"n": 1}, "n", ("n/", "observed")), no("E_REQUEST_INVALID")),
    ("v1-entry-with-an-empty-segment", p1_scalar({"n": 1}, {"n": 1}, "n", ("a//n", "observed")), no("E_REQUEST_INVALID")),
    ("v1-a-bad-plan-comes-before-a-contradiction",
     entries(raw1({}, {"n": 5}, ("n", "n")), ("n", "absent")), no("E_PLAN_INVALID")),
    # protocol 2: nothing is refused that does not contradict
    ("absent-nested-scalar-that-is-not-there", entries(raw2({}, {"a": {}}, ("$.a.b",)), ("$.a.b", "absent")),
     {"object": C, "fields": {"$.a.b": OA}}),
    ("observed-root-entry", entries(raw2({"n": "1"}, {"n": "1"}, ("$.n",)), ("$", "observed"), ("$.n", "observed")),
     {"object": C, "fields": {"$.n": C}}),
    ("absent-element-that-is-not-there", p2([A], [], "observed", None, obs_extra=(('$.l[{k="a"}]', "absent"),)),
     v2(D, D, U)),
]


def num(intent_l, observed_l, spell, seen=(), keys=("k",)):
    """A protocol 1 request around `/l` whose number keys are written as `spell` says: marker -> literal."""
    r = raw1({"l": intent_l}, {"l": observed_l}, (), (("/l", "map", keys, ("v",)),), ("/l",) + tuple(seen))
    for marker, literal in spell.items():
        r = r.replace('"%s"' % marker, literal)
    return r


def element(k):
    """One element with the key `k` (a marker or a value)."""
    return {"k": k, "v": "x"}


def around(intent, observed, coverage, proto):
    """A list under `a`, with one entry for `a` itself."""
    if proto == 1:
        return entries(raw1(intent, observed, (), (("/a/l", "map", ("k",), ("v",)),)), ("/a", coverage))
    return entries(raw2(intent, observed, (), (("$.a.l", ("$.v",)),)), ("$.a", coverage))


# protocol 1: a number key is identified by its value, not by how it was written
CASES += [(n, num([element("@i")], [element("@o")], {"@i": i, "@o": o}, ("/l/{k=%s}/v" % ident,)),
           {"object": C, "fields": {"/l/{k=%s}/v" % ident: C}})
          for n, i, o, ident in (("v1-key-with-a-zero-fraction", "1", "1.0", "1"), ("v1-key-with-an-exponent", "100", "1e2", "100"),
                                 ("v1-key-with-a-capital-exponent", "100", "1E+2", "100"), ("v1-key-minus-zero", "0", "-0", "0"),
                                 ("v1-key-fraction-with-a-trailing-zero", "1.5", "1.50", "1.5"))]
CASES += [("v1-key-repeated-as-" + n, num([element("@a"), element("@b")], [], {"@a": a, "@b": b}), no("E_ELEMENT_IDENTITY"))
          for n, a, b in (("a-fraction", "1", "1.0"), ("an-exponent", "10", "1e1"), ("minus-zero", "0", "-0"))]
CASES += [
    ("v1-key-large-integers-stay-apart",
     num([element("@a"), element("@b")], [element("@a"), element("@b")], {"@a": "9007199254740992", "@b": "9007199254740993"},
         ("/l/{k=9007199254740992}/v", "/l/{k=9007199254740993}/v")),
     {"object": C, "fields": {"/l/{k=9007199254740992}/v": C, "/l/{k=9007199254740993}/v": C}}),
    ("v1-selector-finds-a-number-written-otherwise",
     raw1({"t": [{"k": 1, "v": "x"}]}, {"t": [{"k": "@o", "v": "x"}]}, ("/t/{k=1}/v",), (), ("/t/{k=1}/v",)).replace('"@o"', "1.0"),
     {"object": C, "fields": {"/t/{k=1}/v": C}}),
]


def scalar(intent, observed):
    """A protocol 1 request around the scalar `/s`, written with the two literals."""
    return raw1({"s": "@i"}, {"s": "@o"}, ("/s",), (), ("/s",)).replace('"@i"', intent).replace('"@o"', observed)


def same(ident):
    """The expectation of a conformant element under the identity `ident`."""
    return {"object": C, "fields": {"/l/{k=%s}/v" % ident: C}}


# protocol 1 numbers (the names start with "v1-number-": a refusal here is the library's too)
CASES += [("v1-number-" + n, num([element("@i")], [element("@o")], {"@i": i, "@o": o}, ("/l/{k=%s}/v" % ident,)), same(ident))
          for n, i, o, ident in (("one-with-a-zero-exponent", "1", "1e0", "1"), ("a-million", "1000000", "1000000.0", "1000000"),
                                 ("a-negative-million", "-1000000", "-1e6", "-1000000"), ("zero-and-minus-zero-point", "0", "-0.0", "0"),
                                 ("zero-point-and-zero", "0.0", "0", "0"), ("zero-with-a-large-negative-exponent", "0", "0e-400", "0"),
                                 ("the-largest-exact-fraction-spelling", "9007199254740991", "9007199254740991.0", "9007199254740991"),
                                 ("a-large-integer-literal-stays-exact", "9007199254740993", "9007199254740993", "9007199254740993"),
                                 ("a-tenth", "0.1", "0.10", "0.1"))]
CASES += [("v1-number-key-beyond-exactness-" + n, num([element("@a")], [element("@a")], {"@a": a}), no("E_ELEMENT_IDENTITY"))
          for n, a in (("2-to-53", "9007199254740992.0"), ("2-to-53-plus-one", "9007199254740993.0"), ("1e23", "1e23"),
                       ("negative", "-1e23"))]
for n, literal in (("overflow", "1e400"), ("negative-overflow", "-1e400"), ("underflow", "1e-400"), ("negative-underflow", "-1e-400"),
                   ("underflow-just-below-the-smallest", "2e-324")):
    CASES += [
        ("v1-number-" + n + "-as-a-key", num([element("@a")], [element("@a")], {"@a": literal}), no("E_REQUEST_INVALID")),
        ("v1-number-" + n + "-as-a-scalar", scalar(literal, literal), no("E_REQUEST_INVALID")),
        ("v1-number-" + n + "-in-an-unplanned-member",
         raw1({"s": 1, "x": {"y": ["@a"]}}, {"s": 1}, ("/s",), (), ("/s",)).replace('"@a"', literal), no("E_REQUEST_INVALID")),
        ("v1-number-" + n + "-comes-before-a-missing-identity",
         num([{"v": "x"}], [element("@a")], {"@a": literal}), no("E_REQUEST_INVALID")),
    ]
# an integer literal stays exact beyond the range of a float
CASES += [("v1-number-an-integer-beyond-the-float-range", num([element("@a")], [element("@a")], {"@a": "1" + "0" * 400},
                                                           ("/l/{k=1%s}/v" % ("0" * 400),)), same("1" + "0" * 400)),
          ("v1-number-nine-underflows", scalar("9e-400", "9e-400"), no("E_REQUEST_INVALID"))]


def repeated(old, new):
    """A scalar request in which the text `old` is written as `new`."""
    r = scalar("1", "1")
    assert old in r, (old, r)
    return r.replace(old, new, 1)


# protocol 1: nothing may be written twice, nor under a member name in another case (the command only)
_BASE = scalar("1", "1")
CASES += [("v1-command-refuses-" + n, r, no("E_REQUEST_INVALID")) for n, r in (
    ("a-repeated-field-hiding-an-overflow", repeated('"observed":{', '"observed":{"s":1e400,')),
    ("a-repeated-field", repeated('"intent":{', '"intent":{"s":2,')),
    ("a-repeated-nested-field", repeated('"intent":{', '"intent":{"x":{"c":1,"c":2},')),
    ("a-repeated-envelope-member", repeated('"observation":', '"observation":[],"observation":')),
    ("an-envelope-member-in-another-case", repeated('"observed":{', '"Observed":{"s":1e400},"observed":{')),
    ("a-repeated-protocol", repeated('{"protocol":1', '{"protocol":1,"protocol":1')),
)]
# a key is never rounded
CASES += [("v1-number-a-rounded-key-" + n, num([element("@a")], [element("@a")], {"@a": a}), no("E_ELEMENT_IDENTITY"))
          for n, a in (("near-one", "1.00000000000000001"), ("a-long-tenth", "0.1000000000000000000001"),
                       ("below-the-limit", "9007199254740990.9"))]


def numeric(intent, observed):
    """The scalar request of two literals, compared `numeric`ally."""
    return scalar(intent, observed).replace('"compare":"exact"', '"compare":"numeric"')


def judged(verdict):
    """The expectation for the scalar `/s`."""
    return {"object": C if verdict == C else "DRIFT", "fields": {"/s": verdict}}


# `numeric` compares decimal values in both languages
CASES += [("v1-number-numeric-" + n, numeric(i, o), judged(v)) for n, i, o, v in (
    ("a-tenth-and-its-string", "0.1", '"0.1"', C), ("a-tenth-and-a-fraction", "0.1", '"1/10"', C),
    ("a-longer-literal-differs", "1.0", "1.00000000000000001", "DRIFT"), ("a-longer-literal-itself", "1.00000000000000001",
                                                                       "1.00000000000000001", C),
    ("beyond-2-to-53", "9007199254740993.0", "9007199254740993", C), ("a-million", "1e6", "1000000", C),
    ("trailing-zeros", "0.10", "1e-1", C), ("not-the-binary-value", "0.1", '"0.1000000000000000055511151231257827021181583404541015625"', "DRIFT"),
)]
CASES += [("v1-number-exact-rounds-a-fraction", scalar("1.00000000000000001", "1"), judged(C))]
# the digit limit: 4096 digits are read, one more is refused before it is converted
_INT, _FRAC = "7" * 4096, "1." + "1" * 4095
for n, literal in (("integer", _INT), ("fraction", _FRAC)):
    CASES += [("v1-number-at-the-digit-limit-" + n, numeric(literal, literal), judged(C)),
              ("v1-number-over-the-digit-limit-" + n, numeric(literal + "1", literal + "1"), no("E_REQUEST_INVALID"))]
CASES += [("v1-number-at-the-digit-limit-as-a-key", num([element("@a")], [element("@a")], {"@a": _INT}, ("/l/{k=%s}/v" % _INT,)),
           same(_INT)),
          ("v1-number-over-the-digit-limit-as-a-key", num([element("@a")], [element("@a")], {"@a": _INT + "1"}),
           no("E_REQUEST_INVALID")),
          ("v1-number-a-long-numeric-string-is-not-a-number", numeric('"%s1"' % _INT, '"%s1"' % _INT), judged("NOT_COMPARABLE")),
          ("v1-number-a-long-string-compared-exactly", scalar('"%s1"' % _INT, '"%s1"' % _INT), judged(C))]
# an exponent a string writes is bounded too (8192): such a text is not read as a number, in both languages
CASES += [("v1-number-numeric-string-exponent-" + n, numeric('"%s"' % i, '"%s"' % o), judged(v)) for n, i, o, v in (
    ("at-the-limit", "1e8192", "1e8192", C), ("over-the-limit", "1e8193", "1e8193", "NOT_COMPARABLE"),
    ("a-zero-over-the-limit", "0e9999999", "0", "NOT_COMPARABLE"), ("negative-over-the-limit", "1e-8193", "1e-8193", "NOT_COMPARABLE"),
    ("binary-over-the-limit", "0x1p10000001", "0x1p10000001", "NOT_COMPARABLE"),
    ("in-a-fraction", "1e999999999/3", "1e999999999/3", "NOT_COMPARABLE"),
    ("in-a-fraction-below-the-library-limit", "1e100000/3", "1e100000/3", "NOT_COMPARABLE"),
    ("right-of-a-fraction", "1/3e100000", "1/3e100000", "NOT_COMPARABLE"), ("a-fraction-at-the-limit", "1/10", "1e-1", C),
    ("leading-zeros", "1e0000000008192", "1e8192", C),
    ("an-octal-looking-fraction", "12/014", "1", "NOT_COMPARABLE"), ("an-octal-looking-denominator", "010/3", "010/3", "NOT_COMPARABLE"),
    ("an-underscore-after-a-leading-zero", "0_8/3", "8/3", "NOT_COMPARABLE"), ("a-valid-octal-with-an-underscore", "0_1/3", "1/3", "NOT_COMPARABLE"), ("a-signed-octal-looking-numerator", "-014/3", "-14/3", "NOT_COMPARABLE"),
    # review r3 (2cefb86): a separator in the exponent, the other exponent markers and signs, and the shapes the mutants showed
    ("an-underscore-in-the-exponent-over-the-limit", "1e1_8193", "1e1_8193", "NOT_COMPARABLE"),
    ("an-underscore-in-the-exponent-far-over-the-limit", "1e99999_9", "1e99999_9", "NOT_COMPARABLE"),
    ("a-negative-underscore-exponent-over-the-limit", "1e-99999_9", "1e-99999_9", "NOT_COMPARABLE"),
    ("a-binary-underscore-exponent-over-the-limit", "8p1_8193", "8p1_8193", "NOT_COMPARABLE"),
    ("an-underscore-in-the-exponent-at-the-limit", "1e8_192", "1e8192", C),
    ("a-five-digit-exponent", "1e10000", "1e10000", "NOT_COMPARABLE"), ("a-plus-signed-exponent-over-the-limit", "1e+8193", "1e+8193", "NOT_COMPARABLE"),
    ("a-binary-exponent-below-the-limit", "1p9000", "1p9000", "NOT_COMPARABLE"), ("a-capital-e-over-the-limit", "1E8193", "1E8193", "NOT_COMPARABLE"),
    ("a-hex-text-with-two-markers", "0xep8193", "0xep8193", "NOT_COMPARABLE"), ("a-zero-with-a-capital-e", "0E5", "0", C),
    ("a-signed-octal-looking-numerator-plus", "+014/3", "+14/3", "NOT_COMPARABLE"),
    ("a-double-zero-numerator", "00/3", "0", "NOT_COMPARABLE"), ("a-zero-prefixed-numerator", "0010/3", "10/3", "NOT_COMPARABLE"), ("a-short-zero-prefixed-numerator", "01/3", "1/3", "NOT_COMPARABLE"),
    ("hex-digits-count-at-the-limit", "0x" + "f" * 4095, "0x" + "f" * 4095, C),
    ("capital-hex-digits-count-at-the-limit", "0x" + "F" * 4095, "0x" + "F" * 4095, C),
    ("capital-hex-digits-count-over-the-limit", "0x" + "F" * 4096, "0x" + "F" * 4096, "NOT_COMPARABLE"),
    ("a-capital-x-prefix-counts-hex-digits", "0X" + "f" * 4096, "0X" + "f" * 4096, "NOT_COMPARABLE"),
    ("a-capital-p-over-the-limit", "1P8193", "1P8193", "NOT_COMPARABLE"), ("a-capital-p-with-an-underscore-over-the-limit", "1P1_8193", "1P1_8193", "NOT_COMPARABLE"),
    # a hexadecimal text whose last digits follow an e (or E) reads as an exponent, as in Go
    ("a-hex-text-with-an-e-at-the-limit", "0x1e8192", "0x1e8192", C),
    ("a-hex-text-with-an-e-and-five-digits", "0x2e10000", "0x2e10000", "NOT_COMPARABLE"),
    ("a-hex-text-with-an-e-and-an-underscore", "0x2e1_0000", "0x2e1_0000", "NOT_COMPARABLE"),
    ("a-hex-text-with-two-e", "0x1e1e9999", "0x1e1e9999", "NOT_COMPARABLE"),
    ("a-hex-text-with-a-capital-e", "0x1E8193", "0x1E8193", "NOT_COMPARABLE"),
    ("hex-digits-count-over-the-limit", "0x" + "f" * 4096, "0x" + "f" * 4096, "NOT_COMPARABLE"),
    ("hex-digits-count-in-a-fraction", "0x" + "f" * 2049 + "/0x" + "f" * 2048, "1", "NOT_COMPARABLE"),
    ("a-plain-leading-zero-is-decimal", "010", "10", C), ("a-zero-numerator", "0/5", "0", C), ("a-decimal-fraction", "12/12", "1", C),
)]
# a number literal with a zero mantissa is a zero however large its exponent
CASES += [("v1-number-zero-with-a-huge-exponent-is-compared", numeric("0e99999999", "0"), judged(C))]
# F3, F4: a fraction without an exponent that overflows or underflows, and zeros count as digits
CASES += [("v1-number-a-fraction-overflow-without-an-exponent", scalar("1" * 400 + ".5", "1"), no("E_REQUEST_INVALID")),
          ("v1-number-a-fraction-underflow-without-an-exponent", scalar("0." + "0" * 400 + "1", "1"), no("E_REQUEST_INVALID")),
          ("v1-number-a-fraction-underflow-as-a-key", num([element("@a")], [element("@a")], {"@a": "0." + "0" * 400 + "1"}),
           no("E_REQUEST_INVALID")),
          ("v1-number-zeros-count-as-digits-at-the-limit", numeric("1" + "0" * 4095, "1" + "0" * 4095), judged(C)),
          ("v1-number-zeros-count-as-digits-over-the-limit", numeric("1" + "0" * 4096, "1" + "0" * 4096), no("E_REQUEST_INVALID"))]
# the command reads the request as sent: a number its coverage would keep from the library is refused too
CASES += [("v1-command-refuses-an-" + n + "-its-coverage-hides",
           raw1({"s": 1}, {"s": 1, "h": "@a"}, ("/s",), (), ("/s",)).replace('"@a"', literal), no("E_REQUEST_INVALID"))
          for n, literal in (("overflow", "1e400"), ("underflow", "1e-400"))]
CASES += [("v1-number-" + n + "-as-a-scalar-is-compared", scalar(a, a), {"object": C, "fields": {"/s": C}})
          for n, a in (("1e23", "1e23"), ("smallest-subnormal", "5e-324"))]
# an entry above a planned list agrees with the observed value, also when the list has no element and is not there
for proto, prefix, side, path in ((1, "v1-", "", "/a/l"), (2, "", "observed", "$.a.l")):
    CASES += [
        (prefix + "list-below-an-absent-parent-that-is-there", around({}, {"a": {}}, "absent", proto),
         no("E_COVERAGE_CONTRADICTION", side)),
        (prefix + "list-below-an-observed-parent-that-is-missing", around({}, {}, "observed", proto),
         no("E_COVERAGE_CONTRADICTION", side)),
        (prefix + "list-below-an-absent-parent-that-is-not-there", around({"a": {"l": []}}, {}, "absent", proto),
         {"object": I, "fields": {path: U}}),
    ]

text = json.dumps({"note": "Lists, types and coverage: outcomes written by hand (make_vectors.py).",
                   "cases": [{"name": n, "request": r, "expect": e} for n, r, e in CASES]}, indent=1, ensure_ascii=False) + "\n"
target = pathlib.Path(__file__).with_name("vectors.json")
if sys.argv[1:] == ["--check"]:
    sys.exit(0 if target.read_text() == text else "vectors.json is not what make_vectors.py writes")
target.write_text(text)
print(len(CASES), "cases")
