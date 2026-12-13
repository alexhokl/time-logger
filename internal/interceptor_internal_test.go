package internal

import (
	"context"
	"errors"
	"net"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"

	"github.com/alexhokl/time-logger/database"
)

var testServerInfo = &grpc.UnaryServerInfo{FullMethod: "/timelogger.v1.TestService/Test"}

// userEchoHandler returns the authenticated user ID it was called with.
func userEchoHandler(ctx context.Context, _ any) (any, error) {
	return userIDFromContext(ctx)
}

func failingHandler(context.Context, any) (any, error) {
	return nil, status.Error(codes.NotFound, "not found")
}

func TestDummyAuthenticationInterceptor(t *testing.T) {
	tests := []struct {
		name     string
		handler  grpc.UnaryHandler
		expected any
		code     codes.Code
	}{
		{name: "every caller is user 1", handler: userEchoHandler, expected: uint(1), code: codes.OK},
		{name: "a handler error is passed through", handler: failingHandler, expected: nil, code: codes.NotFound},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			resp, err := DummyAuthenticationInterceptor(t.Context(), nil, testServerInfo, test.handler)
			assert.Equal(t, test.code, status.Code(err))
			assert.Equal(t, test.expected, resp)
		})
	}
}

func TestErrorLoggingInterceptor(t *testing.T) {
	t.Run("a successful response is passed through", func(t *testing.T) {
		resp, err := ErrorLoggingInterceptor(t.Context(), nil, testServerInfo,
			func(context.Context, any) (any, error) { return "ok", nil })
		require.NoError(t, err)
		assert.Equal(t, "ok", resp)
	})

	t.Run("an error is passed through", func(t *testing.T) {
		_, err := ErrorLoggingInterceptor(t.Context(), nil, testServerInfo, failingHandler)
		assert.Equal(t, codes.NotFound, status.Code(err))
	})
}

func TestRecoveryInterceptor(t *testing.T) {
	t.Run("a panic becomes INTERNAL without leaking its message", func(t *testing.T) {
		resp, err := RecoveryInterceptor(t.Context(), nil, testServerInfo,
			func(context.Context, any) (any, error) { panic("secret state") })
		assert.Nil(t, resp)
		assert.Equal(t, codes.Internal, status.Code(err))
		assert.NotContains(t, err.Error(), "secret state")
	})

	t.Run("a normal response is passed through", func(t *testing.T) {
		resp, err := RecoveryInterceptor(t.Context(), nil, testServerInfo,
			func(context.Context, any) (any, error) { return "ok", nil })
		require.NoError(t, err)
		assert.Equal(t, "ok", resp)
	})
}

// fakeAddr is a net.Addr with an arbitrary string form.
type fakeAddr string

func (a fakeAddr) Network() string { return "tcp" }
func (a fakeAddr) String() string  { return string(a) }

// The Tailscale interceptor is exercised only on the paths that do not ask the
// tailnet who the caller is; the private server is nil and never consulted.
func TestTailscaleAuthenticationInterceptor(t *testing.T) {
	db := newHandlerTestDB(t)
	require.NoError(t, db.Create(&database.TailscaleAddress{Address: "100.64.0.1", UserID: testUserID}).Error)
	interceptor := NewTailscaleAuthenticationInterceptor(db, nil)

	withPeer := func(addr net.Addr) context.Context {
		return peer.NewContext(t.Context(), &peer.Peer{Addr: addr})
	}

	tests := []struct {
		name     string
		ctx      context.Context
		handler  grpc.UnaryHandler
		expected any
		code     codes.Code
	}{
		{name: "a request without a peer is refused", ctx: t.Context(), handler: userEchoHandler, code: codes.Internal},
		{name: "a peer address without a port is refused", ctx: withPeer(fakeAddr("100.64.0.1")), handler: userEchoHandler, code: codes.Internal},
		{
			name:     "a known address is mapped onto its user",
			ctx:      withPeer(&net.TCPAddr{IP: net.ParseIP("100.64.0.1"), Port: 41641}),
			handler:  userEchoHandler,
			expected: testUserID,
			code:     codes.OK,
		},
		{
			name:    "a handler error for a known address is passed through",
			ctx:     withPeer(&net.TCPAddr{IP: net.ParseIP("100.64.0.1"), Port: 41641}),
			handler: failingHandler,
			code:    codes.NotFound,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			resp, err := interceptor.Intercept(test.ctx, nil, testServerInfo, test.handler)
			assert.Equal(t, test.code, status.Code(err))
			assert.Equal(t, test.expected, resp)
		})
	}
}

func TestGetAddressInfo(t *testing.T) {
	db := newHandlerTestDB(t)
	require.NoError(t, db.Create(&database.TailscaleAddress{Address: "100.64.0.1", UserID: testUserID}).Error)

	userID, ok := getAddressInfo(db, "100.64.0.1")
	assert.True(t, ok)
	assert.Equal(t, testUserID, userID)

	_, ok = getAddressInfo(db, "100.64.0.2")
	assert.False(t, ok)
}

func TestGetOrCreateUser(t *testing.T) {
	db := newHandlerTestDB(t)

	existing, err := getOrCreateUser(db, "test@example.com")
	require.NoError(t, err)
	assert.Equal(t, testUserID, existing.ID)

	created, err := getOrCreateUser(db, "new@example.com")
	require.NoError(t, err)
	assert.NotEqual(t, testUserID, created.ID)

	again, err := getOrCreateUser(db, "new@example.com")
	require.NoError(t, err)
	assert.Equal(t, created.ID, again.ID)

	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())
	_, err = getOrCreateUser(db, "closed@example.com")
	assert.Error(t, err)
}

func TestDomainErrorsMapOntoStatusCodes(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		code     codes.Code
		message  string
		internal bool
	}{
		{name: "nil stays nil", err: nil, code: codes.OK},
		{name: "a status error passes through", err: status.Error(codes.PermissionDenied, "no"), code: codes.PermissionDenied, message: "no"},
		{name: "a project name collision", err: ErrProjectAlreadyExists{Name: "acme"}, code: codes.AlreadyExists, message: "project [acme] already exists"},
		{name: "a task name collision", err: ErrTaskAlreadyExists{Name: "design", Project: "acme"}, code: codes.AlreadyExists, message: "task [design] already exists in project [acme]"},
		{name: "a tag name collision", err: ErrTagAlreadyExists{Name: "billable"}, code: codes.AlreadyExists, message: "tag [billable] already exists"},
		{name: "a project with entries", err: ErrProjectHasEntries{Name: "acme", Count: 2}, code: codes.FailedPrecondition, message: "still has 2 time entries"},
		{name: "a running timer without a description", err: ErrTimerAlreadyRunning{EntryID: 7}, code: codes.FailedPrecondition, message: "a timer is already running (entry 7)"},
		{name: "a running timer with a description", err: ErrTimerAlreadyRunning{EntryID: 7, Description: "writing"}, code: codes.FailedPrecondition, message: `a timer is already running: "writing" (entry 7)`},
		{name: "no running timer", err: ErrNoTimerRunning{}, code: codes.FailedPrecondition, message: "no timer is currently running"},
		{name: "an invalid time spec", err: ErrInvalidTimeSpec{Reason: "end before start"}, code: codes.InvalidArgument, message: "invalid time specification: end before start"},
		{name: "a task from another project", err: ErrTaskProjectMismatch{TaskName: "design", TaskProject: "acme", Project: "other"}, code: codes.InvalidArgument, message: "task [design] belongs to project [acme], not [other]"},
		{name: "an unknown timezone", err: ErrUnknownTimezone{Name: "Mars/Olympus"}, code: codes.InvalidArgument, message: "unknown timezone [Mars/Olympus]"},
		{name: "a validation failure", err: invalid("name is required"), code: codes.InvalidArgument, message: "name is required"},
		{name: "an unknown error is hidden", err: errors.New("disk I/O error at /var/db"), code: codes.Internal, message: "internal server error"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := toStatusError(test.err)
			if test.err == nil {
				assert.NoError(t, err)
				return
			}
			assert.Equal(t, test.code, status.Code(err))
			assert.Contains(t, status.Convert(err).Message(), test.message)
		})
	}
}

func TestIsUniqueViolation(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		expected bool
	}{
		{name: "nil is not a violation", err: nil, expected: false},
		{name: "a driver message is recognised", err: errors.New("UNIQUE constraint failed: tags.name"), expected: true},
		{name: "another error is not a violation", err: errors.New("disk full"), expected: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.expected, isUniqueViolation(test.err))
		})
	}
}
