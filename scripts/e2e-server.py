#!/usr/bin/env python3
"""Start an isolated API instance for browser tests; production data is never used."""
import os
import hashlib
import hmac
import json
import threading
import socketserver
import sqlite3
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
    smtp_server = None
    mailbox = []
    mailbox_lock = threading.Lock()
    notification_config = ''
    notification_secret = secrets.token_hex(32)
    if os.environ.get('GB_E2E_NOTIFICATIONS') == '1':
        class SMTPReceiver(socketserver.StreamRequestHandler):
            # Изолированный SMTP принимает только тестовые письма и никогда не пишет токены в stdout.
            def handle(self):
                self.connection.settimeout(10)
                self.wfile.write(b'220 fixture ESMTP\r\n')
                recipients = []
                while True:
                    line = self.rfile.readline()
                    if not line:
                        break
                    command = line.decode().strip()
                    if command.startswith(('EHLO', 'HELO')):
                        self.wfile.write(b'250 fixture\r\n')
                    elif command.startswith('RCPT TO:'):
                        recipients.append(command[len('RCPT TO:'):].strip('<>'))
                        self.wfile.write(b'250 OK\r\n')
                    elif command == 'DATA':
                        self.wfile.write(b'354 Send data\r\n')
                        data = []
                        while True:
                            chunk = self.rfile.readline()
                            if chunk in (b'.\r\n', b''):
                                break
                            data.append(chunk)
                        with mailbox_lock:
                            mailbox.append({'recipients': recipients[:], 'message': b''.join(data).decode()})
                        self.wfile.write(b'250 OK\r\n')
                    elif command == 'QUIT':
                        self.wfile.write(b'221 Bye\r\n')
                        break
                    else:
                        self.wfile.write(b'250 OK\r\n')

        smtp_server = socketserver.ThreadingTCPServer(('127.0.0.1', 0), SMTPReceiver)
        smtp_server.daemon_threads = True
        threading.Thread(target=smtp_server.serve_forever, daemon=True).start()

        class NotificationReceiver(BaseHTTPRequestHandler):
            def do_GET(self):
                if self.path != '/mail':
                    self.send_response(404)
                    self.end_headers()
                    return
                with mailbox_lock:
                    body = json.dumps(mailbox).encode()
                self.send_response(200)
                self.send_header('Content-Type', 'application/json')
                self.send_header('Cache-Control', 'no-store')
                self.end_headers()
                self.wfile.write(body)

            # Тестовый получатель подтверждает только корректно подписанные запросы, не выводя тело/заголовки.
            def do_POST(self):
                if self.path == '/complete-build':
                    # Записываем результат только в временную БД тестового сервера, чтобы проверить реальный outbox без Docker-сборки.
                    project_id = int(json.loads(self.rfile.read(int(self.headers['Content-Length'])))['project_id'])
                    with sqlite3.connect(Path(tmp) / 'builder.db') as database:
                        database.execute('PRAGMA foreign_keys=ON')
                        build = database.execute("INSERT INTO builds(project_id,commit_sha,ref,status,priority,finished_at) VALUES(?,?,'main','failed','normal',CURRENT_TIMESTAMP)", (project_id, 'a' * 40))
                        database.execute("INSERT INTO build_events(build_id,event_type,created_at) VALUES(?,'failed',CURRENT_TIMESTAMP)", (build.lastrowid,))
                    self.send_response(204)
                    self.end_headers()
                    return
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

        receiver = ThreadingHTTPServer(('127.0.0.1', 18081), NotificationReceiver)
        threading.Thread(target=receiver.serve_forever, daemon=True).start()
        notification_config = f'''notifications:
  enabled: true
  builder_url: http://127.0.0.1:18080
  smtp:
    address: 127.0.0.1:{smtp_server.server_address[1]}
    tls: none
    from: builder@example.com
  channels:
    - name: browser-fixture
      url: http://127.0.0.1:{receiver.server_port}/hook
      secret_env: GB_E2E_NOTIFICATION_SECRET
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
    env = dict(os.environ, GB_E2E_NOTIFICATION_SECRET=notification_secret, SECRET_KEY=secrets.token_hex(32), JWT_SECRET=secrets.token_hex(32), ADMIN_PASSWORD='browser-test-password')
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

        if smtp_server is not None:
            smtp_server.shutdown()
            smtp_server.server_close()
