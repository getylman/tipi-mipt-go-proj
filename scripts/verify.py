"""End-to-end check of OTLP delivery and cross-service correlation through Grafana APIs."""
import base64
import json
import os
import time
import urllib.error
import urllib.parse
import urllib.request
import uuid
from load import wait_ready, INGESTION, PRICING

GRAFANA = os.getenv('GRAFANA_URL', 'http://localhost:3000')
AUTH = base64.b64encode(('admin:' + os.getenv('GRAFANA_ADMIN_PASSWORD', 'admin')).encode()).decode()


def get(path):
    req = urllib.request.Request(GRAFANA + path, headers={'Authorization': 'Basic ' + AUTH})
    with urllib.request.urlopen(req, timeout=15) as r:
        return json.load(r)


def poll(check, description, timeout=90):
    deadline = time.monotonic() + timeout
    last = None
    while time.monotonic() < deadline:
        try:
            value = check()
            if value:
                print('PASS:', description, flush=True)
                return value
        except (OSError, ValueError, AssertionError) as e:
            last = e
        time.sleep(2)
    raise SystemExit(f'FAIL: {description}: {last}')


def prom(expr):
    return get('/api/datasources/proxy/uid/prometheus/api/v1/query?' + urllib.parse.urlencode({'query': expr}))['data']['result']


def main():
    for url in (PRICING, INGESTION):
        wait_ready(url)
    trace = uuid.uuid4().hex
    req = urllib.request.Request(INGESTION + '/v1/usage',
        data=json.dumps({'user_id': '11111111-1111-4111-8111-111111111111',
                         'items': [{'product_id': 'vcpu', 'quantity': 2}]}).encode(),
        headers={'Content-Type': 'application/json', 'traceparent': f'00-{trace}-0123456789abcdef-01'})
    with urllib.request.urlopen(req, timeout=10) as r:
        assert json.load(r)['total_price'] == 5
    # Invalid request must produce a DB span under the incoming request trace.
    invalid_trace = uuid.uuid4().hex
    req = urllib.request.Request(INGESTION + '/v1/estimate', data=b'{"items":[]}',
        headers={'Content-Type': 'application/json', 'traceparent': f'00-{invalid_trace}-0123456789abcdef-01'})
    try:
        urllib.request.urlopen(req, timeout=10)
        raise AssertionError('invalid request accepted')
    except urllib.error.HTTPError as e:
        assert e.code == 400
        e.close()
    sources = get('/api/datasources')
    assert {s['uid'] for s in sources} >= {'tempo', 'loki', 'prometheus'}
    print('PASS: three provisioned data sources')
    poll(lambda: len(prom('sum by(service_name)(http_server_request_duration_seconds_count)')) == 2,
         'HTTP SDK metrics from both services in Prometheus')
    poll(lambda: prom('db_client_operation_duration_seconds_count{db_collection_name="consumption"}'),
         'database operation metrics')
    poll(lambda: prom('cloud_pricer_items_total{cloud_pricer_operation="usage"}'), 'business SDK metrics')

    def trace_spans(trace_id):
        doc = get('/api/datasources/proxy/uid/tempo/api/traces/' + trace_id)
        batches = doc.get('batches', doc.get('resourceSpans', []))
        resources, spans = set(), []
        for b in batches:
            for a in b.get('resource', {}).get('attributes', []):
                if a['key'] == 'service.name':
                    resources.add(a['value']['stringValue'])
            for scope in b.get('scopeSpans', b.get('instrumentationLibrarySpans', [])):
                spans.extend(scope.get('spans', []))
        return resources, spans

    def full_trace():
        services, spans = trace_spans(trace)
        names = {s['name'] for s in spans}
        return services == {'ingestion', 'pricing'} and 'BATCH INSERT consumption' in names
    poll(full_trace, 'same trace contains ingestion -> HTTP client -> pricing -> PostgreSQL')
    poll(lambda: any('invalid_metrics' in s['name'] for s in trace_spans(invalid_trace)[1]),
         'rejected payload SQL span retains incoming trace')

    def logs_correlate():
        query = '{service_name=~"ingestion|pricing"} | trace_id="' + trace + '"'
        doc = get('/api/datasources/proxy/uid/loki/loki/api/v1/query_range?' + urllib.parse.urlencode({'query': query, 'limit': 100, 'since': '10m'}))
        return {r['stream']['service_name'] for r in doc['data']['result']} == {'ingestion', 'pricing'}
    poll(logs_correlate, 'structured logs from both services match the Tempo trace_id')
    for uid in ('cloud-pricer-overview', 'cloud-pricer-ingestion', 'cloud-pricer-pricing'):
        assert get('/api/dashboards/uid/' + uid)['dashboard']['panels']
    print('PASS: overview and two service dashboards provisioned')
    dashboard = get('/api/dashboards/uid/cloud-pricer-overview')['dashboard']
    for panel in dashboard['panels']:
        if panel.get('datasource', {}).get('uid') == 'prometheus':
            for target in panel['targets']:
                # Validate every dashboard PromQL query for both service selections.
                for service in ('ingestion', 'pricing'):
                    prom(target['expr'].replace('$service', service))
    print('PASS: all dashboard queries execute for both services')
    rules = get('/api/v1/provisioning/alert-rules')
    assert len(rules) == 6 and all(not r.get('isPaused', False) for r in rules)
    print('PASS: six active Grafana alert rules')
    print('Trace:', trace)


if __name__ == '__main__':
    main()
