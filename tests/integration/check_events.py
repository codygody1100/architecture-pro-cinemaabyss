"""Verify API -> Kafka -> consumer log using real offsets and event IDs."""
from datetime import datetime, timezone
import json
from pathlib import Path
import subprocess
import time
import urllib.request

ROOT = Path(__file__).resolve().parents[2]


def main():
    stamp = datetime.now(timezone.utc).isoformat().replace('+00:00', 'Z')
    payloads = {
        'movie': {'movie_id': 1, 'title': 'Kafka integration check', 'action': 'viewed', 'user_id': 1},
        'user': {'user_id': 1, 'action': 'logged_in', 'timestamp': stamp},
        'payment': {'payment_id': 1, 'user_id': 1, 'amount': 9.99, 'status': 'completed', 'timestamp': stamp},
    }
    responses = []
    for kind, payload in payloads.items():
        req = urllib.request.Request('http://localhost:8000/api/events/' + kind,
                                     data=json.dumps(payload).encode(), headers={'Content-Type': 'application/json'})
        with urllib.request.urlopen(req, timeout=35) as response:
            assert response.status == 201 and response.headers['X-Backend'] == 'events'
            result = json.load(response)
        assert result['status'] == 'success'
        assert result['partition'] >= 0 and result['offset'] >= 0
        assert result['event']['type'] == kind and result['event']['payload'] == payload
        responses.append(result)
    deadline = time.monotonic() + 30
    while True:
        logs = subprocess.check_output(['docker', 'compose', 'logs', '--no-color', '--since', stamp, 'events-service'], cwd=ROOT).decode('utf-8')
        consumed = [line for line in logs.splitlines() if 'consumed topic=' in line]
        matched = [next((line for line in consumed if r['event']['id'] in line
                        and f"topic={r['event']['type']}-events partition={r['partition']} offset={r['offset']} " in line), None)
                   for r in responses]
        if all(matched):
            break
        if time.monotonic() >= deadline:
            raise AssertionError('Published events were not found in consumer logs')
        time.sleep(0.5)
    output = ROOT / 'tests' / 'integration' / 'reports'
    output.mkdir(parents=True, exist_ok=True)
    (output / 'events.json').write_text(json.dumps({'checked_at': stamp, 'responses': responses, 'consumer_logs': matched, 'passed': True}, indent=2) + '\n', encoding='utf-8')
    print('\n'.join(matched))
    print('PASS: all three event types published via Proxy and consumed at the returned Kafka positions')


if __name__ == '__main__':
    main()
