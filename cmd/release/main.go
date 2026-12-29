// The release program publishes a version: the tag, the branch "stable", and the
// release on Forgejo.
//
// Home Assistant reads the version from config.yaml in a branch, not from a tag.
// So this program makes a commit with the version and the changelog, tags it, and
// moves the branch "stable" to it. The branch main keeps version 0.0.0.
//
// It runs after the image is in the registry, because Home Assistant offers the
// update as soon as the branch moves.
package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	configFile    = "towonel_agent/config.yaml"
	changelogFile = "towonel_agent/CHANGELOG.md"
	branch        = "stable"
	title         = "# Changelog\n"
)

var (
	tagPattern     = regexp.MustCompile(`^v\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$`)
	versionPattern = regexp.MustCompile(`(?m)^version: .*$`)
	headingPattern = regexp.MustCompile(`(?m)^(#{1,4}) `)
)

// version is the output of semVersie.
type version struct {
	Tag        string `json:"tag_name"`
	Name       string `json:"name"`
	Notes      string `json:"body"`
	Prerelease bool   `json:"prerelease"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "release:", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	tag := os.Getenv("TAG")
	v := version{Tag: tag, Name: tag, Notes: os.Getenv("NOTES"), Prerelease: os.Getenv("PRERELEASE") == "true"}
	if !tagPattern.MatchString(tag) {
		return fmt.Errorf("%q is not a version", tag)
	}
	token := os.Getenv("TOKEN")
	repo := repository{dir: ".", token: token}
	if err := repo.publish(ctx, v); err != nil {
		return err
	}
	url := os.Getenv("GITHUB_API_URL") + "/repos/" + os.Getenv("GITHUB_REPOSITORY") + "/releases"
	return createRelease(ctx, url, token, v)
}

// setVersion returns the app configuration with this version.
func setVersion(config, number string) (string, error) {
	if count := len(versionPattern.FindAllString(config, -1)); count != 1 {
		return "", fmt.Errorf("%s must have one version, and it has %d", configFile, count)
	}
	return versionPattern.ReplaceAllLiteralString(config, `version: "`+number+`"`), nil
}

// addToChangelog returns the changelog with this version at the top. The titles
// in the notes go below the title of the version.
func addToChangelog(changelog, number, notes string) string {
	text := title + "\n## " + number + "\n\n" + headingPattern.ReplaceAllString(strings.TrimSpace(notes), "##$1 ") + "\n"
	if older := strings.TrimSpace(strings.TrimPrefix(changelog, title)); older != "" {
		text += "\n" + older + "\n"
	}
	return text
}

type repository struct{ dir, token string }

func (r repository) git(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = r.dir
	cmd.Env = os.Environ()
	if r.token != "" {
		// In the environment, so that the token is not in a command or an error.
		credentials := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + r.token))
		cmd.Env = append(cmd.Env, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http.extraHeader",
			"GIT_CONFIG_VALUE_0=Authorization: Basic "+credentials)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, stderr.String())
	}
	return string(output), nil
}

// publish commits the version, and pushes the tag and the branch in one step. The
// commit does not go to the branch main.
func (r repository) publish(ctx context.Context, v version) error {
	number := strings.TrimPrefix(v.Tag, "v")
	changelog, err := r.previousChangelog(ctx)
	if err != nil {
		return err
	}
	config, err := os.ReadFile(filepath.Join(r.dir, configFile))
	if err != nil {
		return err
	}
	newConfig, err := setVersion(string(config), number)
	if err != nil {
		return err
	}
	for name, content := range map[string]string{
		configFile:    newConfig,
		changelogFile: addToChangelog(changelog, number, v.Notes),
	} {
		if err := os.WriteFile(filepath.Join(r.dir, name), []byte(content), 0o600); err != nil {
			return err
		}
	}

	refs := []string{"HEAD:refs/tags/" + v.Tag}
	if !v.Prerelease {
		refs = append(refs, "+HEAD:refs/heads/"+branch)
	}
	for _, args := range [][]string{
		{"add", "--", configFile, changelogFile},
		{
			"-c", "user.name=forgejo-actions", "-c", "user.email=forgejo-actions@noreply.git.rphilipsen.nl",
			"commit", "--quiet", "-m", "chore: set version to " + number,
		},
		append([]string{"push", "--quiet", "--atomic", "origin"}, refs...),
	} {
		if _, err := r.git(ctx, args...); err != nil {
			return err
		}
	}
	return nil
}

// previousChangelog returns the changelog of the last version, or nothing before
// the first one.
func (r repository) previousChangelog(ctx context.Context) (string, error) {
	ref := "refs/heads/" + branch
	found, err := r.git(ctx, "ls-remote", "origin", ref)
	if err != nil || found == "" {
		return "", err
	}
	if _, err := r.git(ctx, "fetch", "--quiet", "origin", ref); err != nil {
		return "", err
	}
	return r.git(ctx, "show", "FETCH_HEAD:"+changelogFile)
}

func createRelease(ctx context.Context, url, token string, v version) error {
	body, err := json.Marshal(v)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "token "+token)
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusCreated {
		answer, _ := io.ReadAll(io.LimitReader(response.Body, 1000))
		return fmt.Errorf("the release got status %s: %s", response.Status, answer)
	}
	return nil
}
