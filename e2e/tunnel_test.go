//go:build e2e

package e2e

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

var (
	agentImagePattern = regexp.MustCompile(`(?m)^FROM (\S*towonel-agent\S*) AS`)
	invitePattern     = regexp.MustCompile(`tt_inv_2_\S+`)
)

type answer struct {
	Name    string      `json:"name"`
	Host    string      `json:"host"`
	Headers http.Header `json:"headers"`
}

// TestTunnel tests the route of a visitor:
//
//	visitor -> Towonel server -+- app -> Home Assistant            (exact name)
//	                           +- second agent -> cluster gateway  (wildcard)
//
// The second agent has the role of an agent in a cluster.
func TestTunnel(t *testing.T) {
	t.Parallel()
	a := newAuthority(t)
	a.issue("hub", "hub.example.test")
	a.issue("hass", hostname)
	net := network(t)

	caddyfile, err := filepath.Abs("server.Caddyfile")
	if err != nil {
		t.Fatal(err)
	}
	server := create(t, "server", "--network", net,
		"--network-alias", "hub.example.test", "--network-alias", "edge.example.test",
		"--env", "TOWONEL_HUB_PUBLIC_URL=https://hub.example.test",
		"--env", "TOWONEL_EDGE_ADVERTISED_ADDRESSES=edge.example.test:443",
		"--env", "TOWONEL_HUB_LISTEN_ADDR=127.0.0.1:8443",
		"--env", "TOWONEL_HUB_TRUSTED_PROXIES=127.0.0.1/32", serverImage)
	server.copy(a.dir, "/").copy(caddyfile, "/etc/caddy/Caddyfile").start()
	var health struct {
		NodeID string `json:"node_id"`
	}
	eventually(t, "the server answers", func() bool {
		output, err := server.exec("curl", "-fs", "http://127.0.0.1:8443/v1/health")
		return err == nil && json.Unmarshal([]byte(output), &health) == nil && health.NodeID != ""
	})
	invite := func(name, hostnames string) string {
		// With "=", because the random key can start with "-".
		output, err := server.exec("sh", "-c", `towonel invite create --hub-url http://127.0.0.1:8443 \
			--api-key="$(cat /data/operator.key)" --name="$1" --hostnames="$2"`, "sh", name, hostnames)
		token := invitePattern.FindString(output)
		if err != nil || token == "" {
			t.Fatalf("no invite for %s: %v", hostnames, err)
		}
		return token
	}
	clusterInvite := invite("cluster", "*.example.test")
	appInvite := invite("home-assistant", hostname)

	newFakeHass(t, a, net, "home-assistant", "homeassistant")
	newFakeHass(t, a, net, "cluster", "cluster-gateway")
	dockerfile, err := os.ReadFile("../Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	agentImage := agentImagePattern.FindSubmatch(dockerfile)
	if agentImage == nil {
		t.Fatal("no agent image in the Dockerfile")
	}
	cluster := create(t, "cluster agent", "--network", net, "--env", "SSL_CERT_FILE=/certs/ca.pem",
		"--env", "TOWONEL_INVITE_TOKEN="+clusterInvite,
		"--env", `TOWONEL_AGENT_SERVICES=[{"hostname":"*.example.test","origin":"cluster-gateway:443","proxy_protocol":"none"}]`,
		string(agentImage[1])).copy(a.dir, "/").start()

	visitor := create(t, "visitor", "--network", net, "--entrypoint", "sleep", serverImage, "infinity").copy(a.dir, "/").start()
	serverAddress := server.address()
	visit := func(args ...string) string {
		output, _ := visitor.exec(append([]string{
			"curl", "-s", "-m", "5", "--cacert", "/certs/ca.pem",
			"--resolve", hostname + ":443:" + serverAddress,
		}, args...)...)
		return output
	}
	visitHome := func(args ...string) (got answer) {
		_ = json.Unmarshal([]byte(visit(append(args, "https://"+hostname+"/")...)), &got)
		return got
	}
	arrivesAt := func(name string) func() bool {
		return func() bool { return visitHome().Name == name }
	}

	eventually(t, "without the app, visitors go to the cluster", arrivesAt("cluster"))

	// Not a subtest, because a failure makes the next steps useless.
	other, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	options := defaultOptions(appInvite)
	options["trusted_edges"] = []string{hex.EncodeToString(other)}
	stranger := newApp(t, a, options, "--network", net).start()
	eventually(t, "the app registers at the hub", func() bool { return strings.Contains(stranger.logs(), "bootstrap complete") })
	time.Sleep(3 * time.Second)
	if !arrivesAt("cluster")() {
		t.Fatal("the app connects to a server with another key")
	}
	mustDocker(t, "kill", stranger.id)

	options["trusted_edges"] = []string{health.NodeID}
	app := newApp(t, a, options, "--network", net).start()
	eventually(t, "with the app, visitors go to Home Assistant", arrivesAt("home-assistant"))

	t.Run("Home Assistant gets the real address of a visitor that lies", func(t *testing.T) {
		got := visitHome("-H", "X-Forwarded-For: 192.0.2.66", "-H", "X-Forwarded-Proto: http", "-H", "X-Forwarded-Host: evil.example")
		if want := visitor.address(); len(got.Headers["X-Forwarded-For"]) != 1 || got.Headers.Get("X-Forwarded-For") != want {
			t.Errorf("X-Forwarded-For is %q, want %q", got.Headers["X-Forwarded-For"], want)
		}
		if got.Headers.Get("X-Forwarded-Proto") != "https" || got.Headers.Get("X-Forwarded-Host") != hostname || got.Host != hostname {
			t.Errorf("wrong headers: %+v", got)
		}
	})

	t.Run("WebSocket", func(t *testing.T) {
		got := visit("--http1.1", "-i", "-N", "-H", "Connection: Upgrade", "-H", "Upgrade: websocket",
			"-H", "Sec-WebSocket-Version: 13", "-H", "Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==", "https://"+hostname+"/api/websocket")
		if !strings.Contains(got, "101 Switching Protocols") || !strings.Contains(got, "hello") {
			t.Errorf("got %q", got)
		}
	})

	mustDocker(t, "stop", app.id)
	eventually(t, "after a stop of the app, visitors go to the cluster", arrivesAt("cluster"))
	app.start()
	eventually(t, "after a start of the app, visitors go to Home Assistant", arrivesAt("home-assistant"))
	mustDocker(t, "stop", cluster.id)
	time.Sleep(3 * time.Second)
	if !arrivesAt("home-assistant")() {
		t.Error("the app needs the cluster")
	}
}
