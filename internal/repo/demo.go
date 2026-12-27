package repo

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// Demo makes a small practice repository in dir, replacing an earlier one.
// Its "origin" is a folder next to it, so a push needs no network.
func Demo(dir string) (*Repo, error) {
	mark := filepath.Join(dir, ".gittask-demo")
	if _, err := os.Stat(dir); err == nil {
		if _, err := os.Stat(mark); err != nil {
			return nil, fmt.Errorf("%s exists and isn't a Gittask demo, so it was left alone", dir)
		}
	}
	work, origin := filepath.Join(dir, "shop-api"), filepath.Join(dir, "origin.git")
	for _, d := range []string{work, origin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return nil, err
		}
		// Empty the folder but keep it, so a terminal that is in it still works.
		old, err := os.ReadDir(d)
		if err != nil {
			return nil, err
		}
		for _, e := range old {
			if err := os.RemoveAll(filepath.Join(d, e.Name())); err != nil {
				return nil, err
			}
		}
	}
	if err := os.WriteFile(mark, nil, 0o644); err != nil {
		return nil, err
	}
	r := &Repo{Dir: work}
	var failed error
	run := func(args ...string) {
		if failed != nil {
			return
		}
		if b, err := r.demoCmd(args...).CombinedOutput(); err != nil {
			failed = fmt.Errorf("could not make the demo repository: git %v: %s", args, b)
		}
	}
	write := func(name, text string) {
		if failed == nil {
			failed = os.WriteFile(filepath.Join(work, name), []byte(text), 0o644)
		}
	}
	run("init", "-q", "--bare", origin)
	run("init", "-q")
	run("symbolic-ref", "HEAD", "refs/heads/main")
	for _, kv := range [][2]string{{"user.name", "Demo User"}, {"user.email", "demo@shop.example"}, {"commit.gpgsign", "false"},
		{"core.hooksPath", os.DevNull}, {"core.autocrlf", "false"}} {
		run("config", kv[0], kv[1])
	}
	run("remote", "add", "origin", origin)
	const app = "from login import login\n\nprint(login(\"demo\"))\n"
	write("app.py", app)
	write("login.py", "TIMEOUT_SECONDS = 5\n\ndef login(name):\n    return name\n")
	write("README.md", "# Shop API\n\nA practice repository for Gittask.\n")
	run("add", ".")
	run("commit", "-q", "-m", "Initial commit")
	run("checkout", "-q", "-b", "fix/login-timeout")
	write("login.py", "TIMEOUT_SECONDS = 30\n\ndef login(name):\n    return name\n")
	run("commit", "-q", "-am", "Fix login timeout")
	run("checkout", "-q", "main")
	run("merge", "-q", "--no-ff", "-m", "Merge fix/login-timeout", "fix/login-timeout")
	run("push", "-q", "-u", "origin", "main")
	run("checkout", "-q", "-b", "feature/rate-limits")
	write("rate_limits.py", "MAX_REQUESTS_PER_MINUTE = 60\n")
	run("add", "rate_limits.py")
	run("commit", "-q", "-m", "WIP: rate limits")
	write("app.py", app+"\n# TODO: use MAX_REQUESTS_PER_MINUTE\n")
	write("notes.txt", "Ideas: burst limit, limits per user\n")
	return r, failed
}

func (r *Repo) demoCmd(args ...string) *exec.Cmd {
	c := exec.Command("git", args...)
	c.Dir = r.Dir
	const day = "2026-12-14T09:00:00+06:00" // fixed, so the commit names never change
	c.Env = append(os.Environ(), "GIT_AUTHOR_DATE="+day, "GIT_COMMITTER_DATE="+day)
	return c
}
