package schedule

import (
	"context"
	"testing"

	"github.com/duxweb/runa/task"
)

func TestSchedulePropagatesMarshalErrorOnFreeze(t *testing.T) {
	tasks := task.New()
	tasks.Register("bad", func(ctx context.Context, item *task.TaskOf[chan int]) error { return nil })

	reg := New()
	reg.Register("job-bad", "@every 1m", "bad", make(chan int))
	if err := reg.Freeze(tasks); err == nil {
		t.Fatal("expected marshal error to be reported by Freeze")
	}
}
