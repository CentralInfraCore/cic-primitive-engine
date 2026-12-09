"""The text of a number in a protocol 1 identity, written with no engine code."""


class Rounded(float):
    """A number whose literal says something else than the shortest text of the float it reads as; keeps the literal."""

    def __new__(cls, value, text):
        self = super().__new__(cls, value)
        self.text = text
        return self


def written(v):
    """The text of a number key: an integer exactly, another number as the shortest float (Go's %v), None if it has none."""
    if isinstance(v, bool) or not isinstance(v, float):
        return v
    if isinstance(v, Rounded) or v != v or v in (float("inf"), float("-inf")):
        return None
    if v == int(v):
        return int(v) if abs(v) <= 2 ** 53 - 1 else None
    text = repr(v)
    if "e" not in text and v != 0 and not 1e-4 <= abs(v) < 1e6:
        mantissa, exponent = ("%.16e" % v).split("e")
        for precision in range(17):
            mantissa, exponent = ("%.*e" % (precision, v)).split("e")
            if float(mantissa + "e" + exponent) == v:
                break
        return mantissa + "e" + exponent
    return text[:-2] if text.endswith(".0") else text
