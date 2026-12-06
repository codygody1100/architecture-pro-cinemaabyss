"""Exercise real Proxy routing by editing Compose, recreating Proxy, then restoring it.

Run from any directory: python tests/integration/check_migration.py
Requires the running Docker Compose stack. Does not remove containers or data.
"""
from collections import Counter
from datetime import datetime, timezone
import json
from pathlib import Path
import re
import subprocess
import time
import urllib.error
import urllib.request

ROOT = Path(__file__).resolve().parents[2]
COMPOSE = ROOT / 'docker-compose.yml'
BASE = 'http://localhost:8000'


def request(path, payload=None):
    data = None if payload is None else json.dumps(payload).encode()
    req = urllib.request.Request(BASE + path, data=data, headers={'Content-Type': 'application/json'})
    with urllib.request.urlopen(req, timeout=35) as response:
        return response.status, response.headers, response.read()


def recreate_proxy():
    subprocess.run(['docker', 'compose', 'up', '-d', '--no-deps', 'proxy-service'], cwd=ROOT, check=True)
    deadline = time.monotonic() + 45
    while time.monotonic() < deadline:
        try:
            if request('/health')[0] == 200:
                return
        except (OSError, urllib.error.URLError):
            pass
        time.sleep(0.5)
    raise RuntimeError('Proxy did not become ready')


def main():
    original = COMPOSE.read_bytes()
    results = []
    baseline = None
    try:
        for gradual, percent in [(True, 0), (True, 50), (True, 100), (False, 0)]:
            updated, count = re.subn(rb'(MOVIES_MIGRATION_PERCENT: ")\d+("\r?$)',
                                    lambda m: m[1] + str(percent).encode() + m[2], original, flags=re.M)
            assert count == 1, 'Expected one percentage setting'
            updated, count = re.subn(rb'(GRADUAL_MIGRATION: ")(true|false)("\r?$)',
                                    lambda m: m[1] + str(gradual).lower().encode() + m[3], updated, flags=re.M)
            assert count == 1, 'Expected one migration flag'
            COMPOSE.write_bytes(updated)
            recreate_proxy()
            counts = Counter()
            for _ in range(200):
                status, headers, body = request('/api/movies')
                assert status == 200
                # SQL without ORDER BY does not guarantee array order.
                movies = sorted(json.loads(body), key=lambda movie: movie['id'])
                if baseline is None:
                    baseline = movies
                assert movies == baseline, 'Backend responses differ'
                counts[headers['X-Backend']] += 1
            if not gradual or percent == 100:
                assert counts == {'movies': 200}, counts
            elif percent == 0:
                assert counts == {'monolith': 200}, counts
            else:
                assert counts['movies'] > 0 and counts['monolith'] > 0, counts
            assert request('/api/users')[1]['X-Backend'] == 'monolith'
            assert request('/api/movies/health')[1]['X-Backend'] == 'movies'
            results.append({'gradual': gradual, 'percent': percent, 'requests': 200, 'backends': dict(counts)})
            print(json.dumps(results[-1]), flush=True)
        # At 100% read migration (gradual=false), writes retain their explicit owner.
        status, headers, body = request('/api/movies', {'title': 'Migration integration check', 'description': 'Created by check_migration.py', 'genres': ['Test'], 'rating': 8})
        assert status == 201 and headers['X-Backend'] == 'monolith'
        created = json.loads(body)
        status, headers, body = request('/api/movies?id=' + str(created['id']))
        assert status == 200 and headers['X-Backend'] == 'movies' and json.loads(body) == created
        report = {'checked_at': datetime.now(timezone.utc).isoformat(), 'cases': results,
                  'same_data': True, 'write_owner': 'monolith', 'read_after_write': 'movies', 'passed': True}
        output = ROOT / 'tests' / 'integration' / 'reports'
        output.mkdir(parents=True, exist_ok=True)
        (output / 'migration.json').write_text(json.dumps(report, indent=2) + '\n', encoding='utf-8')
    finally:
        COMPOSE.write_bytes(original)
        recreate_proxy()


if __name__ == '__main__':
    main()
