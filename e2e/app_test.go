//go:build e2e

// The end-to-end tests start the real image of the app. TestTunnel also starts a
// Towonel server.
package e2e

import (
	"encoding/base64"
	"math/big"
	"path/filepath"
	"strings"
	"testing"
)

// fakeInvite is a valid invite for a server that does not exist.
func fakeInvite() string {
	encode := base64.RawURLEncoding.EncodeToString
	return "tt_inv_2_" + strings.Join([]string{
		encode([]byte("https://hub.example.test")),
		encode(make([]byte, 16)), encode(make([]byte, 32)), encode(make([]byte, 32)),
	}, ".")
}

func TestWrongOptions(t *testing.T) {
	t.Parallel()
	a := newAuthority(t)
	a.issue("hass", hostname)
	for name, test := range map[string]struct {
		option string
		value  any
		want   string
	}{
		"invite":      {"invite_token", nil, "option invite_token"},
		"hostname":    {"hostname", "https://" + hostname, "option hostname"},
		"certificate": {"certfile", "other.pem", "are missing, not valid"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			options := defaultOptions(fakeInvite())
			options[test.option] = test.value
			app := newApp(t, a, options).start()
			if code := app.exitCode(); code != 1 {
				t.Errorf("exit code %d", code)
			}
			if logs := app.logs(); !strings.Contains(logs, test.want) {
				t.Errorf("no clear message: %s", logs)
			}
		})
	}
}

// users is the user of each program.
var users = map[string]string{"caddy": "10001", "towonel-agent": "10002"}

// TestWithoutServer covers the parts that must work while the Towonel server is
// not reachable.
func TestWithoutServer(t *testing.T) {
	t.Parallel()
	a := newAuthority(t)
	first := a.issue("hass", hostname)
	renewed := a.issue("renewed", hostname)
	net := network(t)
	newFakeHass(t, a, net, "home-assistant", "homeassistant")
	invite := fakeInvite()
	app := newApp(t, a, defaultOptions(invite), "--network", net).start()
	inspector := newInspector(t, a, app)

	served := func() *big.Int {
		output, _ := inspector.exec("curl", "-s", "-m", "5", "-o", "/dev/null", "-w", "%{certs}", "--haproxy-protocol",
			"--cacert", "/certs/ca.pem", "--resolve", hostname+":8443:127.0.0.1", "https://"+hostname+":8443/")
		return serial(output)
	}
	eventually(t, "Caddy answers with the first certificate", func() bool {
		got := served()
		return got != nil && got.Cmp(first) == 0
	})
	if _, err := docker("exec", app.id, "/app", "healthcheck"); err != nil {
		t.Errorf("not healthy without a server: %v", err)
	}

	t.Run("a connection without the PROXY header gets no answer", func(t *testing.T) {
		if output, err := inspector.exec("curl", "-s", "-m", "5", "--cacert", "/certs/ca.pem",
			"--resolve", hostname+":8443:127.0.0.1", "https://"+hostname+":8443/"); err == nil {
			t.Errorf("got %s", output)
		}
	})

	t.Run("programs have no privileges", func(t *testing.T) {
		for name, user := range users {
			status, err := inspector.exec("cat", "/proc/"+inspector.processes()[name]+"/status")
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{
				"Uid:" + strings.Repeat("\t"+user, 4) + "\n", "Gid:" + strings.Repeat("\t"+user, 4) + "\n", "Groups:\t \n",
				"CapInh:\t0000000000000000", "CapPrm:\t0000000000000000", "CapEff:\t0000000000000000",
				"CapBnd:\t0000000000000000", "CapAmb:\t0000000000000000", "NoNewPrivs:\t1",
			} {
				if !strings.Contains(status, want) {
					t.Errorf("%s: no %q in %s", name, want, status)
				}
			}
		}
	})

	t.Run("only the agent gets the invite", func(t *testing.T) {
		// The environment of a program is readable only for its own user.
		environment := func(name, user string) (string, error) {
			return docker("exec", "--user", user+":"+user, inspector.id, "cat", "/proc/"+inspector.processes()[name]+"/environ")
		}
		if agent, err := environment("towonel-agent", users["towonel-agent"]); err != nil || !strings.Contains(agent, invite) {
			t.Errorf("the agent does not get the invite: %v", err)
		}
		caddy, err := environment("caddy", users["caddy"])
		if err != nil || !strings.Contains(caddy, "HASS_HOSTNAME="+hostname) || strings.Contains(caddy, invite) {
			t.Errorf("Caddy gets the wrong environment: %v", err)
		}
		// A break-in into one program must not give the secret of the other one.
		if _, err := environment("towonel-agent", users["caddy"]); err == nil {
			t.Error("the user of Caddy can read the invite of the agent")
		}
		// Only the user of Caddy can open the folder with the private key and
		// the admin socket.
		folder := "/proc/" + inspector.processes()["caddy"] + "/root/tmp/towonel"
		if got, err := inspector.exec("stat", "-c", "%u:%g %a", folder, folder+"/privkey.pem"); err != nil ||
			got != users["caddy"]+":"+users["caddy"]+" 700\n"+users["caddy"]+":"+users["caddy"]+" 400" {
			t.Errorf("wrong owner or mode: %q, %v", got, err)
		}
		if _, err := inspector.exec("test", "-S", folder+"/admin.sock"); err != nil {
			t.Errorf("no admin socket in the folder: %v", err)
		}
	})

	t.Run("renewal", func(t *testing.T) {
		app.copy(filepath.Join(a.dir, "renewed.pem"), "/ssl/fullchain.pem")
		eventually(t, "a message for a certificate without its key", func() bool {
			return strings.Contains(app.logs(), "Caddy keeps the old certificate")
		})
		if got := served(); got == nil || got.Cmp(first) != 0 {
			t.Error("half a renewal changed the certificate")
		}
		app.copy(filepath.Join(a.dir, "renewed.key"), "/ssl/privkey.pem")
		eventually(t, "Caddy answers with the new certificate", func() bool {
			got := served()
			return got != nil && got.Cmp(renewed) == 0
		})
	})

	t.Run("clean stop without secrets in the log", func(t *testing.T) {
		mustDocker(t, "stop", app.id)
		if code := app.exitCode(); code != 0 {
			t.Errorf("exit code %d", code)
		}
		logs := app.logs()
		if !strings.Contains(logs, "Stop.") {
			t.Error("no message about the stop")
		}
		if strings.Contains(logs, strings.TrimPrefix(invite, "tt_inv_2_")) || strings.Contains(logs, "PRIVATE KEY") {
			t.Error("the log contains a secret")
		}
	})
}

func TestProgramStops(t *testing.T) {
	t.Parallel()
	a := newAuthority(t)
	a.issue("hass", hostname)
	for _, name := range []string{"caddy", "towonel-agent"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			app := newApp(t, a, defaultOptions(fakeInvite())).start()
			inspector := newInspector(t, a, app)
			eventually(t, name+" runs", func() bool { return inspector.processes()[name] != "" })
			if _, err := inspector.exec("sh", "-c", "kill -9 "+inspector.processes()[name]); err != nil {
				t.Fatal(err)
			}
			if code := app.exitCode(); code != 1 {
				t.Errorf("exit code %d", code)
			}
			if want := name + " stopped, so the app stops"; !strings.Contains(app.logs(), want) {
				t.Errorf("the log does not contain %q", want)
			}
		})
	}
}
