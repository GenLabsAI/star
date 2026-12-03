"""Feed Star's terminal output to pyte without losing codespan text.

Star pads inline code with ``styles.CodespanPadding`` = ``"\u00a0\ufe0e"``,
a single one-cell grapheme (a no-break space plus the text-presentation
variation selector). Real terminals draw that pair as one blank cell and
then carry on with the codespan's text.

pyte 0.8.2 cannot represent the variation selector: once it sees U+FE0E
it drops the rest of the line, so every proof capture made with a raw
``pyte.ByteStream`` shows blanks where repo names, commit SHAs, file paths
and function names live inside codespans. That is a capture bug, not an
app bug -- the raw ANSI stream carries the text (see
``codespan_sentinel_bytes`` below).

``PyteFeed`` rewrites the sentinel to its one visible cell (U+00A0)
before handing bytes to pyte, which is what a terminal displays. It holds
back a split sentinel at a chunk boundary so the rewrite never depends on
how the pty happened to chunk the stream.
"""

from __future__ import annotations

SENTINEL = "\u00a0\ufe0e"
SENTINEL_BYTES = SENTINEL.encode("utf-8")
# The longest suffix of SENTINEL_BYTES that could be the start of a
# sentinel split across two reads.
_MAX_PARTIAL = len(SENTINEL_BYTES) - 1


class PyteFeed:
    """Wraps a pyte stream and feeds sentinel-normalized bytes."""

    def __init__(self, stream):
        self.stream = stream
        self._pending = b""

    def feed(self, data: bytes) -> None:
        data = self._pending + data
        self._pending = b""
        # Hold back a trailing prefix of the sentinel for the next read.
        for n in range(min(_MAX_PARTIAL, len(data)), 0, -1):
            if SENTINEL_BYTES.startswith(data[-n:]):
                self._pending = data[-n:]
                data = data[:-n]
                break
        self.stream.feed(data.replace(SENTINEL_BYTES, "\u00a0".encode()))

    def flush(self) -> None:
        if self._pending:
            self.stream.feed(self._pending)
            self._pending = b""
