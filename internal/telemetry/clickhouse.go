package telemetry

import (
	"context"
	"fmt"
	"log/slog"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

// ClickHouseConfig configures the batching ClickHouse sink.
type ClickHouseConfig struct {
	// DSN is a clickhouse-go DSN, e.g. clickhouse://user:pass@host:9000/db.
	DSN string `yaml:"dsn" json:"dsn"`
	// Table is the fully qualified destination table.
	Table string `yaml:"table" json:"table"`
	// Shards is the number of independent queue/writer pairs. Each shard owns
	// its own column buffers and connection, so writers never contend.
	Shards int `yaml:"shards" json:"shards"`
	// QueueSize is the per-shard queue depth. When a queue is full events are
	// dropped rather than slowing down the redirect path.
	QueueSize int `yaml:"queue_size" json:"queue_size"`
	// BatchSize is the number of rows a shard buffers before flushing.
	BatchSize int `yaml:"batch_size" json:"batch_size"`
	// FlushInterval bounds how long a partial batch waits.
	FlushInterval time.Duration `yaml:"flush_interval" json:"flush_interval"`
	// AutoMigrate creates the destination table at startup when missing.
	AutoMigrate bool `yaml:"auto_migrate" json:"auto_migrate"`
}

func (c *ClickHouseConfig) withDefaults() {
	if c.Table == "" {
		c.Table = "redirect_events"
	}
	if c.Shards <= 0 {
		c.Shards = 2
	}
	if c.QueueSize <= 0 {
		c.QueueSize = 65536
	}
	if c.BatchSize <= 0 {
		c.BatchSize = 8192
	}
	if c.FlushInterval <= 0 {
		c.FlushInterval = time.Second
	}
}

// Stats are cumulative counters describing sink health.
type Stats struct {
	Enqueued  uint64 `json:"enqueued"`
	Dropped   uint64 `json:"dropped"`
	Inserted  uint64 `json:"inserted"`
	Batches   uint64 `json:"batches"`
	Failures  uint64 `json:"failures"`
	QueueUsed int    `json:"queue_used"`
}

// ClickHouse is a Sink that batches events into columnar inserts.
type ClickHouse struct {
	conn   driver.Conn
	table  string
	cfg    ClickHouseConfig
	log    *slog.Logger
	queues []chan Event
	wg     sync.WaitGroup
	once   sync.Once

	rr       atomic.Uint64
	enqueued atomic.Uint64
	dropped  atomic.Uint64
	inserted atomic.Uint64
	batches  atomic.Uint64
	failures atomic.Uint64
}

// NewClickHouse connects to ClickHouse and starts the writer shards.
func NewClickHouse(ctx context.Context, cfg ClickHouseConfig, log *slog.Logger) (*ClickHouse, error) {
	cfg.withDefaults()
	opts, err := clickhouse.ParseDSN(cfg.DSN)
	if err != nil {
		return nil, fmt.Errorf("parsing clickhouse dsn: %w", err)
	}
	if opts.MaxOpenConns < cfg.Shards {
		opts.MaxOpenConns = cfg.Shards
	}
	opts.MaxIdleConns = opts.MaxOpenConns
	if opts.Compression == nil {
		opts.Compression = &clickhouse.Compression{Method: clickhouse.CompressionLZ4}
	}
	conn, err := clickhouse.Open(opts)
	if err != nil {
		return nil, fmt.Errorf("connecting to clickhouse: %w", err)
	}
	if err := conn.Ping(ctx); err != nil {
		conn.Close()
		return nil, fmt.Errorf("pinging clickhouse: %w", err)
	}
	if cfg.AutoMigrate {
		if err := conn.Exec(ctx, SchemaDDL(cfg.Table)); err != nil {
			conn.Close()
			return nil, fmt.Errorf("creating table %s: %w", cfg.Table, err)
		}
	}

	ch := &ClickHouse{conn: conn, table: cfg.Table, cfg: cfg, log: log}
	ch.queues = make([]chan Event, cfg.Shards)
	for i := range ch.queues {
		ch.queues[i] = make(chan Event, cfg.QueueSize)
		ch.wg.Add(1)
		go ch.run(ch.queues[i])
	}
	return ch, nil
}

// Record implements Sink. It never blocks: when the target shard queue is
// saturated the event is dropped and counted.
func (c *ClickHouse) Record(e *Event) {
	q := c.queues[int(c.rr.Add(1)%uint64(len(c.queues)))]
	select {
	case q <- *e:
		c.enqueued.Add(1)
	default:
		c.dropped.Add(1)
	}
}

// Close drains the queues and stops the writer shards.
func (c *ClickHouse) Close() error {
	c.once.Do(func() {
		for _, q := range c.queues {
			close(q)
		}
		c.wg.Wait()
		c.conn.Close()
	})
	return nil
}

// Stats returns a snapshot of the sink counters.
func (c *ClickHouse) Stats() Stats {
	used := 0
	for _, q := range c.queues {
		used += len(q)
	}
	return Stats{
		Enqueued:  c.enqueued.Load(),
		Dropped:   c.dropped.Load(),
		Inserted:  c.inserted.Load(),
		Batches:   c.batches.Load(),
		Failures:  c.failures.Load(),
		QueueUsed: used,
	}
}

func (c *ClickHouse) run(q <-chan Event) {
	defer c.wg.Done()
	cols := newColumns(c.cfg.BatchSize)
	ticker := time.NewTicker(c.cfg.FlushInterval)
	defer ticker.Stop()

	for {
		select {
		case e, ok := <-q:
			if !ok {
				c.flush(cols)
				return
			}
			cols.append(&e)
			if cols.rows() >= c.cfg.BatchSize {
				c.flush(cols)
			}
		case <-ticker.C:
			c.flush(cols)
		}
	}
}

func (c *ClickHouse) flush(cols *columns) {
	n := cols.rows()
	if n == 0 {
		return
	}
	defer cols.reset()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := c.send(ctx, cols); err != nil {
		c.failures.Add(1)
		c.dropped.Add(uint64(n))
		c.log.Error("clickhouse insert failed", "rows", n, "error", err)
		return
	}
	c.batches.Add(1)
	c.inserted.Add(uint64(n))
}

func (c *ClickHouse) send(ctx context.Context, cols *columns) error {
	batch, err := c.conn.PrepareBatch(ctx, "INSERT INTO "+c.table, driver.WithReleaseConnection())
	if err != nil {
		return fmt.Errorf("preparing batch: %w", err)
	}
	if err := cols.bind(batch); err != nil {
		batch.Abort()
		return err
	}
	if err := batch.Send(); err != nil {
		return fmt.Errorf("sending batch: %w", err)
	}
	return nil
}

// columns is a shard-local, reusable columnar buffer. Appending an event costs
// a slice append per column and the batch is handed to the driver column-wise,
// which avoids the per-row reflection path of batch.Append.
type columns struct {
	ts        []time.Time
	method    []string
	host      []string
	path      []string
	query     []string
	userAgent []string
	referer   []string
	clientIP  []netip.Addr
	country   []string
	region    []string
	city      []string
	asn       []uint32
	evaluated []uint16
	rule      []string
	ruleIndex []int32
	status    []uint16
	location  []string
	duration  []uint32
}

func newColumns(n int) *columns {
	return &columns{
		ts:        make([]time.Time, 0, n),
		method:    make([]string, 0, n),
		host:      make([]string, 0, n),
		path:      make([]string, 0, n),
		query:     make([]string, 0, n),
		userAgent: make([]string, 0, n),
		referer:   make([]string, 0, n),
		clientIP:  make([]netip.Addr, 0, n),
		country:   make([]string, 0, n),
		region:    make([]string, 0, n),
		city:      make([]string, 0, n),
		asn:       make([]uint32, 0, n),
		evaluated: make([]uint16, 0, n),
		rule:      make([]string, 0, n),
		ruleIndex: make([]int32, 0, n),
		status:    make([]uint16, 0, n),
		location:  make([]string, 0, n),
		duration:  make([]uint32, 0, n),
	}
}

func (c *columns) rows() int { return len(c.ts) }

func (c *columns) append(e *Event) {
	ip := e.ClientIP
	if !ip.IsValid() {
		ip = netip.IPv6Unspecified()
	}
	c.ts = append(c.ts, e.Timestamp)
	c.method = append(c.method, e.Method)
	c.host = append(c.host, e.Host)
	c.path = append(c.path, e.Path)
	c.query = append(c.query, e.Query)
	c.userAgent = append(c.userAgent, e.UserAgent)
	c.referer = append(c.referer, e.Referer)
	c.clientIP = append(c.clientIP, ip)
	c.country = append(c.country, e.Country)
	c.region = append(c.region, e.Region)
	c.city = append(c.city, e.City)
	c.asn = append(c.asn, e.ASN)
	c.evaluated = append(c.evaluated, e.RulesEvaluated)
	c.rule = append(c.rule, e.MatchedRule)
	c.ruleIndex = append(c.ruleIndex, e.MatchedIndex)
	c.status = append(c.status, e.Status)
	c.location = append(c.location, e.Location)
	c.duration = append(c.duration, e.DurationNS)
}

func (c *columns) reset() {
	c.ts = c.ts[:0]
	c.method = c.method[:0]
	c.host = c.host[:0]
	c.path = c.path[:0]
	c.query = c.query[:0]
	c.userAgent = c.userAgent[:0]
	c.referer = c.referer[:0]
	c.clientIP = c.clientIP[:0]
	c.country = c.country[:0]
	c.region = c.region[:0]
	c.city = c.city[:0]
	c.asn = c.asn[:0]
	c.evaluated = c.evaluated[:0]
	c.rule = c.rule[:0]
	c.ruleIndex = c.ruleIndex[:0]
	c.status = c.status[:0]
	c.location = c.location[:0]
	c.duration = c.duration[:0]
}

func (c *columns) bind(batch driver.Batch) error {
	values := []any{
		c.ts, c.method, c.host, c.path, c.query, c.userAgent, c.referer,
		c.clientIP, c.country, c.region, c.city, c.asn, c.evaluated,
		c.rule, c.ruleIndex, c.status, c.location, c.duration,
	}
	for i, v := range values {
		if err := batch.Column(i).Append(v); err != nil {
			return fmt.Errorf("appending column %d: %w", i, err)
		}
	}
	return nil
}

// SchemaDDL returns the CREATE TABLE statement for the events table.
func SchemaDDL(table string) string {
	return `CREATE TABLE IF NOT EXISTS ` + table + ` (
	ts              DateTime64(3, 'UTC') CODEC(Delta, ZSTD(1)),
	method          LowCardinality(String),
	host            LowCardinality(String),
	path            String CODEC(ZSTD(1)),
	query           String CODEC(ZSTD(1)),
	user_agent      String CODEC(ZSTD(1)),
	referer         String CODEC(ZSTD(1)),
	client_ip       IPv6,
	country         LowCardinality(String),
	region          LowCardinality(String),
	city            String CODEC(ZSTD(1)),
	asn             UInt32 CODEC(T64, ZSTD(1)),
	rules_evaluated UInt16 CODEC(T64, ZSTD(1)),
	matched_rule    LowCardinality(String),
	matched_index   Int32 CODEC(T64, ZSTD(1)),
	status          UInt16 CODEC(T64, ZSTD(1)),
	location        String CODEC(ZSTD(1)),
	duration_ns     UInt32 CODEC(T64, ZSTD(1))
)
ENGINE = MergeTree
PARTITION BY toYYYYMMDD(ts)
ORDER BY (host, matched_rule, ts)
TTL toDateTime(ts) + INTERVAL 90 DAY
SETTINGS index_granularity = 8192`
}
