#!/usr/bin/env python3
"""Start an isolated API instance for browser tests; production data is never used."""
import os
import secrets
import signal
import subprocess
import tempfile
from pathlib import Path
root = Path(__file__).resolve().parents[1]
with tempfile.TemporaryDirectory(prefix='gb-browser-') as tmp:
    config = Path(tmp) / 'config.yaml'
    config.write_text(f'''server:
  host: 127.0.0.1
  port: 18080
database:
  driver: sqlite
  dsn: {tmp}/builder.db
builder:
  artifacts_dir: {tmp}/artifacts
logging:
  dir: {tmp}/logs
''')
    env = dict(os.environ, SECRET_KEY=secrets.token_hex(32), JWT_SECRET=secrets.token_hex(32), ADMIN_PASSWORD='browser-test-password')
    for key in ['DATABASE_DSN', 'DATABASE_DRIVER', 'DATABASE_PASSWORD_FILE', 'ADMIN_PASSWORD_FILE']:
        env.pop(key, None)
    binary = Path(tmp) / 'server'
    subprocess.run(['go', 'build', '-o', str(binary), './cmd/server'], cwd=root, env=env, check=True)
    child = subprocess.Popen([str(binary), '--config='+str(config)], cwd=root, env=env)
    signal.signal(signal.SIGTERM, lambda *_: child.terminate())
    signal.signal(signal.SIGINT, lambda *_: child.terminate())
    try:
        child.wait()
    finally:
        if child.poll() is None:
            child.terminate()
            child.wait(timeout=80)
