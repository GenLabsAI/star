#!/bin/sh
cat > /tmp/proof/hook-input.json
echo "hook-ran" >> /tmp/proof/hook-calls.txt
printf '{"version":1,"decision":"deny","reason":"the proof hook refused this call"}' | tee /tmp/proof/hook-output.json
