GO ?= go
CLICKHOUSE_DSN ?= clickhouse://default@127.0.0.1:9000/default

.PHONY: build test test-integration bench lint vet fmt clickhouse-up clickhouse-down run

build:
	$(GO) build -trimpath -o bin/redirectd ./cmd/redirectd

test:
	$(GO) test -race ./...

# Requires a reachable ClickHouse (make clickhouse-up).
test-integration:
	CLICKHOUSE_DSN=$(CLICKHOUSE_DSN) $(GO) test -race ./...

bench:
	$(GO) test -run '^$$' -bench . -benchmem ./...

vet:
	$(GO) vet ./...

fmt:
	gofmt -l -w .

lint: vet
	gofmt -l . | tee /dev/stderr | (! read)

clickhouse-up:
	docker compose -f deploy/docker-compose.yml up -d clickhouse

clickhouse-down:
	docker compose -f deploy/docker-compose.yml down -v

run: build
	./bin/redirectd -rules rules.example.yaml
