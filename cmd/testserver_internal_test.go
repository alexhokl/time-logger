package cmd

import (
	"bytes"
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/alexhokl/time-logger/database"
)

// listenLocal listens on an ephemeral loopback port until the test ends.
func listenLocal(t *testing.T) net.Listener {
	t.Helper()
	var config net.ListenConfig
	listener, err := config.Listen(context.Background(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	return listener
}

// startTestServer serves the real gRPC services, built by buildGrpcServer
// without Tailscale (so every caller is the dummy local user), on 127.0.0.1
// against a fresh SQLite file, and returns the address to pass as --service.
func startTestServer(t *testing.T) string {
	t.Helper()
	db, err := getDatabaseConnection(filepath.Join(t.TempDir(), "time-logger.db"))
	require.NoError(t, err)
	require.NoError(t, database.AutoMigrate(db))
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})

	listener := listenLocal(t)
	server, _ := buildGrpcServer(db, nil)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	return listener.Addr().String()
}

// isolateEnvironment blanks every environment variable Viper would otherwise
// read, so the user's own configuration never leaks into a test. Viper treats
// an empty variable as unset.
func isolateEnvironment(t *testing.T) {
	t.Helper()
	for _, name := range []string{
		"SERVICE", "INSECURE", "CONFIG", "FORMAT",
		"DATABASE", "HOSTNAME", "TS_AUTH_KEY", "TS_STATE_DIR", "PORT",
	} {
		t.Setenv(strings.ToUpper(envPrefix)+"_"+name, "")
	}
}

// emptyConfigFile returns an empty config file, passed as --config so that
// ~/.time-logger.yaml and the user config directory are never read.
func emptyConfigFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(path, nil, 0o600))
	return path
}

// testCLI runs commands of the real command tree against a test server.
type testCLI struct {
	t          *testing.T
	address    string
	configFile string
}

func newCLI(t *testing.T) *testCLI {
	t.Helper()
	isolateEnvironment(t)
	t.Cleanup(func() {
		resetFlags(rootCmd)
		viper.Reset()
	})
	return &testCLI{t: t, address: startTestServer(t), configFile: emptyConfigFile(t)}
}

// run executes the command given by args with --service and --config added,
// and returns what it printed to standard output. Every flag is reset before
// and after so each run starts from the defaults.
func (c *testCLI) run(args ...string) (string, error) {
	c.t.Helper()
	full := append([]string{}, args...)
	if c.address != "" {
		full = append(full, "--service", c.address)
	}
	full = append(full, "--config", c.configFile)
	return execute(c.t, full...)
}

// mustRun is run that fails the test on an error.
func (c *testCLI) mustRun(args ...string) string {
	c.t.Helper()
	out, err := c.run(args...)
	require.NoErrorf(c.t, err, "%v", args)
	return out
}

// execute runs the root command with exactly the given arguments and captures
// standard output. The commands print through fmt and os.Stdout rather than
// cmd.OutOrStdout, so os.Stdout itself is swapped for a pipe.
func execute(t *testing.T, args ...string) (string, error) {
	t.Helper()
	resetFlags(rootCmd)
	defer resetFlags(rootCmd)

	reader, writer, err := os.Pipe()
	require.NoError(t, err)
	captured := make(chan string, 1)
	go func() {
		data, _ := io.ReadAll(reader)
		captured <- string(data)
	}()

	original := os.Stdout
	os.Stdout = writer
	var cobraOut bytes.Buffer
	rootCmd.SetOut(&cobraOut)
	rootCmd.SetErr(&cobraOut)
	rootCmd.SetArgs(args)
	defer func() {
		rootCmd.SetOut(nil)
		rootCmd.SetErr(nil)
		rootCmd.SetArgs(nil)
	}()

	runErr := rootCmd.ExecuteContext(context.Background())

	os.Stdout = original
	_ = writer.Close()
	out := <-captured
	_ = reader.Close()
	return out + cobraOut.String(), runErr
}

// resetFlags restores every flag of cmd and its subcommands to its default
// value and clears its changed state, as cobra keeps both between executions.
func resetFlags(cmd *cobra.Command) {
	reset := func(flag *pflag.Flag) {
		if slice, ok := flag.Value.(pflag.SliceValue); ok {
			_ = slice.Replace(nil)
		} else {
			_ = flag.Value.Set(flag.DefValue)
		}
		flag.Changed = false
	}
	cmd.Flags().VisitAll(reset)
	cmd.PersistentFlags().VisitAll(reset)
	for _, child := range cmd.Commands() {
		resetFlags(child)
	}
}

// assertContains fails the test unless out contains every expected substring.
func assertContains(t *testing.T, out string, expected ...string) {
	t.Helper()
	for _, e := range expected {
		assert.Containsf(t, out, e, "output:\n%s", out)
	}
}
