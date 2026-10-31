#!/usr/bin/env python3
"""Exercise the compiled server and CLI against an isolated database."""
import json
import os
from pathlib import Path
import secrets
import subprocess
import tempfile
import time
import urllib.request

root = Path(__file__).resolve().parents[1]
with tempfile.TemporaryDirectory(prefix='gb-smoke-') as tmp:
    config = Path(tmp) / 'config.yaml'
    config.write_text(f'server:\n  host: 127.0.0.1\n  port: 18081\ndatabase:\n  driver: sqlite\n  dsn: {tmp}/db.sqlite\nlogging:\n  dir: {tmp}/logs\nbuilder:\n  docker_host: unix:///nonexistent-gb-smoke.sock\n  artifacts_dir: {tmp}/artifacts\n')
    env = dict(os.environ, SECRET_KEY=secrets.token_hex(32), JWT_SECRET=secrets.token_hex(32), ADMIN_PASSWORD=secrets.token_hex(24), XDG_CONFIG_HOME=tmp, ACLI_URL='http://127.0.0.1:18081')
    for key in ['DATABASE_DRIVER', 'DATABASE_DSN', 'DATABASE_PASSWORD_FILE', 'ACLI_TOKEN']:
        env.pop(key, None)
    env['ACLI_PASSWORD'] = env['ADMIN_PASSWORD']
    with open(Path(tmp) / 'server.log', 'w') as log:
        server = subprocess.Popen([str(root / 'bin/server'), '--config', str(config)], cwd=root, env=env, stdout=log, stderr=log)
        try:
            for _ in range(100):
                try:
                    with urllib.request.urlopen(env['ACLI_URL'] + '/healthz', timeout=1) as response:
                        assert response.status == 200
                    break
                except OSError:
                    if server.poll() is not None:
                        raise RuntimeError('server terminated during startup')
                    time.sleep(.1)
            else:
                raise RuntimeError('server startup timed out')
            def cli(*args):
                result = subprocess.run([str(root / 'bin/acli'), *args], cwd=root, env=env, text=True, capture_output=True, timeout=20)
                if result.returncode:
                    raise RuntimeError(f'CLI {args[0]} failed: {result.stderr}')
                return result.stdout
            cli('login', '--username=admin')
            cli('project', 'add', '--name=smoke', '--repo-url=https://example.com/test.git', '--webhook-secret=' + secrets.token_hex(16))
            build = json.loads(cli('build', 'trigger', '--project=smoke'))['build_id']
            cli('build', 'logs', str(build), 'clone')
            cli('build', 'logs', str(build))
            result = json.loads(cli('--json', 'build', 'list'))
            assert result['items'][0]['id'] == build
            assert result['items'][0]['status'] == 'failed', 'missing Docker must produce failed build'
            cli('queue', 'list')
            cli('queue', 'clear')
            print('PASS: startup, migrations, bootstrap, CLI login/project/trigger/logs/list/queue; failed Docker state persisted.')
        finally:
            server.terminate()
            server.wait(timeout=80)
