import os, sys, time, json, re
HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)
import detached_run as P

P.HOME = os.path.abspath(os.environ["DRIVE_HOME"])
P.SESSION_ID = ""
model_key = P.enroll()
config_dir, data_dir, work_dir = P.prepare(model_key)
out = os.path.abspath(sys.argv[2])
os.makedirs(out, exist_ok=True)
log = open(os.path.join(out, "reopen.txt"), "w")
frames = []
def note(line):
    log.write("t=%.1fs %s\n" % (time.time()-started, line)); log.flush(); print(line, flush=True)
def frame(name, s):
    view = s.view()
    log.write("\n=== screen: %s ===\n%s\n" % (name, view)); log.flush()
    frames.append((name, view, s.grid()))
started = time.time()
s = P.Session(sys.argv[1], config_dir, data_dir, work_dir, model_key)
for _ in range(30):
    s.drain(1)
    if "master" in s.view() or "New Session" in s.view():
        break
note("star reopened")
s.send("/cloud work", 1.2)
s.enter(3.0)
for _ in range(30):
    s.drain(1)
    if "Cloud work" in s.view() and "enter open" in s.view():
        break
frame("1. cloud work list after reopen", s)
lines = [l for l in s.view().splitlines() if re.search(r"(running|finished|stopped|failed) ·", l)]
index = None
for i, line in enumerate(lines):
    if "Cloud turn" in line and "finished" in line:
        index = i
        break
note("rows=%d selected_cloud_turn_index=%s" % (len(lines), index))
if index is None:
    note("no finished Cloud turn row found")
    s.kill(); log.close(); sys.exit(1)
for _ in range(index):
    os.write(s.fd, b"\x1b[B"); time.sleep(0.25)
s.drain(0.8)
s.enter(2.0)
ok = False
for _ in range(45):
    s.drain(1)
    v = s.view()
    if "CLOUD-STEP-ONE" in v and "CLOUD-STEP-TWO" in v and "DONE" in v and "enter open" not in v:
        ok = True
        break
s.drain(2)
frame("2. the finished turn opened from the account record", s)
note("transcript visible with both steps and DONE: " + ("YES" if ok else "NO"))
s.kill(); log.close()
for i, (name, _, grid) in enumerate(frames):
    with open(os.path.join(out, "grid-reopen-%d.json" % i), "w") as fh:
        json.dump(grid, fh)
with open(os.path.join(out, "reopen_result.json"), "w") as fh:
    json.dump({"ok": ok, "rows": len(lines), "selected_index": index}, fh)
sys.exit(0 if ok else 1)
