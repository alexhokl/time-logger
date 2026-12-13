package internal

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"

	timeloggerv1 "github.com/alexhokl/time-logger/proto/timelogger/v1"
)

func TestUpdateProject(t *testing.T) {
	f := newFixtures(t)
	projectID := f.mustProject(t, "acme")
	f.mustProject(t, "taken")

	t.Run("the masked fields are applied", func(t *testing.T) {
		resp, err := f.project.UpdateProject(authContext(), &timeloggerv1.UpdateProjectRequest{
			Id:         projectID,
			UpdateMask: []string{"name", "color"},
			Name:       "  acme corp ",
			Color:      " #4285F4 ",
		})
		require.NoError(t, err)
		assert.Equal(t, "acme corp", resp.GetProject().GetName())
		assert.Equal(t, "#4285F4", resp.GetProject().GetColor())
	})

	t.Run("a mask naming no known field changes nothing", func(t *testing.T) {
		resp, err := f.project.UpdateProject(authContext(), &timeloggerv1.UpdateProjectRequest{
			Id:         projectID,
			UpdateMask: []string{"archived"},
			Name:       "ignored",
		})
		require.NoError(t, err)
		assert.Equal(t, "acme corp", resp.GetProject().GetName())
	})

	tests := []struct {
		name     string
		req      *timeloggerv1.UpdateProjectRequest
		expected codes.Code
	}{
		{name: "a blank name is rejected", req: &timeloggerv1.UpdateProjectRequest{Id: projectID, UpdateMask: []string{"name"}, Name: " "}, expected: codes.InvalidArgument},
		{name: "a name already in use is rejected", req: &timeloggerv1.UpdateProjectRequest{Id: projectID, UpdateMask: []string{"name"}, Name: "taken"}, expected: codes.AlreadyExists},
		{name: "a missing project is not found", req: &timeloggerv1.UpdateProjectRequest{Id: 99, UpdateMask: []string{"name"}, Name: "x"}, expected: codes.NotFound},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := f.project.UpdateProject(authContext(), test.req)
			assertStatusCode(t, err, test.expected)
		})
	}
}

func TestListProjectsWithStats(t *testing.T) {
	f := newFixtures(t)
	projectID := f.mustProject(t, "acme")
	f.mustProject(t, "idle")
	f.mustEntry(t, projectID, fixedNow.Add(-3*time.Hour), time.Hour)
	f.mustEntry(t, projectID, fixedNow.Add(-2*time.Hour), 30*time.Minute)

	resp, err := f.project.ListProjects(authContext(), &timeloggerv1.ListProjectsRequest{IncludeStats: true})
	require.NoError(t, err)
	require.Len(t, resp.GetProjects(), 2)

	byName := map[string]*timeloggerv1.Project{}
	for _, p := range resp.GetProjects() {
		byName[p.GetName()] = p
	}
	assert.Equal(t, int64(2), byName["acme"].GetEntryCount())
	assert.Equal(t, int64(5400), byName["acme"].GetTotalSeconds())
	assert.Zero(t, byName["idle"].GetEntryCount())
}

func TestCreateTag(t *testing.T) {
	f := newFixtures(t)

	resp, err := f.tag.CreateTag(authContext(), &timeloggerv1.CreateTagRequest{Name: "  Billable "})
	require.NoError(t, err)
	assert.Equal(t, "billable", resp.GetTag().GetName())

	tests := []struct {
		name     string
		tagName  string
		expected codes.Code
	}{
		{name: "a blank name is rejected", tagName: "   ", expected: codes.InvalidArgument},
		{name: "a name differing only in case is a duplicate", tagName: "BILLABLE", expected: codes.AlreadyExists},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := f.tag.CreateTag(authContext(), &timeloggerv1.CreateTagRequest{Name: test.tagName})
			assertStatusCode(t, err, test.expected)
		})
	}
}

func TestListTagsWithStats(t *testing.T) {
	f := newFixtures(t)
	projectID := f.mustProject(t, "acme")
	f.mustEntry(t, projectID, fixedNow.Add(-3*time.Hour), time.Hour, "billable", "meeting")
	f.mustEntry(t, projectID, fixedNow.Add(-2*time.Hour), 30*time.Minute, "billable")
	_, err := f.tag.CreateTag(authContext(), &timeloggerv1.CreateTagRequest{Name: "unused"})
	require.NoError(t, err)

	resp, err := f.tag.ListTags(authContext(), &timeloggerv1.ListTagsRequest{IncludeStats: true})
	require.NoError(t, err)

	type stats struct {
		entries int64
		seconds int64
	}
	got := map[string]stats{}
	for _, tag := range resp.GetTags() {
		got[tag.GetName()] = stats{tag.GetEntryCount(), tag.GetTotalSeconds()}
	}
	assert.Equal(t, map[string]stats{
		"billable": {2, 5400},
		"meeting":  {1, 3600},
		"unused":   {0, 0},
	}, got)
}

func TestRenameAndDeleteTagValidation(t *testing.T) {
	f := newFixtures(t)
	resp, err := f.tag.CreateTag(authContext(), &timeloggerv1.CreateTagRequest{Name: "billable"})
	require.NoError(t, err)
	tagID := resp.GetTag().GetId()
	_, err = f.tag.CreateTag(authContext(), &timeloggerv1.CreateTagRequest{Name: "taken"})
	require.NoError(t, err)

	t.Run("a blank name is rejected", func(t *testing.T) {
		_, err := f.tag.RenameTag(authContext(), &timeloggerv1.RenameTagRequest{Id: tagID, Name: " "})
		assertStatusCode(t, err, codes.InvalidArgument)
	})
	t.Run("a name already in use is rejected", func(t *testing.T) {
		_, err := f.tag.RenameTag(authContext(), &timeloggerv1.RenameTagRequest{Id: tagID, Name: "Taken"})
		assertStatusCode(t, err, codes.AlreadyExists)
	})
	t.Run("renaming a missing tag is not found", func(t *testing.T) {
		_, err := f.tag.RenameTag(authContext(), &timeloggerv1.RenameTagRequest{Id: 99, Name: "x"})
		assertStatusCode(t, err, codes.NotFound)
	})
	t.Run("deleting a missing tag is not found", func(t *testing.T) {
		_, err := f.tag.DeleteTag(authContext(), &timeloggerv1.DeleteTagRequest{Id: 99})
		assertStatusCode(t, err, codes.NotFound)
	})
	t.Run("deleting tag zero is not found", func(t *testing.T) {
		_, err := f.tag.DeleteTag(authContext(), &timeloggerv1.DeleteTagRequest{})
		assertStatusCode(t, err, codes.NotFound)
	})
}

func TestCreateTaskValidation(t *testing.T) {
	f := newFixtures(t)
	projectID := f.mustProject(t, "acme")
	f.mustTask(t, projectID, "design")

	tests := []struct {
		name     string
		req      *timeloggerv1.CreateTaskRequest
		expected codes.Code
	}{
		{name: "a blank name is rejected", req: &timeloggerv1.CreateTaskRequest{Name: " ", ProjectId: projectID}, expected: codes.InvalidArgument},
		{name: "a missing project id is rejected", req: &timeloggerv1.CreateTaskRequest{Name: "x"}, expected: codes.InvalidArgument},
		{name: "an unknown project is not found", req: &timeloggerv1.CreateTaskRequest{Name: "x", ProjectId: 99}, expected: codes.NotFound},
		{name: "a duplicate name in the project is rejected", req: &timeloggerv1.CreateTaskRequest{Name: "design", ProjectId: projectID}, expected: codes.AlreadyExists},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := f.task.CreateTask(authContext(), test.req)
			assertStatusCode(t, err, test.expected)
		})
	}
}

func TestGetTask(t *testing.T) {
	f := newFixtures(t)
	projectID := f.mustProject(t, "acme")
	taskID := f.mustTask(t, projectID, "design")
	seconds := int64(1800)
	_, err := f.entry.CreateEntry(authContext(), &timeloggerv1.CreateEntryRequest{
		TaskId: taskID,
		Time:   &timeloggerv1.TimeSpec{StartTime: timestampOf(fixedNow.Add(-time.Hour)), DurationSeconds: &seconds},
	})
	require.NoError(t, err)

	tests := []struct {
		name            string
		includeStats    bool
		expectedEntries int64
		expectedSeconds int64
	}{
		{name: "stats are omitted by default", includeStats: false},
		{name: "stats are included on request", includeStats: true, expectedEntries: 1, expectedSeconds: 1800},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			resp, err := f.task.GetTask(authContext(), &timeloggerv1.GetTaskRequest{Id: taskID, IncludeStats: test.includeStats})
			require.NoError(t, err)
			assert.Equal(t, "design", resp.GetTask().GetName())
			assert.Equal(t, "acme", resp.GetTask().GetProjectName())
			assert.Equal(t, test.expectedEntries, resp.GetTask().GetEntryCount())
			assert.Equal(t, test.expectedSeconds, resp.GetTask().GetTotalSeconds())
		})
	}

	t.Run("a missing task is not found", func(t *testing.T) {
		_, err := f.task.GetTask(authContext(), &timeloggerv1.GetTaskRequest{Id: 99})
		assertStatusCode(t, err, codes.NotFound)
	})
}

func TestListTasks(t *testing.T) {
	f := newFixtures(t)
	acme := f.mustProject(t, "acme")
	other := f.mustProject(t, "other")
	design := f.mustTask(t, acme, "design")
	archived := f.mustTask(t, acme, "archived")
	f.mustTask(t, other, "review")

	_, err := f.task.SetTaskArchived(authContext(), &timeloggerv1.SetTaskArchivedRequest{Id: archived, Archived: true})
	require.NoError(t, err)

	seconds := int64(600)
	_, err = f.entry.CreateEntry(authContext(), &timeloggerv1.CreateEntryRequest{
		TaskId: design,
		Time:   &timeloggerv1.TimeSpec{StartTime: timestampOf(fixedNow.Add(-time.Hour)), DurationSeconds: &seconds},
	})
	require.NoError(t, err)

	tests := []struct {
		name     string
		req      *timeloggerv1.ListTasksRequest
		expected []string
	}{
		{name: "archived tasks are hidden by default", req: &timeloggerv1.ListTasksRequest{}, expected: []string{"design", "review"}},
		{name: "archived tasks are listed on request", req: &timeloggerv1.ListTasksRequest{IncludeArchived: true}, expected: []string{"archived", "design", "review"}},
		{name: "tasks are filtered by project", req: &timeloggerv1.ListTasksRequest{ProjectId: acme, IncludeArchived: true}, expected: []string{"archived", "design"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			resp, err := f.task.ListTasks(authContext(), test.req)
			require.NoError(t, err)
			names := make([]string, 0, len(resp.GetTasks()))
			for _, task := range resp.GetTasks() {
				names = append(names, task.GetName())
			}
			assert.Equal(t, test.expected, names)
		})
	}

	t.Run("stats are included on request", func(t *testing.T) {
		resp, err := f.task.ListTasks(authContext(), &timeloggerv1.ListTasksRequest{ProjectId: acme, IncludeStats: true})
		require.NoError(t, err)
		require.Len(t, resp.GetTasks(), 1)
		assert.Equal(t, int64(1), resp.GetTasks()[0].GetEntryCount())
		assert.Equal(t, int64(600), resp.GetTasks()[0].GetTotalSeconds())
	})
}

func TestSetTaskArchived(t *testing.T) {
	f := newFixtures(t)
	projectID := f.mustProject(t, "acme")
	taskID := f.mustTask(t, projectID, "design")

	for _, archived := range []bool{true, false} {
		resp, err := f.task.SetTaskArchived(authContext(), &timeloggerv1.SetTaskArchivedRequest{Id: taskID, Archived: archived})
		require.NoError(t, err)
		assert.Equal(t, archived, resp.GetTask().GetArchived())

		got, err := f.task.GetTask(authContext(), &timeloggerv1.GetTaskRequest{Id: taskID})
		require.NoError(t, err)
		assert.Equal(t, archived, got.GetTask().GetArchived())
	}

	_, err := f.task.SetTaskArchived(authContext(), &timeloggerv1.SetTaskArchivedRequest{Id: 99, Archived: true})
	assertStatusCode(t, err, codes.NotFound)
}

func TestUpdateTaskValidation(t *testing.T) {
	f := newFixtures(t)
	projectID := f.mustProject(t, "acme")
	taskID := f.mustTask(t, projectID, "design")
	f.mustTask(t, projectID, "taken")

	t.Run("a rename is applied", func(t *testing.T) {
		resp, err := f.task.UpdateTask(authContext(), &timeloggerv1.UpdateTaskRequest{Id: taskID, UpdateMask: []string{"name"}, Name: " build "})
		require.NoError(t, err)
		assert.Equal(t, "build", resp.GetTask().GetName())
	})

	t.Run("naming the current project changes nothing", func(t *testing.T) {
		resp, err := f.task.UpdateTask(authContext(), &timeloggerv1.UpdateTaskRequest{Id: taskID, UpdateMask: []string{"project_id"}, ProjectId: projectID})
		require.NoError(t, err)
		assert.Equal(t, "build", resp.GetTask().GetName())
	})

	tests := []struct {
		name     string
		req      *timeloggerv1.UpdateTaskRequest
		expected codes.Code
	}{
		{name: "a missing task is not found", req: &timeloggerv1.UpdateTaskRequest{Id: 99, UpdateMask: []string{"name"}, Name: "x"}, expected: codes.NotFound},
		{name: "a blank name is rejected", req: &timeloggerv1.UpdateTaskRequest{Id: taskID, UpdateMask: []string{"name"}, Name: " "}, expected: codes.InvalidArgument},
		{name: "a name already in use is rejected", req: &timeloggerv1.UpdateTaskRequest{Id: taskID, UpdateMask: []string{"name"}, Name: "taken"}, expected: codes.AlreadyExists},
		{name: "an unknown project is not found", req: &timeloggerv1.UpdateTaskRequest{Id: taskID, UpdateMask: []string{"project_id"}, ProjectId: 99}, expected: codes.NotFound},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := f.task.UpdateTask(authContext(), test.req)
			assertStatusCode(t, err, test.expected)
		})
	}
}

func TestMonthlyReportCoversTheCalendarMonth(t *testing.T) {
	f := newFixtures(t)
	f.mustSetTimezone(t, "UTC")
	projectID := f.mustProject(t, "acme")
	f.mustEntry(t, projectID, time.Date(2026, 8, 1, 9, 0, 0, 0, time.UTC), time.Hour)
	f.mustEntry(t, projectID, time.Date(2026, 8, 31, 9, 0, 0, 0, time.UTC), time.Hour)
	f.mustEntry(t, projectID, time.Date(2026, 9, 1, 9, 0, 0, 0, time.UTC), time.Hour)

	resp, err := f.report.GetMonthlyReport(authContext(), &timeloggerv1.GetMonthlyReportRequest{
		Date: &timeloggerv1.Date{Year: 2026, Month: 8, Day: 15},
	})
	require.NoError(t, err)

	report := resp.GetReport()
	assert.Equal(t, &timeloggerv1.Date{Year: 2026, Month: 8, Day: 1}, report.GetFrom())
	assert.Equal(t, &timeloggerv1.Date{Year: 2026, Month: 8, Day: 31}, report.GetTo())
	assert.Equal(t, int64(7200), report.GetTotalSeconds())
	assert.Equal(t, int64(2), report.GetEntryCount())
}

func TestReportsRejectAnInvalidDate(t *testing.T) {
	f := newFixtures(t)
	invalidDate := &timeloggerv1.Date{Year: 2026, Month: 13, Day: 1}
	valid := &timeloggerv1.Date{Year: 2026, Month: 8, Day: 1}

	tests := []struct {
		name string
		call func() error
	}{
		{name: "daily", call: func() error {
			_, err := f.report.GetDailyReport(authContext(), &timeloggerv1.GetDailyReportRequest{Date: invalidDate})
			return err
		}},
		{name: "weekly", call: func() error {
			_, err := f.report.GetWeeklyReport(authContext(), &timeloggerv1.GetWeeklyReportRequest{Date: invalidDate})
			return err
		}},
		{name: "monthly", call: func() error {
			_, err := f.report.GetMonthlyReport(authContext(), &timeloggerv1.GetMonthlyReportRequest{Date: invalidDate})
			return err
		}},
		{name: "range with an invalid start", call: func() error {
			_, err := f.report.GetRangeReport(authContext(), &timeloggerv1.GetRangeReportRequest{From: invalidDate, To: valid})
			return err
		}},
		{name: "range with an invalid end", call: func() error {
			_, err := f.report.GetRangeReport(authContext(), &timeloggerv1.GetRangeReportRequest{From: valid, To: invalidDate})
			return err
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assertStatusCode(t, test.call(), codes.InvalidArgument)
		})
	}
}

func TestCatalogHandlersRequireAuthentication(t *testing.T) {
	f := newFixtures(t)
	ctx := t.Context()

	calls := map[string]func() error{
		"UpdateProject": func() error {
			_, err := f.project.UpdateProject(ctx, &timeloggerv1.UpdateProjectRequest{Id: 1})
			return err
		},
		"CreateTag": func() error {
			_, err := f.tag.CreateTag(ctx, &timeloggerv1.CreateTagRequest{Name: "x"})
			return err
		},
		"GetTask": func() error {
			_, err := f.task.GetTask(ctx, &timeloggerv1.GetTaskRequest{Id: 1})
			return err
		},
		"ListTasks": func() error {
			_, err := f.task.ListTasks(ctx, &timeloggerv1.ListTasksRequest{})
			return err
		},
		"SetTaskArchived": func() error {
			_, err := f.task.SetTaskArchived(ctx, &timeloggerv1.SetTaskArchivedRequest{Id: 1})
			return err
		},
		"GetMonthlyReport": func() error {
			_, err := f.report.GetMonthlyReport(ctx, &timeloggerv1.GetMonthlyReportRequest{})
			return err
		},
		"GetRangeReport": func() error {
			_, err := f.report.GetRangeReport(ctx, &timeloggerv1.GetRangeReportRequest{})
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			assertStatusCode(t, call(), codes.Unauthenticated)
		})
	}
}
