package internal

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/metric/noop"

	"github.com/alexhokl/time-logger/database"
	timeloggerv1 "github.com/alexhokl/time-logger/proto/timelogger/v1"
)

func TestServiceConstructorsUseTheRealClock(t *testing.T) {
	db := newHandlerTestDB(t)

	clocks := map[string]base{
		"project":  NewProjectService(db).base,
		"task":     NewTaskService(db).base,
		"tag":      NewTagService(db).base,
		"entry":    NewTimeEntryService(db).base,
		"timer":    NewTimerService(db).base,
		"goal":     NewGoalService(db).base,
		"report":   NewReportService(db).base,
		"settings": NewSettingsService(db).base,
	}
	for name, b := range clocks {
		t.Run(name, func(t *testing.T) {
			assert.Same(t, db, b.db)
			assert.WithinDuration(t, time.Now(), b.clock(), time.Minute)
		})
	}
}

func TestLoadUserSettings(t *testing.T) {
	db := newHandlerTestDB(t)
	require.NoError(t, db.Create(&database.UserSetting{
		UserID:       testUserID,
		Timezone:     "Europe/London",
		WeekStartsOn: int(time.Sunday),
	}).Error)

	require.NoError(t, LoadUserSettings(db))

	// The settings row is removed from the database, so the value can only
	// come from the warmed cache.
	require.NoError(t, db.Exec("DELETE FROM user_settings").Error)
	resp, err := NewSettingsService(db).GetSettings(authContext(), &timeloggerv1.GetSettingsRequest{})
	require.NoError(t, err)
	assert.Equal(t, "Europe/London", resp.GetSettings().GetTimezone())

	t.Run("a database failure is returned", func(t *testing.T) {
		sqlDB, err := db.DB()
		require.NoError(t, err)
		require.NoError(t, sqlDB.Close())
		assert.Error(t, LoadUserSettings(db))
	})
}

func TestResolveUserFallsBackToUTCForAnUnknownTimezone(t *testing.T) {
	f := newFixtures(t)
	// Bypass the handler's validation to simulate a row written by an older
	// build or a host whose zoneinfo has since lost the zone.
	require.NoError(t, f.db.Create(&database.UserSetting{UserID: testUserID, Timezone: "Mars/Olympus"}).Error)

	user, err := f.report.resolveUser(authContext())
	require.NoError(t, err)
	assert.Equal(t, time.UTC, user.Location)
}

func TestMetricsRecording(t *testing.T) {
	original := appMetrics
	t.Cleanup(func() { appMetrics = original })

	metrics, err := NewMetrics(noop.NewMeterProvider().Meter(meterName))
	require.NoError(t, err)
	require.NotNil(t, metrics.AuthAttempts)
	require.NotNil(t, metrics.TrackedSeconds)

	// Each helper must be safe both without and with registered instruments.
	for _, registered := range []*Metrics{nil, metrics} {
		appMetrics = registered
		ctx := t.Context()
		assert.NotPanics(t, func() {
			recordAuthAttempt(ctx, "dummy", "success")
			recordRecordsReturned(ctx, "ListTags", "tag", 3)
			recordBulkBatchSize(ctx, "CreateEntries", "create", 2)
			recordReportComputeDuration(ctx, "daily", 1.5)
			recordReportRowsReturned(ctx, "daily", 4)
			recordTimerStart(ctx, "success")
			recordTimerStop(ctx, "stop")
			recordTrackedSeconds(ctx, 60)
		})
	}
}

func TestSetupOTelHonoursTheDisableSwitch(t *testing.T) {
	t.Setenv("OTEL_SDK_DISABLED", "true")

	shutdown, err := SetupOTel(t.Context())
	require.NoError(t, err)
	require.NotNil(t, shutdown)
	assert.NoError(t, shutdown(t.Context()))
}

func TestGCPResourceAttributes(t *testing.T) {
	tests := []struct {
		name     string
		project  string
		region   string
		expected map[string]string
	}{
		{name: "nothing is known outside GCP", expected: map[string]string{}},
		{
			name:    "the project and region are described",
			project: "my-project",
			region:  "asia-east1",
			expected: map[string]string{
				"cloud.provider":   "gcp",
				"cloud.account.id": "my-project",
				"gcp.project_id":   "my-project",
				"cloud.region":     "asia-east1",
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("GOOGLE_CLOUD_PROJECT", test.project)
			t.Setenv("GOOGLE_CLOUD_REGION", test.region)

			got := map[string]string{}
			for _, attr := range gcpResourceAttributes() {
				got[string(attr.Key)] = attr.Value.AsString()
			}
			assert.Equal(t, test.expected, got)
		})
	}
}
