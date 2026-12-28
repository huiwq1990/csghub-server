//go:build !ee && !saas

package workflow

import (
	"context"
	"errors"
	"fmt"

	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"opencsg.com/csghub-server/common/config"
)

const (
	syncAsClientScheduleID = "sync-as-client-schedule"
	syncDisabledNote       = "Paused by CSGHub: multi-source synchronization is disabled"
)

// Temporal persists schedules across worker restarts. Skipping creation alone
// would leave a previously enabled installation syncing in the background.
func reconcileSyncAsClientSchedule(ctx context.Context, scheduler *scheduleClient, cfg *config.Config) error {
	enabled := cfg.MultiSync.Enabled && !cfg.Saas
	spec := client.ScheduleSpec{CronExpressions: []string{cfg.CronJob.SyncAsClientCronExpression}}
	action := &client.ScheduleWorkflowAction{
		ID:        "sync-as-client-workflow",
		TaskQueue: CronJobQueueName,
		Workflow:  SyncAsClientWorkflow,
	}
	if enabled {
		_, err := scheduler.createWithTimeout(ctx, client.ScheduleOptions{
			ID: syncAsClientScheduleID, Spec: spec, Action: action,
			Overlap: enumspb.SCHEDULE_OVERLAP_POLICY_SKIP,
		})
		if err == nil {
			return nil
		}
		if !errors.Is(err, temporal.ErrScheduleAlreadyRunning) {
			return fmt.Errorf("create sync-as-client schedule: %w", err)
		}
	}

	handle := scheduler.GetHandle(ctx, syncAsClientScheduleID)
	err := handle.Update(ctx, client.ScheduleUpdateOptions{DoUpdate: func(input client.ScheduleUpdateInput) (*client.ScheduleUpdate, error) {
		schedule := input.Description.Schedule
		state := client.ScheduleState{}
		if schedule.State != nil {
			state = *schedule.State
		}
		if !enabled {
			if state.Paused {
				return nil, temporal.ErrSkipScheduleUpdate
			}
			state.Paused = true
			state.Note = syncDisabledNote
		} else {
			// Resume only pauses owned by this switch, never an operator pause.
			if state.Paused && state.Note == syncDisabledNote {
				state.Paused = false
				state.Note = ""
			}
			schedule.Spec = &spec
			if existing, ok := schedule.Action.(*client.ScheduleWorkflowAction); ok && existing.WorkflowExecutionTimeout == 0 {
				copied := *existing
				copied.WorkflowExecutionTimeout = action.WorkflowExecutionTimeout
				schedule.Action = &copied
			}
		}
		schedule.State = &state
		return &client.ScheduleUpdate{Schedule: &schedule}, nil
	}})
	var missing *serviceerror.NotFound
	if !enabled && errors.As(err, &missing) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("reconcile sync-as-client schedule: %w", err)
	}
	return nil
}
