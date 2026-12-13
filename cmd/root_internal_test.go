package cmd

import (
	"io"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExecute(t *testing.T) {
	isolateEnvironment(t)
	originalExit := exit
	t.Cleanup(func() {
		exit = originalExit
		rootCmd.SetArgs(nil)
		rootCmd.SetOut(nil)
		rootCmd.SetErr(nil)
		resetFlags(rootCmd)
		viper.Reset()
	})

	tests := []struct {
		name         string
		args         []string
		expectedCode int
	}{
		{name: "an unknown command exits with status 1", args: []string{"bogus"}, expectedCode: 1},
		{name: "a successful command does not exit", args: []string{"list"}, expectedCode: -1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			code := -1
			exit = func(c int) { code = c }
			resetFlags(rootCmd)
			rootCmd.SetArgs(append(test.args, "--config", emptyConfigFile(t)))
			rootCmd.SetOut(io.Discard)
			rootCmd.SetErr(io.Discard)
			Execute()
			assert.Equal(t, test.expectedCode, code)
		})
	}
}

func TestIsServerCommand(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		expected bool
	}{
		{name: "serve is the server", args: []string{"serve"}, expected: true},
		{name: "a client verb is not the server", args: []string{"list", "projects"}, expected: false},
		{name: "the root is not the server", args: nil, expected: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cmd, _, err := rootCmd.Find(test.args)
			require.NoError(t, err)
			assert.Equal(t, test.expected, isServerCommand(cmd))
		})
	}
}

func TestBindEnvironmentVariablesToRootOptions(t *testing.T) {
	t.Run("unset options fall back to viper", func(t *testing.T) {
		defer viper.Reset()
		viper.Set("service", "localhost:8080")
		viper.Set("insecure", true)
		viper.Set("config", "/etc/time-logger.yaml")
		viper.Set("format", "json")

		opts := rootOptions{}
		bindEnvironmentVariablesToRootOptions(&opts)

		assert.Equal(t, rootOptions{
			serviceURI:              "localhost:8080",
			allowInsecureConnection: true,
			cfgFile:                 "/etc/time-logger.yaml",
			format:                  "json",
		}, opts)
	})

	t.Run("explicit options win over viper", func(t *testing.T) {
		defer viper.Reset()
		viper.Set("service", "localhost:8080")
		viper.Set("format", "json")

		opts := rootOptions{serviceURI: "127.0.0.1:9000", format: "csv"}
		bindEnvironmentVariablesToRootOptions(&opts)

		assert.Equal(t, "127.0.0.1:9000", opts.serviceURI)
		assert.Equal(t, "csv", opts.format)
	})
}

func TestGetConnectionCredentials(t *testing.T) {
	tests := []struct {
		name     string
		secure   bool
		expected string
	}{
		{name: "a secure connection uses TLS", secure: true, expected: "tls"},
		{name: "an insecure connection uses plaintext", secure: false, expected: "insecure"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.expected, getConnectionCredentials(test.secure).Info().SecurityProtocol)
		})
	}
}

func TestDial_InsecureFlagDowngradesARemoteAddress(t *testing.T) {
	original := rootOpts
	t.Cleanup(func() { rootOpts = original })

	// grpc.NewClient does not connect until the first call, so no network
	// traffic is generated here.
	rootOpts = rootOptions{serviceURI: "time-logger.example.invalid:443", allowInsecureConnection: true}
	conn, err := dial()
	require.NoError(t, err)
	_ = conn.Close()
}
