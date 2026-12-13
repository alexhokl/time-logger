package cmd

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/alexhokl/time-logger/internal"
)

// TestCommands runs each client command against a real server. The steps
// share one database, so they run in order and build on each other.
//
// Instants are given with an explicit UTC offset and the user's timezone is
// set to UTC first, so the day an entry falls on does not depend on the
// timezone of the machine running the test.
func TestCommands(t *testing.T) {
	c := newCLI(t)

	steps := []struct {
		name     string
		args     []string
		expected []string
	}{
		{"get settings shows the defaults", []string{"get", "settings"}, []string{internal.DefaultTimezone, "Monday", "off", "(none)"}},
		{"set the timezone to UTC", []string{"update", "settings", "--timezone", "UTC"}, []string{"UTC"}},
		{"list projects when empty", []string{"list", "projects"}, []string{"No results."}},
		{"create project", []string{"create", "project", "acme", "--color", "#4285F4"}, []string{"acme", "#4285F4"}},
		{"create project to delete", []string{"create", "project", "spare"}, []string{"spare"}},
		{"create task", []string{"create", "task", "design", "--project", "1"}, []string{"design", "acme"}},
		{"create task to delete", []string{"create", "task", "spare-task", "-p", "1"}, []string{"spare-task"}},
		{"create tag", []string{"create", "tag", "Billable"}, []string{"billable"}},
		{"create tag to delete", []string{"create", "tag", "scratch"}, []string{"scratch"}},
		{
			"create entry from start and end",
			[]string{"create", "entry", "standup", "--start", "2026-08-03T09:00:00Z", "--end", "2026-08-03T10:30:00Z", "-p", "1", "-t", "1", "--tag", "billable"},
			[]string{"standup", "1h30m", "acme", "design", "billable"},
		},
		{
			"create entry from a date and a duration",
			[]string{"create", "entry", "-m", "planning", "--date", "2026-08-04", "--duration", "45"},
			[]string{"planning", "45m"},
		},
		{"list entries", []string{"list", "entries"}, []string{"standup", "planning", "Total: 2h15m across 2 entries"}},
		{
			"list entries with filters",
			[]string{"list", "entries", "--from", "2026-08-01", "--to", "2026-08-31", "-p", "1", "-t", "1", "--tag", "billable", "--search", "stand", "--asc", "-n", "10", "--offset", "0"},
			[]string{"standup", "Total: 1h30m across 1 entries"},
		},
		{"get entry", []string{"get", "entry", "1"}, []string{"standup", "1h30m"}},
		{"update entry", []string{"update", "entry", "2", "-m", "sprint planning", "-p", "1", "--tag", "meeting", "--duration", "1h"}, []string{"sprint planning", "1h", "meeting", "acme"}},
		{"update entry date", []string{"update", "entry", "2", "--date", "2026-08-05", "--duration", "1h"}, []string{"sprint planning"}},
		{"copy entries", []string{"copy", "entries", "1", "--to", "2026-08-06"}, []string{"standup", "1h30m"}},
		{"list entries as csv", []string{"list", "entries", "--format", "csv", "--fields", "id,description,seconds"}, []string{"id,description,seconds", "standup,5400"}},
		{"list projects", []string{"list", "projects"}, []string{"ID", "NAME", "acme", "spare"}},
		{"list projects with stats", []string{"list", "project", "--all", "--stats"}, []string{"acme", "4h"}},
		{"update project", []string{"update", "project", "1", "--name", "acme corp", "--color", "#000000"}, []string{"acme corp", "#000000"}},
		{"archive project", []string{"archive", "2"}, []string{"spare", "yes"}},
		{"archived projects are hidden", []string{"list", "projects"}, []string{"acme corp"}},
		{"unarchive project", []string{"archive", "2", "--undo"}, []string{"spare", "no"}},
		{"list tasks", []string{"list", "tasks", "-p", "1", "--all", "--stats"}, []string{"design", "spare-task", "acme corp"}},
		{"update task", []string{"update", "task", "1", "--name", "build"}, []string{"build"}},
		{"move task", []string{"update", "task", "2", "-p", "2"}, []string{"spare-task", "spare"}},
		{"list tags", []string{"list", "tags", "--stats"}, []string{"billable", "meeting", "scratch"}},
		{"rename tag", []string{"update", "tag", "2", "--name", "Draft"}, []string{"draft"}},
		{"start timer", []string{"start", "writing", "-p", "1", "--tag", "deep"}, []string{"writing", "yes"}},
		{"status shows the running timer", []string{"status"}, []string{"writing", "yes"}},
		{"stop timer and rename it", []string{"stop", "-m", "writing docs"}, []string{"writing docs", "no"}},
		{"status without a timer", []string{"status"}, []string{"No timer is running."}},
		{"start backdated timer", []string{"start", "--description", "reading", "--at", "2026-08-03T11:00:00Z"}, []string{"reading"}},
		{"cancel timer", []string{"cancel"}, []string{"Timer cancelled."}},
		{"status without a timer as csv", []string{"status", "--format", "csv"}, []string{"id,date,start,end,duration"}},
		{
			"create goal",
			[]string{"create", "goal", "-p", "1", "--hours", "10", "--period", "weekly", "--from", "2026-08-01", "--until", "2026-12-31"},
			[]string{"acme corp", "10.0h", "weekly", "2026-08-01", "2026-12-31"},
		},
		{"create task goal", []string{"create", "goal", "-t", "1", "--hours", "1", "--period", "daily", "--from", "2026-08-01"}, []string{"acme corp / build", "daily"}},
		{"create goal for all work", []string{"create", "goal", "--hours", "100", "--period", "monthly", "--from", "2026-08-01"}, []string{"(all work)", "monthly"}},
		{"list goals", []string{"list", "goals", "-p", "1"}, []string{"acme corp", "weekly", "daily"}},
		{"list active goals", []string{"list", "goal", "--active"}, []string{"(all work)"}},
		{"report goals", []string{"report", "goals", "--date", "2026-08-03"}, []string{"acme corp", "2026-08-03 to 2026-08-09", "10h", "4h", "6h"}},
		{"report goals for one project", []string{"report", "goals", "--date", "2026-08-03", "-p", "1"}, []string{"acme corp / build", "+30m"}},
		{"daily report", []string{"report", "daily", "--date", "2026-08-03"}, []string{"acme corp", "1h30m", "2026-08-03 to 2026-08-03 (UTC)"}},
		{"weekly report by task", []string{"report", "weekly", "--date", "2026-08-03", "-g", "task"}, []string{"build", "2026-08-03 to 2026-08-09", "Total: 4h"}},
		{"monthly report by tag", []string{"report", "monthly", "--date", "2026-08-03", "--group-by", "tag", "--tag", "billable"}, []string{"billable", "2026-08-01 to 2026-08-31"}},
		{"range report by day", []string{"report", "range", "--from", "2026-08-01", "--to", "2026-08-31", "-g", "day", "-p", "1", "-t", "1"}, []string{"2026-08-03", "2026-08-06"}},
		{"daily report for today", []string{"report", "today"}, []string{"Total:"}},
		{"heatmap", []string{"report", "heatmap", "--from", "2026-08-01", "--to", "2026-08-07", "-p", "1"}, []string{"2026-08-03", "1h30m", "█", "Total: 4h"}},
		{"streaks", []string{"report", "streaks", "--from", "2026-08-01", "--to", "2026-08-31", "--minimum", "30"}, []string{"2026-08-05  2026-08-06  2     2h30m", "Active days: 3", "Current streak: none", "Longest streak: 2 days"}},
		{
			"update settings",
			[]string{"update", "settings", "--week-starts-on", "sunday", "--rounding", "15", "--default-project", "1"},
			[]string{"Sunday", "15 minutes", "acme corp (1)"},
		},
		{"delete goal", []string{"delete", "goal", "1"}, []string{"Deleted goal 1."}},
		{"delete entry", []string{"rm", "entry", "3"}, []string{"Deleted entry 3."}},
		{"delete task", []string{"delete", "task", "2"}, []string{"Deleted task 2."}},
		{"delete tag", []string{"delete", "tag", "2"}, []string{"Deleted tag 2."}},
		{"delete project", []string{"delete", "project", "2"}, []string{"Deleted project 2."}},
		// The settings cache is process-wide and keyed by user, so the
		// defaults are restored for the tests that follow.
		{
			"restore the default settings",
			[]string{"update", "settings", "--timezone", internal.DefaultTimezone, "--week-starts-on", "monday", "--rounding", "0", "--default-project", "0"},
			[]string{internal.DefaultTimezone, "Monday", "off", "(none)"},
		},
	}
	for _, step := range steps {
		t.Run(step.name, func(t *testing.T) {
			out, err := c.run(step.args...)
			require.NoError(t, err)
			assertContains(t, out, step.expected...)
		})
	}
}

// TestCommands_JSONOutput checks that --format json emits typed values and
// that --fields narrows them, including to a column the text table hides.
func TestCommands_JSONOutput(t *testing.T) {
	c := newCLI(t)
	c.mustRun("create", "project", "acme")

	var projects []map[string]any
	out := c.mustRun("list", "projects", "--format", "json", "--fields", "name,seconds")
	require.NoError(t, json.Unmarshal([]byte(out), &projects))
	assert.Equal(t, []map[string]any{{"name": "acme", "seconds": float64(0)}}, projects)

	var entries []map[string]any
	out = c.mustRun("status", "--format", "json")
	require.NoError(t, json.Unmarshal([]byte(out), &entries))
	assert.Empty(t, entries)
}

// TestCommands_ServerErrors checks that each command reports a failed call.
// Every identifier refers to a record that does not exist.
func TestCommands_ServerErrors(t *testing.T) {
	c := newCLI(t)

	tests := []struct {
		args     []string
		expected string
	}{
		{[]string{"get", "entry", "99"}, "NotFound"},
		{[]string{"create", "entry", "x", "--duration", "30", "-p", "99"}, "NotFound"},
		{[]string{"create", "project", " "}, "InvalidArgument"},
		{[]string{"create", "task", "x", "-p", "99"}, "NotFound"},
		{[]string{"create", "tag", " "}, "InvalidArgument"},
		{[]string{"create", "goal", "--hours", "1", "-p", "99"}, "NotFound"},
		{[]string{"update", "entry", "99", "-m", "x"}, "NotFound"},
		{[]string{"update", "project", "99", "--name", "x"}, "NotFound"},
		{[]string{"update", "task", "99", "--name", "x"}, "NotFound"},
		{[]string{"update", "tag", "99", "--name", "x"}, "NotFound"},
		{[]string{"update", "settings", "--timezone", "Mars/Olympus"}, "InvalidArgument"},
		{[]string{"delete", "entry", "99"}, "NotFound"},
		{[]string{"delete", "project", "99"}, "NotFound"},
		{[]string{"delete", "task", "99"}, "NotFound"},
		{[]string{"delete", "tag", "99"}, "NotFound"},
		{[]string{"delete", "goal", "99"}, "NotFound"},
		{[]string{"archive", "99"}, "NotFound"},
		{[]string{"copy", "entries", "99", "--to", "2026-08-01"}, "InvalidArgument"},
		{[]string{"stop"}, "FailedPrecondition"},
		{[]string{"cancel"}, "FailedPrecondition"},
		{[]string{"start", "x", "-p", "99"}, "NotFound"},
		{[]string{"report", "range", "--from", "2026-08-10", "--to", "2026-08-01"}, "InvalidArgument"},
		{[]string{"report", "daily", "--date", "0001-01-01"}, "InvalidArgument"},
		{[]string{"report", "weekly", "--date", "0001-01-01"}, "InvalidArgument"},
		{[]string{"report", "monthly", "--date", "0001-01-01"}, "InvalidArgument"},
		{[]string{"report", "goals", "--date", "0001-01-01"}, "InvalidArgument"},
		{[]string{"report", "heatmap", "--from", "2026-08-10", "--to", "2026-08-01"}, "InvalidArgument"},
		{[]string{"report", "streaks", "--from", "2026-08-10", "--to", "2026-08-01"}, "InvalidArgument"},
	}
	for _, test := range tests {
		t.Run(strings.Join(test.args, " "), func(t *testing.T) {
			_, err := c.run(test.args...)
			require.Error(t, err)
			assert.Contains(t, err.Error(), test.expected)
		})
	}
}

// TestCommands_InvalidArguments checks errors raised before any call is made.
func TestCommands_InvalidArguments(t *testing.T) {
	c := newCLI(t)

	tests := []struct {
		args     []string
		expected string
	}{
		{[]string{"list", "projects", "--format", "xml"}, "format must be one of"},
		{[]string{"get", "entry", "abc"}, "invalid id"},
		{[]string{"update", "entry", "0", "-m", "x"}, "invalid id"},
		{[]string{"update", "entry", "1"}, "nothing to update"},
		{[]string{"update", "entry", "1", "--start", "soon"}, "invalid time"},
		{[]string{"update", "project", "x"}, "invalid id"},
		{[]string{"update", "project", "1"}, "nothing to update"},
		{[]string{"update", "task", "x"}, "invalid id"},
		{[]string{"update", "task", "1"}, "nothing to update"},
		{[]string{"update", "tag", "x", "--name", "y"}, "invalid id"},
		{[]string{"update", "settings"}, "nothing to update"},
		{[]string{"update", "settings", "--week-starts-on", "someday"}, "invalid day"},
		{[]string{"delete", "entry", "x"}, "invalid id"},
		{[]string{"delete", "project", "x"}, "invalid id"},
		{[]string{"delete", "task", "x"}, "invalid id"},
		{[]string{"delete", "tag", "x"}, "invalid id"},
		{[]string{"delete", "goal", "x"}, "invalid id"},
		{[]string{"archive", "x"}, "invalid id"},
		{[]string{"copy", "entries", "x", "--to", "today"}, "invalid id"},
		{[]string{"copy", "entries", "1", "--to", "someday"}, "invalid date"},
		{[]string{"create", "entry", "x", "--duration", "soon"}, "invalid duration"},
		{[]string{"create", "entry", "x", "--date", "someday"}, "invalid date"},
		{[]string{"create", "entry", "x", "--end", "soon"}, "invalid time"},
		{[]string{"create", "goal", "--hours", "1", "--period", "yearly"}, "invalid period"},
		{[]string{"create", "goal", "--hours", "1", "--from", "someday"}, "invalid date"},
		{[]string{"create", "goal", "--hours", "1", "--until", "someday"}, "invalid date"},
		{[]string{"create", "task", "x"}, `required flag(s) "project" not set`},
		{[]string{"list", "entries", "--from", "someday"}, "invalid date"},
		{[]string{"list", "entries", "--to", "someday"}, "invalid date"},
		{[]string{"start", "--at", "soon"}, "invalid time"},
		{[]string{"stop", "--at", "soon"}, "invalid time"},
		{[]string{"report", "daily", "-g", "week"}, "invalid group-by"},
		{[]string{"report", "daily", "--date", "someday"}, "invalid date"},
		{[]string{"report", "weekly", "-g", "week"}, "invalid group-by"},
		{[]string{"report", "weekly", "--date", "someday"}, "invalid date"},
		{[]string{"report", "monthly", "-g", "week"}, "invalid group-by"},
		{[]string{"report", "monthly", "--date", "someday"}, "invalid date"},
		{[]string{"report", "range", "--from", "2026-08-01"}, `required flag(s) "to" not set`},
		{[]string{"report", "range", "--from", "2026-08-01", "--to", "2026-08-02", "-g", "week"}, "invalid group-by"},
		{[]string{"report", "range", "--from", "someday", "--to", "2026-08-02"}, "invalid date"},
		{[]string{"report", "range", "--from", "2026-08-01", "--to", "someday"}, "invalid date"},
		{[]string{"report", "goals", "--date", "someday"}, "invalid date"},
		{[]string{"report", "heatmap", "--from", "someday"}, "invalid date"},
		{[]string{"report", "heatmap", "--from", "2026-08-01", "--to", "someday"}, "invalid date"},
		{[]string{"report", "streaks", "--from", "someday"}, "invalid date"},
		{[]string{"report", "streaks", "--to", "someday"}, "invalid date"},
		{[]string{"report", "streaks", "--minimum", "soon"}, "invalid duration"},
	}
	for _, test := range tests {
		t.Run(strings.Join(test.args, " "), func(t *testing.T) {
			_, err := c.run(test.args...)
			require.Error(t, err)
			assert.Contains(t, err.Error(), test.expected)
		})
	}
}

// TestCommands_ConnectionErrors checks that every command fails cleanly when
// no server is configured or its address cannot be parsed.
func TestCommands_ConnectionErrors(t *testing.T) {
	commands := [][]string{
		{"create", "entry", "x"},
		{"create", "project", "x"},
		{"create", "task", "x", "-p", "1"},
		{"create", "tag", "x"},
		{"create", "goal", "--hours", "1"},
		{"list", "entries"},
		{"list", "projects"},
		{"list", "tasks"},
		{"list", "tags"},
		{"list", "goals"},
		{"get", "entry", "1"},
		{"get", "settings"},
		{"update", "entry", "1", "-m", "x"},
		{"update", "project", "1", "--name", "x"},
		{"update", "task", "1", "--name", "x"},
		{"update", "tag", "1", "--name", "x"},
		{"update", "settings", "--rounding", "5"},
		{"delete", "entry", "1"},
		{"delete", "project", "1"},
		{"delete", "task", "1"},
		{"delete", "tag", "1"},
		{"delete", "goal", "1"},
		{"archive", "1"},
		{"copy", "entries", "1", "--to", "today"},
		{"start"},
		{"stop"},
		{"status"},
		{"cancel"},
		{"report", "daily"},
		{"report", "weekly"},
		{"report", "monthly"},
		{"report", "range", "--from", "today", "--to", "today"},
		{"report", "goals"},
		{"report", "heatmap", "--from", "today"},
		{"report", "streaks"},
	}

	tests := []struct {
		name     string
		address  string
		expected string
	}{
		{name: "no server configured", address: "", expected: "no server configured"},
		{name: "unparsable address", address: "%%invalid", expected: "failed to connect to %%invalid"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			c := newCLI(t)
			c.address = test.address
			for _, args := range commands {
				t.Run(strings.Join(args, " "), func(t *testing.T) {
					_, err := c.run(args...)
					require.Error(t, err)
					assert.Contains(t, err.Error(), test.expected)
				})
			}
		})
	}
}

// TestCommands_ServiceFromConfigFile checks that the service address falls
// back to the config file when --service is not passed.
func TestCommands_ServiceFromConfigFile(t *testing.T) {
	c := newCLI(t)
	require.NoError(t, os.WriteFile(c.configFile, []byte("service: "+c.address+"\n"), 0o600))
	c.address = ""

	out := c.mustRun("list", "projects")
	assert.Contains(t, out, "No results.")
}
