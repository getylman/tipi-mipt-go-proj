"""Readiness-gated deterministic traffic; optional real upstream failure for SLO demo."""
import json
import os
import time
import urllib.error
import urllib.request

INGESTION = os.getenv('INGESTION_URL', 'http://localhost:8080')
PRICING = os.getenv('PRICING_URL', 'http://localhost:8081')


def wait_ready(url, timeout=180):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        try:
            with urllib.request.urlopen(url + '/readyz', timeout=3) as r:
                if r.status == 200:
                    print('ready:', url, flush=True)
                    return
        except (OSError, urllib.error.URLError):
            pass
        time.sleep(1)
    raise SystemExit('readiness timeout: ' + url)


def run(duration, rps, failure_every=0, stop_event=None, started_event=None):
    if rps <= 0 or duration <= 0 or failure_every < 0:
        raise ValueError('RPS and DURATION must be positive; FAILURE_EVERY must be nonnegative')
    # Both readiness polls must succeed before the first business request.
    for url in (PRICING, INGESTION):
        wait_ready(url)
    if started_event is not None:
        started_event.set()
    deadline = time.monotonic() + duration
    n = 0
    counts = {}
    while time.monotonic() < deadline and not (stop_event and stop_event.is_set()):
        start = time.monotonic()
        n += 1
        usage = n % 2 == 0
        body = {'items': [{'product_id': 'vcpu', 'quantity': 2}, {'product_id': 'ram_gb', 'quantity': 4}]}
        if usage:
            body['user_id'] = '11111111-1111-4111-8111-111111111111'
        if failure_every and n % failure_every == 0:
            # Valid at ingestion, unknown to pricing: existing behavior gives 500/404
            # at pricing and 502 at ingestion. No artificial failure endpoint needed.
            body['items'][0]['product_id'] = 'unknown-demo-product'
        elif n % 10 == 0:
            body['items'] = []  # 400 rejection persisted in ingestion DB
        req = urllib.request.Request(INGESTION + ('/v1/usage' if usage else '/v1/estimate'),
                                     data=json.dumps(body).encode(), headers={'Content-Type': 'application/json'})
        try:
            with urllib.request.urlopen(req, timeout=10) as r:
                r.read()
                status = r.status
        except urllib.error.HTTPError as e:
            status = e.code
            e.close()
        except OSError:
            status = 'connection_error'
        counts[str(status)] = counts.get(str(status), 0) + 1
        if n % 50 == 0:
            print('responses:', counts, flush=True)
        delay = max(0, 1 / rps - (time.monotonic() - start))
        if stop_event is not None:
            stop_event.wait(delay)
        else:
            time.sleep(delay)
    print('completed:', counts, flush=True)
    return counts


if __name__ == '__main__':
    run(float(os.getenv('DURATION', '120')), float(os.getenv('RPS', '5')),
        int(os.getenv('FAILURE_EVERY', '0')))
