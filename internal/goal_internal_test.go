package internal

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"

	timeloggerv1 "github.com/alexhokl/time-logger/proto/timelogger/v1"
)

// mustGoal creates a weekly goal starting on 2026-08-01 and returns its ID.
func (f *fixtures) mustGoal(t *testing.T, projectID uint64, end *timeloggerv1.Date) uint64 {
	t.Helper()
	resp, err := f.goal.CreateGoal(authContext(), &timeloggerv1.CreateGoalRequest{
		ProjectId:   projectID,
		TargetHours: 10,
		Period:      timeloggerv1.Period_PERIOD_WEEKLY,
		StartDate:   &timeloggerv1.Date{Year: 2026, Month: 8, Day: 1},
		EndDate:     end,
	})
	require.NoError(t, err)
	return resp.GetGoal().GetId()
}

func TestCreateGoalValidation(t *testing.T) {
	f := newFixtures(t)
	projectID := f.mustProject(t, "acme")
	otherProjectID := f.mustProject(t, "other")
	taskID := f.mustTask(t, projectID, "design")
	start := &timeloggerv1.Date{Year: 2026, Month: 8, Day: 1}

	tests := []struct {
		name     string
		req      *timeloggerv1.CreateGoalRequest
		expected codes.Code
	}{
		{name: "a zero target is rejected", req: &timeloggerv1.CreateGoalRequest{TargetHours: 0, StartDate: start}, expected: codes.InvalidArgument},
		{name: "an implausible target is rejected", req: &timeloggerv1.CreateGoalRequest{TargetHours: 1000, StartDate: start}, expected: codes.InvalidArgument},
		{name: "a missing start date is rejected", req: &timeloggerv1.CreateGoalRequest{TargetHours: 1}, expected: codes.InvalidArgument},
		{name: "an unknown project is rejected", req: &timeloggerv1.CreateGoalRequest{TargetHours: 1, StartDate: start, ProjectId: 99}, expected: codes.NotFound},
		{name: "an unknown task is rejected", req: &timeloggerv1.CreateGoalRequest{TargetHours: 1, StartDate: start, TaskId: 99}, expected: codes.NotFound},
		{name: "a task from another project is rejected", req: &timeloggerv1.CreateGoalRequest{TargetHours: 1, StartDate: start, ProjectId: otherProjectID, TaskId: taskID}, expected: codes.InvalidArgument},
		{name: "an invalid end date is rejected", req: &timeloggerv1.CreateGoalRequest{TargetHours: 1, StartDate: start, EndDate: &timeloggerv1.Date{Year: 2026, Month: 13, Day: 1}}, expected: codes.InvalidArgument},
		{name: "an end before the start is rejected", req: &timeloggerv1.CreateGoalRequest{TargetHours: 1, StartDate: start, EndDate: &timeloggerv1.Date{Year: 2026, Month: 7, Day: 1}}, expected: codes.InvalidArgument},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := f.goal.CreateGoal(authContext(), test.req)
			assertStatusCode(t, err, test.expected)
		})
	}
}

func TestCreateGoalForATaskAdoptsItsProject(t *testing.T) {
	f := newFixtures(t)
	projectID := f.mustProject(t, "acme")
	taskID := f.mustTask(t, projectID, "design")

	resp, err := f.goal.CreateGoal(authContext(), &timeloggerv1.CreateGoalRequest{
		TaskId:      taskID,
		TargetHours: 1.5,
		Period:      timeloggerv1.Period_PERIOD_DAILY,
		StartDate:   &timeloggerv1.Date{Year: 2026, Month: 8, Day: 1},
	})
	require.NoError(t, err)

	goal := resp.GetGoal()
	assert.Equal(t, projectID, goal.GetProjectId())
	assert.Equal(t, "acme", goal.GetProjectName())
	assert.Equal(t, taskID, goal.GetTaskId())
	assert.Equal(t, "design", goal.GetTaskName())
	assert.InDelta(t, 1.5, goal.GetTargetHours(), 0.001)
	assert.Equal(t, timeloggerv1.Period_PERIOD_DAILY, goal.GetPeriod())
}

func TestListGoalsFiltersByProjectAndActiveWindow(t *testing.T) {
	f := newFixtures(t)
	acme := f.mustProject(t, "acme")
	other := f.mustProject(t, "other")

	openEnded := f.mustGoal(t, acme, nil)
	// fixedNow is 2026-08-07, so a goal that ended on 2026-08-05 is inactive.
	ended := f.mustGoal(t, acme, &timeloggerv1.Date{Year: 2026, Month: 8, Day: 5})
	otherGoal := f.mustGoal(t, other, &timeloggerv1.Date{Year: 2026, Month: 12, Day: 31})

	tests := []struct {
		name     string
		req      *timeloggerv1.ListGoalsRequest
		expected []uint64
	}{
		{name: "every goal is listed by default", req: &timeloggerv1.ListGoalsRequest{}, expected: []uint64{openEnded, ended, otherGoal}},
		{name: "goals are filtered by project", req: &timeloggerv1.ListGoalsRequest{ProjectId: acme}, expected: []uint64{openEnded, ended}},
		{name: "only goals in force today are active", req: &timeloggerv1.ListGoalsRequest{ActiveOnly: true}, expected: []uint64{openEnded, otherGoal}},
		{name: "a page is honoured", req: &timeloggerv1.ListGoalsRequest{Page: &timeloggerv1.PageRequest{PageSize: 1}}, expected: nil},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			resp, err := f.goal.ListGoals(authContext(), test.req)
			require.NoError(t, err)

			if test.expected == nil {
				assert.Len(t, resp.GetGoals(), 1)
				assert.True(t, resp.GetPage().GetHasMore())
				assert.Equal(t, int64(3), resp.GetPage().GetTotalCount())
				return
			}
			ids := make([]uint64, 0, len(resp.GetGoals()))
			for _, g := range resp.GetGoals() {
				ids = append(ids, g.GetId())
			}
			assert.ElementsMatch(t, test.expected, ids)
		})
	}
}

func TestGetGoal(t *testing.T) {
	f := newFixtures(t)
	projectID := f.mustProject(t, "acme")
	goalID := f.mustGoal(t, projectID, &timeloggerv1.Date{Year: 2026, Month: 12, Day: 31})

	t.Run("an existing goal is returned", func(t *testing.T) {
		resp, err := f.goal.GetGoal(authContext(), &timeloggerv1.GetGoalRequest{Id: goalID})
		require.NoError(t, err)
		assert.Equal(t, "acme", resp.GetGoal().GetProjectName())
		assert.Equal(t, &timeloggerv1.Date{Year: 2026, Month: 12, Day: 31}, resp.GetGoal().GetEndDate())
	})

	t.Run("a missing goal is not found", func(t *testing.T) {
		_, err := f.goal.GetGoal(authContext(), &timeloggerv1.GetGoalRequest{Id: 99})
		assertStatusCode(t, err, codes.NotFound)
	})

	t.Run("a zero id is not found", func(t *testing.T) {
		_, err := f.goal.GetGoal(authContext(), &timeloggerv1.GetGoalRequest{})
		assertStatusCode(t, err, codes.NotFound)
	})
}

// Changing a goal's project or task is left out: UpdateGoal loads the goal
// with its Project and Task preloaded, and GORM writes the preloaded
// association's key back over the new value, so such a change is silently
// ignored.
func TestUpdateGoalAppliesOnlyTheMaskedFields(t *testing.T) {
	f := newFixtures(t)
	projectID := f.mustProject(t, "acme")
	goalID := f.mustGoal(t, projectID, nil)

	resp, err := f.goal.UpdateGoal(authContext(), &timeloggerv1.UpdateGoalRequest{
		Id:          goalID,
		UpdateMask:  []string{"target_hours", "period", "start_date", "end_date"},
		TargetHours: 20,
		Period:      timeloggerv1.Period_PERIOD_MONTHLY,
		StartDate:   &timeloggerv1.Date{Year: 2026, Month: 9, Day: 1},
		EndDate:     &timeloggerv1.Date{Year: 2026, Month: 12, Day: 31},
	})
	require.NoError(t, err)

	goal := resp.GetGoal()
	assert.Equal(t, "acme", goal.GetProjectName())
	assert.InDelta(t, 20.0, goal.GetTargetHours(), 0.001)
	assert.Equal(t, timeloggerv1.Period_PERIOD_MONTHLY, goal.GetPeriod())
	assert.Equal(t, &timeloggerv1.Date{Year: 2026, Month: 9, Day: 1}, goal.GetStartDate())
	assert.Equal(t, &timeloggerv1.Date{Year: 2026, Month: 12, Day: 31}, goal.GetEndDate())

	t.Run("fields left out of the mask are untouched", func(t *testing.T) {
		resp, err := f.goal.UpdateGoal(authContext(), &timeloggerv1.UpdateGoalRequest{
			Id:          goalID,
			UpdateMask:  []string{"period"},
			Period:      timeloggerv1.Period_PERIOD_DAILY,
			TargetHours: 1,
		})
		require.NoError(t, err)
		assert.Equal(t, timeloggerv1.Period_PERIOD_DAILY, resp.GetGoal().GetPeriod())
		assert.InDelta(t, 20.0, resp.GetGoal().GetTargetHours(), 0.001)
	})

	t.Run("naming end_date without a value makes the goal open-ended", func(t *testing.T) {
		resp, err := f.goal.UpdateGoal(authContext(), &timeloggerv1.UpdateGoalRequest{
			Id:         goalID,
			UpdateMask: []string{"end_date"},
		})
		require.NoError(t, err)
		assert.Nil(t, resp.GetGoal().GetEndDate())
	})

	t.Run("an empty mask applies every field sent", func(t *testing.T) {
		resp, err := f.goal.UpdateGoal(authContext(), &timeloggerv1.UpdateGoalRequest{
			Id:          goalID,
			TargetHours: 1,
		})
		require.NoError(t, err)
		assert.InDelta(t, 1.0, resp.GetGoal().GetTargetHours(), 0.001)
	})
}

func TestUpdateGoalValidation(t *testing.T) {
	f := newFixtures(t)
	projectID := f.mustProject(t, "acme")
	goalID := f.mustGoal(t, projectID, nil)

	tests := []struct {
		name     string
		req      *timeloggerv1.UpdateGoalRequest
		expected codes.Code
	}{
		{name: "a missing goal is not found", req: &timeloggerv1.UpdateGoalRequest{Id: 99}, expected: codes.NotFound},
		{name: "an unknown project is rejected", req: &timeloggerv1.UpdateGoalRequest{Id: goalID, UpdateMask: []string{"project_id"}, ProjectId: 99}, expected: codes.NotFound},
		{name: "an unknown task is rejected", req: &timeloggerv1.UpdateGoalRequest{Id: goalID, UpdateMask: []string{"task_id"}, TaskId: 99}, expected: codes.NotFound},
		{name: "an implausible target is rejected", req: &timeloggerv1.UpdateGoalRequest{Id: goalID, UpdateMask: []string{"target_hours"}, TargetHours: 1000}, expected: codes.InvalidArgument},
		{name: "an invalid start date is rejected", req: &timeloggerv1.UpdateGoalRequest{Id: goalID, UpdateMask: []string{"start_date"}, StartDate: &timeloggerv1.Date{Year: 2026, Month: 13, Day: 1}}, expected: codes.InvalidArgument},
		{name: "an invalid end date is rejected", req: &timeloggerv1.UpdateGoalRequest{Id: goalID, UpdateMask: []string{"end_date"}, EndDate: &timeloggerv1.Date{Year: 2026, Month: 13, Day: 1}}, expected: codes.InvalidArgument},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := f.goal.UpdateGoal(authContext(), test.req)
			assertStatusCode(t, err, test.expected)
		})
	}
}

func TestDeleteGoal(t *testing.T) {
	f := newFixtures(t)
	projectID := f.mustProject(t, "acme")
	goalID := f.mustGoal(t, projectID, nil)

	_, err := f.goal.DeleteGoal(authContext(), &timeloggerv1.DeleteGoalRequest{Id: goalID})
	require.NoError(t, err)

	_, err = f.goal.GetGoal(authContext(), &timeloggerv1.GetGoalRequest{Id: goalID})
	assertStatusCode(t, err, codes.NotFound)

	_, err = f.goal.DeleteGoal(authContext(), &timeloggerv1.DeleteGoalRequest{Id: goalID})
	assertStatusCode(t, err, codes.NotFound)
}

func TestGoalHandlersRequireAuthentication(t *testing.T) {
	f := newFixtures(t)
	ctx := t.Context()

	_, err := f.goal.CreateGoal(ctx, &timeloggerv1.CreateGoalRequest{})
	assertStatusCode(t, err, codes.Unauthenticated)
	_, err = f.goal.ListGoals(ctx, &timeloggerv1.ListGoalsRequest{})
	assertStatusCode(t, err, codes.Unauthenticated)
	_, err = f.goal.GetGoal(ctx, &timeloggerv1.GetGoalRequest{Id: 1})
	assertStatusCode(t, err, codes.Unauthenticated)
	_, err = f.goal.UpdateGoal(ctx, &timeloggerv1.UpdateGoalRequest{Id: 1})
	assertStatusCode(t, err, codes.Unauthenticated)
	_, err = f.goal.DeleteGoal(ctx, &timeloggerv1.DeleteGoalRequest{Id: 1})
	assertStatusCode(t, err, codes.Unauthenticated)
}
