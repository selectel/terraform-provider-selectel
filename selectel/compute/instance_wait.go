package compute

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/retry"
	sdk "github.com/selectel/compute-go/pkg/v1"
	"github.com/selectel/compute-go/pkg/v1/server"
)

// Server statuses of the API that the provider acts on.
const (
	statusActive       = "ACTIVE"
	statusBuild        = "BUILD"
	statusError        = "ERROR"
	statusShutoff      = "SHUTOFF"
	statusPaused       = "PAUSED"
	statusShelved      = "SHELVED"
	statusOffloaded    = "SHELVED_OFFLOADED"
	statusResize       = "RESIZE"
	statusVerifyResize = "VERIFY_RESIZE"
	statusRebuild      = "REBUILD"
	statusPassword     = "PASSWORD"
)

// transitionalStatuses are reported while an operation runs. They say nothing
// about the power state that the server is going to have.
var transitionalStatuses = []string{
	statusBuild, statusResize, statusVerifyResize, statusRebuild, statusPassword,
	"REBOOT", "HARD_REBOOT", "REVERT_RESIZE", "UNKNOWN",
}

// serverFault is the reason that the API gives for a failed server operation.
func serverFault(view *server.View) string {
	if view == nil || view.Fault == nil || view.Fault.Message == "" {
		return "the API gave no reason"
	}

	return view.Fault.Message
}

// waitServer polls the server until it has one of the target statuses and
// returns it. ERROR ends the wait unless it is a target, and so does any status
// that is neither pending nor a target. An empty target waits for the server
// to disappear.
func (r *instanceResource) waitServer(
	ctx context.Context, client *sdk.Client, id string, pending, target []string,
) (*server.View, error) {
	// Every caller sets a deadline on ctx, and the wait ends at it.
	deadline, _ := ctx.Deadline()
	// The last observed server answers a poll that failed with a transient
	// error: a nil result would count as a missing server.
	last := &server.View{ID: id, Status: pending[0]}
	wait := retry.StateChangeConf{
		Pending:      pending,
		Target:       target,
		Timeout:      time.Until(deadline),
		PollInterval: r.pollInterval,
		Refresh: func() (any, string, error) {
			current, _, err := server.Get(ctx, client, id)
			switch {
			case sdk.IsKind(err, sdk.KindNotFound):
				return nil, "", nil
			case isTransient(err):
				return last, last.Status, nil
			case err != nil:
				return nil, "", fmt.Errorf("observe cloud server %s: %w", id, err)
			}
			last = current
			if current.Status == statusError && !slices.Contains(target, statusError) {
				return current, current.Status, fmt.Errorf("cloud server %s is in the %s status: %s",
					id, statusError, serverFault(current))
			}

			return current, current.Status, nil
		},
	}
	current, err := wait.WaitForStateContext(ctx)
	if err != nil {
		if timedOut(err) {
			return last, fmt.Errorf("wait for cloud server %s: timeout in the %s status", id, last.Status)
		}

		return last, fmt.Errorf("wait for cloud server %s: %w", id, err)
	}
	if current == nil {
		return nil, nil
	}

	return current.(*server.View), nil
}

// waitServerGone waits until the API no longer returns the server. Any status
// is accepted on the way: a server in ERROR is deleted as well.
func (r *instanceResource) waitServerGone(ctx context.Context, client *sdk.Client, id string) error {
	const present, gone = "present", "gone"
	deadline, _ := ctx.Deadline()
	wait := retry.StateChangeConf{
		Pending:      []string{present},
		Target:       []string{gone},
		Timeout:      time.Until(deadline),
		PollInterval: r.pollInterval,
		Refresh: func() (any, string, error) {
			current, _, err := server.Get(ctx, client, id)
			switch {
			case serverGone(current, err) && err == nil:
				return id, gone, nil
			case serverGone(current, err):
				if err := confirmServerAbsent(ctx, client, id); err != nil {
					return nil, "", err
				}

				return id, gone, nil
			case err != nil && !isTransient(err):
				return nil, "", fmt.Errorf("observe cloud server %s: %w", id, err)
			}

			return id, present, nil
		},
	}
	if _, err := wait.WaitForStateContext(ctx); err != nil {
		return fmt.Errorf("wait for deleted cloud server %s: %w", id, err)
	}

	return nil
}

// powerStateOf maps a server status to the power state of the resource. A
// transitional status keeps the previous power state.
func powerStateOf(status, previous string) string {
	if slices.Contains(transitionalStatuses, status) {
		return previous
	}

	return strings.ToLower(status)
}

// powerTransition is the action that brings a server from one settable power
// state to another, with the statuses to wait through and for.
type powerTransition struct {
	name    string
	act     func(context.Context, *sdk.Client, string) (*sdk.Response, error)
	pending []string
	target  string
}

func powerTransitionTo(wanted string, from string) (powerTransition, bool) {
	switch {
	case wanted == powerShutoff && from == powerActive:
		return powerTransition{"stop", server.Stop, []string{statusActive}, statusShutoff}, true
	case wanted == powerPaused && from == powerActive:
		return powerTransition{"pause", server.Pause, []string{statusActive}, statusPaused}, true
	case wanted == powerShelved && (from == powerActive || from == powerShutoff || from == powerPaused):
		// The cloud offloads a shelved server at once, so the administrative
		// offload action is not needed.
		return powerTransition{
			"shelve", server.Shelve, []string{statusActive, statusShutoff, statusPaused, statusShelved}, statusOffloaded,
		}, true
	case wanted == powerActive && from == powerShutoff:
		return powerTransition{"start", server.Start, []string{statusShutoff}, statusActive}, true
	case wanted == powerActive && from == powerPaused:
		return powerTransition{"unpause", server.Unpause, []string{statusPaused}, statusActive}, true
	case wanted == powerActive && (from == powerShelved || from == strings.ToLower(statusShelved)):
		return powerTransition{"unshelve", server.Unshelve, []string{statusOffloaded, statusShelved}, statusActive}, true
	default:
		return powerTransition{}, false
	}
}

// setPowerState brings the server to the wanted power state and waits for it.
// A state that the server cannot enter directly is reached through active.
func (r *instanceResource) setPowerState(ctx context.Context, client *sdk.Client, id, from, wanted string) error {
	if from == wanted {
		return nil
	}
	transition, ok := powerTransitionTo(wanted, from)
	if !ok && from != powerActive && wanted != powerActive {
		if err := r.setPowerState(ctx, client, id, from, powerActive); err != nil {
			return err
		}
		from = powerActive
		transition, ok = powerTransitionTo(wanted, from)
	}
	if !ok {
		return fmt.Errorf("cloud server %s cannot go from the %s power state to %s", id, from, wanted)
	}
	if _, err := transition.act(ctx, client, id); err != nil {
		return fmt.Errorf("%s cloud server %s: %s", transition.name, id, withCauses(err))
	}
	if _, err := r.waitServer(ctx, client, id, transition.pending, []string{transition.target}); err != nil {
		return fmt.Errorf("%s: %w", transition.name, err)
	}

	return nil
}

// waitOperation polls the server while it runs a task and until done accepts
// it. ERROR ends the wait with the reason that the API gives.
func (r *instanceResource) waitOperation(
	ctx context.Context, client *sdk.Client, id string, done func(*server.View) (bool, error),
) (*server.View, error) {
	const running, finished = "running", "finished"
	deadline, _ := ctx.Deadline()
	last := &server.View{ID: id}
	wait := retry.StateChangeConf{
		Pending:      []string{running},
		Target:       []string{finished},
		Timeout:      time.Until(deadline),
		PollInterval: r.pollInterval,
		Refresh: func() (any, string, error) {
			current, _, err := server.Get(ctx, client, id)
			switch {
			case isTransient(err):
				return last, running, nil
			case err != nil:
				return nil, "", fmt.Errorf("observe cloud server %s: %s", id, withCauses(err))
			}
			last = current
			if current.Status == statusError {
				return nil, "", fmt.Errorf("cloud server %s is in the %s status: %s", id, statusError, serverFault(current))
			}
			if current.TaskState != "" {
				return current, running, nil
			}
			ok, err := done(current)
			if err != nil {
				return nil, "", err
			}
			if !ok {
				return current, running, nil
			}

			return current, finished, nil
		},
	}
	current, err := wait.WaitForStateContext(ctx)
	if err != nil {
		if timedOut(err) {
			return last, fmt.Errorf("wait for cloud server %s: timeout in the %s status", id, last.Status)
		}

		return last, err
	}

	return current.(*server.View), nil
}
