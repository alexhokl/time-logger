package cmd

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	pserver "github.com/alexhokl/privateserver/server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"

	timeloggerv1 "github.com/alexhokl/time-logger/proto/timelogger/v1"
)

// setServeOpts replaces serveOpts for the duration of the test.
func setServeOpts(t *testing.T, opts serveOptions) {
	t.Helper()
	original := serveOpts
	serveOpts = opts
	t.Cleanup(func() { serveOpts = original })
}

// freePort returns a TCP port that was free a moment ago.
func freePort(t *testing.T) int {
	t.Helper()
	listener := listenLocal(t)
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	return port
}

// occupiedPort returns a port held by a listener until the test ends. The
// listener binds every interface, as runServe does, so the bind conflicts.
func occupiedPort(t *testing.T) int {
	t.Helper()
	var config net.ListenConfig
	listener, err := config.Listen(context.Background(), "tcp", ":0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	return listener.Addr().(*net.TCPAddr).Port
}

func TestValidateServeOptions(t *testing.T) {
	tests := []struct {
		name     string
		opts     serveOptions
		expected string
	}{
		{name: "a missing database path is rejected", opts: serveOptions{Port: 8080}, expected: "a database file path is required"},
		{name: "a zero port is rejected", opts: serveOptions{Port: 0, DatabaseFilePath: "x.db"}, expected: "port 0 is out of range"},
		{name: "a port above 65535 is rejected", opts: serveOptions{Port: 65536, DatabaseFilePath: "x.db"}, expected: "port 65536 is out of range"},
		{name: "a hostname without a state directory is rejected", opts: serveOptions{Port: 8080, DatabaseFilePath: "x.db", Hostname: "tl"}, expected: "--ts-state-dir is required"},
		{name: "a local server is accepted", opts: serveOptions{Port: 8080, DatabaseFilePath: "x.db"}},
		{name: "a tailnet server with a state directory is accepted", opts: serveOptions{Port: 443, DatabaseFilePath: "x.db", Hostname: "tl", TailscaleStateDirectory: "state"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validateServeOptions(test.opts)
			if test.expected == "" {
				assert.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), test.expected)
		})
	}
}

func TestRunServe_Errors(t *testing.T) {
	t.Setenv("OTEL_SDK_DISABLED", "true")

	tests := []struct {
		name     string
		opts     func(t *testing.T) serveOptions
		expected string
	}{
		{
			name:     "invalid options are rejected before anything starts",
			opts:     func(*testing.T) serveOptions { return serveOptions{Port: 0, DatabaseFilePath: "x.db"} },
			expected: "out of range",
		},
		{
			name: "a database under a regular file cannot be opened",
			opts: func(t *testing.T) serveOptions {
				parent := filepath.Join(t.TempDir(), "file")
				require.NoError(t, os.WriteFile(parent, nil, 0o600))
				return serveOptions{Port: freePort(t), DatabaseFilePath: filepath.Join(parent, "time-logger.db")}
			},
			expected: "failed to connect to database",
		},
		{
			name: "a file that is not a database cannot be opened",
			opts: func(t *testing.T) serveOptions {
				path := filepath.Join(t.TempDir(), "time-logger.db")
				require.NoError(t, os.WriteFile(path, []byte("this is not a sqlite database, just some text"), 0o600))
				return serveOptions{Port: freePort(t), DatabaseFilePath: path}
			},
			expected: "failed to connect to database",
		},
		{
			// A view occupying the name of a table makes CREATE TABLE fail.
			name: "a database whose schema conflicts cannot be migrated",
			opts: func(t *testing.T) serveOptions {
				path := filepath.Join(t.TempDir(), "time-logger.db")
				db, err := getDatabaseConnection(path)
				require.NoError(t, err)
				require.NoError(t, db.Exec("CREATE VIEW users AS SELECT 1 AS id").Error)
				sqlDB, err := db.DB()
				require.NoError(t, err)
				require.NoError(t, sqlDB.Close())
				return serveOptions{Port: freePort(t), DatabaseFilePath: path}
			},
			expected: "failed to migrate database schema",
		},
		{
			name: "a port in use cannot be listened on",
			opts: func(t *testing.T) serveOptions {
				return serveOptions{Port: occupiedPort(t), DatabaseFilePath: filepath.Join(t.TempDir(), "time-logger.db")}
			},
			expected: "failed to listen on port",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			setServeOpts(t, test.opts(t))
			err := runServe(serveCmd, nil)
			require.Error(t, err)
			assert.Contains(t, err.Error(), test.expected)
		})
	}
}

// TestServeCommand_InvalidOptions runs serve through the command tree, which
// also applies the Viper fallbacks, and checks that it fails validation.
func TestServeCommand_InvalidOptions(t *testing.T) {
	isolateEnvironment(t)
	t.Setenv("OTEL_SDK_DISABLED", "true")
	original := serveOpts
	t.Cleanup(func() { serveOpts = original })

	_, err := execute(t, "serve", "--port", "70000", "--database", "x.db", "--config", emptyConfigFile(t))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "port 70000 is out of range")
}

// TestRunServe_ServesAndShutsDownOnSignal starts the server, waits until it
// answers a call, then sends SIGINT to the test process, which runServe
// handles by shutting down gracefully.
func TestRunServe_ServesAndShutsDownOnSignal(t *testing.T) {
	t.Setenv("OTEL_SDK_DISABLED", "true")
	port := freePort(t)
	setServeOpts(t, serveOptions{Port: port, DatabaseFilePath: filepath.Join(t.TempDir(), "time-logger.db")})

	done := make(chan error, 1)
	go func() { done <- runServe(serveCmd, nil) }()

	conn, err := grpc.NewClient(fmt.Sprintf("127.0.0.1:%d", port), grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	client := timeloggerv1.NewProjectServiceClient(conn)

	deadline := time.Now().Add(10 * time.Second)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		_, err := client.ListProjects(ctx, &timeloggerv1.ListProjectsRequest{})
		cancel()
		if err == nil {
			break
		}
		select {
		case serveErr := <-done:
			t.Fatalf("runServe returned early: %v", serveErr)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("server did not answer in time: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}

	health, err := healthpb.NewHealthClient(conn).Check(context.Background(), &healthpb.HealthCheckRequest{})
	require.NoError(t, err)
	assert.Equal(t, healthpb.HealthCheckResponse_SERVING, health.GetStatus())

	require.NoError(t, syscall.Kill(syscall.Getpid(), syscall.SIGINT))
	select {
	case err := <-done:
		assert.NoError(t, err)
	case <-time.After(10 * time.Second):
		t.Fatalf("server did not shut down in time")
	}
}

// TestBuildGrpcServer_WithTailscale checks that a server is built with the
// Tailscale interceptor. No request is made, so the zero-value private server
// is never asked to reach the tailnet.
func TestBuildGrpcServer_WithTailscale(t *testing.T) {
	db, err := getDatabaseConnection(filepath.Join(t.TempDir(), "time-logger.db"))
	require.NoError(t, err)

	server, health := buildGrpcServer(db, &pserver.Server{})
	require.NotNil(t, server)
	require.NotNil(t, health)
	assert.Contains(t, server.GetServiceInfo(), "timelogger.v1.ProjectService")
	server.Stop()
}

func TestBuildListeners_WithoutHostname(t *testing.T) {
	port := freePort(t)
	setServeOpts(t, serveOptions{Port: port})

	privateServer, listener, redirect, err := buildListeners(context.Background())
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })

	assert.Nil(t, privateServer)
	assert.Nil(t, redirect)
	assert.Equal(t, port, listener.Addr().(*net.TCPAddr).Port)
}

func TestRedirectServer(t *testing.T) {
	t.Run("serve returns nil after a shutdown", func(t *testing.T) {
		redirect := &redirectServer{
			listener: listenLocal(t),
			server: &http.Server{
				Handler:           http.RedirectHandler("https://example.invalid", http.StatusMovedPermanently),
				ReadHeaderTimeout: readHeaderTimeout,
			},
		}

		done := make(chan error, 1)
		go func() { done <- redirect.serve() }()

		client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		deadline := time.Now().Add(10 * time.Second)
		for {
			req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://"+redirect.listener.Addr().String(), nil)
			require.NoError(t, err)
			resp, err := client.Do(req)
			if err == nil {
				_ = resp.Body.Close()
				assert.Equal(t, http.StatusMovedPermanently, resp.StatusCode)
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("redirect listener did not answer in time: %v", err)
			}
			time.Sleep(20 * time.Millisecond)
		}

		require.NoError(t, redirect.shutdown(context.Background()))
		select {
		case err := <-done:
			assert.NoError(t, err)
		case <-time.After(10 * time.Second):
			t.Fatalf("serve did not return after shutdown")
		}
	})

	t.Run("serve reports a failure of the listener", func(t *testing.T) {
		listener := listenLocal(t)
		require.NoError(t, listener.Close())
		redirect := &redirectServer{
			listener: listener,
			server:   &http.Server{ReadHeaderTimeout: readHeaderTimeout},
		}
		assert.Error(t, redirect.serve())
	})
}
