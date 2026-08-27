# redirectd

A single-binary HTTP redirect service. Redirect rules are [expr](https://github.com/expr-lang/expr)
expressions over the request plus optional geolocation, and every request is
recorded to ClickHouse — request attributes, how many rules were evaluated,
which rule finally fired, and how long evaluation took.

```yaml
rules:
  - id: eu-gdpr
    when: geo.in_eu and has_prefix("/signup")
    hosts: ["www.example.com"]
    action:
      status: 302
      location: https://eu.example.com/signup
      preserve_query: true

  - id: mobile-app
    when: method == "GET" and header("User-Agent") matches "(?i)android|iphone"
    action:
      location_expr: '"https://m.example.com" + path'

default:
  status: 307
  location: https://www.example.com/
```

## Running

```bash
make clickhouse-up                      # ClickHouse on :9000 with the schema loaded
REDIRECTD_TRUST_PROXY_HEADERS=true go run ./cmd/redirectd -rules rules.example.yaml

# -> 302 https://ca.example.com/shop/hats?size=8
curl -i -H 'CF-IPCountry: CA' -H 'X-Forwarded-Proto: https' \
  'http://localhost:8080/shop/hats?size=8'
```

Configuration comes from `-config` (see `config.example.yaml`), overridden by
environment variables (`REDIRECTD_ADDR`, `REDIRECTD_RULES`,
`REDIRECTD_TRUST_PROXY_HEADERS`, `REDIRECTD_GEO_CITY_DB`, `CLICKHOUSE_DSN`,
`CLICKHOUSE_BATCH_SIZE`, …). `-check` validates and compiles the rule file and
exits, which is what you want in CI and in a deploy preflight.

With `trust_proxy_headers` enabled, `X-Forwarded-For`/`X-Real-IP` determine the
client IP (and thus geo) and `X-Forwarded-Proto` determines `scheme`; leave it
off unless a proxy you control strips those headers from clients.

`docker compose -f deploy/docker-compose.yml up` brings up ClickHouse and the
service together.

### Admin endpoints

Served on a separate listener (`admin_addr`, loopback by default):

| Endpoint | Purpose |
| --- | --- |
| `GET /healthz` | liveness |
| `GET /stats` | request/redirect counters plus telemetry queue, drop, batch and failure counts |
| `GET /rules` | the compiled rule set currently serving traffic |
| `POST /reload` | recompile the rule file and swap it in atomically (also on `SIGHUP`) |

A reload that fails to compile leaves the running rule set untouched.

## Rules

Rules are evaluated in order and the first match wins; `default` fires when
nothing matches, otherwise the response is `no_match_status` (404).

Each rule has an `id`, a `when` expression, optional native prefilters, and an
`action`:

- **prefilters** — `hosts` (exact or `*.example.com`), `prefix`, `methods`.
  These are plain Go comparisons applied before the expression runs, so a rule
  that cannot match costs a string compare instead of a VM execution, and does
  not count toward `rules_evaluated`. `hosts` additionally puts the rule in a
  per-host index, so a request only ever walks its own host's rules plus the
  global ones.
- **action** — `status` (3xx, default 302), exactly one of `location` or
  `location_expr`, `preserve_query`, and extra response `headers`.

### Expression environment

| | |
| --- | --- |
| Request | `method`, `scheme`, `host`, `path`, `query`, `ip` |
| Helpers | `header(name)`, `cookie(name)`, `param(name)`, `has_prefix(prefix)` |
| Geo | `geo.country`, `geo.continent`, `geo.region`, `geo.city`, `geo.postal_code`, `geo.time_zone`, `geo.latitude`, `geo.longitude`, `geo.asn`, `geo.org`, `geo.in_eu`, `geo.is_anonymous` |
| Time / rollout | `hour`, `minute`, `weekday`, `bucket` (stable 0–99 hash of the client IP) |

`bucket` gives sticky percentage rollouts: `bucket < 5` sends 5% of clients to a
canary and keeps sending the same clients there.

### Geolocation

Two sources, tried in order: CDN/edge headers (`CF-IPCountry`,
`CloudFront-Viewer-Country`, `X-Vercel-IP-Country`, `Fastly-Geo-Country-Code`,
`X-Geo-Country` and their region/city variants), then MaxMind GeoIP2/GeoLite2
City and ASN databases if `geo.city_db` / `geo.asn_db` are configured. Header
lookups short-circuit the database lookup when they already answer the query.

Headers only supply `country`, `region` and `city`. Rules reading any other geo
field — `in_eu`, `continent`, `latitude`/`longitude`, `asn`, `is_anonymous` —
require a MaxMind database; without one those fields stay zero and such rules
never match.

If no rule in the file references `geo`, the databases are never opened and no
lookup happens per request.

## Telemetry

Every request produces one row:

`ts, method, host, path, query, user_agent, referer, client_ip, country, region, city, asn, rules_evaluated, matched_rule, matched_index, status, location, duration_ns`

`duration_ns` measures rule evaluation, not the socket write, so it is a clean
signal for rule-set cost.

The table is `MergeTree`, partitioned by day, ordered by `(host, matched_rule, ts)`,
`LowCardinality` on the repetitive columns, `Delta`/`T64` + `ZSTD` codecs on the
rest, with a 90-day TTL. `deploy/clickhouse/schema.sql` also defines a
per-minute `AggregatingMergeTree` rollup and materialized view for dashboards.
With `auto_migrate` the service creates the raw table itself on startup.

Useful queries:

```sql
-- Rule hit distribution and evaluation cost for the last hour.
SELECT matched_rule,
       count() AS hits,
       avg(rules_evaluated) AS avg_rules,
       quantile(0.99)(duration_ns) AS p99_ns
FROM redirects.redirect_events
WHERE ts > now() - INTERVAL 1 HOUR
GROUP BY matched_rule ORDER BY hits DESC;

-- Rules that never fire are dead weight in the evaluation path.
SELECT matched_rule, max(ts) AS last_hit
FROM redirects.redirect_events GROUP BY matched_rule;

-- Same, from the rollup (no raw scan).
SELECT matched_rule, countMerge(hits) AS hits,
       quantilesMerge(0.5, 0.9, 0.99)(duration_ns) AS latency
FROM redirects.redirect_events_1m
WHERE minute > now() - INTERVAL 1 DAY GROUP BY matched_rule;
```

## How it stays fast

Request path:

- Expressions are compiled once, with `expr.Optimize` and `expr.AsBool`, against
  a **typed struct** environment rather than a map — field access compiles to an
  index, and helpers are typed `func` fields so expr uses its fast call path
  instead of reflection.
- Environments and expr VMs come from `sync.Pool`s; the environment's helper
  closures are bound once at construction, not per request.
- Host indexing plus native prefilters mean most rules are never executed.
- Geo is resolved lazily and only for rule sets that reference it; MaxMind
  records decode into pooled structs.
- The active rule set is an `atomic.Pointer`, so reloads never lock or block
  in-flight requests.

Telemetry path:

- `Record` is non-blocking. Events go to one of N sharded queues; if a queue is
  full the event is dropped and counted (visible in `/stats`) rather than
  slowing the redirect.
- Each shard writer owns a reusable **columnar** buffer and appends batches
  directly into the native-protocol column blocks, so a batch costs no
  per-row allocation and no `[]any` boxing.
- Batches flush on size or interval, over LZ4-compressed native connections.
  The response is written and flushed before any of this happens.

Measured on an Intel Xeon Platinum 8559C (`make bench`):

| Benchmark | ns/op | allocs/op |
| --- | --- | --- |
| `ServeHTTP` (redirect, telemetry enabled) | 437 | 11 |
| `Eval` 2 rules | 734 | 6 |
| `Eval` 11 rules | 2098 | 15 |
| `Eval` 101 rules | 14346 | 105 |
| `EnvReset` | 54 | 1 |

## Development

```bash
make test              # unit tests, ClickHouse tests skip themselves
make clickhouse-up
make test-integration  # includes the real ClickHouse round-trip
make bench lint
```
