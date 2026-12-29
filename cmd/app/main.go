// The app starts Caddy and the Towonel agent. If one of them stops, the app
// stops, and the watchdog of Home Assistant starts it again.
//
// The app runs as root, because only root can read the options and the private
// key. Caddy and the agent each run as their own user, without capabilities. So
// Caddy cannot read the invite of the agent, and the agent cannot read the key.
package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
)

const (
	optionsFile = "/data/options.json"
	sslDir      = "/ssl"
	// /tmp is in memory (tmpfs in config.yaml), so the key is not written to disk.
	runDir = "/tmp/towonel"
	// The agent keeps no files, but its user needs a home.
	agentDir  = "/tmp/towonel-agent"
	caddyfile = "/etc/caddy/Caddyfile"

	caddyUser = 10001
	agentUser = 10002

	caddyAddress       = "127.0.0.1:8443"
	agentHealthAddress = "127.0.0.1:9090"

	// Docker kills the app 10 seconds after the stop signal.
	stopLimit = 8 * time.Second
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "healthcheck" {
		if err := healthcheck(caddyAddress, agentHealthAddress); err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
		return
	}
	if err := run(); err != nil {
		logf("ERROR: %v", err)
		os.Exit(1)
	}
}

func logf(format string, args ...any) {
	fmt.Printf("%s app: %s\n", time.Now().UTC().Format(time.RFC3339), fmt.Sprintf(format, args...))
}

// healthcheck returns an error if a program does not accept connections.
func healthcheck(addresses ...string) error {
	for _, address := range addresses {
		connection, err := net.DialTimeout("tcp", address, 3*time.Second)
		if err != nil {
			return err
		}
		if err := connection.Close(); err != nil {
			return err
		}
	}
	return nil
}

// run runs both programs until one of them stops or the app gets a stop signal.
func run() error {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer cancel()

	o, err := readOptions(optionsFile)
	if err != nil {
		return err
	}
	interval, err := certificateInterval()
	if err != nil {
		return err
	}
	for dir, owner := range map[string]int{runDir: caddyUser, agentDir: agentUser} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		if err := os.Chown(dir, owner, owner); err != nil {
			return err
		}
	}
	cert := &certificate{
		certFile: filepath.Join(sslDir, o.CertFile),
		keyFile:  filepath.Join(sslDir, o.KeyFile),
		target:   runDir,
		owner:    caddyUser,
	}
	if _, err := cert.refresh(); err != nil {
		return err
	}
	agentEnv, err := o.agentEnv()
	if err != nil {
		return err
	}
	if err := dropPrivileges(); err != nil {
		return err
	}

	stopped := make(chan string, 2)
	var programs []*program
	defer func() { stopAll(programs, stopLimit) }()
	for _, next := range []struct {
		name string
		cmd  *exec.Cmd
	}{
		{"caddy", asUser(caddyUser, exec.Command("caddy", "run", "--config", caddyfile, "--adapter", "caddyfile"), o.caddyEnv())},
		{"towonel-agent", asUser(agentUser, exec.Command("towonel-agent"), agentEnv)},
	} {
		p, err := start(next.name, next.cmd, stopped)
		if err != nil {
			return err
		}
		programs = append(programs, p)
	}
	logf("Started for %s.", o.Hostname)

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			logf("Stop.")
			return nil
		case name := <-stopped:
			return fmt.Errorf("%s stopped, so the app stops", name)
		case <-ticker.C:
			renew(ctx, cert, o.caddyEnv())
		}
	}
}

// certificateInterval is the time between two looks at the certificate files.
// Only the tests change it.
func certificateInterval() (time.Duration, error) {
	value, ok := os.LookupEnv("CERT_INTERVAL")
	if !ok {
		return time.Minute, nil
	}
	interval, err := time.ParseDuration(value)
	if err != nil || interval <= 0 {
		return 0, fmt.Errorf("CERT_INTERVAL %q is not a time", value)
	}
	return interval, nil
}

// renew gives Caddy the new certificate, if there is one.
func renew(ctx context.Context, cert *certificate, env []string) {
	changed, err := cert.refresh()
	if err != nil {
		logf("Caddy keeps the old certificate: %v", err)
		return
	}
	if !changed {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	reload := exec.CommandContext(ctx, "caddy", "reload", "--force",
		"--config", caddyfile, "--adapter", "caddyfile", "--address", "unix/"+runDir+"/admin.sock")
	if err := asUser(caddyUser, reload, env).Run(); err != nil {
		logf("Caddy did not load the new certificate, and the app tries again: %v", err)
		cert.retry()
		return
	}
	logf("Caddy uses the new certificate.")
}
