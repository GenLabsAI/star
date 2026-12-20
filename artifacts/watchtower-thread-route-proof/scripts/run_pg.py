#!/usr/bin/env python3
"""Keep the local proof Postgres running."""
import os
import sys
import time
import pgserver

ROOT = os.path.dirname(os.path.abspath(__file__))
srv = pgserver.get_server(os.path.join(ROOT, "pgdata"), cleanup_mode=None)
print("pg running", srv.get_uri(), flush=True)
while True:
    time.sleep(3600)
