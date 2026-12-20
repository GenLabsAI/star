#!/usr/bin/env python3
"""Create a local thread, start a real cloud run on the local API, wait for its question."""
import json, sys, time, urllib.request, urllib.error

ROOT = '.proof'
API = 'http://127.0.0.1:8000'

def sid(name):
    return open(f'{ROOT}/{name}.sid').read().strip()

def call(method, path, sess, body=None):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(API + path, data=data, method=method)
    req.add_header('Cookie', 'sessionid=' + sess)
    if data is not None:
        req.add_header('Content-Type', 'application/json')
    try:
        with urllib.request.urlopen(req, timeout=30) as resp:
            raw = resp.read()
            return resp.status, json.loads(raw or b'{}')
    except urllib.error.HTTPError as exc:
        return exc.code, exc.read().decode()

def main():
    title = sys.argv[1]
    text = sys.argv[2]
    out = sys.argv[3]
    owner = sid('owner')
    st, th = call('POST', '/deca/v1/threads', owner, {
        'project_key': 'github.com/genlabsai/star', 'source': 'cloud',
        'title': title, 'visibility': 'public',
    })
    if st not in (200, 201):
        raise SystemExit(f'thread create failed {st}: {th}')
    tid = th['thread']['id']
    st, res = call('POST', f'/deca/v1/threads/{tid}/prompt', owner, {'text': text})
    if st not in (200, 201):
        raise SystemExit(f'prompt failed {st}: {res}')
    time.sleep(2)
    q = {}
    for _ in range(30):
        st, q = call('GET', f'/deca/v1/threads/{tid}/question', owner)
        if st == 200 and q.get('pending_question'):
            break
        time.sleep(1)
    if not q.get('pending_question'):
        raise SystemExit(f'no pending question: {st} {q}')
    data = {'thread_id': tid, 'run_id': q.get('run_id'), 'title': title,
            'question_id': q['pending_question']['id']}
    json.dump(data, open(out, 'w'), indent=1)
    print(json.dumps(data, indent=1))

if __name__ == '__main__':
    main()
