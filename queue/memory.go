package queue

import (
	"container/heap"
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/duxweb/runa/core"
)

// MemoryDriver creates an in-process queue driver.
func MemoryDriver() Driver {
	return &memoryDriver{
		pending:      make(map[string]map[string]*pendingEntry),
		pendingHeaps: make(map[string]*pendingHeap),
		reserved:     make(map[string]map[string]*JobMessage),
		failed:       make(map[string]map[string]*JobMessage),
		unique:       make(map[string]uniqueLock),
		instances:    make(map[string]WorkerInstance),
	}
}

type uniqueLock struct {
	id       string
	expireAt time.Time
}

type pendingEntry struct {
	msg   *JobMessage
	index int
}

type pendingHeap []*pendingEntry

func (h pendingHeap) Len() int { return len(h) }

func (h pendingHeap) Less(i, j int) bool {
	a, b := h[i].msg, h[j].msg
	if a.RunAt.Equal(b.RunAt) {
		if a.CreatedAt.Equal(b.CreatedAt) {
			return a.ID < b.ID
		}
		return a.CreatedAt.Before(b.CreatedAt)
	}
	return a.RunAt.Before(b.RunAt)
}

func (h pendingHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].index = i
	h[j].index = j
}

func (h *pendingHeap) Push(x any) {
	entry := x.(*pendingEntry)
	entry.index = len(*h)
	*h = append(*h, entry)
}

func (h *pendingHeap) Pop() any {
	old := *h
	n := len(old)
	entry := old[n-1]
	old[n-1] = nil
	entry.index = -1
	*h = old[:n-1]
	return entry
}

type memoryDriver struct {
	mu           sync.Mutex
	pending      map[string]map[string]*pendingEntry
	pendingHeaps map[string]*pendingHeap
	reserved     map[string]map[string]*JobMessage
	failed       map[string]map[string]*JobMessage
	unique       map[string]uniqueLock
	instances    map[string]WorkerInstance
	closed       bool
}

func (driver *memoryDriver) Name() string { return "memory" }

func (driver *memoryDriver) Push(ctx context.Context, queueName string, job *JobMessage) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if queueName == "" {
		return "", fmt.Errorf("queue name is required")
	}
	if job == nil {
		return "", fmt.Errorf("job is required")
	}
	driver.mu.Lock()
	defer driver.mu.Unlock()
	if driver.closed {
		return "", fmt.Errorf("memory queue is closed")
	}
	now := core.Now()
	key := uniqueKey(queueName, job.Name, job.Unique)
	if key != "" {
		if lock, ok := driver.unique[key]; ok {
			if lock.expireAt.IsZero() || lock.expireAt.After(now) {
				return lock.id, nil
			}
			delete(driver.unique, key)
		}
	}
	item := cloneMessage(job)
	item.Queue = queueName
	item.UniqueStrategy = normalizeUniqueStrategy(item.Unique, item.UniqueStrategy)
	if item.ID == "" {
		suffix, err := randomHex(8)
		if err != nil {
			return "", err
		}
		item.ID = fmt.Sprintf("mem-%d-%s", now.UnixNano(), suffix)
	}
	if item.CreatedAt.IsZero() {
		item.CreatedAt = now
	}
	if item.RunAt.IsZero() {
		item.RunAt = now
	}
	item.UpdatedAt = now
	driver.enqueuePendingLocked(queueName, item)
	if key != "" {
		driver.unique[key] = uniqueLock{id: item.ID, expireAt: uniqueExpireAt(now, item.UniqueTTL)}
	}
	return item.ID, nil
}

func (driver *memoryDriver) Reserve(ctx context.Context, queueName string, limit int, lease time.Duration) ([]*JobMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 1
	}
	if lease <= 0 {
		lease = DefaultLease
	}
	driver.mu.Lock()
	defer driver.mu.Unlock()
	if driver.closed {
		return nil, fmt.Errorf("memory queue is closed")
	}
	now := core.Now()
	driver.requeueExpiredLocked(queueName, now)
	h := driver.pendingHeaps[queueName]
	if h == nil || len(*h) == 0 {
		return nil, nil
	}
	pendingBucket := driver.pending[queueName]
	results := make([]*JobMessage, 0, min(limit, len(*h)))
	for len(*h) > 0 && len(results) < limit {
		top := (*h)[0]
		if top.msg.RunAt.After(now) {
			break
		}
		entry := heap.Pop(h).(*pendingEntry)
		item := entry.msg
		delete(pendingBucket, item.ID)
		item.Attempt++
		item.ReservedUntil = now.Add(lease)
		item.UpdatedAt = now
		driver.bucket(driver.reserved, queueName)[item.ID] = item
		driver.deleteUniqueUntilStartLocked(item)
		results = append(results, cloneMessage(item))
	}
	return results, nil
}

func (driver *memoryDriver) Ack(ctx context.Context, queueName string, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	driver.mu.Lock()
	defer driver.mu.Unlock()
	item := driver.reserved[queueName][id]
	if item == nil {
		return fmt.Errorf("job %s is not reserved", id)
	}
	delete(driver.reserved[queueName], id)
	driver.deleteUniqueLocked(item)
	return nil
}

func (driver *memoryDriver) Release(ctx context.Context, queueName string, id string, delay time.Duration, reason string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	driver.mu.Lock()
	defer driver.mu.Unlock()
	item := driver.reserved[queueName][id]
	if item == nil {
		return fmt.Errorf("job %s is not reserved", id)
	}
	delete(driver.reserved[queueName], id)
	now := core.Now()
	item.RunAt = now.Add(delay)
	item.ReservedUntil = time.Time{}
	item.LastError = reason
	item.UpdatedAt = now
	driver.enqueuePendingLocked(queueName, item)
	return nil
}

func (driver *memoryDriver) Fail(ctx context.Context, queueName string, id string, reason string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	driver.mu.Lock()
	defer driver.mu.Unlock()
	item := driver.reserved[queueName][id]
	if item == nil {
		return fmt.Errorf("job %s is not reserved", id)
	}
	delete(driver.reserved[queueName], id)
	now := core.Now()
	item.ReservedUntil = time.Time{}
	item.LastError = reason
	item.UpdatedAt = now
	driver.bucket(driver.failed, queueName)[id] = item
	driver.deleteUniqueUntilDoneLocked(item)
	return nil
}

func (driver *memoryDriver) Renew(ctx context.Context, queueName string, id string, lease time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if lease <= 0 {
		lease = DefaultLease
	}
	driver.mu.Lock()
	defer driver.mu.Unlock()
	item := driver.reserved[queueName][id]
	if item == nil {
		return nil
	}
	now := core.Now()
	item.ReservedUntil = now.Add(lease)
	item.UpdatedAt = now
	return nil
}

func (driver *memoryDriver) Delete(ctx context.Context, queueName string, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	driver.mu.Lock()
	defer driver.mu.Unlock()
	if entry := driver.pending[queueName][id]; entry != nil {
		delete(driver.pending[queueName], id)
		if h := driver.pendingHeaps[queueName]; h != nil && entry.index >= 0 && entry.index < len(*h) {
			heap.Remove(h, entry.index)
		}
		driver.deleteUniqueLocked(entry.msg)
		return nil
	}
	for _, store := range []map[string]map[string]*JobMessage{driver.reserved, driver.failed} {
		if item := store[queueName][id]; item != nil {
			delete(store[queueName], id)
			driver.deleteUniqueLocked(item)
			return nil
		}
	}
	return fmt.Errorf("job %s is not found", id)
}

func (driver *memoryDriver) Purge(ctx context.Context, queueName string, state JobState, olderThan time.Time) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if state != StateFailed {
		return 0, nil
	}
	driver.mu.Lock()
	defer driver.mu.Unlock()
	var count int64
	for id, item := range driver.failed[queueName] {
		if item.UpdatedAt.IsZero() || !item.UpdatedAt.Before(olderThan) {
			continue
		}
		delete(driver.failed[queueName], id)
		driver.deleteUniqueLocked(item)
		count++
	}
	return count, nil
}

func (driver *memoryDriver) Count(ctx context.Context, queueName string, state JobState) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	driver.mu.Lock()
	defer driver.mu.Unlock()
	now := core.Now()
	switch state {
	case StatePending:
		return int64(countPendingEntries(driver.pending[queueName], func(item *JobMessage) bool { return !item.RunAt.After(now) })), nil
	case StateDelayed:
		return int64(countPendingEntries(driver.pending[queueName], func(item *JobMessage) bool { return item.RunAt.After(now) })), nil
	case StateReserved:
		return int64(len(driver.reserved[queueName])), nil
	case StateFailed:
		return int64(len(driver.failed[queueName])), nil
	default:
		return 0, nil
	}
}

func (driver *memoryDriver) List(ctx context.Context, queueName string, query JobQuery) ([]*JobMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	driver.mu.Lock()
	defer driver.mu.Unlock()
	now := core.Now()
	var items []*JobMessage
	switch query.State {
	case StateDelayed:
		source := driver.pending[queueName]
		items = make([]*JobMessage, 0, len(source))
		for _, entry := range source {
			if entry.msg.RunAt.After(now) {
				items = append(items, cloneMessage(entry.msg))
			}
		}
	case StateReserved:
		source := driver.reserved[queueName]
		items = make([]*JobMessage, 0, len(source))
		for _, item := range source {
			items = append(items, cloneMessage(item))
		}
	case StateFailed:
		source := driver.failed[queueName]
		items = make([]*JobMessage, 0, len(source))
		for _, item := range source {
			items = append(items, cloneMessage(item))
		}
	default:
		source := driver.pending[queueName]
		items = make([]*JobMessage, 0, len(source))
		for _, entry := range source {
			if !entry.msg.RunAt.After(now) {
				items = append(items, cloneMessage(entry.msg))
			}
		}
	}
	sortMessages(items)
	return paginateMessages(items, query.Page, query.Limit), nil
}

func (driver *memoryDriver) Close(context.Context) error {
	driver.mu.Lock()
	defer driver.mu.Unlock()
	driver.closed = true
	return nil
}

func (driver *memoryDriver) Register(ctx context.Context, worker WorkerInstance) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	driver.mu.Lock()
	defer driver.mu.Unlock()
	now := core.Now()
	if worker.StartedAt.IsZero() {
		worker.StartedAt = now
	}
	worker.HeartbeatAt = now
	worker.Status = "running"
	driver.instances[worker.ID] = worker
	return nil
}

func (driver *memoryDriver) Heartbeat(ctx context.Context, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	driver.mu.Lock()
	defer driver.mu.Unlock()
	instance := driver.instances[id]
	if instance.ID == "" {
		return fmt.Errorf("worker instance %s is not registered", id)
	}
	instance.HeartbeatAt = core.Now()
	instance.Status = "running"
	driver.instances[id] = instance
	return nil
}

func (driver *memoryDriver) Unregister(ctx context.Context, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	driver.mu.Lock()
	defer driver.mu.Unlock()
	delete(driver.instances, id)
	return nil
}

func (driver *memoryDriver) Instances(ctx context.Context, worker string) ([]WorkerInstance, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	driver.mu.Lock()
	defer driver.mu.Unlock()
	now := core.Now()
	items := make([]WorkerInstance, 0)
	for _, instance := range driver.instances {
		if worker != "" && instance.Worker != worker {
			continue
		}
		if now.Sub(instance.HeartbeatAt) > 3*DefaultLease {
			continue
		}
		items = append(items, instance)
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	return items, nil
}

func (driver *memoryDriver) bucket(store map[string]map[string]*JobMessage, queueName string) map[string]*JobMessage {
	if store[queueName] == nil {
		store[queueName] = make(map[string]*JobMessage)
	}
	return store[queueName]
}

func (driver *memoryDriver) enqueuePendingLocked(queueName string, item *JobMessage) {
	bucket := driver.pending[queueName]
	if bucket == nil {
		bucket = make(map[string]*pendingEntry)
		driver.pending[queueName] = bucket
	}
	h := driver.pendingHeaps[queueName]
	if h == nil {
		h = &pendingHeap{}
		driver.pendingHeaps[queueName] = h
	}
	if existing := bucket[item.ID]; existing != nil {
		existing.msg = item
		if existing.index >= 0 && existing.index < len(*h) {
			heap.Fix(h, existing.index)
		}
		return
	}
	entry := &pendingEntry{msg: item, index: -1}
	bucket[item.ID] = entry
	heap.Push(h, entry)
}

func (driver *memoryDriver) requeueExpiredLocked(queueName string, now time.Time) {
	for id, item := range driver.reserved[queueName] {
		if item.ReservedUntil.IsZero() || item.ReservedUntil.After(now) {
			continue
		}
		delete(driver.reserved[queueName], id)
		item.ReservedUntil = time.Time{}
		item.RunAt = now
		item.UpdatedAt = now
		driver.enqueuePendingLocked(queueName, item)
	}
}

func (driver *memoryDriver) deleteUniqueLocked(item *JobMessage) {
	key := uniqueKey(item.Queue, item.Name, item.Unique)
	if key == "" {
		return
	}
	lock, ok := driver.unique[key]
	if ok && lock.id == item.ID {
		delete(driver.unique, key)
	}
}

func (driver *memoryDriver) deleteUniqueUntilStartLocked(item *JobMessage) {
	if item.UniqueStrategy == string(UniqueStrategyUntilStart) {
		driver.deleteUniqueLocked(item)
	}
}

func (driver *memoryDriver) deleteUniqueUntilDoneLocked(item *JobMessage) {
	if item.UniqueStrategy == "" || item.UniqueStrategy == string(UniqueStrategyUntilDone) {
		driver.deleteUniqueLocked(item)
	}
}

func uniqueExpireAt(now time.Time, ttl time.Duration) time.Time {
	if ttl <= 0 {
		return time.Time{}
	}
	return now.Add(ttl)
}

func uniqueKey(queueName string, jobName string, value string) string {
	if value == "" {
		return ""
	}
	return queueName + "\x00" + jobName + "\x00" + value
}

func cloneMessage(input *JobMessage) *JobMessage {
	if input == nil {
		return nil
	}
	output := *input
	output.Payload = append([]byte(nil), input.Payload...)
	output.Meta = core.CloneMap(input.Meta)
	return &output
}

func sortMessages(items []*JobMessage) {
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].RunAt.Equal(items[j].RunAt) {
			if items[i].CreatedAt.Equal(items[j].CreatedAt) {
				return items[i].ID < items[j].ID
			}
			return items[i].CreatedAt.Before(items[j].CreatedAt)
		}
		return items[i].RunAt.Before(items[j].RunAt)
	})
}

func countPendingEntries(items map[string]*pendingEntry, fn func(*JobMessage) bool) int {
	count := 0
	for _, entry := range items {
		if fn == nil || fn(entry.msg) {
			count++
		}
	}
	return count
}

func paginateMessages(items []*JobMessage, page int, limit int) []*JobMessage {
	if limit <= 0 {
		return items
	}
	if page <= 0 {
		page = 1
	}
	start := (page - 1) * limit
	if start >= len(items) {
		return nil
	}
	end := start + limit
	if end > len(items) {
		end = len(items)
	}
	return items[start:end]
}
