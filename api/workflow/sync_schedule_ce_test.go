//go:build !ee && !saas

package workflow

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"opencsg.com/csghub-server/common/config"
)

func TestReconcileSyncScheduleCreate(t *testing.T) {
	cfg := &config.Config{}
	cfg.MultiSync.Enabled = true
	cfg.CronJob.SyncAsClientCronExpression = "*/10 * * * *"
	inner := &timeoutRecordingScheduleClient{}
	require.NoError(t, reconcileSyncAsClientSchedule(context.Background(), newScheduleClient(inner), cfg))
	require.Len(t, inner.created, 1)
	got := inner.created[0]
	require.Equal(t, "sync-as-client-schedule", got.ID)
	require.Equal(t, []string{"*/10 * * * *"}, got.Spec.CronExpressions)
	require.Equal(t, enumspb.SCHEDULE_OVERLAP_POLICY_SKIP, got.Overlap)
	action := got.Action.(*client.ScheduleWorkflowAction)
	require.Equal(t, "sync-as-client-workflow", action.ID)
	require.Equal(t, CronJobQueueName, action.TaskQueue)
	require.Equal(t, 20*time.Minute, action.WorkflowExecutionTimeout)
}

func TestReconcileSyncScheduleExisting(t *testing.T) {
	for _, tc := range []struct {
		name            string
		enabled, paused bool
		note            string
		wantPaused      bool
		wantNote        string
	}{
		{"disable running schedule", false, false, "", true, syncDisabledNote},
		{"disabled restart", false, true, syncDisabledNote, true, syncDisabledNote},
		{"disable preserves operator pause", false, true, "maintenance", true, "maintenance"},
		{"reenable program pause", true, true, syncDisabledNote, false, ""},
		{"reenable preserves operator pause", true, true, "maintenance", true, "maintenance"},
		{"update running schedule cron", true, false, "operator note", false, "operator note"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{}
			cfg.MultiSync.Enabled = tc.enabled
			cfg.CronJob.SyncAsClientCronExpression = "*/10 * * * *"
			original := client.Schedule{
				Spec:   &client.ScheduleSpec{CronExpressions: []string{"*/5 * * * *"}},
				State:  &client.ScheduleState{Paused: tc.paused, Note: tc.note, LimitedActions: true, RemainingActions: 9},
				Action: &client.ScheduleWorkflowAction{ID: "keep-action", WorkflowExecutionTimeout: time.Hour},
				Policy: &client.SchedulePolicies{Overlap: enumspb.SCHEDULE_OVERLAP_POLICY_SKIP},
			}
			handle := &updateScheduleHandle{schedule: original}
			inner := &existingScheduleClient{handle: handle, createErr: temporal.ErrScheduleAlreadyRunning}
			require.NoError(t, reconcileSyncAsClientSchedule(context.Background(), newScheduleClient(inner), cfg))
			got := handle.schedule
			require.Equal(t, tc.wantPaused, got.State.Paused)
			require.Equal(t, tc.wantNote, got.State.Note)
			require.Equal(t, 9, got.State.RemainingActions)
			require.True(t, got.State.LimitedActions)
			require.Equal(t, original.Action, got.Action)
			require.Equal(t, original.Policy, got.Policy)
			if tc.enabled {
				require.Equal(t, []string{"*/10 * * * *"}, got.Spec.CronExpressions)
			} else {
				require.Equal(t, original.Spec, got.Spec)
			}
			require.Equal(t, tc.paused, original.State.Paused)
		})
	}
}

func TestReconcileSyncScheduleErrors(t *testing.T) {
	missing := serviceerror.NewNotFound("missing schedule")
	failed := errors.New("unavailable")
	for _, tc := range []struct {
		name                          string
		enabled                       bool
		createErr, updateErr, wantErr error
	}{
		{"disabled new installation", false, failed, missing, nil},
		{"disabled update failure", false, failed, failed, failed},
		{"enabled create failure", true, failed, nil, failed},
		{"enabled update failure", true, temporal.ErrScheduleAlreadyRunning, failed, failed},
		{"enabled deleted concurrently", true, temporal.ErrScheduleAlreadyRunning, missing, missing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{}
			cfg.MultiSync.Enabled = tc.enabled
			handle := &updateScheduleHandle{updateErr: tc.updateErr}
			inner := &existingScheduleClient{handle: handle, createErr: tc.createErr}
			require.ErrorIs(t, reconcileSyncAsClientSchedule(context.Background(), newScheduleClient(inner), cfg), tc.wantErr)
		})
	}
}

func TestReconcileSyncScheduleBackfillsTimeout(t *testing.T) {
	cfg := &config.Config{}
	cfg.MultiSync.Enabled = true
	cfg.CronJob.SyncAsClientCronExpression = "*/10 * * * *"
	original := &client.ScheduleWorkflowAction{ID: "keep-action"}
	handle := &updateScheduleHandle{schedule: client.Schedule{Action: original}}
	inner := &existingScheduleClient{handle: handle, createErr: temporal.ErrScheduleAlreadyRunning}
	require.NoError(t, reconcileSyncAsClientSchedule(context.Background(), newScheduleClient(inner), cfg))
	action := handle.schedule.Action.(*client.ScheduleWorkflowAction)
	require.Equal(t, original.ID, action.ID)
	require.Equal(t, 20*time.Minute, action.WorkflowExecutionTimeout)
	require.Zero(t, original.WorkflowExecutionTimeout)
}
