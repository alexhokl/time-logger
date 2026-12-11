package internal

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDateFromTime(t *testing.T) {
	got, err := DateFromTime(time.Date(2026, time.December, 11, 23, 30, 0, 0, time.UTC))
	require.NoError(t, err)
	assert.Equal(t, int32(2026), got.GetYear())
	assert.Equal(t, int32(12), got.GetMonth())
	assert.Equal(t, int32(11), got.GetDay())
}

func TestDateFromTime_YearOutOfRange(t *testing.T) {
	// A year beyond the range of int32 must fail rather than wrap around.
	_, err := DateFromTime(time.Date(3_000_000_000, time.January, 1, 0, 0, 0, 0, time.UTC))
	require.ErrorContains(t, err, "invalid year")
}

func TestBuildStreaks_ActiveDays(t *testing.T) {
	from := time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC)
	to := from.AddDate(0, 0, 3)
	totals := map[string]dayTotal{
		from.Format(dayKeyLayout):                  {seconds: 3600, count: 1},
		from.AddDate(0, 0, 1).Format(dayKeyLayout): {seconds: 3600, count: 1},
		from.AddDate(0, 0, 3).Format(dayKeyLayout): {seconds: 60, count: 1},
	}

	streaks, activeDays, err := buildStreaks(from, to, totals, 600)
	require.NoError(t, err)
	assert.Equal(t, int32(3), activeDays)
	require.Len(t, streaks, 1)
	assert.Equal(t, int32(2), streaks[0].GetDays())
	assert.Equal(t, int32(1), streaks[0].GetStartDate().GetDay())
	assert.Equal(t, int32(2), streaks[0].GetEndDate().GetDay())
}
