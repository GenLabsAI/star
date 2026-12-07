#!/bin/sh
# The proof's editor stub: it proves Enter reached a real editor invocation
# with the finding's file and line, then hands the terminal back. A real
# EDITOR (vim, nvim, code) receives the same argv.
echo
echo "=== EDITOR JUMP (proof stub) ==="
echo "argv: $*"
echo "=================================="
sleep 2
