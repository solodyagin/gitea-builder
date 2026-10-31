#!/usr/bin/env python3
"""Start an isolated API instance for browser tests; production data is never used."""
import os
import hashlib
import hmac
import json
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import secrets
import signal
import subprocess
import tempfile
from pathlib import Path
root = Path(__file__).resolve().parents[1]
with tempfile.TemporaryDirectory(prefix='gb-browser-') as tmp:
    receiver = None
    notification_config = ''
    notification_secret = secrets.token_hex(32)
    if os.environ.get('ACLI_E2E_NOTIFICATIONS') == '1':
        class NotificationReceiver(BaseHTTPRequestHandler):
            # Тестовый получатель подтверждает только корректно подписанные запросы, не выводя тело/заголовки.
            def do_POST(self):
                body = self.rfile.read(int(self.headers.get('Content-Length', '0')))
                timestamp = self.headers.get('X-GB-Timestamp', '')
                expected = 'sha256=' + hmac.new(notification_secret.encode(), timestamp.encode() + b'.' + body, hashlib.sha256).hexdigest()
                try:
                    payload = json.loads(body)
                    valid = abs(time.time() - int(timestamp)) < 300 and payload['delivery_id'] == self.headers.get('X-GB-Delivery') and hmac.compare_digest(expected, self.headers.get('X-GB-Signature', ''))
                except (ValueError, KeyError):
                    valid = False
                self.send_response(204 if valid else 403)
                self.end_headers()

            def log_message(self, *_):
                pass

        receiver = ThreadingHTTPServer(('127.0.0.1', 0), NotificationReceiver)
        threading.Thread(target=receiver.serve_forever, daemon=True).start()
        notification_config = f'''notifications:
  enabled: true
  builder_url: http://127.0.0.1:18080
  channels:
    - name: browser-fixture
      url: http://127.0.0.1:{receiver.server_port}/hook
      secret_env: ACLI_E2E_NOTIFICATION_SECRET
      allow_personal_projects: true
'''
    config = Path(tmp) / 'config.yaml'
    config.write_text(f'''server:
  host: 127.0.0.1
  port: 18080
  trusted_proxies: [127.0.0.1]
database:
  driver: sqlite
  dsn: {tmp}/builder.db
builder:
  artifacts_dir: {tmp}/artifacts
logging:
  dir: {tmp}/logs
''')
    config.write_text(config.read_text() + notification_config)
    env = dict(os.environ, ACLI_E2E_NOTIFICATION_SECRET=notification_secret, SECRET_KEY=secrets.token_hex(32), JWT_SECRET=secrets.token_hex(32), ADMIN_PASSWORD='browser-test-password')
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
        if receiver is not None:
            receiver.shutdown()
            receiver.server_close()
