// Package serverbusy repeats Compute API requests that a cloud server refuses
// while it runs another task.
package serverbusy

import (
	"context"
	"strings"
	"time"

	sdk "github.com/selectel/compute-go/pkg/v1"
)

// Is reports a request that the cloud refused because the cloud server runs
// another task, for example a parallel attach or detach: Nova answers 409 with
// "... while it is in task_state ...". The same request succeeds once the task
// ends. Other conflicts, such as a port in use or a locked server, are final.
func Is(err error) bool {
	return sdk.IsKind(err, sdk.KindConflict) && strings.Contains(err.Error(), "task_state")
}

// Retry repeats the request while the cloud server is busy with another task,
// until the request is accepted or refused otherwise or the context ends.
func Retry(ctx context.Context, interval time.Duration, request func() error) error {
	for {
		err := request()
		if !Is(err) {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(interval):
		}
	}
}
