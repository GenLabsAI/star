#!/usr/bin/env python3
"""Build the still frames for preview-proof.gif.

Each frame is HTML rendered by the cloud browser. The text comes from the
captured transcript of a real run; the app frame is the exact body the
preview URL served. This is not a screen recording, and README.md says so.
"""
import html
import pathlib

HERE = pathlib.Path(__file__).resolve().parent
OUT = HERE / "captures"
FRAMES = OUT / "frames"
FRAMES.mkdir(parents=True, exist_ok=True)

transcript = (OUT / "transcript.txt").read_text()
app_html = (OUT / "served-app.html").read_text()

# Split the real transcript at the points the story turns.
pub_end = transcript.index("# the URL serves")
revoked_at = transcript.index("# the app exits")
disposed_at = transcript.index("# the environment is disposed")

head = transcript[:pub_end].rstrip()
served = transcript[pub_end:revoked_at].rstrip()
torn_down = transcript[revoked_at:].rstrip()

TERM = """<!doctype html><meta charset="utf-8">
<style>
 html,body{margin:0;background:#0b0b0c}
 body{width:1280px;height:720px;box-sizing:border-box;padding:28px 32px;
      color:#e8e2d4;font:15px/1.5 ui-monospace,SFMono-Regular,Menlo,monospace;
      white-space:pre-wrap;word-break:break-word;overflow:hidden}
 .dim{color:#8a8578} .ok{color:#7ddc7d} .bad{color:#ff8b6b}
</style><pre>%s</pre>"""


def term_frame(text: str, name: str, title: str, tone: str = "") -> None:
    body = html.escape(text)
    if tone == "ok":
        body = body.replace("HTTP 200", '<span class="ok">HTTP 200</span>')
    if tone == "bad":
        body = body.replace("HTTP 404", '<span class="bad">HTTP 404</span>')
        body = body.replace("HTTP 000", '<span class="bad">HTTP 000</span>')
        body = body.replace("curl: (7)", '<span class="bad">curl: (7)</span>')
    banner = f'<span class="dim">{html.escape(title)}</span>\n\n'
    (FRAMES / f"{name}.html").write_text(TERM % (banner + body))


def app_frame(name: str) -> None:
    (FRAMES / f"{name}.html").write_text(app_html)


term_frame(head, "01-published", "STAR — preview proof · local reference edge (not a cloud machine)")
app_frame("02-app")
term_frame(served, "03-served", "STAR — the bytes the preview URL served (curl through the edge)", "ok")
term_frame(torn_down, "04-torn-down", "STAR — teardown", "bad")
print("frames written to", FRAMES)
