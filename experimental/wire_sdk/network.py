"""Small leaky-ReLU classifier trained by SGD on multiclass hinge loss."""

from operator import mul
from random import Random


def _forward(w1, w2, x):
    inputs = [*x, 1]  # Last column of w1 holds the bias.
    h = [sum(map(mul, row, inputs)) for row in w1]
    h = [max(a, a / 8) for a in h]
    return h, [sum(map(mul, row, h)) for row in w2]


def predict(net: dict, x: list[int]) -> int:
    """Run the exported network directly. Both weight scales cancel in argmax."""
    if len(x) + 1 != len(net["w1"][0]):
        raise ValueError("Wrong number of input features")
    _, scores = _forward(net["w1"], net["w2"], x)
    return max(range(len(scores)), key=scores.__getitem__)


def _examples(xs, ys):
    rows = {}
    for x, y in zip(xs, ys, strict=True):
        if rows.setdefault(tuple(x), y) != y:
            raise ValueError("Conflicting targets for identical features")
    if not rows or min(ys) < 0:
        raise ValueError("Expected examples with nonnegative class indices")

    # Centering keeps constant features from dominating the gradients. Fold
    # the means into the hidden bias on export so prediction uses raw bits.
    means = [sum(c) / len(rows) for c in zip(*rows, strict=True)]
    data = [
        ([b - m for b, m in zip(x, means, strict=True)], y) for x, y in rows.items()
    ]
    return rows, means, data


def _step(w1, w2, x, y, rate):
    hidden, scores = _forward(w1, w2, x)
    scores[y] -= 1  # Update only if the correct class lacks unit margin.
    rival = max(range(len(scores)), key=scores.__getitem__)
    if rival == y:
        return
    for k, a in enumerate(hidden):
        delta = rate * (w2[y][k] - w2[rival][k]) * (1 if a > 0 else 0.125)
        for i, bit in enumerate(x):
            w1[k][i] += delta * bit
        w1[k][-1] += delta
        w2[y][k] += rate * a
        w2[rival][k] -= rate * a


def _quantize(w1, w2, means):
    folded = [r[:-1] + [r[-1] - sum(map(mul, r, means))] for r in w1]
    return {
        name: [[round(w * 1024) for w in row] for row in matrix]
        for name, matrix in (("w1", folded), ("w2", w2))
    }


def fit(xs: list[list[int]], ys: list[int]) -> dict:
    """Return quantized weights only after an exact replay of every distinct row."""
    rows, means, data = _examples(xs, ys)
    rng = Random(42)
    w1 = [[rng.uniform(-0.4, 0.4) for _ in means] + [0.3] for _ in range(24)]
    w2 = [[rng.uniform(-0.3, 0.3) for _ in w1] for _ in range(max(ys) + 1)]

    for epoch in range(500):
        rng.shuffle(data)
        rate = 0.055 / (1 + epoch / 80)
        for x, y in data:
            _step(w1, w2, x, y, rate)

        if epoch % 5 == 4:
            net = _quantize(w1, w2, means)
            if all(predict(net, x) == y for x, y in rows.items()):
                return net
    raise RuntimeError("Could not fit all examples after quantization")
