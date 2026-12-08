package console

import (
	"sort"
	"sync"
	"time"

	"github.com/duxweb/runa/core"
	"github.com/duxweb/runa/database"
	"github.com/duxweb/runa/middleware/logger"
	runaprovider "github.com/duxweb/runa/provider"
	"github.com/duxweb/runa/route"
)

const defaultMonitorLimit = 500

// MonitorStore stores console metrics and logs.
type MonitorStore interface {
	RecordAccess(AccessLog)
	RecordQueue(QueueSample)
	RecordJob(JobLog)
	RecordMessage(MessageLog)
	RecordRPC(RPCLog)
	RecordWS(WSSample)
	RecordSQL(database.SQLLog)
	AccessLogs(limit int) []AccessLog
	ErrorLogs(limit int) []ErrorLog
	SlowLogs(limit int) []AccessLog
	RouteStats(limit int) []RouteStat
	TrafficSeries(window time.Duration, points int) []MetricPoint
	ErrorSeries(window time.Duration, points int) []MetricPoint
	LatencySeries(window time.Duration, points int) []MetricPoint
	StatusSeries(window time.Duration, points int) []MetricPoint
	QueuePressureSeries(window time.Duration, points int) []MetricPoint
	WorkerThroughputSeries(window time.Duration, points int) []MetricPoint
	JobFailureSeries(window time.Duration, points int) []MetricPoint
	JobLogs(limit int) []JobLog
	JobStats(limit int) []JobStat
	JobLatencySeries(window time.Duration, points int) []MetricPoint
	MessageLogs(limit int) []MessageLog
	MessageStats(limit int) []MessageStat
	MessagePublishSeries(window time.Duration, points int) []MetricPoint
	MessageConsumeSeries(window time.Duration, points int) []MetricPoint
	MessageErrorSeries(window time.Duration, points int) []MetricPoint
	RPCLogs(limit int) []RPCLog
	RPCStats(limit int) []RPCStat
	RPCSeries(window time.Duration, points int) []MetricPoint
	RPCErrorSeries(window time.Duration, points int) []MetricPoint
	RPCLatencySeries(window time.Duration, points int) []MetricPoint
	WSSamples(limit int) []WSSample
	WSMessageInSeries(window time.Duration, points int) []MetricPoint
	WSMessageOutSeries(window time.Duration, points int) []MetricPoint
	SQLLogs(limit int) []database.SQLLog
	SQLStats(limit int) []SQLStat
	SQLSeries(window time.Duration, points int) []MetricPoint
	SQLErrorSeries(window time.Duration, points int) []MetricPoint
	SQLLatencySeries(window time.Duration, points int) []MetricPoint
}

// AccessLog describes one HTTP request captured by the console monitor.
type AccessLog struct {
	Time      time.Time     `json:"time"`
	RequestID string        `json:"request_id"`
	Method    string        `json:"method"`
	Path      string        `json:"path"`
	Route     string        `json:"route"`
	Status    int           `json:"status"`
	IP        string        `json:"ip"`
	Latency   time.Duration `json:"latency"`
	Slow      bool          `json:"slow"`
	Error     string        `json:"error,omitempty"`
	Source    string        `json:"source,omitempty"`
}

// ErrorLog describes one failed request captured by the console monitor.
type ErrorLog struct {
	Time      time.Time     `json:"time"`
	RequestID string        `json:"request_id"`
	Method    string        `json:"method"`
	Path      string        `json:"path"`
	Route     string        `json:"route"`
	Status    int           `json:"status"`
	Latency   time.Duration `json:"latency"`
	Error     string        `json:"error"`
	Source    string        `json:"source,omitempty"`
}

// RouteStat aggregates HTTP request metrics by route.
type RouteStat struct {
	Method    string        `json:"method"`
	Route     string        `json:"route"`
	Path      string        `json:"path"`
	Count     int64         `json:"count"`
	Errors    int64         `json:"errors"`
	Min       time.Duration `json:"min"`
	Max       time.Duration `json:"max"`
	Avg       time.Duration `json:"avg"`
	LastSeen  time.Time     `json:"last_seen"`
	LastState int           `json:"last_status"`
}

// MetricPoint describes one chart point.
type MetricPoint struct {
	Label string  `json:"label"`
	Value float64 `json:"value"`
}

// QueueSample describes one queue/worker aggregate sample.
type QueueSample struct {
	Time      time.Time `json:"time"`
	Pending   int64     `json:"pending"`
	Reserved  int64     `json:"reserved"`
	Delayed   int64     `json:"delayed"`
	Failed    int64     `json:"failed"`
	Processed int64     `json:"processed"`
	Succeeded int64     `json:"succeeded"`
	Retried   int64     `json:"retried"`
	Workers   int       `json:"workers"`
	Instances int       `json:"instances"`
}

// JobLog describes one queue job execution.
type JobLog struct {
	Time    time.Time     `json:"time"`
	Queue   string        `json:"queue"`
	Job     string        `json:"job"`
	Attempt int           `json:"attempt"`
	Latency time.Duration `json:"latency"`
	Bytes   int           `json:"bytes"`
	Error   string        `json:"error,omitempty"`
}

// JobStat aggregates queue job execution metrics.
type JobStat struct {
	Queue    string        `json:"queue"`
	Job      string        `json:"job"`
	Count    int64         `json:"count"`
	Errors   int64         `json:"errors"`
	Avg      time.Duration `json:"avg"`
	Max      time.Duration `json:"max"`
	LastSeen time.Time     `json:"last_seen"`
}

type statAccumulator[S any] struct {
	stat  S
	total time.Duration
}

// MessageLog describes one message broker operation.
type MessageLog struct {
	Time     time.Time     `json:"time"`
	Broker   string        `json:"broker"`
	Topic    string        `json:"topic"`
	Consumer string        `json:"consumer,omitempty"`
	Action   string        `json:"action"`
	Latency  time.Duration `json:"latency"`
	Bytes    int           `json:"bytes"`
	Error    string        `json:"error,omitempty"`
}

// MessageStat aggregates message operations by broker/topic/action.
type MessageStat struct {
	Broker   string        `json:"broker"`
	Topic    string        `json:"topic"`
	Consumer string        `json:"consumer,omitempty"`
	Action   string        `json:"action"`
	Count    int64         `json:"count"`
	Errors   int64         `json:"errors"`
	Avg      time.Duration `json:"avg"`
	Max      time.Duration `json:"max"`
	LastSeen time.Time     `json:"last_seen"`
}

// RPCLog describes one JSON-RPC method call.
type RPCLog struct {
	Time      time.Time     `json:"time"`
	Transport string        `json:"transport"`
	Method    string        `json:"method"`
	Latency   time.Duration `json:"latency"`
	Error     string        `json:"error,omitempty"`
}

// RPCStat aggregates JSON-RPC method calls.
type RPCStat struct {
	Method   string        `json:"method"`
	Count    int64         `json:"count"`
	Errors   int64         `json:"errors"`
	Avg      time.Duration `json:"avg"`
	Max      time.Duration `json:"max"`
	LastSeen time.Time     `json:"last_seen"`
}

// WSSample describes one websocket hub aggregate sample.
type WSSample struct {
	Time        time.Time `json:"time"`
	Hub         string    `json:"hub"`
	Clients     int       `json:"clients"`
	Channels    int       `json:"channels"`
	MessagesIn  uint64    `json:"messages_in"`
	MessagesOut uint64    `json:"messages_out"`
	BytesIn     uint64    `json:"bytes_in"`
	BytesOut    uint64    `json:"bytes_out"`
}

// SQLStat aggregates SQL execution metrics.
type SQLStat struct {
	Database string        `json:"database"`
	Dialect  string        `json:"dialect"`
	Table    string        `json:"table"`
	Count    int64         `json:"count"`
	Errors   int64         `json:"errors"`
	Slow     int64         `json:"slow"`
	Avg      time.Duration `json:"avg"`
	Max      time.Duration `json:"max"`
	LastSeen time.Time     `json:"last_seen"`
}

type ringBuffer[T any] struct {
	items []T
	cap   int
	head  int
	count int
}

func newRingBuffer[T any](capacity int) ringBuffer[T] {
	if capacity <= 0 {
		capacity = defaultMonitorLimit
	}
	return ringBuffer[T]{cap: capacity}
}

func (r *ringBuffer[T]) push(item T) {
	if r.cap <= 0 {
		r.cap = defaultMonitorLimit
	}
	if len(r.items) < r.cap {
		r.items = append(r.items, item)
		r.count = len(r.items)
		return
	}
	r.items[r.head] = item
	r.head = (r.head + 1) % r.cap
	r.count = r.cap
}

func (r *ringBuffer[T]) snapshot() []T {
	if r.count == 0 {
		return nil
	}
	out := make([]T, r.count)
	if r.head == 0 {
		copy(out, r.items[:r.count])
		return out
	}
	first := copy(out, r.items[r.head:])
	copy(out[first:], r.items[:r.head])
	return out
}

func (r *ringBuffer[T]) recent(limit int, filter func(T) bool) []T {
	if r.count == 0 || limit <= 0 {
		return []T{}
	}
	out := make([]T, 0, min(limit, r.count))
	n := len(r.items)
	for i := 0; i < r.count && len(out) < limit; i++ {
		idx := (r.head + r.count - 1 - i) % n
		item := r.items[idx]
		if filter == nil || filter(item) {
			out = append(out, item)
		}
	}
	return out
}

// MemoryMonitorStore stores recent monitor data in memory.
type MemoryMonitorStore struct {
	mu      sync.RWMutex
	limit   int
	access  ringBuffer[AccessLog]
	queue   ringBuffer[QueueSample]
	job     ringBuffer[JobLog]
	message ringBuffer[MessageLog]
	rpc     ringBuffer[RPCLog]
	ws      ringBuffer[WSSample]
	sql     ringBuffer[database.SQLLog]
}

// NewMemoryMonitorStore creates an in-memory monitor store.
func NewMemoryMonitorStore(limit ...int) *MemoryMonitorStore {
	value := defaultMonitorLimit
	if len(limit) > 0 && limit[0] > 0 {
		value = limit[0]
	}
	return &MemoryMonitorStore{
		limit:   value,
		access:  newRingBuffer[AccessLog](value),
		queue:   newRingBuffer[QueueSample](value),
		job:     newRingBuffer[JobLog](value),
		message: newRingBuffer[MessageLog](value),
		rpc:     newRingBuffer[RPCLog](value),
		ws:      newRingBuffer[WSSample](value),
		sql:     newRingBuffer[database.SQLLog](value),
	}
}

func (store *MemoryMonitorStore) RecordAccess(item AccessLog) {
	recordItem(store, &store.access, item, func(v *AccessLog) *time.Time { return &v.Time })
}

func (store *MemoryMonitorStore) RecordQueue(item QueueSample) {
	recordItem(store, &store.queue, item, func(v *QueueSample) *time.Time { return &v.Time })
}

func (store *MemoryMonitorStore) RecordJob(item JobLog) {
	recordItem(store, &store.job, item, func(v *JobLog) *time.Time { return &v.Time })
}

func (store *MemoryMonitorStore) RecordMessage(item MessageLog) {
	recordItem(store, &store.message, item, func(v *MessageLog) *time.Time { return &v.Time })
}

func (store *MemoryMonitorStore) RecordRPC(item RPCLog) {
	recordItem(store, &store.rpc, item, func(v *RPCLog) *time.Time { return &v.Time })
}

func (store *MemoryMonitorStore) RecordWS(item WSSample) {
	recordItem(store, &store.ws, item, func(v *WSSample) *time.Time { return &v.Time })
}

func (store *MemoryMonitorStore) RecordSQL(item database.SQLLog) {
	recordItem(store, &store.sql, item, func(v *database.SQLLog) *time.Time { return &v.Time })
}

func (store *MemoryMonitorStore) AccessLogs(limit int) []AccessLog {
	return recentRecords(store, &store.access, limit, nil)
}

func (store *MemoryMonitorStore) ErrorLogs(limit int) []ErrorLog {
	access := recentRecords(store, &store.access, limit, isAccessError)
	items := make([]ErrorLog, 0, len(access))
	for _, item := range access {
		items = append(items, ErrorLog{
			Time:      item.Time,
			RequestID: item.RequestID,
			Method:    item.Method,
			Path:      item.Path,
			Route:     item.Route,
			Status:    item.Status,
			Latency:   item.Latency,
			Error:     item.Error,
			Source:    item.Source,
		})
	}
	return items
}

func (store *MemoryMonitorStore) SlowLogs(limit int) []AccessLog {
	return recentRecords(store, &store.access, limit, func(item AccessLog) bool { return item.Slow })
}

func (store *MemoryMonitorStore) RouteStats(limit int) []RouteStat {
	if store == nil {
		return nil
	}
	store.mu.RLock()
	items := store.access.snapshot()
	store.mu.RUnlock()
	return aggregateStats(
		items,
		limit,
		routeStatKey,
		func(item AccessLog) RouteStat {
			return RouteStat{
				Method: item.Method,
				Route:  routeStatRoute(item),
				Path:   item.Path,
				Min:    item.Latency,
				Max:    item.Latency,
			}
		},
		func(stat *RouteStat, item AccessLog) time.Duration {
			stat.Count++
			if isAccessError(item) {
				stat.Errors++
			}
			if item.Latency < stat.Min {
				stat.Min = item.Latency
			}
			if item.Latency > stat.Max {
				stat.Max = item.Latency
			}
			if item.Time.After(stat.LastSeen) {
				stat.LastSeen = item.Time
				stat.LastState = item.Status
			}
			return item.Latency
		},
		func(stat *RouteStat, total time.Duration) {
			if stat.Count > 0 {
				stat.Avg = total / time.Duration(stat.Count)
			}
		},
		func(a, b RouteStat) bool {
			if a.Count != b.Count {
				return a.Count > b.Count
			}
			if a.Errors != b.Errors {
				return a.Errors > b.Errors
			}
			if !a.LastSeen.Equal(b.LastSeen) {
				return a.LastSeen.After(b.LastSeen)
			}
			return a.Method+" "+a.Path < b.Method+" "+b.Path
		},
	)
}

func routeStatKey(item AccessLog) string {
	return item.Method + "\x00" + routeStatRoute(item) + "\x00" + item.Path
}

func routeStatRoute(item AccessLog) string {
	if item.Route != "" {
		return item.Route
	}
	return item.Path
}

func (store *MemoryMonitorStore) TrafficSeries(window time.Duration, points int) []MetricPoint {
	return countBucketSeries(store, &store.access, window, points, accessTime, nil)
}

func (store *MemoryMonitorStore) ErrorSeries(window time.Duration, points int) []MetricPoint {
	return countBucketSeries(store, &store.access, window, points, accessTime, isAccessError)
}

func (store *MemoryMonitorStore) LatencySeries(window time.Duration, points int) []MetricPoint {
	return avgBucketSeries(store, &store.access, window, points, accessTime, func(item AccessLog) float64 {
		return float64(item.Latency.Milliseconds())
	})
}

func (store *MemoryMonitorStore) StatusSeries(window time.Duration, points int) []MetricPoint {
	store.mu.RLock()
	items := store.access.snapshot()
	store.mu.RUnlock()
	counts := map[string]int{"2xx": 0, "3xx": 0, "4xx": 0, "5xx": 0}
	for _, item := range items {
		switch {
		case item.Status >= 500:
			counts["5xx"]++
		case item.Status >= 400:
			counts["4xx"]++
		case item.Status >= 300:
			counts["3xx"]++
		case item.Status >= 200:
			counts["2xx"]++
		}
	}
	return []MetricPoint{
		{Label: "2xx", Value: float64(counts["2xx"])},
		{Label: "3xx", Value: float64(counts["3xx"])},
		{Label: "4xx", Value: float64(counts["4xx"])},
		{Label: "5xx", Value: float64(counts["5xx"])},
	}
}

func (store *MemoryMonitorStore) QueuePressureSeries(window time.Duration, points int) []MetricPoint {
	return avgBucketSeries(store, &store.queue, window, points, queueTime, func(item QueueSample) float64 {
		return float64(item.Pending + item.Reserved + item.Delayed)
	})
}

func (store *MemoryMonitorStore) WorkerThroughputSeries(window time.Duration, points int) []MetricPoint {
	return deltaBucketSeries(store, &store.queue, window, points, queueTime, nil, func(item QueueSample) float64 {
		return float64(item.Processed)
	})
}

func (store *MemoryMonitorStore) JobFailureSeries(window time.Duration, points int) []MetricPoint {
	return deltaBucketSeries(store, &store.queue, window, points, queueTime, nil, func(item QueueSample) float64 {
		return float64(item.Failed)
	})
}

func (store *MemoryMonitorStore) JobLogs(limit int) []JobLog {
	return recentRecords(store, &store.job, limit, nil)
}

func (store *MemoryMonitorStore) JobStats(limit int) []JobStat {
	items := filterByWindow(store, &store.job, 24*time.Hour, jobTime)
	return aggregateStats(
		items,
		limit,
		func(item JobLog) string { return item.Queue + "\x00" + item.Job },
		func(item JobLog) JobStat { return JobStat{Queue: item.Queue, Job: item.Job} },
		func(stat *JobStat, item JobLog) time.Duration {
			stat.Count++
			if item.Error != "" {
				stat.Errors++
			}
			if item.Latency > stat.Max {
				stat.Max = item.Latency
			}
			if item.Time.After(stat.LastSeen) {
				stat.LastSeen = item.Time
			}
			return item.Latency
		},
		func(stat *JobStat, total time.Duration) {
			if stat.Count > 0 {
				stat.Avg = total / time.Duration(stat.Count)
			}
		},
		func(a, b JobStat) bool {
			if a.Count != b.Count {
				return a.Count > b.Count
			}
			return a.Queue+a.Job < b.Queue+b.Job
		},
	)
}

func (store *MemoryMonitorStore) JobLatencySeries(window time.Duration, points int) []MetricPoint {
	return avgBucketSeries(store, &store.job, window, points, jobTime, func(item JobLog) float64 {
		return float64(item.Latency.Milliseconds())
	})
}

func (store *MemoryMonitorStore) MessageLogs(limit int) []MessageLog {
	return recentRecords(store, &store.message, limit, nil)
}

func (store *MemoryMonitorStore) MessageStats(limit int) []MessageStat {
	items := filterByWindow(store, &store.message, 24*time.Hour, messageTime)
	return aggregateStats(
		items,
		limit,
		func(item MessageLog) string {
			return item.Broker + "\x00" + item.Topic + "\x00" + item.Consumer + "\x00" + item.Action
		},
		func(item MessageLog) MessageStat {
			return MessageStat{Broker: item.Broker, Topic: item.Topic, Consumer: item.Consumer, Action: item.Action}
		},
		func(stat *MessageStat, item MessageLog) time.Duration {
			stat.Count++
			if item.Error != "" {
				stat.Errors++
			}
			if item.Latency > stat.Max {
				stat.Max = item.Latency
			}
			if item.Time.After(stat.LastSeen) {
				stat.LastSeen = item.Time
			}
			return item.Latency
		},
		func(stat *MessageStat, total time.Duration) {
			if stat.Count > 0 {
				stat.Avg = total / time.Duration(stat.Count)
			}
		},
		func(a, b MessageStat) bool {
			if a.Count != b.Count {
				return a.Count > b.Count
			}
			return a.Broker+a.Topic+a.Action < b.Broker+b.Topic+b.Action
		},
	)
}

func (store *MemoryMonitorStore) MessagePublishSeries(window time.Duration, points int) []MetricPoint {
	return countBucketSeries(store, &store.message, window, points, messageTime, func(item MessageLog) bool { return item.Action == "publish" })
}

func (store *MemoryMonitorStore) MessageConsumeSeries(window time.Duration, points int) []MetricPoint {
	return countBucketSeries(store, &store.message, window, points, messageTime, func(item MessageLog) bool { return item.Action == "consume" })
}

func (store *MemoryMonitorStore) MessageErrorSeries(window time.Duration, points int) []MetricPoint {
	return countBucketSeries(store, &store.message, window, points, messageTime, func(item MessageLog) bool { return item.Error != "" })
}

func (store *MemoryMonitorStore) RPCLogs(limit int) []RPCLog {
	return recentRecords(store, &store.rpc, limit, nil)
}

func (store *MemoryMonitorStore) RPCStats(limit int) []RPCStat {
	items := filterByWindow(store, &store.rpc, 24*time.Hour, rpcTime)
	return aggregateStats(
		items,
		limit,
		func(item RPCLog) string { return item.Method },
		func(item RPCLog) RPCStat { return RPCStat{Method: item.Method} },
		func(stat *RPCStat, item RPCLog) time.Duration {
			stat.Count++
			if item.Error != "" {
				stat.Errors++
			}
			if item.Latency > stat.Max {
				stat.Max = item.Latency
			}
			if item.Time.After(stat.LastSeen) {
				stat.LastSeen = item.Time
			}
			return item.Latency
		},
		func(stat *RPCStat, total time.Duration) {
			if stat.Count > 0 {
				stat.Avg = total / time.Duration(stat.Count)
			}
		},
		func(a, b RPCStat) bool {
			if a.Count != b.Count {
				return a.Count > b.Count
			}
			return a.Method < b.Method
		},
	)
}

func (store *MemoryMonitorStore) RPCSeries(window time.Duration, points int) []MetricPoint {
	return countBucketSeries(store, &store.rpc, window, points, rpcTime, nil)
}

func (store *MemoryMonitorStore) RPCErrorSeries(window time.Duration, points int) []MetricPoint {
	return countBucketSeries(store, &store.rpc, window, points, rpcTime, func(item RPCLog) bool { return item.Error != "" })
}

func (store *MemoryMonitorStore) RPCLatencySeries(window time.Duration, points int) []MetricPoint {
	return avgBucketSeries(store, &store.rpc, window, points, rpcTime, func(item RPCLog) float64 {
		return float64(item.Latency.Milliseconds())
	})
}

func (store *MemoryMonitorStore) WSSamples(limit int) []WSSample {
	return recentRecords(store, &store.ws, limit, nil)
}

func (store *MemoryMonitorStore) WSMessageInSeries(window time.Duration, points int) []MetricPoint {
	return deltaBucketSeries(store, &store.ws, window, points, wsTime, wsHub, func(item WSSample) float64 {
		return float64(item.MessagesIn)
	})
}

func (store *MemoryMonitorStore) WSMessageOutSeries(window time.Duration, points int) []MetricPoint {
	return deltaBucketSeries(store, &store.ws, window, points, wsTime, wsHub, func(item WSSample) float64 {
		return float64(item.MessagesOut)
	})
}

func (store *MemoryMonitorStore) SQLLogs(limit int) []database.SQLLog {
	return recentRecords(store, &store.sql, limit, nil)
}

func (store *MemoryMonitorStore) SQLStats(limit int) []SQLStat {
	items := filterByWindow(store, &store.sql, 24*time.Hour, sqlTime)
	return aggregateStats(
		items,
		limit,
		func(item database.SQLLog) string { return item.Database + "\x00" + item.Dialect + "\x00" + item.Table },
		func(item database.SQLLog) SQLStat {
			return SQLStat{Database: item.Database, Dialect: item.Dialect, Table: item.Table}
		},
		func(stat *SQLStat, item database.SQLLog) time.Duration {
			stat.Count++
			if item.Error != "" {
				stat.Errors++
			}
			if item.Slow {
				stat.Slow++
			}
			if item.Latency > stat.Max {
				stat.Max = item.Latency
			}
			if item.Time.After(stat.LastSeen) {
				stat.LastSeen = item.Time
			}
			return item.Latency
		},
		func(stat *SQLStat, total time.Duration) {
			if stat.Count > 0 {
				stat.Avg = total / time.Duration(stat.Count)
			}
		},
		func(a, b SQLStat) bool {
			if a.Count != b.Count {
				return a.Count > b.Count
			}
			return a.Database+a.Table < b.Database+b.Table
		},
	)
}

func (store *MemoryMonitorStore) SQLSeries(window time.Duration, points int) []MetricPoint {
	return countBucketSeries(store, &store.sql, window, points, sqlTime, nil)
}

func (store *MemoryMonitorStore) SQLErrorSeries(window time.Duration, points int) []MetricPoint {
	return countBucketSeries(store, &store.sql, window, points, sqlTime, func(item database.SQLLog) bool { return item.Error != "" })
}

func (store *MemoryMonitorStore) SQLLatencySeries(window time.Duration, points int) []MetricPoint {
	return avgBucketSeries(store, &store.sql, window, points, sqlTime, func(item database.SQLLog) float64 {
		return float64(item.Latency.Milliseconds())
	})
}

func accessTime(item AccessLog) time.Time        { return item.Time }
func queueTime(item QueueSample) time.Time       { return item.Time }
func jobTime(item JobLog) time.Time              { return item.Time }
func messageTime(item MessageLog) time.Time      { return item.Time }
func rpcTime(item RPCLog) time.Time              { return item.Time }
func wsTime(item WSSample) time.Time             { return item.Time }
func sqlTime(item database.SQLLog) time.Time     { return item.Time }
func wsHub(item WSSample) string                 { return item.Hub }
func isAccessError(item AccessLog) bool          { return item.Status >= 500 || item.Error != "" }

func recordItem[T any](store *MemoryMonitorStore, buf *ringBuffer[T], item T, timePtr func(*T) *time.Time) {
	if store == nil {
		return
	}
	if ts := timePtr(&item); ts.IsZero() {
		*ts = core.Now()
	}
	store.mu.Lock()
	buf.push(item)
	store.mu.Unlock()
}

func recentRecords[T any](store *MemoryMonitorStore, buf *ringBuffer[T], limit int, filter func(T) bool) []T {
	if store == nil {
		return nil
	}
	if limit <= 0 {
		limit = 50
	}
	store.mu.RLock()
	out := buf.recent(limit, filter)
	store.mu.RUnlock()
	return out
}

func filterByWindow[T any](store *MemoryMonitorStore, buf *ringBuffer[T], window time.Duration, timeOf func(T) time.Time) []T {
	if store == nil {
		return nil
	}
	if window <= 0 {
		window = time.Hour
	}
	cutoff := core.Now().Add(-window)
	store.mu.RLock()
	items := buf.snapshot()
	store.mu.RUnlock()
	index := sort.Search(len(items), func(i int) bool { return !timeOf(items[i]).Before(cutoff) })
	return items[index:]
}

func aggregateStats[T, S any](
	items []T,
	limit int,
	keyFn func(T) string,
	initFn func(T) S,
	updateFn func(*S, T) time.Duration,
	finalizeFn func(*S, time.Duration),
	lessFn func(a, b S) bool,
) []S {
	if limit <= 0 {
		limit = 100
	}
	stats := make(map[string]*statAccumulator[S])
	for _, item := range items {
		key := keyFn(item)
		current := stats[key]
		if current == nil {
			current = &statAccumulator[S]{stat: initFn(item)}
			stats[key] = current
		}
		current.total += updateFn(&current.stat, item)
	}
	out := make([]S, 0, len(stats))
	for _, entry := range stats {
		finalizeFn(&entry.stat, entry.total)
		out = append(out, entry.stat)
	}
	sort.Slice(out, func(i, j int) bool { return lessFn(out[i], out[j]) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func countBucketSeries[T any](store *MemoryMonitorStore, buf *ringBuffer[T], window time.Duration, points int, timeOf func(T) time.Time, filter func(T) bool) []MetricPoint {
	items := filterByWindow(store, buf, window, timeOf)
	buckets := timeBuckets(window, points)
	for _, item := range items {
		if filter != nil && !filter(item) {
			continue
		}
		index := bucketIndex(timeOf(item), window, points)
		if index >= 0 && index < len(buckets) {
			buckets[index].Value++
		}
	}
	return buckets
}

func avgBucketSeries[T any](store *MemoryMonitorStore, buf *ringBuffer[T], window time.Duration, points int, timeOf func(T) time.Time, value func(T) float64) []MetricPoint {
	items := filterByWindow(store, buf, window, timeOf)
	buckets := timeBuckets(window, points)
	counts := make([]float64, len(buckets))
	for _, item := range items {
		index := bucketIndex(timeOf(item), window, points)
		if index >= 0 && index < len(buckets) {
			buckets[index].Value += value(item)
			counts[index]++
		}
	}
	for index := range buckets {
		if counts[index] > 0 {
			buckets[index].Value /= counts[index]
		}
	}
	return buckets
}

func deltaBucketSeries[T any](store *MemoryMonitorStore, buf *ringBuffer[T], window time.Duration, points int, timeOf func(T) time.Time, groupKey func(T) string, value func(T) float64) []MetricPoint {
	items := filterByWindow(store, buf, window, timeOf)
	buckets := timeBuckets(window, points)
	if len(items) < 2 {
		return buckets
	}
	if groupKey == nil {
		for index := 1; index < len(items); index++ {
			delta := value(items[index]) - value(items[index-1])
			if delta < 0 {
				delta = 0
			}
			bucket := bucketIndex(timeOf(items[index]), window, points)
			if bucket >= 0 && bucket < len(buckets) {
				buckets[bucket].Value += delta
			}
		}
		return buckets
	}
	lastByKey := map[string]T{}
	for _, item := range items {
		key := groupKey(item)
		last, ok := lastByKey[key]
		lastByKey[key] = item
		if !ok {
			continue
		}
		delta := value(item) - value(last)
		if delta < 0 {
			delta = 0
		}
		bucket := bucketIndex(timeOf(item), window, points)
		if bucket >= 0 && bucket < len(buckets) {
			buckets[bucket].Value += delta
		}
	}
	return buckets
}

func timeBuckets(window time.Duration, points int) []MetricPoint {
	if points <= 0 {
		points = 12
	}
	if window <= 0 {
		window = time.Hour
	}
	step := window / time.Duration(points)
	if step <= 0 {
		step = time.Minute
	}
	start := core.Now().Add(-window).Truncate(step)
	items := make([]MetricPoint, points)
	for i := range items {
		items[i] = MetricPoint{Label: start.Add(time.Duration(i) * step).Format("15:04"), Value: 0}
	}
	return items
}

func bucketIndex(value time.Time, window time.Duration, points int) int {
	if points <= 0 {
		points = 12
	}
	if window <= 0 {
		window = time.Hour
	}
	start := core.Now().Add(-window)
	if value.Before(start) {
		return -1
	}
	step := window / time.Duration(points)
	if step <= 0 {
		step = time.Minute
	}
	return int(value.Sub(start) / step)
}

// MonitorStoreOf returns the app-scoped monitor store.
func MonitorStoreOf(app AppContext) MonitorStore {
	store, err := runaprovider.Invoke[MonitorStore](app)
	if err == nil && store != nil {
		return store
	}
	return NewMemoryMonitorStore()
}

// MonitorStoreProvider registers a custom monitor store.
func MonitorStoreProvider(store MonitorStore) runaprovider.Provider {
	return monitorStoreProvider{store: store}
}

type monitorStoreProvider struct {
	runaprovider.Base
	store MonitorStore
}

func (provider monitorStoreProvider) Name() string { return "console.monitor" }
func (item monitorStoreProvider) Register(ctx runaprovider.Context) error {
	if item.store == nil {
		return nil
	}
	app := AppContext(ctx)
	provideMonitorStore(app, item.store)
	provideSQLRecorder(app, item.store)
	return nil
}

func monitorMiddleware(store MonitorStore, slow time.Duration) route.Middleware {
	return func(next route.Handler) route.Handler {
		return func(ctx *route.Context) error {
			start := time.Now()
			writer := ctx.Response()
			recorder := route.NewStatusRecorder(ctx.Response())
			ctx.SetResponse(recorder)
			defer ctx.SetResponse(writer)
			err := next(ctx)
			status := recorder.Status()
			if err != nil && !recorder.Written() {
				status = route.ErrorStatus(err)
			}
			latency := time.Since(start)
			item := AccessLog{
				Time:      core.Now(),
				RequestID: ctx.RequestID(),
				Method:    ctx.Request().Method,
				Path:      ctx.Request().URL.Path,
				Status:    status,
				IP:        ctx.IP(),
				Latency:   latency,
				Slow:      slow > 0 && latency >= slow,
			}
			if ctx.Route() != nil {
				item.Route = ctx.Route().RouteName
			}
			if err != nil {
				item.Error = err.Error()
				if source := errorSource(err); source != "" {
					item.Source = source
				}
			}
			if shouldRecordAccess(item) {
				store.RecordAccess(item)
			}
			return err
		}
	}
}

func shouldRecordAccess(item AccessLog) bool {
	if logger.MatchPath(item.Path, "/favicon.ico") {
		return false
	}
	return true
}

func errorSource(err error) string {
	if err == nil {
		return ""
	}
	if withSource, ok := err.(interface{ Source() string }); ok {
		return withSource.Source()
	}
	return ""
}
