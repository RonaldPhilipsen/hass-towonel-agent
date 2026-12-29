package main

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
)

const testInvite = "tt_inv_2_secret"

func with(changes map[string]any) []byte {
	all := map[string]any{
		"invite_token": testInvite, "hostname": "hass.example.com", "trusted_edges": []string{},
		"certfile": "fullchain.pem", "keyfile": "privkey.pem", "log_level": "info",
	}
	maps.Copy(all, changes)
	content, _ := json.Marshal(all)
	return content
}

func TestParseOptions(t *testing.T) {
	key := strings.Repeat("a1", 32)
	for name, changes := range map[string]map[string]any{
		"defaults":           {},
		"trusted edge":       {"trusted_edges": []string{key}},
		"folder in /ssl":     {"certfile": "hass/fullchain.pem"},
		"no log level":       {"log_level": nil},
		"no list of edges":   {"trusted_edges": nil},
		"name with a number": {"hostname": "hass-2.example.com"},
	} {
		if _, err := parseOptions(with(changes)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestParseOptionsErrors(t *testing.T) {
	tests := []struct {
		name    string
		changes map[string]any
		want    string
	}{
		{"no invite", map[string]any{"invite_token": nil}, "invite_token"},
		{"other token", map[string]any{"invite_token": "tt_edge_2_secret"}, "invite_token"},
		{"no hostname", map[string]any{"hostname": ""}, "hostname"},
		{"address", map[string]any{"hostname": "https://hass.example.com"}, "hostname"},
		{"Caddyfile code", map[string]any{"hostname": "a.b {\n}"}, "hostname"},
		{"new line", map[string]any{"hostname": "hass.example.com\n"}, "hostname"},
		{"parent folder", map[string]any{"keyfile": "../data/options.json"}, "keyfile"},
		{"absolute path", map[string]any{"certfile": "/data/options.json"}, "certfile"},
		{"no file", map[string]any{"certfile": ""}, "certfile"},
		{"short key", map[string]any{"trusted_edges": []string{"abc"}}, "trusted edge"},
		{"log level", map[string]any{"log_level": "loud"}, "log_level"},
		{"wrong type", map[string]any{"hostname": 1}, "not valid JSON"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := parseOptions(with(test.changes))
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("got %v, want %q", err, test.want)
			}
			if strings.Contains(err.Error(), "secret") {
				t.Error("the error contains the invite")
			}
		})
	}
}

func TestEnvironment(t *testing.T) {
	t.Setenv("HOME_ASSISTANT_SECRET", "x")
	key := strings.Repeat("0f", 32)
	o, err := parseOptions(with(map[string]any{"trusted_edges": []string{key}, "log_level": "trace"}))
	if err != nil {
		t.Fatal(err)
	}
	caddy := o.caddyEnv()
	agent, err := o.agentEnv()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(caddy, "\n"), testInvite) {
		t.Error("Caddy gets the invite")
	}
	if !slices.Contains(caddy, "CADDY_LOG_LEVEL=DEBUG") {
		t.Error("Caddy has no level trace")
	}
	for _, want := range []string{
		"TOWONEL_INVITE_TOKEN=" + testInvite,
		`TOWONEL_AGENT_TRUSTED_EDGES=["` + key + `"]`,
		`TOWONEL_AGENT_SERVICES=[{"hostname":"hass.example.com","origin":"127.0.0.1:8443","proxy_protocol":"v2","tls_mode":{"mode":"passthrough"}}]`,
	} {
		if !slices.Contains(agent, want) {
			t.Errorf("the agent does not get %s", want)
		}
	}
	for _, variable := range slices.Concat(caddy, agent) {
		if strings.HasPrefix(variable, "HOME_ASSISTANT_SECRET") {
			t.Error("a program gets the environment of the app")
		}
	}

	// An empty list would let the agent trust no edge.
	o.TrustedEdges = nil
	agent, _ = o.agentEnv()
	if strings.Contains(strings.Join(agent, "\n"), "TRUSTED_EDGES") {
		t.Error("an empty list of edges must not go to the agent")
	}
}
