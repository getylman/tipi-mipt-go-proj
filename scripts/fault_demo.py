"""Reversible fault demos on this project's Colima Compose stack."""
import argparse
from concurrent.futures import ThreadPoolExecutor
import json
from pathlib import Path
import signal
import subprocess
import threading
import time
import urllib.error
import urllib.request

from load import INGESTION, PRICING, run, wait_ready

ROOT = Path(__file__).resolve().parents[1]
TARGETS = ('pricing-db', 'ingestion-db', 'pricing', 'ingestion', 'otel-collector')


def compose_action(action, target):
    subprocess.run([str(ROOT / 'observability.sh'), action, target], check=True)


def http(url, body=None):
    headers = {'Content-Type': 'application/json'}
    data = None if body is None else json.dumps(body).encode()
    try:
        with urllib.request.urlopen(urllib.request.Request(url, data=data, headers=headers), timeout=4) as r:
            r.read()
            return r.status
    except urllib.error.HTTPError as e:
        status = e.code
        e.close()
        return status
    except OSError:
        return 0  # No HTTP response: the service is physically stopped.


def check_fault(target):
    # (liveness, readiness), in Pricing / Ingestion order.
    expected = {
        'pricing-db': ((200, 503), (200, 503)),
        'ingestion-db': ((200, 200), (200, 503)),
        'pricing': ((0, 0), (200, 503)),
        'ingestion': ((200, 200), (0, 0)),
        'otel-collector': ((200, 200), (200, 200)),
    }[target]
    for url, want in zip((PRICING, INGESTION), expected):
        got = (http(url + '/healthz'), http(url + '/readyz'))
        print(f'{url}: healthz={got[0]}, readyz={got[1]} (0 = no HTTP response)', flush=True)
        if got != want:
            raise RuntimeError(f'{target}: expected {want}, got {got} for {url}')
    body = {'user_id': '11111111-1111-4111-8111-111111111111',
            'items': [{'product_id': 'vcpu', 'quantity': 2}]}
    want = {'pricing-db': 502, 'ingestion-db': 200, 'pricing': 502,
            'ingestion': 0, 'otel-collector': 200}[target]
    got = http(INGESTION + '/v1/usage', body)
    if got != want:
        raise RuntimeError(f'usage: expected {want}, got {got}')
    print(f'PASS: usage={got}', flush=True)
    if target == 'ingestion-db':
        if http(INGESTION + '/v1/estimate', {'items': []}) != 400:
            raise RuntimeError('invalid request must remain 400 while rejected-payload storage is down')
        print('Ingestion DB down: valid usage still works; rejected payload cannot be persisted. See Loki.', flush=True)
    if target == 'ingestion':
        if http(PRICING + '/v1/products') != 200:
            raise RuntimeError('Pricing must remain available')
        print('PASS: Pricing catalog is available independently', flush=True)


def demo(target, args):
    print(f'\n=== {target}: baseline → stop → verify → hold → restore ===', flush=True)
    running = subprocess.check_output([str(ROOT / 'observability.sh'), 'ps', '--status', 'running', '--services'], text=True).splitlines()
    if target not in running:
        raise RuntimeError(f'{target} is not running. Start the stack with ./observability.sh up first.')
    for url in (PRICING, INGESTION):
        wait_ready(url)
    stop, started = threading.Event(), threading.Event()
    with ThreadPoolExecutor(max_workers=1) as pool:
        # The load only starts after both readiness checks pass, then continues during the fault.
        traffic = pool.submit(run, args.warmup + args.hold + args.recovery + 300,
                              args.rps, 0, stop, started)
        restore_needed = False
        try:
            deadline = time.monotonic() + 185
            while not started.wait(.2):
                if traffic.done():
                    traffic.result()
                if time.monotonic() > deadline:
                    raise RuntimeError('load readiness timeout')
            print(f'Baseline traffic: {args.warmup}s', flush=True)
            time.sleep(args.warmup)
            # Set before stop: interruption during docker stop also requires restoration.
            restore_needed = True
            compose_action('stop', target)
            check_fault(target)
            print(f'Holding fault for {args.hold}s. Open Grafana RED / SLO / Alerting.', flush=True)
            time.sleep(args.hold)
        finally:
            try:
                if restore_needed:
                    print(f'Restoring {target}...', flush=True)
                    compose_action('start', target)
                    for url in (PRICING, INGESTION):
                        wait_ready(url)
                    print('PASS: both services ready again', flush=True)
                    if http(INGESTION + '/v1/estimate', {'items': [{'product_id': 'vcpu', 'quantity': 2}]}) != 200:
                        raise RuntimeError('business request failed after recovery')
                    print(f'Recovery traffic: {args.recovery}s', flush=True)
                    time.sleep(args.recovery)
            finally:
                stop.set()
                counts = traffic.result(timeout=15)
                print(f'{target}: response totals {counts}', flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('scenario', choices=(*TARGETS, 'all'), help='all runs both DB and both microservice faults')
    parser.add_argument('--hold', type=float, default=90, help='seconds the component remains stopped (default 90)')
    parser.add_argument('--warmup', type=float, default=10, help='baseline traffic seconds (default 10)')
    parser.add_argument('--recovery', type=float, default=15, help='traffic after restoration (default 15)')
    parser.add_argument('--rps', type=float, default=5, help='target requests/sec; sequential, best effort')
    args = parser.parse_args()
    if args.hold < 0 or args.warmup < 0 or args.recovery < 0 or args.rps <= 0:
        parser.error('durations must be nonnegative; rps must be positive')
    # SIGINT and SIGTERM go through finally so the stopped component is restored.
    def interrupted(signum, frame):
        signal.signal(signal.SIGINT, signal.SIG_IGN)
        signal.signal(signal.SIGTERM, signal.SIG_IGN)
        raise KeyboardInterrupt
    signal.signal(signal.SIGINT, interrupted)
    signal.signal(signal.SIGTERM, interrupted)
    try:
        for target in TARGETS[:4] if args.scenario == 'all' else (args.scenario,):
            demo(target, args)
    except KeyboardInterrupt:
        print('Demo interrupted; restoration attempted.', flush=True)
        return 130
    return 0


if __name__ == '__main__':
    raise SystemExit(main())
