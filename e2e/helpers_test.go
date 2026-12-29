//go:build e2e

package e2e

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	// The server image has curl and a shell, so the tests also use it as the
	// visitor and to look into the app.
	serverImage = "git.ow-ops.eu/towonel/towonel-hub-caddy:1.16.0@sha256:76b41b56633ff14762d3b018d82803b25da1932269326e78adb9c5beb7561c2c"

	hostname = "hass.example.test"
)

func appImage() string {
	if image := os.Getenv("APP_IMAGE"); image != "" {
		return image
	}
	return "hass-towonel-agent:test"
}

// docker runs a Docker command. The tests use no bind mounts, because in CI the
// Docker server can be on another file system.
func docker(args ...string) (string, error) {
	output, err := exec.Command("docker", args...).CombinedOutput()
	if err != nil {
		return string(output), fmt.Errorf("docker %s: %w: %s", args[0], err, output)
	}
	return strings.TrimSpace(string(output)), nil
}

func mustDocker(t *testing.T, args ...string) string {
	t.Helper()
	output, err := docker(args...)
	if err != nil {
		t.Fatal(err)
	}
	return output
}

// eventually waits until the condition is true.
func eventually(t *testing.T, what string, condition func() bool) {
	t.Helper()
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(300 * time.Millisecond) {
		if condition() {
			return
		}
	}
	t.Fatalf("not after 30 seconds: %s", what)
}

type container struct {
	t        *testing.T
	name, id string
}

// create makes a container that goes away after the test. If the test fails, it
// writes the log of the container.
func create(t *testing.T, name string, args ...string) *container {
	t.Helper()
	// The error stream can contain the progress of a download.
	output, err := exec.Command("docker", append([]string{"create"}, args...)...).Output()
	if err != nil {
		t.Fatalf("cannot create %s: %v", name, err)
	}
	c := &container{t: t, name: name, id: strings.TrimSpace(string(output))}
	t.Cleanup(func() {
		if t.Failed() {
			lines := strings.Split(c.logs(), "\n")
			t.Logf("log of %s:\n%s", name, strings.Join(lines[max(0, len(lines)-25):], "\n"))
		}
		_, _ = docker("kill", c.id) // "rm" can wait ten seconds, "kill" does not.
		_, _ = docker("rm", "-f", "-v", c.id)
	})
	return c
}

func (c *container) start() *container {
	c.t.Helper()
	mustDocker(c.t, "start", c.id)
	return c
}

func (c *container) copy(source, target string) *container {
	c.t.Helper()
	mustDocker(c.t, "cp", source, c.id+":"+target)
	return c
}

func (c *container) exec(args ...string) (string, error) {
	return docker(append([]string{"exec", c.id}, args...)...)
}

func (c *container) logs() string {
	output, _ := docker("logs", c.id)
	return output
}

func (c *container) address() string {
	c.t.Helper()
	return mustDocker(c.t, "inspect", "-f", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}", c.id)
}

// exitCode waits until the container stops.
func (c *container) exitCode() int {
	c.t.Helper()
	eventually(c.t, c.name+" stops", func() bool {
		running, err := docker("inspect", "-f", "{{.State.Running}}", c.id)
		return err == nil && running == "false"
	})
	code, err := strconv.Atoi(mustDocker(c.t, "inspect", "-f", "{{.State.ExitCode}}", c.id))
	if err != nil {
		c.t.Fatal(err)
	}
	return code
}

func network(t *testing.T) string {
	t.Helper()
	name := fmt.Sprintf("towonel-e2e-%d-%d", os.Getpid(), time.Now().UnixNano())
	mustDocker(t, "network", "create", name)
	t.Cleanup(func() { _, _ = docker("network", "rm", name) })
	return name
}

// authority is the certificate authority of a test.
type authority struct {
	t    *testing.T
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	dir  string // ca.pem and all certificates, for /certs in the containers
}

func newAuthority(t *testing.T) *authority {
	t.Helper()
	a := &authority{t: t, dir: filepath.Join(t.TempDir(), "certs")}
	if err := os.Mkdir(a.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	a.key = a.newKey()
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Test CA"}, IsCA: true,
		BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &a.key.PublicKey, a.key)
	if err != nil {
		t.Fatal(err)
	}
	if a.cert, err = x509.ParseCertificate(der); err != nil {
		t.Fatal(err)
	}
	a.write("ca.pem", "CERTIFICATE", der)
	return a
}

func (a *authority) newKey() *ecdsa.PrivateKey {
	a.t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		a.t.Fatal(err)
	}
	return key
}

func (a *authority) write(name, kind string, der []byte) {
	a.t.Helper()
	content := pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der})
	if err := os.WriteFile(filepath.Join(a.dir, name), content, 0o644); err != nil {
		a.t.Fatal(err)
	}
}

// issue writes <file>.pem and <file>.key, and returns the serial number.
func (a *authority) issue(file, name string) *big.Int {
	a.t.Helper()
	serial, err := rand.Int(rand.Reader, big.NewInt(1<<62))
	if err != nil {
		a.t.Fatal(err)
	}
	key := a.newKey()
	template := &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: name}, DNSNames: []string{name},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		NotBefore:   time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, template, a.cert, &key.PublicKey, a.key)
	if err != nil {
		a.t.Fatal(err)
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		a.t.Fatal(err)
	}
	a.write(file+".pem", "CERTIFICATE", der)
	a.write(file+".key", "PRIVATE KEY", private)
	return serial
}

type appOptions map[string]any

func defaultOptions(invite string) appOptions {
	return appOptions{
		"invite_token": invite, "hostname": hostname, "trusted_edges": []string{},
		"certfile": "fullchain.pem", "keyfile": "privkey.pem", "log_level": "info",
	}
}

// newApp makes the app like the Supervisor does: options that only root can read,
// the certificate in /ssl, and /tmp in memory.
func newApp(t *testing.T, a *authority, options appOptions, args ...string) *container {
	t.Helper()
	dir := t.TempDir()
	content, err := json.Marshal(options)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{"data/options.json": content}
	for target, source := range map[string]string{"fullchain.pem": "hass.pem", "privkey.pem": "hass.key", "ca.pem": "ca.pem"} {
		if files["ssl/"+target], err = os.ReadFile(filepath.Join(a.dir, source)); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		mode := os.FileMode(0o600)
		if name == "ssl/ca.pem" {
			mode = 0o644
		}
		if err := os.WriteFile(path, content, mode); err != nil {
			t.Fatal(err)
		}
	}
	args = append([]string{"--tmpfs", "/tmp", "--env", "SSL_CERT_FILE=/ssl/ca.pem", "--env", "CERT_INTERVAL=1s"}, args...)
	app := create(t, "app", append(args, appImage())...)
	return app.copy(filepath.Join(dir, "data"), "/").copy(filepath.Join(dir, "ssl"), "/")
}

// newFakeHass starts a fake Home Assistant with this alias in the network.
func newFakeHass(t *testing.T, a *authority, network, name, alias string) {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "fakehass")
	build := exec.Command("go", "build", "-o", binary, "./fakehass")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, output)
	}
	c := create(t, name, "--network", network, "--network-alias", alias, "--env", "NAME="+name,
		"--user", "0", "--entrypoint", "/fakehass", serverImage)
	c.copy(a.dir, "/").copy(binary, "/fakehass").start()
}

// newInspector starts a container with a shell in the network and the process
// list of the app, because the app has no shell. SYS_PTRACE lets it look at the
// files of the app through /proc.
func newInspector(t *testing.T, a *authority, app *container) *container {
	t.Helper()
	c := create(t, "inspector", "--network", "container:"+app.id, "--pid", "container:"+app.id,
		"--user", "0", "--cap-add", "SYS_PTRACE", "--entrypoint", "sleep", serverImage, "infinity")
	return c.copy(a.dir, "/").start()
}

// processes returns the process number of each program of the app.
func (c *container) processes() map[string]string {
	output, _ := c.exec("sh", "-c", `for p in /proc/[0-9]*; do echo "$(cat "$p/comm") ${p#/proc/}"; done 2>/dev/null`)
	found := map[string]string{}
	for line := range strings.Lines(output) {
		if fields := strings.Fields(line); len(fields) == 2 {
			found[fields[0]] = fields[1]
		}
	}
	return found
}

// serial returns the serial number of the certificate in the output of curl.
func serial(output string) *big.Int {
	block, _ := pem.Decode([]byte(output[bytes.Index([]byte(output+"-----BEGIN"), []byte("-----BEGIN")):]))
	if block == nil {
		return nil
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil
	}
	return cert.SerialNumber
}
