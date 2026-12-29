package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSetVersion(t *testing.T) {
	got, err := setVersion("name: x\nversion: \"0.0.0\"\nslug: y\n", "1.2.3")
	if want := "name: x\nversion: \"1.2.3\"\nslug: y\n"; err != nil || got != want {
		t.Errorf("got %q, %v", got, err)
	}
	for _, config := range []string{"name: x\n", "version: 1\nversion: 2\n"} {
		if _, err := setVersion(config, "1.2.3"); err == nil {
			t.Errorf("no error for %q", config)
		}
	}
}

// The release must be able to change the real file.
func TestSetVersionOfTheApp(t *testing.T) {
	config, err := os.ReadFile(filepath.Join("..", "..", configFile))
	if err != nil {
		t.Fatal(err)
	}
	got, err := setVersion(string(config), "1.2.3")
	if err != nil || !strings.Contains(got, "\nversion: \"1.2.3\"\n") {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestAddToChangelog(t *testing.T) {
	first := addToChangelog("", "0.1.0", "# Notes\n\n- first\n")
	if want := "# Changelog\n\n## 0.1.0\n\n### Notes\n\n- first\n"; first != want {
		t.Errorf("first: got %q", first)
	}
	second := addToChangelog(first, "0.2.0", "- second")
	if want := "# Changelog\n\n## 0.2.0\n\n- second\n\n## 0.1.0\n\n### Notes\n\n- first\n"; second != want {
		t.Errorf("second: got %q", second)
	}
}

func TestTagPattern(t *testing.T) {
	for tag, want := range map[string]bool{"v1.2.3": true, "v1.2.3-rc1": true, "1.2.3": false, "v1.2": false, "v1.2.3 x": false, "": false} {
		if tagPattern.MatchString(tag) != want {
			t.Errorf("%q: want %v", tag, want)
		}
	}
}

// must runs Git and stops the test after an error.
func must(t *testing.T, r repository, args ...string) string {
	t.Helper()
	output, err := r.git(t.Context(), args...)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(output)
}

func TestPublish(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	remote := repository{dir: t.TempDir()}
	must(t, remote, "init", "--quiet", "--bare", "--initial-branch=main")
	work := t.TempDir()
	r := repository{dir: work, token: "secret"}
	must(t, r, "init", "--quiet", "--initial-branch=main")
	must(t, r, "remote", "add", "origin", remote.dir)
	if err := os.Mkdir(filepath.Join(work, "towonel_agent"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, configFile), []byte("version: \"0.0.0\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	must(t, r, "add", ".")
	must(t, r, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "--quiet", "-m", "x")
	must(t, r, "push", "--quiet", "origin", "main")
	main := must(t, r, "rev-parse", "HEAD")

	release := func(v version) {
		t.Helper()
		// Each release starts from main, as in CI.
		must(t, r, "checkout", "--quiet", "--detach", main)
		if err := r.publish(t.Context(), v); err != nil {
			t.Fatal(err)
		}
	}
	config := func(ref string) string { return must(t, remote, "show", ref+":"+configFile) }

	release(version{Tag: "v0.1.0", Notes: "- first"})
	release(version{Tag: "v0.2.0", Notes: "- second"})
	if got := config("stable"); got != `version: "0.2.0"` {
		t.Errorf("stable: %s", got)
	}
	if got := config("v0.1.0"); got != `version: "0.1.0"` {
		t.Errorf("v0.1.0: %s", got)
	}
	changelog := must(t, remote, "show", "stable:"+changelogFile)
	if !strings.Contains(changelog, "- first") || !strings.Contains(changelog, "- second") {
		t.Errorf("changelog: %s", changelog)
	}

	release(version{Tag: "v0.3.0-rc1", Notes: "- third", Prerelease: true})
	if config("v0.3.0-rc1") != `version: "0.3.0-rc1"` || config("stable") != `version: "0.2.0"` {
		t.Error("a prerelease must not move stable")
	}
	if got := must(t, remote, "rev-parse", "main"); got != main {
		t.Error("main moved")
	}

	must(t, r, "checkout", "--quiet", "--detach", main)
	err := r.publish(t.Context(), version{Tag: "v0.2.0", Notes: "- again"})
	if err == nil {
		t.Error("a tag must not move")
	} else if strings.Contains(err.Error(), "secret") {
		t.Error("the error contains the token")
	}
}

func TestCreateRelease(t *testing.T) {
	status := http.StatusCreated
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var v version
		if err := json.NewDecoder(r.Body).Decode(&v); err != nil || v.Tag != "v1.0.0" || v.Notes != "notes" {
			t.Errorf("wrong release: %+v, %v", v, err)
		}
		if r.Header.Get("Authorization") != "token secret" {
			t.Error("no token")
		}
		w.WriteHeader(status)
	}))
	defer server.Close()
	v := version{Tag: "v1.0.0", Name: "v1.0.0", Notes: "notes"}
	if err := createRelease(t.Context(), server.URL, "secret", v); err != nil {
		t.Error(err)
	}
	status = http.StatusConflict
	if err := createRelease(t.Context(), server.URL, "secret", v); err == nil {
		t.Error("no error for status 409")
	}
}
