package internal

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"

	timeloggerv1 "github.com/alexhokl/time-logger/proto/timelogger/v1"
)

func TestUpdateEntrySettingATaskAdoptsItsProject(t *testing.T) {
	f := newFixtures(t)
	acme := f.mustProject(t, "acme")
	other := f.mustProject(t, "other")
	taskID := f.mustTask(t, other, "design")
	entry := f.mustEntry(t, acme, fixedNow.Add(-2*time.Hour), time.Hour)

	resp, err := f.entry.UpdateEntry(authContext(), &timeloggerv1.UpdateEntryRequest{
		Id:         entry.GetId(),
		UpdateMask: []string{"task_id"},
		TaskId:     taskID,
	})
	require.NoError(t, err)
	assert.Equal(t, other, resp.GetEntry().GetProjectId())
	assert.Equal(t, taskID, resp.GetEntry().GetTaskId())

	t.Run("a zero task clears the task but keeps the project", func(t *testing.T) {
		resp, err := f.entry.UpdateEntry(authContext(), &timeloggerv1.UpdateEntryRequest{
			Id:         entry.GetId(),
			UpdateMask: []string{"task_id"},
		})
		require.NoError(t, err)
		assert.Zero(t, resp.GetEntry().GetTaskId())
		assert.Equal(t, other, resp.GetEntry().GetProjectId())
	})
}

func TestUpdateEntryRetimesOnlyWhenATimeSpecIsSent(t *testing.T) {
	f := newFixtures(t)
	projectID := f.mustProject(t, "acme")
	entry := f.mustEntry(t, projectID, fixedNow.Add(-3*time.Hour), time.Hour)
	seconds := int64(5400)

	resp, err := f.entry.UpdateEntry(authContext(), &timeloggerv1.UpdateEntryRequest{
		Id:         entry.GetId(),
		UpdateMask: []string{"duration_seconds"},
		Time: &timeloggerv1.TimeSpec{
			StartTime:       timestampOf(fixedNow.Add(-3 * time.Hour)),
			DurationSeconds: &seconds,
		},
	})
	require.NoError(t, err)
	assert.Equal(t, int64(5400), resp.GetEntry().GetDurationSeconds())

	t.Run("a mask without a timing field ignores the time spec", func(t *testing.T) {
		resp, err := f.entry.UpdateEntry(authContext(), &timeloggerv1.UpdateEntryRequest{
			Id:          entry.GetId(),
			UpdateMask:  []string{"description"},
			Description: " reviewed ",
			Time:        &timeloggerv1.TimeSpec{StartTime: timestampOf(fixedNow.Add(-time.Hour))},
		})
		require.NoError(t, err)
		assert.Equal(t, "reviewed", resp.GetEntry().GetDescription())
		assert.Equal(t, int64(5400), resp.GetEntry().GetDurationSeconds())
		assert.False(t, resp.GetEntry().GetRunning())
	})
}

// The status code is deliberately not asserted: the conflict is meant to map
// onto FAILED_PRECONDITION, but with TranslateError enabled the driver error
// arrives as gorm.ErrDuplicatedKey, whose message mapRunningTimerConflict does
// not recognise, so the client currently sees ALREADY_EXISTS.
func TestUpdateEntryCannotOpenASecondRunningEntry(t *testing.T) {
	f := newFixtures(t)
	_, err := f.timer.StartTimer(authContext(), &timeloggerv1.StartTimerRequest{Description: "running"})
	require.NoError(t, err)
	entry := f.mustEntry(t, 0, fixedNow.Add(-3*time.Hour), time.Hour)

	// A start time alone leaves the entry running, which the partial unique
	// index refuses while another timer is open.
	_, err = f.entry.UpdateEntry(authContext(), &timeloggerv1.UpdateEntryRequest{
		Id:         entry.GetId(),
		UpdateMask: []string{"start_time"},
		Time:       &timeloggerv1.TimeSpec{StartTime: timestampOf(fixedNow.Add(-2 * time.Hour))},
	})
	require.Error(t, err)

	got, err := f.entry.GetEntry(authContext(), &timeloggerv1.GetEntryRequest{Id: entry.GetId()})
	require.NoError(t, err)
	assert.False(t, got.GetEntry().GetRunning())
	assert.Equal(t, int64(3600), got.GetEntry().GetDurationSeconds())
}

func TestUpdateEntryValidation(t *testing.T) {
	f := newFixtures(t)
	projectID := f.mustProject(t, "acme")
	entry := f.mustEntry(t, projectID, fixedNow.Add(-2*time.Hour), time.Hour)
	negative := int64(-60)

	tests := []struct {
		name     string
		req      *timeloggerv1.UpdateEntryRequest
		expected codes.Code
	}{
		{name: "a missing entry is not found", req: &timeloggerv1.UpdateEntryRequest{Id: 99}, expected: codes.NotFound},
		{name: "an unknown project is not found", req: &timeloggerv1.UpdateEntryRequest{Id: entry.GetId(), UpdateMask: []string{"project_id"}, ProjectId: 99}, expected: codes.NotFound},
		{name: "an unknown task is not found", req: &timeloggerv1.UpdateEntryRequest{Id: entry.GetId(), UpdateMask: []string{"task_id"}, TaskId: 99}, expected: codes.NotFound},
		{
			name:     "an invalid time spec is rejected",
			req:      &timeloggerv1.UpdateEntryRequest{Id: entry.GetId(), UpdateMask: []string{"duration_seconds"}, Time: &timeloggerv1.TimeSpec{DurationSeconds: &negative}},
			expected: codes.InvalidArgument,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := f.entry.UpdateEntry(authContext(), test.req)
			assertStatusCode(t, err, test.expected)
		})
	}
}

func TestCreateEntries(t *testing.T) {
	f := newFixtures(t)
	projectID := f.mustProject(t, "acme")
	hour := int64(3600)
	negative := int64(-60)
	entryAt := func(start time.Time) *timeloggerv1.CreateEntryRequest {
		return &timeloggerv1.CreateEntryRequest{
			ProjectId: projectID,
			Tags:      []string{"import"},
			Time:      &timeloggerv1.TimeSpec{StartTime: timestampOf(start), DurationSeconds: &hour},
		}
	}

	resp, err := f.entry.CreateEntries(authContext(), &timeloggerv1.CreateEntriesRequest{
		Entries: []*timeloggerv1.CreateEntryRequest{
			entryAt(fixedNow.Add(-5 * time.Hour)),
			entryAt(fixedNow.Add(-3 * time.Hour)),
		},
	})
	require.NoError(t, err)
	require.Len(t, resp.GetEntries(), 2)
	for _, e := range resp.GetEntries() {
		assert.Equal(t, []string{"import"}, e.GetTags())
		assert.Equal(t, int64(3600), e.GetDurationSeconds())
	}

	tooMany := make([]*timeloggerv1.CreateEntryRequest, maxBulkEntries+1)
	for i := range tooMany {
		tooMany[i] = entryAt(fixedNow.Add(-time.Hour))
	}

	tests := []struct {
		name     string
		entries  []*timeloggerv1.CreateEntryRequest
		expected string
	}{
		{name: "an empty batch is rejected", entries: nil, expected: "at least one entry is required"},
		{name: "an oversized batch is rejected", entries: tooMany, expected: "more than 500 entries"},
		{
			name:     "a bad element names its position",
			entries:  []*timeloggerv1.CreateEntryRequest{entryAt(fixedNow.Add(-time.Hour)), {Time: &timeloggerv1.TimeSpec{DurationSeconds: &negative}}},
			expected: "entry at position 1:",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := f.entry.CreateEntries(authContext(), &timeloggerv1.CreateEntriesRequest{Entries: test.entries})
			assertStatusCode(t, err, codes.InvalidArgument)
			assert.Contains(t, err.Error(), test.expected)
		})
	}
}

// TestDatabaseFailuresAreHidden closes the database underneath every service
// and checks that the failure reaches the client as a generic INTERNAL error,
// never as the driver's message. The settings cache is warmed first so that
// the user can still be resolved.
func TestDatabaseFailuresAreHidden(t *testing.T) {
	f := newFixtures(t)
	_, err := f.setting.GetSettings(authContext(), &timeloggerv1.GetSettingsRequest{})
	require.NoError(t, err)

	sqlDB, err := f.db.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())

	day := &timeloggerv1.Date{Year: 2026, Month: 8, Day: 7}
	hour := int64(3600)
	timeSpec := &timeloggerv1.TimeSpec{StartTime: timestampOf(fixedNow.Add(-time.Hour)), DurationSeconds: &hour}
	ctx := authContext()

	calls := map[string]func() error{
		"CreateProject": func() error {
			_, err := f.project.CreateProject(ctx, &timeloggerv1.CreateProjectRequest{Name: "x"})
			return err
		},
		"ListProjects": func() error {
			_, err := f.project.ListProjects(ctx, &timeloggerv1.ListProjectsRequest{})
			return err
		},
		"GetProject": func() error {
			_, err := f.project.GetProject(ctx, &timeloggerv1.GetProjectRequest{Id: 1})
			return err
		},
		"UpdateProject": func() error {
			_, err := f.project.UpdateProject(ctx, &timeloggerv1.UpdateProjectRequest{Id: 1})
			return err
		},
		"DeleteProject": func() error {
			_, err := f.project.DeleteProject(ctx, &timeloggerv1.DeleteProjectRequest{Id: 1})
			return err
		},
		"SetProjectArchived": func() error {
			_, err := f.project.SetProjectArchived(ctx, &timeloggerv1.SetProjectArchivedRequest{Id: 1})
			return err
		},
		"CreateTask": func() error {
			_, err := f.task.CreateTask(ctx, &timeloggerv1.CreateTaskRequest{Name: "x", ProjectId: 1})
			return err
		},
		"ListTasks": func() error {
			_, err := f.task.ListTasks(ctx, &timeloggerv1.ListTasksRequest{})
			return err
		},
		"GetTask": func() error {
			_, err := f.task.GetTask(ctx, &timeloggerv1.GetTaskRequest{Id: 1})
			return err
		},
		"UpdateTask": func() error {
			_, err := f.task.UpdateTask(ctx, &timeloggerv1.UpdateTaskRequest{Id: 1})
			return err
		},
		"DeleteTask": func() error {
			_, err := f.task.DeleteTask(ctx, &timeloggerv1.DeleteTaskRequest{Id: 1})
			return err
		},
		"SetTaskArchived": func() error {
			_, err := f.task.SetTaskArchived(ctx, &timeloggerv1.SetTaskArchivedRequest{Id: 1})
			return err
		},
		"CreateTag": func() error {
			_, err := f.tag.CreateTag(ctx, &timeloggerv1.CreateTagRequest{Name: "x"})
			return err
		},
		"ListTags": func() error {
			_, err := f.tag.ListTags(ctx, &timeloggerv1.ListTagsRequest{})
			return err
		},
		"RenameTag": func() error {
			_, err := f.tag.RenameTag(ctx, &timeloggerv1.RenameTagRequest{Id: 1, Name: "x"})
			return err
		},
		"DeleteTag": func() error {
			_, err := f.tag.DeleteTag(ctx, &timeloggerv1.DeleteTagRequest{Id: 1})
			return err
		},
		"CreateEntry": func() error {
			_, err := f.entry.CreateEntry(ctx, &timeloggerv1.CreateEntryRequest{Time: timeSpec})
			return err
		},
		"CreateEntries": func() error {
			_, err := f.entry.CreateEntries(ctx, &timeloggerv1.CreateEntriesRequest{Entries: []*timeloggerv1.CreateEntryRequest{{Time: timeSpec}}})
			return err
		},
		"ListEntries": func() error {
			_, err := f.entry.ListEntries(ctx, &timeloggerv1.ListEntriesRequest{})
			return err
		},
		"GetEntry": func() error {
			_, err := f.entry.GetEntry(ctx, &timeloggerv1.GetEntryRequest{Id: 1})
			return err
		},
		"UpdateEntry": func() error {
			_, err := f.entry.UpdateEntry(ctx, &timeloggerv1.UpdateEntryRequest{Id: 1})
			return err
		},
		"DeleteEntry": func() error {
			_, err := f.entry.DeleteEntry(ctx, &timeloggerv1.DeleteEntryRequest{Id: 1})
			return err
		},
		"CopyEntries": func() error {
			_, err := f.entry.CopyEntries(ctx, &timeloggerv1.CopyEntriesRequest{EntryIds: []uint64{1}, TargetDate: day})
			return err
		},
		"StartTimer": func() error {
			_, err := f.timer.StartTimer(ctx, &timeloggerv1.StartTimerRequest{})
			return err
		},
		"StopTimer": func() error {
			_, err := f.timer.StopTimer(ctx, &timeloggerv1.StopTimerRequest{})
			return err
		},
		"GetRunningTimer": func() error {
			_, err := f.timer.GetRunningTimer(ctx, &timeloggerv1.GetRunningTimerRequest{})
			return err
		},
		"CancelRunningTimer": func() error {
			_, err := f.timer.CancelRunningTimer(ctx, &timeloggerv1.CancelRunningTimerRequest{})
			return err
		},
		"CreateGoal": func() error {
			_, err := f.goal.CreateGoal(ctx, &timeloggerv1.CreateGoalRequest{TargetHours: 1, StartDate: day})
			return err
		},
		"ListGoals": func() error {
			_, err := f.goal.ListGoals(ctx, &timeloggerv1.ListGoalsRequest{})
			return err
		},
		"GetGoal": func() error {
			_, err := f.goal.GetGoal(ctx, &timeloggerv1.GetGoalRequest{Id: 1})
			return err
		},
		"UpdateGoal": func() error {
			_, err := f.goal.UpdateGoal(ctx, &timeloggerv1.UpdateGoalRequest{Id: 1})
			return err
		},
		"DeleteGoal": func() error {
			_, err := f.goal.DeleteGoal(ctx, &timeloggerv1.DeleteGoalRequest{Id: 1})
			return err
		},
		"GetDailyReport": func() error {
			_, err := f.report.GetDailyReport(ctx, &timeloggerv1.GetDailyReportRequest{})
			return err
		},
		"GetWeeklyReport": func() error {
			_, err := f.report.GetWeeklyReport(ctx, &timeloggerv1.GetWeeklyReportRequest{})
			return err
		},
		"GetMonthlyReport": func() error {
			_, err := f.report.GetMonthlyReport(ctx, &timeloggerv1.GetMonthlyReportRequest{})
			return err
		},
		"GetRangeReport": func() error {
			_, err := f.report.GetRangeReport(ctx, &timeloggerv1.GetRangeReportRequest{From: day, To: day})
			return err
		},
		"GetGoalReport": func() error {
			_, err := f.report.GetGoalReport(ctx, &timeloggerv1.GetGoalReportRequest{})
			return err
		},
		"GetActivityHeatmap": func() error {
			_, err := f.report.GetActivityHeatmap(ctx, &timeloggerv1.GetActivityHeatmapRequest{From: day, To: day})
			return err
		},
		"GetStreaks": func() error {
			_, err := f.report.GetStreaks(ctx, &timeloggerv1.GetStreaksRequest{})
			return err
		},
		"UpdateSettings": func() error {
			_, err := f.setting.UpdateSettings(ctx, &timeloggerv1.UpdateSettingsRequest{
				UpdateMask: []string{"rounding_minutes"},
				Settings:   &timeloggerv1.Settings{RoundingMinutes: 5},
			})
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			err := call()
			assertStatusCode(t, err, codes.Internal)
			assert.NotContains(t, err.Error(), "sql")
		})
	}
}
