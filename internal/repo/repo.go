package repo

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Repo is one repository on disk.
type Repo struct{ Dir string }

// File is a changed file.
type File struct {
	Path  string `json:"path"`
	Code  string `json:"code"` // git's two letters: staged, then not staged
	Label string `json:"label"`
}

// Commit is one line of history.
type Commit struct {
	Hash    string   `json:"hash"`
	Subject string   `json:"subject"`
	Refs    []string `json:"refs,omitempty"`
	Mine    bool     `json:"mine"` // part of the current branch
}

// State is what the repository looks like now.
type State struct {
	Name     string   `json:"name"`
	Branch   string   `json:"branch"` // empty when no branch is checked out
	Upstream string   `json:"upstream"`
	Track    string   `json:"track"` // such as "ahead 1"
	Remotes  []string `json:"remotes"`
	Branches []string `json:"branches"`
	Files    []File   `json:"files"`
	Commits  []Commit `json:"commits"`
	Stashes  []string `json:"stashes"`
	Print    string   `json:"-"` // changes whenever the repository does

	remoteNames []string // branches on a remote, without its name
	recent      []string
}

// Open finds the repository that dir is in.
func Open(dir string) (*Repo, error) {
	if _, err := exec.LookPath("git"); err != nil {
		return nil, errors.New("git isn't installed")
	}
	r := &Repo{Dir: dir}
	top, err := r.out("rev-parse", "--show-toplevel")
	if err != nil {
		return nil, fmt.Errorf("%s isn't inside a git repository", dir)
	}
	r.Dir = strings.TrimSpace(top)
	return r, nil
}

func (r *Repo) cmd(ctx context.Context, args ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, "git", args...) // an argument list: no shell is involved
	c.Dir = r.Dir
	c.WaitDelay = 2 * time.Second
	c.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_EDITOR=true", "GIT_SEQUENCE_EDITOR=true", "GIT_PAGER=cat", "LC_ALL=C")
	return c
}

func (r *Repo) out(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c := r.cmd(ctx, args...)
	c.Env = append(c.Env, "GIT_OPTIONAL_LOCKS=0")
	b, err := c.Output()
	return string(b), err
}

func lines(s string) []string {
	out := []string{}
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimRight(l, "\r"); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// State reads the repository.
func (r *Repo) State() (*State, error) {
	st := &State{Name: filepath.Base(r.Dir), Files: []File{}, Commits: []Commit{}}
	get := func(args ...string) string { s, _ := r.out(args...); return s }
	status, err := r.out("status", "--porcelain", "-z")
	if err != nil {
		return nil, errors.New("git can't read this repository")
	}
	parts := strings.Split(status, "\x00")
	for i := 0; i < len(parts); i++ {
		if len(parts[i]) < 4 {
			continue
		}
		f := File{Code: parts[i][:2], Path: parts[i][3:]}
		f.Label = label(f.Code)
		if f.Code[0] == 'R' || f.Code[0] == 'C' {
			i++ // the old name follows
		}
		st.Files = append(st.Files, f)
	}
	st.Branch = strings.TrimSpace(get("branch", "--show-current"))
	st.Remotes = lines(get("remote"))
	refs := get("for-each-ref", "--format=%(refname)%09%(objectname)%09%(upstream:short)%09%(upstream:track,nobracket)")
	st.Branches = []string{}
	for _, l := range lines(refs) {
		f := strings.Split(l, "\t")
		if b, ok := strings.CutPrefix(f[0], "refs/heads/"); ok {
			st.Branches = append(st.Branches, b)
			if b == st.Branch {
				st.Upstream, st.Track = f[2], f[3]
			}
		} else if b, ok := strings.CutPrefix(f[0], "refs/remotes/"); ok {
			if _, name, ok := strings.Cut(b, "/"); ok && name != "HEAD" {
				st.remoteNames = append(st.remoteNames, name)
			}
		}
	}
	mine := map[string]bool{}
	for _, h := range lines(get("log", "-200", "--format=%H")) {
		mine[h] = true
	}
	for _, l := range lines(get("log", "--topo-order", "-14", "--format=%H%x09%h%x09%s%x09%D", "--decorate=short", "HEAD", "--branches", "--remotes")) {
		f := strings.SplitN(l, "\t", 4)
		if len(f) < 4 {
			continue
		}
		c := Commit{Hash: f[1], Subject: f[2], Mine: mine[f[0]]}
		for _, d := range strings.Split(f[3], ", ") {
			d = strings.TrimPrefix(strings.TrimPrefix(d, "HEAD -> "), "tag: ")
			if d != "" && d != "HEAD" && !strings.HasSuffix(d, "/HEAD") {
				c.Refs = append(c.Refs, d)
			}
		}
		st.Commits = append(st.Commits, c)
	}
	st.recent = lines(get("log", "--oneline", "--no-decorate", "-5"))
	st.Stashes = lines(get("stash", "list", "--format=%gd %s"))
	sum := sha256.Sum256([]byte(status + "\x00" + st.Branch + "\x00" + refs + get("rev-parse", "HEAD") + get("diff", "--no-ext-diff", "HEAD") + strings.Join(st.Stashes, "\n")))
	st.Print = hex.EncodeToString(sum[:])
	return st, nil
}

func label(code string) string {
	switch {
	case code == "??":
		return "New, not added"
	case strings.Contains(code, "U") || code == "AA" || code == "DD":
		return "Conflict"
	case code[1] == ' ':
		return "Staged"
	case code[0] != ' ':
		return "Partly staged"
	case code[1] == 'D':
		return "Deleted"
	}
	return "Changed"
}

// Describe is the text the model gets. The bench uses the same form.
func (s *State) Describe() string {
	var b strings.Builder
	list := func(l []string) string {
		if len(l) == 0 {
			return "(none)"
		}
		return strings.Join(l, ", ")
	}
	branch, up := s.Branch, "(no upstream)"
	if branch == "" {
		branch = "(none)"
	}
	if s.Upstream != "" {
		up = "(tracks " + s.Upstream + ")"
	}
	fmt.Fprintf(&b, "Current branch: %s %s\nRemotes: %s\nLocal branches: %s\nStatus (git status --porcelain):\n", branch, up, list(s.Remotes), list(s.Branches))
	if len(s.Files) == 0 {
		b.WriteString("  (clean)\n")
	}
	for i, f := range s.Files {
		if i == 40 {
			fmt.Fprintf(&b, "  (and %d more)\n", len(s.Files)-i)
			break
		}
		fmt.Fprintf(&b, "  %s %s\n", f.Code, f.Path)
	}
	b.WriteString("Last commits (newest first):")
	if len(s.recent) == 0 {
		b.WriteString("\n  (none)")
	}
	for _, c := range s.recent {
		b.WriteString("\n  " + c)
	}
	return b.String()
}

// Effect is one thing a command would do, worked out by git, not the model.
type Effect struct {
	Text  string   `json:"text"`
	Items []string `json:"items,omitempty"`
	Lost  bool     `json:"lost"`
}

// Effects lists what the commands would destroy or upload, as things are now.
func (r *Repo) Effects(cmds []*Command, st *State) []Effect {
	out := []Effect{}
	add := func(lost bool, text string, items []string) {
		if len(items) > 0 {
			out = append(out, Effect{text, items, lost})
		}
	}
	get := func(args ...string) []string { s, _ := r.out(args...); return lines(s) }
	commits := func(args ...string) []string {
		return get(append([]string{"log", "-20", "--format=%h %s"}, args...)...)
	}
	var untracked []string
	for _, f := range st.Files {
		if f.Code == "??" {
			untracked = append(untracked, f.Path)
		}
	}
	changed := func(staged bool, paths []string) []string {
		var l []string
		for _, f := range st.Files {
			if f.Code != "??" && (staged || f.Code[1] != ' ') && match(f.Path, paths) {
				l = append(l, f.Path)
			}
		}
		return l
	}
	wipes, cleans := false, false
	for _, c := range cmds {
		if c.Level == Change && c.Sub == "push" && st.Branch != "" && !c.has("--tags") {
			remote := "origin"
			if len(c.pos) > 0 {
				remote = c.pos[0]
			}
			add(false, "Uploads to "+remote, commits(st.Branch, "--not", "--remotes="+remote))
		}
		if c.Level != Destroy {
			continue
		}
		before := len(out)
		paths := append(append([]string{}, c.pos...), c.paths...)
		switch c.Sub {
		case "reset":
			wipes = true
			add(true, "Changes that will be lost", changed(true, nil))
			if len(c.pos) > 0 {
				args := []string{"HEAD", "--not", c.pos[0]}
				if st.Branch != "" {
					args = append(args, "--exclude="+st.Branch)
				}
				add(true, "Commits that will be lost", commits(append(args, "--branches", "--remotes", "--tags")...))
			}
		case "restore":
			wipes = true
			add(true, "Changes that will be lost", changed(c.has("--staged", "-S"), paths))
		case "checkout":
			wipes = true
			if c.has("-f", "--force") {
				paths = nil
			}
			if len(c.pos) > 1 || (len(c.pos) == 1 && len(c.paths) > 0) {
				add(true, "Changes that will be lost", changed(true, paths))
			} else {
				add(true, "Changes that will be lost", changed(false, paths))
			}
		case "switch":
			if c.has("-f", "--force", "--discard-changes") {
				wipes = true
				add(true, "Changes that will be lost", changed(true, nil))
			}
		case "clean":
			cleans = true
			args := []string{"clean", "-n"}
			for _, o := range []string{"-d", "-x"} {
				if c.has(o) {
					args = append(args, o)
				}
			}
			var l []string
			for _, s := range get(append(append(args, "--"), paths...)...) {
				l = append(l, strings.TrimPrefix(s, "Would remove "))
			}
			add(true, "Files that will be deleted for good", l)
		case "branch":
			if len(c.pos) > 0 && c.has("-D", "-d", "--delete") {
				b := c.pos[0]
				add(true, "Commits that exist only on "+b, commits(b, "--not", "--exclude="+b, "--branches", "--remotes", "--tags"))
				if len(out) == before {
					add(false, "Safe to delete", []string{"Every commit on " + b + " is also somewhere else"})
				}
			}
		case "push":
			add(true, "Can overwrite", []string{"the branch on the remote, for everyone who uses it"})
		case "rebase":
			add(true, "Rewrites history", []string{"the commits on " + st.Branch})
		case "stash":
			add(true, "Stashed work that will be lost", st.Stashes)
		case "rm":
			add(true, "Files that will be deleted", paths)
		}
		if len(out) == before {
			if in([]string{"reset", "restore", "checkout", "clean", "stash"}, c.Sub) {
				add(false, "Nothing to lose right now", []string{c.Text})
			} else {
				add(true, "Hard to undo", []string{c.Text})
			}
		}
	}
	if wipes && !cleans {
		add(false, "Not touched", untracked)
	}
	return out
}

func match(path string, paths []string) bool {
	if len(paths) == 0 {
		return true
	}
	for _, p := range paths {
		p = strings.TrimSuffix(strings.TrimPrefix(p, "./"), "/")
		if p == "." || p == "" || p == path || strings.HasPrefix(path, p+"/") {
			return true
		}
		if ok, _ := filepath.Match(p, path); ok {
			return true
		}
	}
	return false
}

const maxOutput = 64 << 10

// Run runs one checked command.
func (r *Repo) Run(ctx context.Context, c *Command) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	x := r.cmd(ctx, c.Args...)
	var b bytes.Buffer
	x.Stdout, x.Stderr = &b, &b
	err := x.Run()
	if ctx.Err() == context.DeadlineExceeded {
		err = errors.New("it took longer than a minute and was stopped")
	}
	s := strings.TrimRight(b.String(), "\n")
	if len(s) > maxOutput {
		s = s[:maxOutput] + "\n… (cut here)"
	}
	return strings.ToValidUTF8(s, "?"), err
}

// RunHere runs one checked command in the person's own terminal, with their
// pager and colours, and lets git ask for a password.
func (r *Repo) RunHere(c *Command) error {
	x := exec.Command("git", c.Args...)
	x.Dir = r.Dir
	x.Env = append(os.Environ(), "GIT_EDITOR=true", "GIT_SEQUENCE_EDITOR=true")
	x.Stdin, x.Stdout, x.Stderr = os.Stdin, os.Stdout, os.Stderr
	return x.Run()
}
