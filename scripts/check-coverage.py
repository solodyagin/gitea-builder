#!/usr/bin/env python3
import sys
from collections import defaultdict
counts = defaultdict(lambda: [0, 0])
for line in open(sys.argv[1]):
    if line.startswith('mode:'):
        continue
    location, statements, hits = line.split()
    package = location.rsplit('/', 1)[0]
    counts[package][1] += int(statements)
    if int(hits):
        counts[package][0] += int(statements)
failed = False
for package in ('queue', 'builder', 'deployer'):
    covered, total = counts['gitea-builder/internal/' + package]
    percent = covered / total * 100 if total else 0
    print(f'{package}: {percent:.1f}% (required: 70%)')
    failed |= percent < 70
sys.exit(1 if failed else 0)
