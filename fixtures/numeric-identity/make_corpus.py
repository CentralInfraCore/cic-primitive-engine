"""Writes identity.json: the protocol 1 identity text of 64-bit floats, by the independent reference (no engine code).

Each case is the bit pattern of a float and the text its identity has, "" when it has none. Go and Rust both read it.
Run with --check to compare instead of writing.
"""
import json
import pathlib
import random
import struct
import sys

sys.path.insert(0, str(pathlib.Path(__file__).parent.parent / "lists" / "reference"))
from number_text import written  # noqa: E402


def bits(v):
    """The IEEE 754 bit pattern of a float."""
    return struct.unpack(">Q", struct.pack(">d", v))[0]


def value(b):
    """The float with a bit pattern."""
    return struct.unpack(">d", struct.pack(">Q", b))[0]


values = [0.0, -0.0, 1.0, -1.0, 0.5, 0.1, 100.0, 1e6, 1e6 + 0.5, -1e6, 1234567.0, 0.0001, 0.00001, 1e-100, 5e-324, 1.0000000000000002,
          2.0 ** 52 - 0.5, 2.0 ** 52, 2.0 ** 53 - 1, 2.0 ** 53, 2.0 ** 53 + 2, -(2.0 ** 53 - 1), -(2.0 ** 53), 1e20, 1e23, 1.7976931348623157e308,
          float("inf"), float("-inf"), float("nan")]
rng = random.Random(20261208)
for _ in range(400):
    values.append(value(rng.getrandbits(64)))
    values.append(rng.uniform(-1e7, 1e7))
    values.append(float(rng.randint(-(2 ** 55), 2 ** 55)))
    values.append(rng.randint(-10 ** 9, 10 ** 9) / 10 ** rng.randint(0, 12))

cases = []
for v in values:
    text = written(v)
    cases.append(["%016x" % bits(v), "" if text is None else str(text)])
out = json.dumps({"note": "float bits and the protocol 1 identity text; written by make_corpus.py", "cases": cases}, separators=(",", ":")) + "\n"
target = pathlib.Path(__file__).with_name("identity.json")
if sys.argv[1:] == ["--check"]:
    sys.exit(0 if target.read_text() == out else "identity.json is not what make_corpus.py writes")
target.write_text(out)
print(len(cases), "cases")
