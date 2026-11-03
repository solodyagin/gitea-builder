#!/usr/bin/env python3
"""Read-only checks of the Compose deployment (login creates an ordinary session)."""
import json
import subprocess
import urllib.request
from pathlib import Path

root = Path(__file__).resolve().parents[1]
password = subprocess.check_output(
    ['docker', 'compose', 'run', '--rm', '--no-deps', '--entrypoint', 'cat',
     'secrets-init', '/secrets/admin_password'], cwd=root,
    stderr=subprocess.DEVNULL, text=True).strip()
base = 'http://127.0.0.1:8080'
for path in ['/healthz', '/readyz', '/users']:
    with urllib.request.urlopen(base + path, timeout=10) as response:
        assert response.status == 200, path
request = urllib.request.Request(base + '/api/auth/login', data=json.dumps(
    {'username': 'admin', 'password': password}).encode(),
    headers={'Content-Type': 'application/json'})
with urllib.request.urlopen(request, timeout=10) as response:
    token = json.load(response)['access_token']
headers = {'Authorization': 'Bearer ' + token}
for path in ['/api/me', '/api/users', '/api/deploy-servers', '/api/projects', '/api/builds', '/api/queue']:
    with urllib.request.urlopen(urllib.request.Request(base + path, headers=headers), timeout=10) as response:
        data = json.load(response)
        if path == '/api/users':
            assert data['items']
            for user in data['items']:
                assert user['role'] in ('admin', 'developer', 'viewer')
                assert 'can_create_projects' not in user
                assert 'can_stop_shared_builds' not in user
                assert 'can_cancel_shared_tasks' not in user
                assert 'password_hash' not in user
version = subprocess.check_output(
    ['docker', 'compose', 'exec', '-T', 'postgres', 'psql', '-U', 'builder', '-d', 'builder',
     '-Atc', 'SELECT version FROM schema_migrations WHERE dirty = false;'],
    cwd=root, text=True).strip()
assert version == '18', f'unexpected migration version: {version}'
request = urllib.request.Request(base + '/api/auth/logout', data=b'{}', headers=headers)
with urllib.request.urlopen(request, timeout=10) as response:
    assert response.status == 204
print('PASS: PostgreSQL migration 18, readiness, SPA /users, admin login, users and permissions API, project/build/queue queries, logout.')
