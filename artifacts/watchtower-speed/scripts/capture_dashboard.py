#!/usr/bin/env python3
"""Open /watchtower in the real star-core TUI against the live API and capture
the loaded dashboard as text, grid JSON and PNG."""
import fcntl, json, os, pty, select, struct, sys, termios, time
import pyte, pyte.screens as s
from PIL import Image, ImageDraw, ImageFont

_orig = s.Screen.select_graphic_rendition
s.Screen.select_graphic_rendition = lambda self, *a, private=False, **k: _orig(self, *a)

binary, out_prefix, mintime = sys.argv[1], sys.argv[2], float(sys.argv[3]) if len(sys.argv) > 3 else 0.0
homes = os.path.abspath("artifacts/watchtower-speed/homes") + "/" + os.path.basename(out_prefix)
cfgdir = os.path.join(homes, ".config", "crush"); datadir = os.path.join(homes, ".local", "share", "crush"); work = os.path.join(homes, "work")
for d in (cfgdir, datadir, work): os.makedirs(d, exist_ok=True)
with open(os.path.join(cfgdir, "crush.json"), "w") as f:
    json.dump({"options": {"disable_default_providers": True, "disable_notifications": True},
               "providers": {"local": {"name": "Local", "type": "openai-compat", "base_url": "http://127.0.0.1:9/v1", "api_key": "x",
                                       "models": [{"id": "m", "name": "M", "context_window": 200000}]}},
               "models": {"large": {"provider": "local", "model": "m"}, "small": {"provider": "local", "model": "m"}}}, f)
if not os.path.isdir(os.path.join(work, ".git")):
    os.system(f"git -C {work} init -q && git -C {work} remote add origin https://github.com/genlabsai/star.git")
env = dict(os.environ)
for k in ("DECA_SESSION_ID", "DECA_AGENT_API_BASE_URL"): env.pop(k, None)
env.update({"HOME": homes, "TERM": "xterm-256color", "COLORTERM": "truecolor", "CRUSH_GLOBAL_CONFIG": cfgdir, "CRUSH_GLOBAL_DATA": datadir})
COLS, ROWS = 140, 45
pid, fd = pty.fork()
if pid == 0:
    os.chdir(work); os.execve(os.path.abspath(binary), [os.path.abspath(binary)], env); os._exit(127)
fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", ROWS, COLS, 0, 0))
screen = pyte.Screen(COLS, ROWS); stream = pyte.ByteStream(screen)
def drain(sec):
    end = time.time() + sec
    while time.time() < end:
        r, _, _ = select.select([fd], [], [], 0.1)
        if not r: continue
        try: data = os.read(fd, 65536)
        except OSError: return
        if not data: return
        stream.feed(data)
def view(): return "\n".join(screen.display).rstrip()
def send(text, pause=0.4):
    for ch in text: os.write(fd, ch.encode()); time.sleep(0.02)
    drain(pause)
drain(6)
t_open = time.time()
send("/watchtower", 0.5)
os.write(fd, b"\r")
# Wait until the dashboard finishes its first refresh.
loaded = False
while time.time() - t_open < 45:
    drain(0.5)
    v = view()
    if "Reading your agents" in v: continue
    if ("failed" in v or "stopped" in v or "done" in v) and "Watchtower" in v:
        loaded = True; break
elapsed = round(time.time() - t_open, 3)
drain(0.5)
v = view()
with open(out_prefix + ".txt", "w") as f: f.write(v + "\n")
grid = []
for y in range(ROWS):
    row = []
    for x in range(COLS):
        c = screen.buffer[y][x]
        row.append({"ch": c.data or " ", "fg": c.fg, "bg": c.bg})
    grid.append(row)
with open(out_prefix + ".grid.json", "w") as f: json.dump(grid, f)
font_path = os.path.abspath("internal/ui/image/paintbrush/assets/FiraMono-Regular.ttf")
font = ImageFont.truetype(font_path, 17)
CELL_W, CELL_H = 10.2, 22.2
img = Image.new("RGB", (round(COLS*CELL_W), round(ROWS*CELL_H)), (39,40,34))
draw = ImageDraw.Draw(img)
def rgb(v):
    if isinstance(v, str) and len(v) == 6:
        try: return tuple(int(v[i:i+2],16) for i in (0,2,4))
        except ValueError: return None
    return None
for y in range(ROWS):
    for x in range(COLS):
        c = screen.buffer[y][x]
        if not c.data or c.data == " ": continue
        fg = rgb(c.fg) or (222,220,210)
        bg = rgb(c.bg)
        left, top = round(x*CELL_W), round(y*CELL_H)
        if bg: draw.rectangle([left, top, round((x+1)*CELL_W), round((y+1)*CELL_H)], fill=bg)
        draw.text((left, top-1), c.data, font=font, fill=fg)
img.save(out_prefix + ".png")
try: os.kill(pid, 9)
except ProcessLookupError: pass
print(json.dumps({"binary": os.path.basename(binary), "loaded": loaded, "seconds_from_enter_to_loaded": elapsed, "has_watchtower": "Watchtower" in v, "has_failed": "failed" in v}))
