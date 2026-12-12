package schedule

import (
	"context"
	"fmt"
	"reflect"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/duxweb/runa/core"
	"github.com/duxweb/runa/host"
	runlog "github.com/duxweb/runa/log"
	"github.com/duxweb/runa/task"
	"github.com/robfig/cron/v3"
)

// Option configures a schedule.
type Option func(*Options)

// Options stores schedule settings.
type Options struct {
	Mode           string
	Queue          string
	Timezone       string
	Enabled        bool
	SkipIfRunning  bool
	SkipIfQueued   bool
	DelayIfRunning bool
	Meta           core.Map
}

// Info describes one schedule.
type Info struct {
	Name     string
	Spec     string
	Task     string
	Payload  string
	Mode     string
	Queue    string
	Timezone string
	Enabled  bool
	NextRun  time.Time
	Meta     core.Map
}

// NextRunAt returns the next run time after now.
func (info Info) NextRunAt(now time.Time) time.Time {
	if !info.Enabled {
		return time.Time{}
	}
	schedule, err := info.schedule()
	if err != nil {
		return time.Time{}
	}
	return schedule.Next(now)
}

// Register registers a typed schedule.
func (registry *Registry) Register[T any](name string, spec string, taskName string, payload T, options ...Option) {
	if name == "" || spec == "" || taskName == "" {
		return
	}
	opts := Options{Mode: "direct", Enabled: true, Meta: make(core.Map)}
	for _, option := range options {
		if option != nil {
			option(&opts)
		}
	}
	body, err := task.MarshalPayload(payload)
	payloadType := core.TypeOf[T]()
	registry.mu.Lock()
	defer registry.mu.Unlock()
	registry.entries[name] = append(registry.entries[name], entry{
		name:           name,
		spec:           spec,
		task:           taskName,
		payload:        body,
		payloadType:    payloadType,
		payloadName:    core.TypeName(payloadType),
		mode:           opts.Mode,
		queue:          opts.Queue,
		timezone:       opts.Timezone,
		enabled:        opts.Enabled,
		skipIfRunning:  opts.SkipIfRunning,
		skipIfQueued:   opts.SkipIfQueued,
		delayIfRunning: opts.DelayIfRunning,
		meta:           core.CloneMap(opts.Meta),
		marshalErr:     err,
	})
}

// DynamicEntry describes a runtime-managed schedule entry that can be upserted or replaced dynamically.
type DynamicEntry struct {
	Name           string
	Spec           string
	Task           string
	Payload        []byte
	Timezone       string
	Mode           string
	Queue          string
	Enabled        bool
	SkipIfRunning  bool
	SkipIfQueued   bool
	DelayIfRunning bool
	Meta           core.Map
	Handler        func(context.Context)
}

func (spec DynamicEntry) toEntry() entry {
	mode := strings.TrimSpace(spec.Mode)
	if mode == "" {
		if strings.TrimSpace(spec.Queue) != "" {
			mode = "queue"
		} else {
			mode = "direct"
		}
	}
	return entry{
		name:           strings.TrimSpace(spec.Name),
		spec:           strings.TrimSpace(spec.Spec),
		task:           strings.TrimSpace(spec.Task),
		payload:        append([]byte(nil), spec.Payload...),
		mode:           mode,
		queue:          strings.TrimSpace(spec.Queue),
		timezone:       strings.TrimSpace(spec.Timezone),
		enabled:        spec.Enabled,
		skipIfRunning:  spec.SkipIfRunning,
		skipIfQueued:   spec.SkipIfQueued,
		delayIfRunning: spec.DelayIfRunning,
		meta:           core.CloneMap(spec.Meta),
		handler:        spec.Handler,
	}
}

// OnStart registers a post-boot loader hook invoked by Unit.Start before building the initial cron runner.
func (registry *Registry) OnStart(fn func(context.Context) error) {
	if registry == nil || fn == nil {
		return
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	registry.onStart = append(registry.onStart, fn)
}

// Upsert inserts or replaces a single runtime-managed schedule entry by name.
func (registry *Registry) Upsert(spec DynamicEntry) {
	if registry == nil {
		return
	}
	item := spec.toEntry()
	if item.name == "" || item.spec == "" {
		return
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	registry.entries[item.name] = []entry{item}
}

// Remove deletes a schedule entry by name.
func (registry *Registry) Remove(name string) {
	if registry == nil || name == "" {
		return
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	delete(registry.entries, name)
}

// ReplaceByPrefix atomically replaces all entries whose name starts with prefix while preserving other entries.
func (registry *Registry) ReplaceByPrefix(prefix string, specs ...DynamicEntry) {
	if registry == nil {
		return
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	for name := range registry.entries {
		if prefix == "" || strings.HasPrefix(name, prefix) {
			delete(registry.entries, name)
		}
	}
	for _, spec := range specs {
		item := spec.toEntry()
		if item.name == "" || item.spec == "" {
			continue
		}
		registry.entries[item.name] = []entry{item}
	}
}

// Reload rebuilds the active cron runner on the attached Unit if one is running.
func (registry *Registry) Reload(ctx context.Context) error {
	if registry == nil {
		return nil
	}
	registry.mu.RLock()
	unit := registry.unit
	registry.mu.RUnlock()
	if unit == nil {
		return nil
	}
	return unit.Reload(ctx)
}

// ActiveEntries returns the number of scheduled cron entries on the attached running Unit.
func (registry *Registry) ActiveEntries() int {
	if registry == nil {
		return 0
	}
	registry.mu.RLock()
	unit := registry.unit
	registry.mu.RUnlock()
	if unit == nil {
		return 0
	}
	return unit.ActiveEntries()
}

// ReloadGeneration returns the monotonic reload generation of the attached Unit.
func (registry *Registry) ReloadGeneration() uint64 {
	if registry == nil {
		return 0
	}
	registry.mu.RLock()
	unit := registry.unit
	registry.mu.RUnlock()
	if unit == nil {
		return 0
	}
	return unit.ReloadGeneration()
}

func (registry *Registry) attach(unit *Unit) {
	if registry == nil {
		return
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	registry.unit = unit
}

func (registry *Registry) detach(unit *Unit) {
	if registry == nil {
		return
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if registry.unit == unit {
		registry.unit = nil
	}
}

func (registry *Registry) runOnStart(ctx context.Context) error {
	if registry == nil {
		return nil
	}
	registry.mu.RLock()
	hooks := append([]func(context.Context) error(nil), registry.onStart...)
	registry.mu.RUnlock()
	for _, hook := range hooks {
		if hook == nil {
			continue
		}
		if err := hook(ctx); err != nil {
			return err
		}
	}
	return nil
}

// Freeze validates schedules.
func (registry *Registry) Freeze(tasks interface {
	PayloadType(string) (reflect.Type, bool)
}) error {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	for name, entries := range registry.entries {
		if len(entries) != 1 {
			return fmt.Errorf("schedule %s already registered", name)
		}
		item := entries[0]
		if item.marshalErr != nil {
			return fmt.Errorf("schedule %s payload: %w", name, item.marshalErr)
		}
		if item.handler == nil {
			payload, ok := tasks.PayloadType(item.task)
			if !ok {
				return fmt.Errorf("schedule %s task %s is not registered", name, item.task)
			}
			if payload != item.payloadType {
				return fmt.Errorf("schedule %s payload type mismatch: got %s want %s", name, item.payloadName, core.TypeName(payload))
			}
		}
		if _, err := parseSpec(item); err != nil {
			return fmt.Errorf("schedule %s spec: %w", name, err)
		}
	}
	return nil
}

// Info returns schedule snapshots.
func (registry *Registry) Info() []Info {
	registry.mu.RLock()
	defer registry.mu.RUnlock()
	now := core.Now()
	items := make([]Info, 0, len(registry.entries))
	for name, entries := range registry.entries {
		if len(entries) == 0 {
			continue
		}
		item := entries[len(entries)-1]
		info := Info{Name: name, Spec: item.spec, Task: item.task, Payload: item.payloadName, Mode: item.mode, Queue: item.queue, Timezone: scheduleTimezone(item), Enabled: item.enabled, Meta: core.CloneMap(item.meta)}
		info.NextRun = info.NextRunAt(now)
		items = append(items, info)
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	return items
}

func (registry *Registry) list() []entry {
	registry.mu.RLock()
	defer registry.mu.RUnlock()
	items := make([]entry, 0, len(registry.entries))
	for _, entries := range registry.entries {
		if len(entries) > 0 {
			items = append(items, entries[len(entries)-1])
		}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].name < items[j].name })
	return items
}

func scheduleTimezone(item entry) string {
	if item.timezone != "" {
		return item.timezone
	}
	if core.Location() == nil {
		return ""
	}
	return core.Location().String()
}

type entry struct {
	name           string
	spec           string
	task           string
	payload        []byte
	payloadType    reflect.Type
	payloadName    string
	mode           string
	queue          string
	timezone       string
	enabled        bool
	skipIfRunning  bool
	skipIfQueued   bool
	delayIfRunning bool
	meta           core.Map
	marshalErr     error
	handler        func(context.Context)
}

// Unit runs scheduled jobs as a host unit.
type Unit struct {
	registry  *Registry
	tasks     *task.Registry
	cron      *cron.Cron
	runCtx    context.Context
	cancel    context.CancelFunc
	status    host.Status
	mu        sync.Mutex
	reloadMu  sync.Mutex
	reloadGen uint64
	retired   []context.Context
	state     map[string]*runState
}

// NewUnit creates a schedule host unit.
func NewUnit(registry *Registry, tasks *task.Registry) *Unit {
	return &Unit{registry: registry, tasks: tasks, status: host.Created, state: make(map[string]*runState)}
}

func (unit *Unit) Name() string { return "schedule" }

func (unit *Unit) buildRunner(runCtx context.Context, strict bool) (*cron.Cron, error) {
	cronRunner := cron.New(cron.WithParser(scheduleParser()))
	for _, item := range unit.registry.list() {
		if !item.enabled {
			continue
		}
		if item.marshalErr != nil {
			if strict && item.handler == nil {
				return nil, fmt.Errorf("schedule %s payload: %w", item.name, item.marshalErr)
			}
			runlog.Channel(nil, runlog.Schedule).WarnContext(runCtx, "schedule entry skipped", "name", item.name, "err", item.marshalErr)
			continue
		}
		_, sched, err := parseSchedule(item.spec, scheduleTimezone(item))
		if err != nil {
			if strict && item.handler == nil {
				return nil, err
			}
			runlog.Channel(nil, runlog.Schedule).WarnContext(runCtx, "schedule spec skipped", "name", item.name, "spec", item.spec, "err", err)
			continue
		}
		item := item
		cronRunner.Schedule(sched, cron.FuncJob(func() { unit.run(runCtx, item) }))
	}
	return cronRunner, nil
}

// Start starts the scheduler, running any registered post-boot OnStart loaders first.
func (unit *Unit) Start(ctx context.Context) error {
	unit.mu.Lock()
	if unit.status == host.Running || unit.status == host.Starting {
		unit.mu.Unlock()
		return nil
	}
	if unit.status == host.Stopping {
		unit.mu.Unlock()
		return fmt.Errorf("schedule is still stopping")
	}
	gen := unit.reloadGen
	loaderCtx, stopLoad := context.WithCancel(core.NormalizeContext(ctx))
	defer stopLoad()
	unit.cancel = stopLoad
	unit.status = host.Starting
	unit.mu.Unlock()

	if err := unit.registry.runOnStart(loaderCtx); err != nil {
		unit.setStatus(gen, host.Failed)
		return err
	}

	runCtx, cancel := context.WithCancel(context.Background())
	cronRunner, err := unit.buildRunner(runCtx, true)
	if err != nil {
		cancel()
		unit.setStatus(gen, host.Failed)
		return err
	}
	unit.mu.Lock()
	if unit.reloadGen != gen || unit.status != host.Starting {
		unit.mu.Unlock()
		cancel()
		return context.Canceled
	}
	unit.cron = cronRunner
	unit.runCtx = runCtx
	unit.cancel = cancel
	unit.status = host.Running
	unit.registry.attach(unit)
	cronRunner.Start()
	unit.mu.Unlock()
	return nil
}

// Reload atomically rebuilds the active cron runner from the current Registry entries.
// Concurrent reloads are serialized and guarded by a monotonic generation counter so stale reloads
// never overwrite newer state or resurrect a stopped scheduler.
func (unit *Unit) Reload(ctx context.Context) error {
	unit.reloadMu.Lock()
	defer unit.reloadMu.Unlock()

	unit.mu.Lock()
	if unit.status != host.Running || unit.runCtx == nil {
		unit.mu.Unlock()
		return nil
	}
	unit.reloadGen++
	gen := unit.reloadGen
	runCtx := unit.runCtx
	unit.mu.Unlock()

	nextRunner, err := unit.buildRunner(runCtx, false)
	if err != nil {
		return err
	}

	unit.mu.Lock()
	if unit.status != host.Running || unit.reloadGen != gen {
		unit.mu.Unlock()
		return nil
	}
	nextRunner.Start()
	prev := unit.cron
	unit.cron = nextRunner
	if prev != nil {
		unit.retireLocked(prev)
	}
	unit.mu.Unlock()
	return nil
}

// ActiveEntries returns the number of active cron entries currently scheduled.
func (unit *Unit) ActiveEntries() int {
	unit.mu.Lock()
	defer unit.mu.Unlock()
	if unit.cron == nil {
		return 0
	}
	return len(unit.cron.Entries())
}

// ReloadGeneration returns the monotonic reload generation counter.
func (unit *Unit) ReloadGeneration() uint64 {
	unit.mu.Lock()
	defer unit.mu.Unlock()
	return unit.reloadGen
}

// retireLocked stops scheduling new work and keeps unfinished generations
// visible to Stop. Cron.Stop never waits for the job callbacks themselves.
func (unit *Unit) retireLocked(runner *cron.Cron) {
	remaining := unit.retired[:0]
	for _, done := range unit.retired {
		if done.Err() == nil {
			remaining = append(remaining, done)
		}
	}
	clear(unit.retired[len(remaining):])
	unit.retired = append(remaining, runner.Stop())
}

// Stop stops the scheduler and waits for running jobs.
func (unit *Unit) Stop(ctx context.Context) error {
	ctx = core.NormalizeContext(ctx)
	unit.mu.Lock()
	unit.reloadGen++
	gen := unit.reloadGen
	if unit.cron != nil {
		unit.retireLocked(unit.cron)
	}
	retired := append([]context.Context(nil), unit.retired...)
	cancel := unit.cancel
	unit.cron = nil
	unit.runCtx = nil
	unit.cancel = nil
	unit.status = host.Stopping
	unit.registry.detach(unit)
	unit.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	for _, stopped := range retired {
		select {
		case <-stopped.Done():
		case <-ctx.Done():
			unit.setStatus(gen, host.Failed)
			return ctx.Err()
		}
	}
	unit.setStatus(gen, host.Stopped)
	return nil
}

// Status returns scheduler status.
func (unit *Unit) Status() host.Status {
	unit.mu.Lock()
	defer unit.mu.Unlock()
	return unit.status
}

func (unit *Unit) run(ctx context.Context, item entry) {
	if ctx.Err() != nil {
		return
	}
	state := unit.runState(item.name)
	state.mu.Lock()
	if state.running {
		if item.skipIfRunning {
			state.mu.Unlock()
			return
		}
		if item.delayIfRunning {
			state.pending = true
			state.mu.Unlock()
			return
		}
	}
	state.running = true
	state.mu.Unlock()
	defer func() {
		if recovered := recover(); recovered != nil {
			runlog.Channel(nil, runlog.Schedule).ErrorContext(ctx, "schedule panic", "name", item.name, "task", item.task, "panic", recovered, "stack", string(debug.Stack()))
			state.mu.Lock()
			state.running = false
			state.pending = false
			state.mu.Unlock()
		}
	}()

	for {
		if item.handler != nil {
			item.handler(ctx)
		} else {
			message := task.Message{Name: item.task, Payload: append([]byte(nil), item.payload...), Meta: core.CloneMap(item.meta)}
			if item.queue != "" {
				message.Queue = item.queue
				if item.skipIfQueued {
					message.Unique = "schedule:" + item.name
					message.UniqueStrategy = "until-done"
				}
			}
			if _, err := unit.tasks.DispatchMessage(ctx, message); err != nil {
				runlog.Channel(nil, runlog.Schedule).ErrorContext(ctx, "schedule task failed", "name", item.name, "task", item.task, "err", err)
			}
		}

		state.mu.Lock()
		if !state.pending || ctx.Err() != nil {
			state.pending = false
			state.running = false
			state.mu.Unlock()
			return
		}
		state.pending = false
		state.mu.Unlock()
	}
}

func (unit *Unit) runState(name string) *runState {
	unit.mu.Lock()
	defer unit.mu.Unlock()
	state := unit.state[name]
	if state == nil {
		state = &runState{}
		unit.state[name] = state
	}
	return state
}

func (unit *Unit) setStatus(gen uint64, status host.Status) {
	unit.mu.Lock()
	defer unit.mu.Unlock()
	if unit.reloadGen == gen {
		unit.status = status
	}
}

type runState struct {
	mu      sync.Mutex
	running bool
	pending bool
}

func parseSpec(item entry) (string, error) {
	spec, _, err := parseSchedule(item.spec, scheduleTimezone(item))
	return spec, err
}

func (info Info) schedule() (cron.Schedule, error) {
	timezone := info.Timezone
	if timezone == "" && core.Location() != nil {
		timezone = core.Location().String()
	}
	_, schedule, err := parseSchedule(info.Spec, timezone)
	return schedule, err
}

func parseSchedule(spec string, timezone string) (string, cron.Schedule, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return "", nil, fmt.Errorf("empty spec")
	}
	if duration, err := time.ParseDuration(spec); err == nil {
		spec = "@every " + duration.String()
		schedule, err := scheduleParser().Parse(spec)
		return spec, schedule, err
	}
	if strings.HasPrefix(spec, "CRON_TZ=") || strings.HasPrefix(spec, "TZ=") {
		if !strings.Contains(spec, " ") {
			return "", nil, fmt.Errorf("timezone prefix requires a schedule")
		}
	} else if timezone != "" {
		spec = "CRON_TZ=" + timezone + " " + spec
	}
	schedule, err := scheduleParser().Parse(spec)
	return spec, schedule, err
}

func scheduleParser() cron.Parser {
	return cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)
}

// Direct uses direct task dispatch.
func Direct() Option {
	return func(options *Options) { options.Mode = "direct"; options.Queue = "" }
}

// Queue uses queue dispatch.
func Queue(name string) Option {
	return func(options *Options) { options.Mode = "queue"; options.Queue = name }
}

// Timezone sets schedule timezone.
func Timezone(name string) Option {
	return func(options *Options) { options.Timezone = name }
}

// Enabled sets whether schedule is enabled.
func Enabled(value bool) Option {
	return func(options *Options) { options.Enabled = value }
}

// SkipIfRunning skips a trigger while the previous run is active.
func SkipIfRunning() Option {
	return func(options *Options) { options.SkipIfRunning = true }
}

// SkipIfQueued skips queue dispatch while the previous queued schedule task is still pending or running.
func SkipIfQueued() Option {
	return func(options *Options) { options.SkipIfQueued = true }
}

// DelayIfRunning runs one delayed trigger after the active run completes.
func DelayIfRunning() Option {
	return func(options *Options) { options.DelayIfRunning = true }
}

// Meta sets schedule metadata.
func Meta(key string, value any) Option {
	return func(options *Options) {
		if options.Meta == nil {
			options.Meta = make(core.Map)
		}
		options.Meta[key] = value
	}
}
