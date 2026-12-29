package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var (
	hostnamePattern  = regexp.MustCompile(`^[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+$`)
	publicKeyPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
	logLevels        = []string{"trace", "debug", "info", "warn", "error"}
)

// options is the configuration of the app in Home Assistant.
type options struct {
	InviteToken  string   `json:"invite_token"`
	Hostname     string   `json:"hostname"`
	TrustedEdges []string `json:"trusted_edges"`
	CertFile     string   `json:"certfile"`
	KeyFile      string   `json:"keyfile"`
	LogLevel     string   `json:"log_level"`
}

func readOptions(path string) (options, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return options{}, fmt.Errorf("the options are not readable: %w", err)
	}
	return parseOptions(content)
}

// parseOptions makes sure that each option is usable. An error never contains
// the invite.
func parseOptions(content []byte) (options, error) {
	var o options
	if err := json.Unmarshal(content, &o); err != nil {
		return options{}, errors.New("the options are not valid JSON")
	}
	if o.LogLevel == "" {
		o.LogLevel = "info"
	}
	if !strings.HasPrefix(o.InviteToken, "tt_inv_2_") {
		return options{}, errors.New("the option invite_token must start with tt_inv_2_")
	}
	if !hostnamePattern.MatchString(o.Hostname) {
		return options{}, errors.New("the option hostname must be one full name, for example hass.example.com")
	}
	for _, name := range []string{o.CertFile, o.KeyFile} {
		if !filepath.IsLocal(name) {
			return options{}, errors.New("the options certfile and keyfile must be file names in /ssl")
		}
	}
	// The agent ignores a wrong key and then trusts no edge, so stop here instead.
	for _, edge := range o.TrustedEdges {
		if !publicKeyPattern.MatchString(edge) {
			return options{}, errors.New("each trusted edge must be a public key of 64 hexadecimal characters")
		}
	}
	if !slices.Contains(logLevels, o.LogLevel) {
		return options{}, fmt.Errorf("the option log_level must be one of: %s", strings.Join(logLevels, ", "))
	}
	return o, nil
}

// baseEnv is the environment that both programs need.
func baseEnv(home string) []string {
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home}
	// The tests use their own certificate authority.
	if file, ok := os.LookupEnv("SSL_CERT_FILE"); ok {
		env = append(env, "SSL_CERT_FILE="+file)
	}
	return env
}

// caddyEnv returns the variables of the Caddyfile. The invite is not one of them.
func (o options) caddyEnv() []string {
	level := o.LogLevel
	if level == "trace" {
		level = "debug"
	}
	return append(baseEnv(runDir),
		"RUN_DIR="+runDir,
		"HASS_HOSTNAME="+o.Hostname,
		"CADDY_LOG_LEVEL="+strings.ToUpper(level),
		"XDG_DATA_HOME="+runDir,
		"XDG_CONFIG_HOME="+runDir,
	)
}

// agentEnv returns the configuration of the Towonel agent.
func (o options) agentEnv() ([]string, error) {
	services, err := json.Marshal([]map[string]any{{
		"hostname":       o.Hostname,
		"origin":         caddyAddress,
		"tls_mode":       map[string]string{"mode": "passthrough"},
		"proxy_protocol": "v2",
	}})
	if err != nil {
		return nil, err
	}
	env := append(baseEnv(agentDir),
		"TOWONEL_INVITE_TOKEN="+o.InviteToken,
		"TOWONEL_AGENT_SERVICES="+string(services),
		"TOWONEL_AGENT_HEALTH_LISTEN_ADDR="+agentHealthAddress,
		"RUST_LOG="+o.LogLevel+",opentelemetry_sdk=off",
	)
	if len(o.TrustedEdges) > 0 {
		edges, err := json.Marshal(o.TrustedEdges)
		if err != nil {
			return nil, err
		}
		env = append(env, "TOWONEL_AGENT_TRUSTED_EDGES="+string(edges))
	}
	return env, nil
}
