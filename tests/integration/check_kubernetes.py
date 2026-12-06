"""Verify HTTPS routing and Kafka consumption in an explicitly selected test cluster.

Temporarily changes the migration ConfigMap and restarts Proxy; restores the
original settings in finally. Requires a reachable Ingress and a trusted CA file.
"""
import argparse
from collections import Counter
from datetime import datetime, timezone
import http.client
import json
from pathlib import Path
import socket
import ssl
import subprocess
import tempfile
import time


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--kubeconfig', required=True)
    parser.add_argument('--context', required=True)
    parser.add_argument('--ca-cert', required=True)
    parser.add_argument('--connect-address', default='127.0.0.1')
    parser.add_argument('--hostname', default='cinemaabyss.example.com')
    args = parser.parse_args()
    root = Path(__file__).resolve().parents[2]
    output = root / 'tests/integration/reports'
    output.mkdir(parents=True, exist_ok=True)
    command = ['kubectl', '--kubeconfig', args.kubeconfig, '--context', args.context, '-n', 'cinemaabyss']
    tls = ssl.create_default_context(cafile=args.ca_cert)

    def kubectl(*parts):
        return subprocess.check_output(command + list(parts), encoding='utf-8')

    def request(path, payload=None):
        connection = http.client.HTTPSConnection(args.hostname, context=tls, timeout=35)
        # Preserve TLS hostname verification and HTTP Host while choosing a local IP.
        connection._create_connection = lambda address, timeout, source_address=None: socket.create_connection(
            (args.connect_address, address[1]), timeout, source_address)
        try:
            connection.request('GET' if payload is None else 'POST', path,
                               body=None if payload is None else json.dumps(payload),
                               headers={'Content-Type': 'application/json'})
            response = connection.getresponse()
            return response.status, response.getheader('X-Backend'), json.loads(response.read())
        finally:
            connection.close()

    def configure(data):
        with tempfile.TemporaryDirectory() as folder:
            patch = Path(folder) / 'patch.json'
            patch.write_text(json.dumps({'data': data}), encoding='utf-8')
            kubectl('patch', 'configmap', 'cinemaabyss-config', '--type=merge', '--patch-file', str(patch))
        kubectl('rollout', 'restart', 'deployment/proxy-service')
        print(kubectl('rollout', 'status', 'deployment/proxy-service', '--timeout=90s').strip(), flush=True)

    original = json.loads(kubectl('get', 'configmap', 'cinemaabyss-config', '-o', 'json'))['data']
    restore = {key: original.get(key) for key in ('GRADUAL_MIGRATION', 'MOVIES_MIGRATION_PERCENT')}
    cases = []
    baseline = None
    try:
        for percent in (0, 50, 100):
            configure({'GRADUAL_MIGRATION': 'true', 'MOVIES_MIGRATION_PERCENT': str(percent)})
            counts = Counter()
            for _ in range(200):
                status, backend, movies = request('/api/movies')
                assert status == 200, status
                movies = sorted(movies, key=lambda movie: movie['id'])
                if baseline is None:
                    baseline = movies
                assert movies == baseline, 'Backends returned different movie data'
                counts[backend] += 1
            if percent == 0:
                assert counts == {'monolith': 200}, counts
            elif percent == 100:
                assert counts == {'movies': 200}, counts
            else:
                assert counts['monolith'] > 0 and counts['movies'] > 0, counts
            cases.append({'percent': percent, 'requests': 200, 'backends': dict(counts)})
            print(json.dumps(cases[-1]), flush=True)
    finally:
        configure(restore)

    stamp = datetime.now(timezone.utc).isoformat().replace('+00:00', 'Z')
    payloads = {
        'movie': {'movie_id': 1, 'title': 'Kubernetes integration check', 'action': 'viewed', 'user_id': 1},
        'user': {'user_id': 1, 'action': 'logged_in', 'timestamp': stamp},
        'payment': {'payment_id': 1, 'user_id': 1, 'amount': 9.99, 'status': 'completed', 'timestamp': stamp},
    }
    responses = []
    for kind, payload in payloads.items():
        status, backend, result = request('/api/events/' + kind, payload)
        assert status == 201 and backend == 'events', (status, backend, result)
        assert result['status'] == 'success'
        assert result['partition'] >= 0 and result['offset'] >= 0
        assert result['event']['type'] == kind and result['event']['payload'] == payload
        responses.append(result)
    deadline = time.monotonic() + 30
    while True:
        logs = kubectl('logs', '-l', 'app=events-service', '--prefix', '--tail=200')
        consumed = [line for line in logs.splitlines() if 'consumed topic=' in line]
        matched = [next((line for line in consumed if result['event']['id'] in line
                        and f"topic={result['event']['type']}-events partition={result['partition']} offset={result['offset']} " in line), None)
                   for result in responses]
        if all(matched):
            break
        if time.monotonic() >= deadline:
            raise AssertionError('Published events were not found in consumer logs')
        time.sleep(0.5)
    report = {'checked_at': stamp, 'context': args.context, 'url': 'https://' + args.hostname,
              'tls_verified': True, 'migration': cases, 'same_movie_data': True,
              'restored_config': restore, 'events': responses, 'consumer_logs': matched, 'passed': True}
    (output / 'kubernetes.json').write_text(json.dumps(report, indent=2) + '\n', encoding='utf-8')
    print('\n'.join(matched))
    print('PASS: HTTPS routing at 0/50/100%, same movie data, three Kafka events consumed')


if __name__ == '__main__':
    main()
