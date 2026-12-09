#!/usr/bin/env python3
"""Independent reference of what the evaluator must answer (object, field verdicts or refusal), written from the rules in
docs/EVAL-CLI.md with no engine code, for the requests of ../vectors.json. Exact comparison and the string and number keys of the
vectors only. Run: python3 -B semantics_ref.py ../vectors.json"""
import json
import re
import sys
from fractions import Fraction

from number_text import Rounded, written

NONE = object()


class Refused(Exception):
    """A refused request: code, and side where protocol 2 names one."""

    def __init__(self, code, side=""):
        super().__init__(code)
        self.code, self.side = code, side


def cuts2(path):
    """The offsets at which a segment of a canonical protocol 2 path starts."""
    out, i, quoted, inside = [], 1, False, False
    while i < len(path):
        c = path[i]
        if c == "\\":
            i += 2
            continue
        if quoted:
            quoted = c != '"'
        elif c == '"':
            quoted = True
        elif inside:
            inside = c != "]"
        elif c in ".[":
            out.append(i)
            inside = c == "["
        i += 1
    return out


def names(path, proto):
    """The names of a planned path."""
    if proto == 1:
        return path.strip("/").split("/")
    cuts = cuts2(path) + [len(path)]
    return [re.sub(r"\\(.)", r"\1", path[a + 1:b]) for a, b in zip(cuts, cuts[1:])]


def plain(path, proto):
    """The one form a planned path is compared in, or a refusal: bounded, and in protocol 1 without empty segments."""
    rest = path[1:] if proto == 1 and path.startswith("/") else path
    depth = len(cuts2(path)) if proto == 2 else len(rest.split("/"))
    if len(path.encode()) > 4096 or depth > 64 or depth == 0 or (proto == 1 and "" in rest.split("/")):
        raise Refused("E_PLAN_INVALID")
    return rest


def lies_in(paths, proto):
    """Refuse planned paths of which two are the same or one lies inside another."""
    forms = [plain(p, proto) for p in paths]
    sep = "." if proto == 2 else "/"
    if len(set(forms)) != len(forms) or any(b.startswith(a + sep) for a in forms for b in forms):
        raise Refused("E_PLAN_INVALID")


def get(value, path, side):
    """Follow names; NONE when something is missing; a present parent that is not an object is refused."""
    for n in path:
        if value is NONE:
            return NONE
        if n.startswith("{") and n.endswith("}"):
            if not isinstance(value, list):
                raise Refused("E_VALUE_TYPE", side)
            pairs = [p.split("=", 1) for p in n[1:-1].split(",")]
            value = next((e for e in value if isinstance(e, dict) and all(str(written(e.get(k))) == v for k, v in pairs)), NONE)
            continue
        if not isinstance(value, dict):
            raise Refused("E_VALUE_TYPE", side)
        value = value.get(n, NONE)
    return value


def number(x):
    """Whether a decoded value is a number."""
    return isinstance(x, (int, float)) and not isinstance(x, bool)


def digit_count(text):
    """Every digit of a text; with a hexadecimal prefix, a-f count as well."""
    hexa = "x" in text.lower()
    return sum(c.isdigit() or (hexa and c.lower() in "abcdef") for c in text)


def exponent_over_limit(text):
    """Whether a string writes, after its last e, E, p or P, an optional sign and digits whose value is over 8192."""
    cut = max(text.rfind(c) for c in "eEpP")
    if cut < 0:
        return False
    rest = text[cut + 1:]
    rest = (rest[1:] if rest[:1] in ("+", "-") else rest).replace("_", "")
    return rest.isascii() and rest.isdigit() and int(rest.lstrip("0") or "0") > 8192


def ambiguous_fraction(text):
    """Whether a fraction `a/b` has a side with a leading zero followed by a digit or an underscore."""
    if "/" not in text:
        return False
    return any(len(s) >= 2 and s[0] == "0" and (s[1] == "_" or s[1].isdigit()) for s in (p.lstrip("+-") for p in text.split("/")))


def decimal(x):
    """The decimal value `numeric` comparison reads: a literal as written, a float as its shortest text; None if not a number."""
    if number(x):
        return Fraction(x.text) if isinstance(x, Rounded) else Fraction(x) if isinstance(x, int) else Fraction(repr(x))
    if isinstance(x, str) and digit_count(x) <= 4096 and not exponent_over_limit(x) and not ambiguous_fraction(x):
        plain_hex = re.fullmatch("([+-]?)0[xX]([0-9a-fA-F]+)", x)
        if plain_hex:  # the vectors use no other hexadecimal shape that is a number
            return (-1 if plain_hex.group(1) == "-" else 1) * Fraction(int(plain_hex.group(2), 16))
        try:
            return Fraction(x)
        except (ValueError, ZeroDivisionError):
            return None
    return None


def classify(coverage, intent, observed, compare="exact"):
    """The verdict of one value pair under its coverage."""
    if coverage == "observed":
        if intent is NONE and observed is NONE:
            return "CONFORMANT"
        i, o = (None if x is NONE else x for x in (intent, observed))
        if compare == "numeric" and i is not None and o is not None:
            a, b = decimal(i), decimal(o)
            return "NOT_COMPARABLE" if a is None or b is None else "CONFORMANT" if a == b else "DRIFT"
        if number(i) and number(o):  # exact: an integer exactly, any other number as the float it reads as
            i, o = (x if isinstance(x, int) else int(x) if x == int(x) else float(x) for x in (i, o))
        elif type(i) is not type(o):
            return "NOT_COMPARABLE"
        return "CONFORMANT" if i == o else "DRIFT"
    if coverage == "absent":
        return "DRIFT" if intent is not NONE else "OBSERVED_ABSENT"
    return "UNOBSERVED"


def check_plan(q):
    """Refuse a plan that could skip a comparison."""
    proto, plan = q["protocol"], q["plan"]
    for c in plan["collections"]:
        if not c["elements"] or not c["keys"] or (proto == 1 and c["topology"] != "map"):
            raise Refused("E_PLAN_INVALID")
        if proto == 1 and any(not k or set(k) & set("/,={}") for k in c["keys"]):
            raise Refused("E_PLAN_INVALID")
        lies_in([f["path"] for f in c["elements"]], proto)
    lies_in([f["path"] for f in plan["scalars"]] + [c["path"] for c in plan["collections"]], proto)


def identities(c, items, proto, side):
    """The elements of one side by identity."""
    out = {}
    for e in items:
        if not isinstance(e, dict):
            raise Refused("UNSUPPORTED_SYNTAX" if proto == 2 else "E_ELEMENT_IDENTITY", side)
        parts = []
        for k in c["keys"]:
            name = k["name"] if proto == 2 else k
            v = e.get(name)
            if proto == 2:
                if not isinstance(v, str):
                    raise Refused("PATH_KEY_TYPE", side)
                parts.append('%s="%s"' % (name, v))
            else:
                if v is None or isinstance(v, (dict, list)) or written(v) is None or re.search("[,/]", str(v)):
                    raise Refused("E_ELEMENT_IDENTITY", side)
                parts.append("%s=%s" % (name, json.dumps(v) if isinstance(v, bool) else written(v)))
        ident = ",".join(parts)
        if ident in out:
            raise Refused("PATH_DUPLICATE_IDENTITY" if proto == 2 else "E_ELEMENT_IDENTITY", side)
        out[ident] = e
    return out


def name_of(path, proto):
    """The one name of a path: protocol 1 reads "a" and "/a" alike, and the "}//" of a slashed element field as "}/"."""
    if proto == 2:
        return path
    return (path[1:] if path.startswith("/") else path).replace("}//", "}/")


def is_path(path, proto):
    """Whether an observation entry names a path at all."""
    if proto == 1:
        n = name_of(path, 1)
        return n == "" or "" not in n.split("/")
    return path == "$" or (path.startswith("$") and len(path) > 1 and path[1] in ".[" and not path.endswith("."))


def prefixes(path, proto):
    """The names of the paths around a path, without the root."""
    if proto == 2:
        return [path[:i] for i in cuts2(path)][1:]
    n = name_of(path, 1)
    return [n[:m.start()] for m in re.finditer("/", n)]


def reach(root, path, proto):
    """The value a path names, NONE when it is not there; never refuses."""
    value = root
    if proto == 1:
        parts = name_of(path, 1).split("/")
    else:
        cuts = cuts2(path) + [len(path)]
        parts = []
        for a, b in zip(cuts, cuts[1:]):
            text = path[a:b]
            parts.append("{" + text[2:-2] + "}" if text.startswith("[{") else re.sub(r"\\(.)", r"\1", text[1:]))
    for p in parts:
        if p.startswith("{") and p.endswith("}"):
            pairs = [x.split("=", 1) for x in p[1:-1].split(",")]
            value = next((e for e in value if isinstance(e, dict) and all(str(written(e.get(k))) == v.strip('"') for k, v in pairs)),
                         NONE) if isinstance(value, list) else NONE
        else:
            value = value.get(p, NONE) if isinstance(value, dict) else NONE
        if value is NONE:
            return NONE
    return value


def agree(coverage, value):
    """Refuse a coverage that says the opposite of the observed value."""
    if (coverage == "observed" and value is NONE) or (coverage == "absent" and value is not NONE):
        raise Refused("E_COVERAGE_CONTRADICTION", "observed")


def json_type(v):
    """The JSON type of a decoded value: an integer and a fraction are both numbers."""
    return "number" if isinstance(v, (int, float)) and not isinstance(v, bool) else type(v).__name__


def one_element(roots, path):
    """Protocol 1: a selector names one element, with keys of one type on both sides."""
    values = list(roots)
    for p in path.strip("/").split("/"):
        if p.startswith("{") and p.endswith("}"):
            pairs = [x.split("=", 1) for x in p[1:-1].split(",")]
            found = []
            for i, v in enumerate(values):
                hits = [e for e in v if isinstance(e, dict) and all(str(written(e.get(k))) == w for k, w in pairs)] if isinstance(v, list) else []
                if len(hits) > 1:
                    raise Refused("E_ELEMENT_IDENTITY", "intent" if i == 0 else "observed")
                found.append(hits[0] if hits else None)
            if None not in found and any(json_type(found[0].get(k)) != json_type(found[1].get(k)) for k, _ in pairs):
                raise Refused("E_ELEMENT_IDENTITY", "observed")
            values = found
        else:
            values = [v.get(p) if isinstance(v, dict) else None for v in values]


def text_ok(value):
    """No lone surrogate anywhere (the standard decoder pairs the paired ones)."""
    if isinstance(value, str):
        return not any(0xD800 <= ord(c) <= 0xDFFF for c in value)
    if isinstance(value, dict):
        return all(text_ok(k) and text_ok(v) for k, v in value.items())
    return all(text_ok(v) for v in value) if isinstance(value, list) else True


def evaluate(q):
    """The object verdict and the field verdicts of a request."""
    proto = q["protocol"]
    if not text_ok(q):
        raise Refused("E_REQUEST_INVALID")
    spelled = [name_of(o["path"], proto) for o in q["observation"]]
    if len(set(spelled)) != len(spelled) or any(o["coverage"] not in ("observed", "absent", "unobserved", "unknown") for o in q["observation"]):
        raise Refused("E_REQUEST_INVALID")
    check_plan(q)
    if not all(is_path(o["path"], proto) for o in q["observation"]):
        raise Refused("E_REQUEST_INVALID")
    coverage = {name_of(o["path"], proto): o["coverage"] for o in q["observation"]}
    cov = lambda p: coverage.get(name_of(p, proto), "unobserved")
    for f in q["plan"]["scalars"]:
        n = names(f["path"], proto)
        if len(n) == 1 and n[0] in q["observed"] and cov(f["path"]) == "absent":
            raise Refused("E_COVERAGE_CONTRADICTION", "observed")
    sides = (("intent", q["intent"]), ("observed", q["observed"]))
    def bound(path):
        """Refuse a coverage below an entry that denies it; the enclosing paths of the vectors are the cuts before a name."""
        own = cov(path)
        for a in prefixes(path, proto) + (["$"] if proto == 2 else [""]):
            c = coverage.get(a)
            if c not in (None, "observed") and (own == "observed" or (own == "absent" and c != "absent")):
                raise Refused("E_COVERAGE_CONTRADICTION", "observed")

    def present(path):
        """Every entry on the way to a path, and the path itself, say the same as the observed value."""
        for a in prefixes(path, proto):
            if a in coverage:
                agree(coverage[a], reach(q["observed"], a, proto))
        agree(cov(path), reach(q["observed"], path, proto))

    fields = {}
    for f in q["plan"]["scalars"]:
        n = names(f["path"], proto)
        i, o = (get(root, n, side) for side, root in sides)
        if proto == 1:
            one_element((q["intent"], q["observed"]), f["path"])
        bound(f["path"])
        present(f["path"])
        fields[f["path"]] = classify(cov(f["path"]), i, o, f["compare"])
    for c in q["plan"]["collections"]:
        path, lists, ids = c["path"], [], []
        for side, root in sides:
            v = get(root, names(path, proto), side)
            if proto == 1 and side == "observed":
                one_element((q["intent"], q["observed"]), path)
            if v is not NONE and not isinstance(v, list):
                raise Refused("E_VALUE_TYPE", side)
            lists.append(v)
            ids.append(identities(c, [] if v is NONE else v, proto, side))
        union = sorted(set(ids[0]) | set(ids[1]))
        if proto == 1:
            before, known = name_of(path, proto) + "/", {"{%s}" % i for i in union}
            for o in q["observation"]:
                rest = name_of(o["path"], proto)[len(before):] if name_of(o["path"], proto).startswith(before) else ""
                if rest.startswith("{") and rest.split("/")[0] not in known:
                    raise Refused("E_REQUEST_INVALID")
        hidden = False
        for ident in union:
            a, b = ids[0].get(ident), ids[1].get(ident)
            if proto == 1 and a is not None and b is not None:
                if any(isinstance(a[k], str) != isinstance(b[k], str) for k in c["keys"]):
                    raise Refused("E_ELEMENT_IDENTITY", "observed")
            verdicts = []
            for f in c["elements"]:
                full = "%s[{%s}].%s" % (path, ident, f["path"][2:]) if proto == 2 else "%s/{%s}/%s" % (path, ident, f["path"])
                values = [NONE if e is None else get(e, names(f["path"], proto), side) for e, (side, _) in zip((a, b), sides)]
                if proto == 1:
                    one_element((a or {}, b or {}), f["path"])
                bound(full)
                present(full)
                fields[full] = classify(cov(full), *values, f["compare"])
                verdicts.append(fields[full])
            if (a is None or b is None) and not {"DRIFT", "NOT_COMPARABLE"} & set(verdicts):
                hidden = True
        bound(path)
        for a in prefixes(path, proto):
            if a in coverage:
                agree(coverage[a], reach(q["observed"], a, proto))
        state, wanted, there = cov(path), lists[0] is not NONE, lists[1] is not NONE
        if (state == "observed" and not there) or (state == "absent" and there):
            raise Refused("E_COVERAGE_CONTRADICTION", "observed")
        if state == "observed":
            if not union:
                fields[path] = "CONFORMANT" if wanted else "DRIFT"
            elif hidden:
                fields[path] = "DRIFT"
        elif state == "absent":
            fields[path] = "DRIFT" if wanted else "OBSERVED_ABSENT"
        else:
            fields[path] = "UNOBSERVED"
    values = set(fields.values())
    if {"DRIFT", "NOT_COMPARABLE"} & values:
        return "DRIFT", fields
    return ("INCOMPLETE" if "UNOBSERVED" in values or not fields else "CONFORMANT"), fields


bad = 0
cases = json.load(open(sys.argv[1]))["cases"]
for case in cases:
    unreadable = []

    def integer(text):
        if sum(c.isdigit() for c in text) > 4096:
            unreadable.append("too many digits")
            return 0
        return int(text)

    def fraction(text):
        if sum(c.isdigit() for c in text) > 4096:
            unreadable.append("too many digits")
            return 0.0
        value = float(text)
        if value in (float("inf"), float("-inf")) or (value == 0 and text.lower().split("e")[0].strip("-0.") != ""):
            unreadable.append(text)
        elif value != 0 and Fraction(text) != Fraction(repr(value)):
            return Rounded(value, text)  # no identity; `exact` as the float, `numeric` by the text
        return value

    def members(pairs):
        if len({name for name, _ in pairs}) != len(pairs):
            unreadable.append("a repeated member")
        return dict(pairs)

    q, want = json.loads(case["request"], parse_float=fraction, parse_int=integer, object_pairs_hook=members), case["expect"]
    try:
        if unreadable and q["protocol"] == 1:
            raise Refused("E_REQUEST_INVALID")
        obj, fields = evaluate(q)
        got = {"object": obj, "fields": fields}
    except Refused as r:
        got = {"code": r.code, **({"side": r.side} if r.side and q["protocol"] == 2 and r.code not in ("E_PLAN_INVALID", "E_REQUEST_INVALID") else {})}
    if got != want:
        bad += 1
        print(case["name"], "reference:", got, "expected:", want)
print("semantic reference: %d cases, %d mismatches" % (len(cases), bad))
sys.exit(1 if bad else 0)
