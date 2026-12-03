"""Independent reference of the protocol 2 digests (docs/EVAL-CLI.md): the plan digest, the observation digest and the verdict digest,
computed from a request and the verdict members alone, with no engine code. Run: python3 digest_ref.py ../vectors.json

It checks the DIGESTS and the canonical bytes, not the classification (the field verdicts are taken from the vector). The canonical form
used here is the compact, key-sorted JSON of section A restricted to strings without the characters the engine escapes specially
(angle brackets, ampersand), which is what the vectors contain.
"""

import hashlib
import json
import sys

sys.path.insert(0, __file__.rsplit("/", 2)[0] + "/../elemid/reference")
import elemid_ref  # noqa: E402  (the element identity reference of cic-elemid/1)


def canon(o):
    """The compact, key-sorted JSON text of a value."""
    return json.dumps(o, sort_keys=True, separators=(",", ":"), ensure_ascii=False)


def dig(s):
    """The sha256: digest of a text."""
    return "sha256:" + hashlib.sha256(s.encode()).hexdigest()


def plan_projection(plan):
    """The protocol 2 plan digest projection: scheme names, profile, sorted scalars/collections/elements, keys in declared order."""
    return {
        "path_scheme": "cic-path/1",
        "identity_scheme": "cic-elemid/1",
        "numeric_profile": "cic-poc-numeric/1",
        "scalars": sorted(plan["scalars"], key=lambda x: x["path"]),
        "collections": [
            {"path": c["path"], "keys": c["keys"], "elements": sorted(c["elements"], key=lambda x: x["path"])}
            for c in sorted(plan["collections"], key=lambda x: x["path"])
        ],
    }


def walk(v, names):
    """Follow field names through nested objects: (value, found)."""
    for n in names:
        if not isinstance(v, dict) or n not in v:
            return None, False
        v = v[n]
    return v, True


def observed_value(req, path):
    """The observed value at a classified path (scalar or keyed-list element field), or (None, False)."""
    if "[" not in path:
        return walk(req["observed"], path[2:].split("."))
    for coll in req["plan"]["collections"]:
        if path.startswith(coll["path"] + "["):
            lst, _ = walk(req["observed"], coll["path"][2:].split("."))
            ids, _code = elemid_ref.identities(coll["keys"], lst)
            sel = path[len(coll["path"]) : path.index("]") + 1]
            if sel not in (ids or []):
                return None, False
            return walk(lst[ids.index(sel)], path[path.index("]") + 2 :].split("."))
    return None, False


def check(path):
    """Check every verdict of the vectors; the number of disagreements."""
    doc = json.load(open(path, encoding="utf-8"))
    bad = checked = 0
    for c in doc["cases"]:
        if c["expect"]["exit"] != 0:
            continue
        req = json.loads(c["request"])
        resp = c["expect"]["response"]
        v = resp["verdict"]
        cov = {o["path"]: o["coverage"] for o in req["observation"]}
        fields = []
        for p in sorted(v["fields"]):
            entry = {"path": p, "coverage": cov.get(p, "unobserved")}
            if entry["coverage"] == "observed":
                val, ok = observed_value(req, p)
                entry["value"] = val if ok else None  # an observed path with no value is consumed as null
            fields.append(entry)
        ok = (
            dig(canon({"fields": fields})) == v["observation_digest"]
            and dig(canon(plan_projection(req["plan"]))) == v["conformance_plan_digest"]
            and dig(canon(v)) == resp["verdict_digest"]
            and dig(c["request"]) == resp["request_digest"]
        )
        checked += 1
        if not ok:
            bad += 1
            print("MISMATCH", c["name"])
    print("digest reference: %d verdicts, %d mismatches" % (checked, bad))
    return bad


if __name__ == "__main__":
    sys.exit(1 if check(sys.argv[1]) else 0)
