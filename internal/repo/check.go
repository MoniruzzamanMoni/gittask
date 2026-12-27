// Package repo reads a git repository, checks proposed git commands and runs
// the approved ones. The checks are code: no model decides what is safe.
package repo

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Level says how much a command can do.
type Level int

// From harmless to dangerous.
const (
	Read    Level = iota // only looks
	Change               // changes the repository, nothing is lost
	Destroy              // can lose work
)

func (l Level) String() string { return [...]string{"read", "change", "destroy"}[l] }

// Command is a checked git command.
type Command struct {
	Text  string // as proposed
	Args  []string
	Sub   string
	Level Level
	opts  map[string]bool // options used, short ones one letter each
	pos   []string        // everything else, before "--"
	paths []string        // after "--"
}

// Options each command may use. Anything not listed is refused, so options
// that start other programs or write files can't get through, whatever they
// are called. "x:" takes a value, "x=" may have one after "=".
var allowed = map[string]struct{ long, short string }{
	"status":      {"short branch porcelain= untracked-files= ignored", "sb"},
	"log":         {"oneline graph all stat patch name-only name-status decorate= author: since: until: after: before: grep: max-count: merges no-merges reverse first-parent follow format= pretty= abbrev-commit branches remotes tags", "pn:S:G:i"},
	"diff":        {"staged cached stat name-only name-status word-diff=", "wb"},
	"show":        {"stat name-only name-status oneline patch no-patch format= pretty=", "ps"},
	"blame":       {"", "L:w"},
	"shortlog":    {"summary numbered email", "sne"},
	"cherry":      {"", "v"},
	"reflog":      {"", "n:"},
	"remote":      {"verbose", "v"},
	"branch":      {"list all remotes verbose merged no-merged contains delete move copy force show-current set-upstream-to: unset-upstream sort=", "arvdDmMcClfu:"},
	"tag":         {"list delete annotate message:", "ldam:n"},
	"add":         {"all update", "Au"},
	"commit":      {"message: all amend no-edit allow-empty", "m:a"},
	"switch":      {"create force-create discard-changes force detach track", "cCfdt"},
	"checkout":    {"force detach track", "bBft"},
	"restore":     {"staged worktree source:", "SWs:"},
	"reset":       {"soft mixed hard", ""},
	"revert":      {"no-edit no-commit abort continue mainline:", "nm:"},
	"merge":       {"no-ff ff-only squash no-edit abort continue", "m:"},
	"rebase":      {"abort continue skip onto:", ""},
	"cherry-pick": {"abort continue no-commit", "xn"},
	"stash":       {"include-untracked all staged keep-index message:", "uakm:p"},
	"fetch":       {"all prune tags", "p"},
	"pull":        {"rebase= no-rebase ff-only prune", "r"},
	"push":        {"set-upstream force force-with-lease= delete tags all", "ufd"},
	"clean":       {"force dry-run", "fdnx"},
	"rm":          {"cached force", "rf"},
	"mv":          {"", ""},
}

var (
	reCount = regexp.MustCompile(`^-\d+$`)
	reHash  = regexp.MustCompile(`^(?:HEAD|@|[0-9a-f]{7,40})(?:[~^]\d*)*$`)
)

// split breaks a command into arguments the way a shell would, but refuses
// everything a shell would act on. No shell ever runs.
func split(s string) ([]string, error) {
	var out []string
	var cur strings.Builder
	started := false
	quote := rune(0)
	for _, r := range s {
		switch {
		case r < 32 || r == 127:
			return nil, errors.New("it contains a line break or control character")
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote, started = r, true
		case strings.ContainsRune(";|&<>`$\\()", r):
			return nil, fmt.Errorf("it contains %q, a shell character or a placeholder", r)
		case r == ' ':
			if started {
				out = append(out, cur.String())
				cur.Reset()
				started = false
			}
		default:
			cur.WriteRune(r)
			started = true
		}
	}
	if quote != 0 {
		return nil, errors.New("a quote isn't closed")
	}
	if started {
		out = append(out, cur.String())
	}
	return out, nil
}

// Check parses a proposed command and decides its level, or says why it can't run.
func Check(text string, st *State) (*Command, error) {
	args, err := split(strings.TrimSpace(text))
	if err != nil {
		return nil, err
	}
	if len(args) < 2 || args[0] != "git" {
		return nil, errors.New("it isn't a git command")
	}
	c := &Command{Text: strings.TrimSpace(text), Args: args[1:], Sub: args[1], opts: map[string]bool{}}
	spec, ok := allowed[c.Sub]
	if !ok {
		return nil, fmt.Errorf("Gittask doesn't run \"git %s\"", c.Sub)
	}
	long := map[string]byte{}
	for _, f := range strings.Fields(spec.long) {
		kind := byte(0)
		if k := f[len(f)-1]; k == ':' || k == '=' {
			f, kind = f[:len(f)-1], k
		}
		long["--"+f] = kind
	}
	rest := c.Args[1:]
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		need := func() error {
			if i++; i >= len(rest) {
				return fmt.Errorf("%s needs a value", a)
			}
			return nil
		}
		switch {
		case a == "--":
			c.paths = rest[i+1:]
			i = len(rest)
		case strings.HasPrefix(a, "--"):
			name, _, hasValue := strings.Cut(a, "=")
			kind, ok := long[name]
			if !ok || (hasValue && kind == 0) {
				return nil, fmt.Errorf("the option %s isn't on Gittask's list", a)
			}
			c.opts[name] = true
			if kind == ':' && !hasValue {
				if err := need(); err != nil {
					return nil, err
				}
			}
		case reCount.MatchString(a) && (c.Sub == "log" || c.Sub == "reflog"):
		case len(a) > 1 && a[0] == '-':
			for j := 1; j < len(a); j++ {
				k := strings.IndexByte(spec.short, a[j])
				if k < 0 || a[j] == ':' {
					return nil, fmt.Errorf("the option %s isn't on Gittask's list", a)
				}
				c.opts["-"+a[j:j+1]] = true
				if k+1 < len(spec.short) && spec.short[k+1] == ':' {
					if j == len(a)-1 {
						if err := need(); err != nil {
							return nil, err
						}
					}
					break
				}
			}
		default:
			c.pos = append(c.pos, a)
		}
	}
	if err := c.extra(st); err != nil {
		return nil, err
	}
	c.Level = c.level(st)
	return c, nil
}

func (c *Command) has(names ...string) bool {
	for _, n := range names {
		if c.opts[n] {
			return true
		}
	}
	return false
}

func in(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func (c *Command) extra(st *State) error {
	switch c.Sub {
	case "fetch", "pull", "push":
		// Only remotes the repository already has: an address could be anything.
		if len(c.pos) > 0 && !in(st.Remotes, c.pos[0]) {
			return fmt.Errorf("%q isn't a remote of this repository", c.pos[0])
		}
	case "remote":
		if len(c.pos) > 0 {
			return errors.New("Gittask only lists remotes, it doesn't change them")
		}
	case "reflog":
		if len(c.pos) > 0 && c.pos[0] != "show" {
			return errors.New("Gittask only shows the reflog")
		}
	case "stash":
		if len(c.pos) > 0 && !in([]string{"list", "show", "push", "pop", "apply", "drop", "clear"}, c.pos[0]) {
			return fmt.Errorf("Gittask doesn't run \"git stash %s\"", c.pos[0])
		}
	}
	return nil
}

// level decides how much the command can do. When in doubt, it says Destroy.
func (c *Command) level(st *State) Level {
	switch c.Sub {
	case "status", "log", "diff", "show", "blame", "shortlog", "cherry", "reflog", "remote":
		return Read
	case "branch":
		force := c.has("-f", "--force")
		switch {
		case c.has("-D", "-M", "-C") || force:
			return Destroy
		case c.has("-d", "--delete", "-m", "--move", "-c", "--copy", "-u", "--set-upstream-to", "--unset-upstream"):
			return Change
		case len(c.pos) > 0 && !c.has("--list", "-l", "--contains", "--merged", "--no-merged"):
			return Change // creates a branch
		}
		return Read
	case "tag":
		if c.has("-d", "--delete") {
			return Destroy
		}
		if len(c.pos) == 0 || c.has("-l", "--list") {
			return Read
		}
		return Change
	case "stash":
		if len(c.pos) > 0 {
			switch c.pos[0] {
			case "list", "show":
				return Read
			case "drop", "clear":
				return Destroy
			}
		}
		return Change
	case "reset":
		if c.has("--hard") {
			return Destroy
		}
		return Change
	case "restore":
		if c.has("--staged", "-S") && !c.has("--worktree", "-W") {
			return Change
		}
		return Destroy
	case "clean":
		if c.has("-n", "--dry-run") {
			return Read
		}
		return Destroy
	case "rm":
		if c.has("--cached") && !c.has("-f", "--force") {
			return Change
		}
		return Destroy
	case "switch":
		if c.has("-C", "--force-create", "-f", "--force", "--discard-changes") {
			return Destroy
		}
		return Change
	case "checkout":
		if c.has("-B", "-f", "--force") || len(c.paths) > 0 {
			return Destroy
		}
		if c.has("-b") {
			return Change
		}
		if len(c.pos) == 1 && (in(st.Branches, c.pos[0]) || in(st.remoteNames, c.pos[0]) || reHash.MatchString(c.pos[0])) {
			return Change
		}
		return Destroy // it may be a file, and then its changes are lost
	case "push":
		if c.has("-f", "--force", "--force-with-lease", "-d", "--delete") {
			return Destroy
		}
		for _, p := range c.pos {
			if strings.HasPrefix(p, "+") || strings.HasPrefix(p, ":") {
				return Destroy
			}
		}
		return Change
	case "rebase":
		return Destroy
	case "merge", "cherry-pick", "revert":
		if c.has("--abort") {
			return Destroy // drops conflict fixes made so far
		}
	}
	return Change
}
