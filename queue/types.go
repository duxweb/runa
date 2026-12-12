package queue

import (
	"context"
	"fmt"
	"time"

	"github.com/duxweb/runa/core"
)

const (
	// InternalTaskJob is the reserved job name used by Runa task dispatch.
	InternalTaskJob = "runa.task"
	// InternalEventJob is the reserved job name used by Runa event dispatch.
	InternalEventJob = "runa.event"
	// All targets every queue worker where supported.
	All = "*"
)

// JobState describes a stored job state.
type JobState string

const (
	StatePending  JobState = "pending"
	StateDelayed  JobState = "delayed"
	StateReserved JobState = "reserved"
	StateFailed   JobState = "failed"
)

// UniqueStrategy controls when a unique job lock is released.
type UniqueStrategy string

const (
	// UniqueUntilDone keeps a unique lock until a job succeeds or reaches a terminal failure.
	UniqueStrategyUntilDone UniqueStrategy = "until-done"
	// UniqueUntilStart releases a unique lock when a worker reserves the job.
	UniqueStrategyUntilStart UniqueStrategy = "until-start"
)

// Job stores one typed job execution.
type Job[T any] struct {
	ID         string
	Queue      string
	Name       string
	Payload    T
	Meta       core.Map
	Attempt    int
	MaxAttempt int
	CreatedAt  time.Time
	RunAt      time.Time
	Timeout    time.Duration
}

// Handler executes a typed job.
type Handler[T any] func(ctx context.Context, job *Job[T]) error

// HandlerFunc executes one driver-level job message.
type HandlerFunc func(ctx context.Context, message *JobMessage) error

// Middleware wraps queue job execution.
type Middleware func(HandlerFunc) HandlerFunc

// PushHandlerFunc pushes one serialized job into a queue.
type PushHandlerFunc func(ctx context.Context, queue string, job *JobMessage) (string, error)

// PushMiddleware wraps queue job publishing.
type PushMiddleware func(PushHandlerFunc) PushHandlerFunc

// JobMessage is the driver-level serialized queue payload.
type JobMessage struct {
	ReservationToken string        `json:"-"`
	ID               string        `json:"id"`
	Queue            string        `json:"queue"`
	Name             string        `json:"name"`
	Payload          []byte        `json:"payload"`
	Meta             core.Map      `json:"meta"`
	Attempt          int           `json:"attempt"`
	MaxAttempt       int           `json:"max_attempt"`
	CreatedAt        time.Time     `json:"created_at"`
	RunAt            time.Time     `json:"run_at"`
	ReservedUntil    time.Time     `json:"reserved_until"`
	Timeout          time.Duration `json:"timeout"`
	RetryDelay       time.Duration `json:"retry_delay"`
	Unique           string        `json:"unique"`
	UniqueStrategy   string        `json:"unique_strategy"`
	UniqueTTL        time.Duration `json:"unique_ttl"`
	LastError        string        `json:"last_error"`
	UpdatedAt        time.Time     `json:"updated_at"`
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

// ForPush prepares a private copy for a queue driver. Existing IDs and
// scheduled delivery times survive retries. Reservation state never does.
func (job *JobMessage) ForPush(queueName, idPrefix string, now time.Time) (*JobMessage, error) {
	if job == nil {
		return nil, fmt.Errorf("job is required")
	}
	if queueName == "" {
		return nil, fmt.Errorf("queue name is required")
	}
	item := cloneMessage(job)
	item.Queue = queueName
	item.ReservationToken = ""
	item.ReservedUntil = time.Time{}
	item.UniqueStrategy = normalizeUniqueStrategy(item.Unique, item.UniqueStrategy)
	if item.ID == "" {
		suffix, err := randomHex(8)
		if err != nil {
			return nil, err
		}
		item.ID = fmt.Sprintf("%s-%d-%s", idPrefix, now.UnixNano(), suffix)
	}
	if item.CreatedAt.IsZero() {
		item.CreatedAt = now
	}
	if item.RunAt.IsZero() {
		item.RunAt = now
	}
	item.UpdatedAt = now
	return item, nil
}

// JobQuery filters driver job listing.
type JobQuery struct {
	State JobState
	Page  int
	Limit int
}

// Driver is the minimal queue storage and reliable-consumption contract.
type Driver interface {
	Name() string
	Push(ctx context.Context, queue string, job *JobMessage) (string, error)
	Reserve(ctx context.Context, queue string, limit int, lease time.Duration) ([]*JobMessage, error)
	Ack(ctx context.Context, queue string, id string) error
	Release(ctx context.Context, queue string, id string, delay time.Duration, reason string) error
	Fail(ctx context.Context, queue string, id string, reason string) error
	Renew(ctx context.Context, queue string, id string, lease time.Duration) error
	Delete(ctx context.Context, queue string, id string) error
	Purge(ctx context.Context, queue string, state JobState, olderThan time.Time) (int64, error)
	Count(ctx context.Context, queue string, state JobState) (int64, error)
	List(ctx context.Context, queue string, query JobQuery) ([]*JobMessage, error)
	Close(ctx context.Context) error
}

// WorkerState stores running worker instance heartbeats.
type WorkerState interface {
	Register(ctx context.Context, worker WorkerInstance) error
	Heartbeat(ctx context.Context, id string) error
	Unregister(ctx context.Context, id string) error
	Instances(ctx context.Context, worker string) ([]WorkerInstance, error)
}

// SweepLocker coordinates failed-job cleanup across distributed workers.
type SweepLocker interface {
	LockSweep(ctx context.Context, queue string, ttl time.Duration) (bool, error)
}

// QueueInfo describes one configured queue and its current driver state.
type QueueInfo struct {
	Name     string
	Driver   string
	Workers  []string
	Pending  int64
	Reserved int64
	Delayed  int64
	Failed   int64
	Meta     core.Map
}

// WorkerInfo describes one configured worker group.
type WorkerInfo struct {
	Name        string
	Queues      []string
	Concurrency int
	Instances   int
	Status      string
	Processed   int64
	Succeeded   int64
	Failed      int64
	Retried     int64
	Meta        core.Map
}

// JobInfo describes one registered job handler.
type JobInfo struct {
	Name    string
	Payload string
	Source  string
	Meta    core.Map
}

// WorkerInstance describes one running worker process instance.
type WorkerInstance struct {
	ID          string
	Worker      string
	Hostname    string
	PID         int
	Queues      []string
	Concurrency int
	Busy        int
	Status      string
	StartedAt   time.Time
	HeartbeatAt time.Time
}

func mergeMap(values ...core.Map) core.Map {
	var output core.Map
	for _, item := range values {
		for key, value := range item {
			if output == nil {
				output = make(core.Map)
			}
			output[key] = value
		}
	}
	return output
}

type reservationKey struct{}

// ReservationContext binds the current claim to Ack, Release, Fail and Renew.
// Always use it when consuming Driver.Reserve directly. For compatibility,
// an unbound context is accepted on the first delivery only.
func (job *JobMessage) ReservationContext(ctx context.Context) context.Context {
	if job.ReservationToken == "" {
		return ctx
	}
	return context.WithValue(ctx, reservationKey{}, job.ReservationToken)
}

// ReservationToken returns the reservation identity for driver implementations.
func ReservationToken(ctx context.Context) string {
	token, _ := ctx.Value(reservationKey{}).(string)
	return token
}

// OwnsReservation checks the current claim while the driver holds its lock.
func (job *JobMessage) OwnsReservation(ctx context.Context) bool {
	token := ReservationToken(ctx)
	if token == "" {
		return job.Attempt == 1
	}
	return token == job.ReservationToken
}
