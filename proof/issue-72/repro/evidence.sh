#!/bin/sh
cd /tmp/proof/work || exit 1
echo '$ python3 -c "read the hook input"'
python3 - <<'PY'
import json
d=json.load(open('/tmp/proof/hook-input.json'))
print('event:      ', d['event'])
print('tool_name:  ', d['tool_name'])
print('command:    ', d['tool_input']['params']['command'])
PY
echo
echo '$ cat /tmp/proof/hook-calls.txt'
cat /tmp/proof/hook-calls.txt
echo
echo '$ cat /tmp/proof/hook-output.json'
cat /tmp/proof/hook-output.json
echo
echo '$ ls STAR-TOOL-RAN.txt'
ls STAR-TOOL-RAN.txt 2>&1
