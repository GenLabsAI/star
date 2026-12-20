#!/usr/bin/env python3
"""Keep the local proof Postgres running (pgserver, loopback only)."""
import os
import time
import pgserver

HERE = os.path.dirname(os.path.abspath(__file__))
PROOF = os.path.dirname(HERE)
WORK = os.environ.get("PROOF_WORK", os.path.join(PROOF, "work"))
srv = pgserver.get_server(os.path.join(WORK, "pgdata"), cleanup_mode=None)
print("pg running", srv.get_uri(), flush=True)
while True:
    time.sleep(3600)
