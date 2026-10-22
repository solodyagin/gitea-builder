#!/usr/bin/env python3
"""Initialize local configuration once, without overwriting existing secrets."""
from pathlib import Path
import secrets
import shutil
if not Path('config.yaml').exists():
    shutil.copyfile('configs/config.example.yaml', 'config.yaml')
if not Path('.env').exists():
    values = {key: secrets.token_hex(32) for key in ('SECRET_KEY', 'JWT_SECRET', 'ADMIN_PASSWORD', 'POSTGRES_PASSWORD')}
    with open('.env', 'x') as file:
        for key, value in values.items():
            file.write(f'{key}={value}\n')
    Path('.env').chmod(0o600)
    print('Created .env (0600). ADMIN_PASSWORD is stored there.')
else:
    print('Existing .env preserved.')
Path('secrets').mkdir(mode=0o700, exist_ok=True)
