import os, sys, time, json
sys.path.insert(0, '/tmp')
import proof_detached as P

P.HOME = '/tmp/star-detached-proof-home'
os.environ['DECA_API_KEY'] = os.environ['DECA_API_KEY']
P.SESSION_ID = ''
P.MODEL = 'deca-2.6-mini'
model_key = P.enroll()
config_dir, data_dir, work_dir = P.prepare(model_key)
out = '/tmp/detached-proof'
log = open(os.path.join(out, 'reopen.txt'), 'w')
frames = []
def note(line):
    log.write(line + '\n'); log.flush(); print(line, flush=True)
def frame(name, s):
    view = s.view()
    log.write('\n=== screen: %s ===\n%s\n' % (name, view)); log.flush()
    frames.append((name, view, s.grid()))

s = P.Session('/tmp/star-core', config_dir, data_dir, work_dir, model_key)
for _ in range(120):
    s.drain(1)
    if 'Ready for instructions' in s.view():
        break
note('reopened client ready')
s.send('/cloud work', 1.2)
s.enter(1.0)
for _ in range(60):
    s.drain(1)
    if 'Cloud turn' in s.view() and 'enter open' in s.view():
        break
frame('9. cloud work after the turn finished with no client', s)
note('cloud work list visible; opening the newest finished turn')
s.enter(1.0)
for _ in range(45):
    s.drain(1)
    if 'CLOUD-STEP' in s.view() or 'DONE' in s.view() or 'Both commands' in s.view():
        break
s.drain(3)
frame('10. finished turn opened again from the account record', s)
view = s.view()
note('transcript visible: ' + ('YES' if ('CLOUD-STEP' in view and 'DONE' in view) else 'NO'))
s.kill()
log.close()
for i, (name, _, grid) in enumerate(frames):
    with open(os.path.join(out, 'grid-reopen-%d.json' % i), 'w') as fh:
        json.dump(grid, fh)
