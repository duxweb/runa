package schedule

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/duxweb/runa/core"
	"github.com/duxweb/runa/task"
)

type schedulePayload struct {
	ID int `json:"id"`
}

type captureDispatcher struct {
	messages []task.Message
}

func (dispatcher *captureDispatcher) Dispatch(ctx context.Context, message task.Message) (string, error) {
	dispatcher.messages = append(dispatcher.messages, message)
	return "job-1", nil
}

func TestSkipIfQueuedAddsTaskUnique(t *testing.T) {
	tasks := task.New()
	dispatcher := &captureDispatcher{}
	tasks.QueueDispatcher(dispatcher)
	tasks.Register[schedulePayload]("sync", func(context.Context, *task.TaskOf[schedulePayload]) error { return nil })

	registry := New()
	registry.Register("nightly", "1m", "sync", schedulePayload{ID: 1}, Queue("default"), SkipIfQueued())
	unit := NewUnit(registry, tasks)
	unit.run(context.Background(), registry.list()[0])

	if len(dispatcher.messages) != 1 {
		t.Fatalf("messages = %#v", dispatcher.messages)
	}
	message := dispatcher.messages[0]
	if message.Unique != "schedule:nightly" {
		t.Fatalf("unique = %q", message.Unique)
	}
	if message.UniqueStrategy != "until-done" {
		t.Fatalf("unique strategy = %q", message.UniqueStrategy)
	}
}

func TestQueueWithoutSkipIfQueuedDoesNotAddUnique(t *testing.T) {
	tasks := task.New()
	dispatcher := &captureDispatcher{}
	tasks.QueueDispatcher(dispatcher)
	tasks.Register[schedulePayload]("sync", func(context.Context, *task.TaskOf[schedulePayload]) error { return nil })

	registry := New()
	registry.Register("nightly", "1m", "sync", schedulePayload{ID: 1}, Queue("default"))
	unit := NewUnit(registry, tasks)
	unit.run(context.Background(), registry.list()[0])

	if len(dispatcher.messages) != 1 {
		t.Fatalf("messages = %#v", dispatcher.messages)
	}
	if dispatcher.messages[0].Unique != "" {
		t.Fatalf("unique = %q", dispatcher.messages[0].Unique)
	}
}

func TestInfoNextRunUsesCronSpec(t *testing.T) {
	registry := New()
	registry.Register("nightly", "0 2 * * *", "sync", schedulePayload{ID: 1}, Timezone("UTC"))
	info := registry.Info()[0]
	now := time.Date(2026, 7, 4, 1, 30, 0, 0, time.UTC)
	next := info.NextRunAt(now)
	want := time.Date(2026, 7, 4, 2, 0, 0, 0, time.UTC)
	if !next.Equal(want) {
		t.Fatalf("next = %s want %s", next, want)
	}
}

func TestInfoNextRunUsesDurationSpec(t *testing.T) {
	info := Info{Spec: "15m", Enabled: true}
	now := time.Date(2026, 7, 4, 1, 30, 0, 0, time.UTC)
	next := info.NextRunAt(now)
	want := now.Add(15 * time.Minute)
	if !next.Equal(want) {
		t.Fatalf("next = %s want %s", next, want)
	}
}

func TestInfoNextRunUsesExplicitTimezone(t *testing.T) {
	info := Info{Spec: "0 2 * * *", Timezone: "Asia/Shanghai", Enabled: true}
	now := time.Date(2026, 7, 3, 17, 30, 0, 0, time.UTC)
	next := info.NextRunAt(now)
	want := time.Date(2026, 7, 3, 18, 0, 0, 0, time.UTC)
	if !next.Equal(want) {
		t.Fatalf("next = %s want %s", next, want)
	}
}

func TestInfoNextRunUsesApplicationTimezone(t *testing.T) {
	previousLocation := core.Location()
	defer core.SetLocation(previousLocation)
	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("load location: %v", err)
	}
	core.SetLocation(location)
	info := Info{Spec: "0 2 * * *", Enabled: true}
	now := time.Date(2026, 7, 3, 17, 30, 0, 0, time.UTC)
	next := info.NextRunAt(now)
	want := time.Date(2026, 7, 3, 18, 0, 0, 0, time.UTC)
	if !next.Equal(want) {
		t.Fatalf("next = %s want %s", next, want)
	}
}

func TestInfoNextRunDisabledOrInvalidSpec(t *testing.T) {
	now := time.Date(2026, 7, 4, 1, 30, 0, 0, time.UTC)
	if next := (Info{Spec: "0 2 * * *"}).NextRunAt(now); !next.IsZero() {
		t.Fatalf("disabled next = %s", next)
	}
	if next := (Info{Spec: "bad", Enabled: true}).NextRunAt(now); !next.IsZero() {
		t.Fatalf("invalid next = %s", next)
	}
}

func TestNextRunDescriptorUsesTimezone(t *testing.T) {
	previous := core.Location()
	defer core.SetLocation(previous)
	core.SetLocation(time.UTC)
	now := time.Date(2026, 7, 4, 1, 30, 0, 0, time.UTC)
	for _, spec := range []string{"@daily", "@midnight", "CRON_TZ=Asia/Shanghai @daily", "TZ=Asia/Shanghai @daily"} {
		t.Run(spec, func(t *testing.T) {
			info := Info{Spec: spec, Timezone: "Asia/Shanghai", Enabled: true}
			want := time.Date(2026, 7, 4, 16, 0, 0, 0, time.UTC)
			if next := info.NextRunAt(now); !next.Equal(want) {
				t.Fatalf("next = %s want %s", next, want)
			}
		})
	}
}

func TestFreezeRejectsIncompleteTimezoneSpec(t *testing.T) {
	tasks := task.New()
	tasks.Register[schedulePayload]("sync", func(context.Context, *task.TaskOf[schedulePayload]) error { return nil })
	for _, spec := range []string{"CRON_TZ=UTC", "TZ=Asia/Shanghai"} {
		t.Run(spec, func(t *testing.T) {
			registry := New()
			registry.Register("bad", spec, "sync", schedulePayload{})
			if err := registry.Freeze(tasks); err == nil {
				t.Fatal("expected invalid spec error")
			}
		})
	}
}

func TestInfoPopulatesNextRun(t *testing.T) {
	core.SetClock(core.FixedClock(time.Date(2026, 7, 4, 1, 30, 0, 0, time.UTC)))
	defer core.SetClock(nil)
	registry := New()
	registry.Register("nightly", "0 2 * * *", "sync", schedulePayload{}, Timezone("UTC"))
	registry.Register("paused", "1m", "sync", schedulePayload{}, Enabled(false))
	items := registry.Info()
	want := time.Date(2026, 7, 4, 2, 0, 0, 0, time.UTC)
	if len(items) != 2 || !items[0].NextRun.Equal(want) || !items[1].NextRun.IsZero() {
		t.Fatalf("items = %#v", items)
	}
}

func TestOnStartReplaceByPrefixAndConcurrentReload(t *testing.T) {
	ctx := context.Background()
	tasks := task.New()
	tasks.Register[schedulePayload]("static.sync", func(context.Context, *task.TaskOf[schedulePayload]) error { return nil })

	registry := New()
	registry.Register("static.job", "0 * * * *", "static.sync", schedulePayload{ID: 1})

	var fired atomic.Int32
	registry.OnStart(func(context.Context) error {
		registry.ReplaceByPrefix("db:",
			DynamicEntry{Name: "db:1", Spec: "1s", Enabled: true, Handler: func(context.Context) { fired.Add(1) }},
			DynamicEntry{Name: "db:2", Spec: "0 * * * *", Enabled: true, Handler: func(context.Context) {}},
		)
		return nil
	})
	if err := registry.Freeze(tasks); err != nil {
		t.Fatalf("Freeze failed: %v", err)
	}

	unit := NewUnit(registry, tasks)
	if err := unit.Start(ctx); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	t.Cleanup(func() { _ = unit.Stop(ctx) })

	if got := registry.ActiveEntries(); got != 3 {
		t.Fatalf("ActiveEntries after OnStart = %d, want 3 (1 static + 2 dynamic)", got)
	}

	deadline := time.Now().Add(2500 * time.Millisecond)
	for fired.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
	}
	if fired.Load() == 0 {
		t.Fatal("expected dynamic handler to execute after OnStart")
	}

	// ReplaceByPrefix replaces only db:* while preserving static.job.
	registry.ReplaceByPrefix("db:",
		DynamicEntry{Name: "db:10", Spec: "0 * * * *", Enabled: true, Handler: func(context.Context) {}},
		DynamicEntry{Name: "db:11", Spec: "0 * * * *", Enabled: true, Handler: func(context.Context) {}},
		DynamicEntry{Name: "db:12", Spec: "0 * * * *", Enabled: true, Handler: func(context.Context) {}},
	)

	var wg sync.WaitGroup
	for i := range 12 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			if err := registry.Reload(ctx); err != nil {
				t.Errorf("Reload %d failed: %v", idx, err)
			}
		}(i)
	}
	wg.Wait()

	if got := registry.ActiveEntries(); got != 4 {
		t.Fatalf("ActiveEntries after Reload = %d, want 4 (1 static + 3 dynamic)", got)
	}
	if gen := registry.ReloadGeneration(); gen < 12 {
		t.Fatalf("ReloadGeneration = %d, want >= 12", gen)
	}

	if err := unit.Stop(ctx); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
	if err := registry.Reload(ctx); err != nil {
		t.Fatalf("Reload after Stop failed: %v", err)
	}
	if got := unit.ActiveEntries(); got != 0 {
		t.Fatalf("ActiveEntries after Stop + Reload = %d, want 0", got)
	}
	_ = fmt.Sprint(registry.Info())
}

func TestStopWaitsForRetiredRunner(t *testing.T) {
	registry := New()
	unit := NewUnit(registry, nil)
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	registry.Upsert(DynamicEntry{Name: "block", Spec: "1s", Enabled: true, SkipIfRunning: true, Handler: func(context.Context) {
		once.Do(func() { close(started) })
		<-release
	}})
	if err := unit.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer func() {
		close(release)
		if err := unit.Stop(t.Context()); err != nil {
			t.Error(err)
		}
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("schedule did not start")
	}
	registry.Remove("block")
	for range 2 {
		if err := unit.Reload(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancel()
	if err := unit.Stop(ctx); err != context.DeadlineExceeded {
		t.Fatalf("early stop: %v", err)
	}
}

func TestStopDuringOnStartDoesNotRestartRunner(t *testing.T) {
	registry := New()
	entered, release := make(chan struct{}), make(chan struct{})
	registry.OnStart(func(context.Context) error { close(entered); <-release; return nil })
	unit := NewUnit(registry, task.New())
	defer unit.Stop(t.Context())
	result := make(chan error, 1)
	go func() { result <- unit.Start(t.Context()) }()
	<-entered
	err := unit.Stop(t.Context())
	close(release)
	if err != nil {
		t.Fatal(err)
	}
	if startErr := <-result; startErr == nil || unit.Status() != "stopped" {
		t.Fatalf("stale startup returned %v with status %s", startErr, unit.Status())
	}
}

func TestDelayIfRunningDropsPendingAfterCancellation(t *testing.T) {
	unit := NewUnit(New(), task.New())
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	item := entry{name: "work", delayIfRunning: true}
	item.handler = func(context.Context) {
		calls++
		if calls == 1 {
			unit.run(ctx, item)
			cancel()
		}
	}
	unit.run(ctx, item)
	if calls != 1 {
		t.Fatalf("got %d calls, want one", calls)
	}
}
