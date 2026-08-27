---
name: testing-redirectd
description: How to run and end-to-end test the redirectd HTTP redirect service (rules, geo, admin endpoints, ClickHouse telemetry) locally.
---

# Testing redirectd end-to-end

## Bring the stack up

```bash
export PATH=$PATH:/usr/local/go/bin
go build -o bin/redirectd ./cmd/redirectd

# ClickHouse (compose variant creates db `redirects`, user/pass redirectd/redirectd):
docker compose -f deploy/docker-compose.yml up -d clickhouse
# or a bare server; then use the default user and let auto_migrate create the table:
docker run -d --name ch -p 9000:9000 -p 8123:8123 clickhouse/clickhouse-server:24.8

# Always copy the rules file to /tmp so reload/SIGHUP tests never dirty the repo:
cp rules.example.yaml /tmp/rules_test.yaml
nohup env CLICKHOUSE_DSN='clickhouse://default@127.0.0.1:9000/default' \
  CLICKHOUSE_FLUSH_INTERVAL=500ms REDIRECTD_TRUST_PROXY_HEADERS=true \
  ./bin/redirectd -rules /tmp/rules_test.yaml > /tmp/redirectd.log 2>&1 &
```

Short `CLICKHOUSE_FLUSH_INTERVAL` (500ms) is essential — with the 1s default you will query
ClickHouse before the batch flushes and wrongly conclude rows are missing. Wait ~1.5s after
traffic before querying.

## Gotchas

- `pkill -f redirectd` / `pgrep -f 'redirectd -rules'` also match your own shell's command line and
  will kill the shell (and can SIGHUP the server by accident). Use `pkill -x redirectd` /
  `pgrep -x redirectd`.
- The example rules start with `force-https`, which swallows every plain-http request. Send
  `-H 'X-Forwarded-Proto: https'` (with `REDIRECTD_TRUST_PROXY_HEADERS=true`) to reach later rules.
- CDN geo headers (`CF-IPCountry`, `X-Vercel-IP-Country`, `CloudFront-Viewer-Country`, ...) only
  populate `geo.country` / `region` / `city`. Rules using `geo.in_eu`, `geo.continent`,
  `geo.latitude/longitude`, `geo.asn`, `geo.is_anonymous` need a MaxMind DB
  (`REDIRECTD_GEO_CITY_DB` / `_ASN_DB`); without one they silently never fire. Test header-driven
  geo with country-based rules (e.g. `geo.country in ["CA","MX"]`).
- `rules_evaluated` counts only rules whose expression actually ran; rules skipped by
  `hosts`/`prefix`/`methods` prefilters are excluded. To prove prefilters work, compare two requests
  whose only difference is which prefilters apply (e.g. 1 vs 2 evaluated), not a single number.
- Host wildcards: `*.legacy.example.com` matches `a.b.legacy.example.com` but must NOT match
  `notlegacy.example.com` — a good adversarial check.

## Handy checks

```bash
curl -s 127.0.0.1:8081/stats            # requests/redirects/reloads + telemetry counters
curl -s 127.0.0.1:8081/rules            # compiled rule set currently serving
curl -s -XPOST 127.0.0.1:8081/reload    # 200 on success, 400 + {"error":...} on compile failure
kill -HUP $(pgrep -x redirectd)         # same reload path via signal
docker exec ch-test clickhouse-client -q "SELECT * FROM default.redirect_events ORDER BY ts FORMAT Vertical"
```

For a recording, ClickHouse's HTTP interface renders nicely in Chrome:
`http://127.0.0.1:8123/?user=default&query=SELECT+...+FORMAT+PrettySpaceMonoBlock` (use `+` for
spaces; typed URLs occasionally drop a character, so verify the query echoed in the error output).

## Devin Secrets Needed

None — everything runs locally against a containerized ClickHouse.
