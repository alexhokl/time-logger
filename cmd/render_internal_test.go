package cmd

import (
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	timeloggerv1 "github.com/alexhokl/time-logger/proto/timelogger/v1"
)

var errWrite = errors.New("write failed")

// failingWriter accepts the first `allowed` writes and fails every one after.
type failingWriter struct {
	allowed int
}

func (w *failingWriter) Write(p []byte) (int, error) {
	if w.allowed <= 0 {
		return 0, errWrite
	}
	w.allowed--
	return len(p), nil
}

func TestRenderText_WriteErrors(t *testing.T) {
	withRows := table{Columns: []string{"name"}, Rows: []map[string]any{{"name": "acme"}}}
	withSummary := table{Columns: []string{"name"}, Summary: []string{"Total: 1h"}}

	tests := []struct {
		name    string
		table   table
		allowed int
	}{
		{name: "the empty-result line fails", table: table{Columns: []string{"name"}}, allowed: 0},
		{name: "the table fails when flushed", table: withRows, allowed: 0},
		{name: "the blank line before the summary fails", table: withSummary, allowed: 1},
		{name: "a summary line fails", table: withSummary, allowed: 2},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := renderText(&failingWriter{allowed: test.allowed}, test.table, test.table.Columns)
			assert.ErrorIs(t, err, errWrite)
		})
	}
}

func TestRenderText_PrintsTheSummaryAfterAnEmptyResult(t *testing.T) {
	var out strings.Builder
	require.NoError(t, renderText(&out, table{Columns: []string{"name"}, Summary: []string{"Total: 0m"}}, []string{"name"}))
	assert.Equal(t, "No results.\n\nTotal: 0m\n", out.String())
}

func TestRenderCSV_WriteErrors(t *testing.T) {
	// csv.Writer buffers 4 KiB, so a field larger than that forces the write
	// through to the failing writer.
	long := strings.Repeat("x", 8192)

	tests := []struct {
		name    string
		columns []string
		rows    []map[string]any
		message string
	}{
		{name: "the header fails", columns: []string{long}, message: "failed to write CSV header"},
		{name: "a row fails", columns: []string{"name"}, rows: []map[string]any{{"name": long}}, message: "failed to write CSV row"},
		{name: "the final flush fails", columns: []string{"name"}, rows: []map[string]any{{"name": "acme"}}, message: errWrite.Error()},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := renderCSV(&failingWriter{}, test.rows, test.columns)
			require.Error(t, err)
			assert.Contains(t, err.Error(), test.message)
		})
	}
}

func TestRenderJSON_RejectsAnUnencodableValue(t *testing.T) {
	err := renderJSON([]map[string]any{{"value": math.Inf(1)}}, []string{"value"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to marshal JSON")
}

func TestFilterFields(t *testing.T) {
	record := map[string]any{"id": 1, "name": "acme"}

	tests := []struct {
		name     string
		fields   []string
		expected map[string]any
	}{
		{name: "no fields keeps the whole record", fields: nil, expected: record},
		{name: "named fields are kept", fields: []string{"name"}, expected: map[string]any{"name": "acme"}},
		{name: "unknown fields are skipped", fields: []string{"name", "colour"}, expected: map[string]any{"name": "acme"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.expected, filterFields(record, test.fields))
		})
	}
}

func TestJoinTags(t *testing.T) {
	tests := []struct {
		name     string
		tags     []string
		expected string
	}{
		{name: "no tags is empty", tags: nil, expected: ""},
		{name: "one tag is itself", tags: []string{"billable"}, expected: "billable"},
		{name: "several tags are comma separated", tags: []string{"billable", "meeting"}, expected: "billable,meeting"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.expected, joinTags(test.tags))
		})
	}
}

func TestTimestampFromDate_NilIsNil(t *testing.T) {
	assert.Nil(t, timestampFromDate(nil, 0))
}

func TestLabels(t *testing.T) {
	t.Run("an unspecified weekday reads as Monday", func(t *testing.T) {
		assert.Equal(t, "Monday", weekdayLabel(timeloggerv1.DayOfWeek_DAY_OF_WEEK_UNSPECIFIED))
	})
	t.Run("an unspecified period reads as weekly", func(t *testing.T) {
		assert.Equal(t, "weekly", periodLabel(timeloggerv1.Period_PERIOD_UNSPECIFIED))
	})
}

func TestChangedFlags_CollapsesFlagsNamingTheSameField(t *testing.T) {
	cmd := &cobra.Command{Use: "test"}
	cmd.Flags().String("start", "", "")
	cmd.Flags().String("date", "", "")
	cmd.Flags().String("description", "", "")
	require.NoError(t, cmd.Flags().Set("start", "2026-08-07 09:00"))
	require.NoError(t, cmd.Flags().Set("date", "2026-08-07"))

	mask := changedFlags(cmd, map[string]string{
		"start":       "start_time",
		"date":        "start_time",
		"description": "description",
	})
	assert.Equal(t, []string{"start_time"}, mask)
}
