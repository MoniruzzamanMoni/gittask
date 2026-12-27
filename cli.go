package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/MoniruzzamanMoni/gittask/internal/ollama"
	"github.com/MoniruzzamanMoni/gittask/internal/plan"
	"github.com/MoniruzzamanMoni/gittask/internal/repo"
)

const usage = `gittask turns plain English into git commands, and runs them after you confirm.

  gittask "create a branch for adding a button"
  gittask "undo my last commit but keep the changes"
  gittask -dry-run "push this branch"      show the commands, never run them

Options go before the request:
  -dry-run        show the commands, never run them
  -model NAME     use this Ollama model once
  -ollama URL     Ollama address

Other commands:
  gittask model           choose the model to use from now on
  gittask demo            make (or reset) a practice repository
  gittask eval -models A,B    score models on 24 git questions
  gittask web             the same thing as a page in the browser
`

// errQuiet ends with a failure code when the reason is already on screen.
var errQuiet = errors.New("already shown")

func dataDir() (string, error) {
	d := os.Getenv("GITTASK_HOME")
	if d == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		d = filepath.Join(home, ".gittask")
	}
	return d, os.MkdirAll(d, 0o700)
}

func savedModel(dir string) string {
	b, _ := os.ReadFile(filepath.Join(dir, "model"))
	return strings.TrimSpace(string(b))
}

func isTerminal(f *os.File) bool {
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

// terminal is where the conversation happens.
type terminal struct {
	in    *bufio.Reader
	out   io.Writer
	asks  bool // someone is there to answer
	color bool
}

func newTerminal() *terminal {
	tty := isTerminal(os.Stdout)
	return &terminal{in: bufio.NewReader(os.Stdin), out: os.Stdout, asks: tty && isTerminal(os.Stdin),
		color: tty && os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb"}
}

func (t *terminal) paint(code, s string) string {
	if !t.color {
		return s
	}
	return "\033[" + code + "m" + s + "\033[0m"
}

const (
	bold  = "1"
	dim   = "2"
	green = "32"
	amber = "33"
	red   = "1;31"
)

var levels = map[string]struct{ color, label string }{
	"read":    {green, "only looks"},
	"change":  {amber, "changes the repository"},
	"destroy": {red, "can lose work"},
	"refused": {red, "refused"},
}

// clean drops characters that could move the cursor or hide text. Model output,
// file names and commit messages can hold anything.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
}

func (t *terminal) line(prompt string) (string, bool) {
	fmt.Fprint(t.out, prompt)
	s, err := t.in.ReadString('\n')
	if err != nil {
		fmt.Fprintln(t.out)
		return "", false
	}
	return strings.TrimSpace(s), true
}

// show prints a plan: the commands, what the code found, then the model's words.
func (t *terminal) show(p *plan.Plan) {
	width := 0
	for _, s := range p.Steps {
		width = max(width, len([]rune(clean(s.Command))))
	}
	fmt.Fprintln(t.out)
	for _, s := range p.Steps {
		l := levels[s.Level]
		c := clean(s.Command)
		fmt.Fprintf(t.out, "  %s%s   %s\n", t.paint(bold, c), strings.Repeat(" ", width-len([]rune(c))), t.paint(l.color, l.label))
	}
	if p.Refused != "" {
		fmt.Fprintf(t.out, "\n  %s\n", clean(p.Refused))
	}
	if len(p.Effects) > 0 {
		fmt.Fprintln(t.out)
	}
	for _, e := range p.Effects {
		text := e.Text + ":"
		if e.Lost {
			text = t.paint(red, text)
		}
		fmt.Fprintf(t.out, "  %s\n", text)
		for _, x := range e.Items {
			fmt.Fprintf(t.out, "    %s\n", clean(x))
		}
	}
	if p.Explanation != "" {
		fmt.Fprintf(t.out, "\n  %s\n", t.paint(dim, "Model: "+clean(p.Explanation)))
	}
	fmt.Fprintln(t.out)
}

func (t *terminal) confirm(level string) bool {
	switch level {
	case "read":
		a, ok := t.line("  Press Enter to run, or n to cancel: ")
		return ok && (a == "" || isYes(a))
	case "destroy":
		a, ok := t.line("  " + t.paint(red, "Type yes to run: "))
		return ok && strings.EqualFold(a, "yes")
	}
	a, ok := t.line("  Run? [y/N] ")
	return ok && isYes(a)
}

func isYes(a string) bool { return strings.EqualFold(a, "y") || strings.EqualFold(a, "yes") }

// wait shows that the model is working, and for how long.
func (t *terminal) wait(model string) (stop func()) {
	if !t.color {
		return func() {}
	}
	done, gone := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(gone)
		start := time.Now()
		tick := time.NewTicker(100 * time.Millisecond)
		defer tick.Stop()
		for i := 0; ; i++ {
			fmt.Fprintf(t.out, "\r  %c %s", []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")[i%10], t.paint(dim, fmt.Sprintf("%s is thinking, %d s", model, int(time.Since(start).Seconds()))))
			select {
			case <-done:
				fmt.Fprint(t.out, "\r\033[K")
				return
			case <-tick.C:
			}
		}
	}()
	return func() { close(done); <-gone }
}

func friendly(err error) error {
	switch {
	case errors.Is(err, plan.ErrUnreadable):
		return errors.New("the model couldn't answer that. Try other words, or another model with: gittask model")
	case strings.Contains(err.Error(), "connection refused"):
		return errors.New("Ollama isn't answering. Start Ollama, then try again")
	case strings.Contains(err.Error(), "not found"):
		return fmt.Errorf("%w. Choose an installed one with: gittask model", err)
	}
	return err
}

// pick lets the person choose an installed model, and remembers it.
func (t *terminal) pick(c *ollama.Client, dir, current string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	list, err := c.Models(ctx)
	if err != nil {
		return "", friendly(err)
	}
	if len(list) == 0 {
		return "", errors.New("Ollama has no models yet. Get one with: ollama pull qwen2.5-coder:3b")
	}
	fmt.Fprintln(t.out, "\n  Models in Ollama:")
	for i, m := range list {
		mark := ""
		if m.Name == current {
			mark = t.paint(green, "  in use")
		}
		fmt.Fprintf(t.out, "  %2d  %s %s%s\n", i+1, clean(m.Name), t.paint(dim, fmt.Sprintf("%.1f GB", float64(m.Size)/1e9)), mark)
	}
	if !t.asks {
		return "", errors.New("choose one with: gittask model NAME")
	}
	a, ok := t.line(fmt.Sprintf("\n  Which one? [1-%d] ", len(list)))
	n, err := strconv.Atoi(a)
	if !ok || err != nil || n < 1 || n > len(list) {
		return "", errors.New("no model chosen")
	}
	return list[n-1].Name, saveModel(dir, list[n-1].Name)
}

func saveModel(dir, name string) error {
	return os.WriteFile(filepath.Join(dir, "model"), []byte(name), 0o600)
}

func chooseModel(args []string) error {
	dir, err := dataDir()
	if err != nil {
		return err
	}
	var name string
	if len(args) == 1 {
		if name = args[0]; strings.HasPrefix(name, "-") {
			return errors.New("use: gittask model, or gittask model NAME")
		}
		err = saveModel(dir, name)
	} else {
		name, err = newTerminal().pick(ollama.New(ollamaURL()), dir, savedModel(dir))
	}
	if err == nil {
		fmt.Printf("  Gittask now uses %s.\n", clean(name))
	}
	return err
}

func makeDemo() error {
	dir, err := dataDir()
	if err != nil {
		return err
	}
	r, err := repo.Demo(filepath.Join(dir, "demo"))
	if err != nil {
		return err
	}
	fmt.Printf("Practice repository ready. Go there with:\n\n  cd %s\n\nThen try:\n\n", r.Dir)
	for _, s := range []string{"create a branch for adding a button", "undo my last commit but keep the changes", "push this branch",
		"throw away all my uncommitted changes, including untracked files", "book me a flight to London"} {
		fmt.Printf("  gittask %q\n", s)
	}
	fmt.Println("\nRun gittask demo again to reset it.")
	return nil
}

func request(args []string) error {
	f := flag.NewFlagSet("gittask", flag.ContinueOnError)
	f.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	dry := f.Bool("dry-run", false, "")
	model := f.String("model", "", "")
	base := f.String("ollama", ollamaURL(), "")
	if err := f.Parse(args); err != nil {
		return errQuiet
	}
	text := strings.Join(strings.Fields(strings.Join(f.Args(), " ")), " ")
	if text == "" {
		return errors.New(`say what git should do, for example: gittask "push this branch"`)
	}
	if len(text) > 1000 {
		return errors.New("that request is too long")
	}
	r, err := repo.Open(".")
	if err != nil {
		return errors.New("this folder isn't inside a git repository. Try gittask demo for a practice one")
	}
	dir, err := dataDir()
	if err != nil {
		return err
	}
	t, c := newTerminal(), ollama.New(*base)
	if *model == "" {
		if *model = savedModel(dir); *model == "" {
			if *model, err = t.pick(c, dir, ""); err != nil {
				return err
			}
		}
	}
	return t.handle(r, c, *model, text, *dry, r.RunHere)
}

// handle is one request from start to end. run does the actual work, so tests
// can watch it.
func (t *terminal) handle(r *repo.Repo, c *ollama.Client, model, text string, dry bool, run func(*repo.Command) error) error {
	st, err := r.State()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	stop := t.wait(model)
	a, _, err := plan.Ask(ctx, c, model, plan.Message(st.Describe(), text))
	stop()
	if err != nil {
		return friendly(err)
	}
	p := plan.Check(a, r, st)
	switch p.Status {
	case "not_git":
		fmt.Fprintln(t.out, "  That isn't a git task. Nothing was run.")
		return errQuiet
	case "unsure":
		fmt.Fprintln(t.out, "  Not sure what you want git to do. Try other words. Nothing was run.")
		if p.Explanation != "" {
			fmt.Fprintln(t.out, "  "+t.paint(dim, "Model: "+clean(p.Explanation)))
		}
		return errQuiet
	}
	t.show(p)
	if p.Status == "refused" {
		fmt.Fprintln(t.out, "  Nothing was run.")
		return errQuiet
	}
	if dry {
		fmt.Fprintln(t.out, "  Dry run: nothing was run.")
		return nil
	}
	if !t.asks {
		fmt.Fprintln(t.out, "  Nothing was run, because nobody can confirm here.")
		return errQuiet
	}
	if !t.confirm(p.Level) {
		fmt.Fprintln(t.out, "  Cancelled. Nothing was run.")
		return errQuiet
	}
	// The warning was about the repository as it was then.
	if now, err := r.State(); err != nil || now.Print != st.Print {
		return errors.New("the repository changed while you were deciding. Nothing was run, please ask again")
	}
	fmt.Fprintln(t.out)
	for i, cmd := range p.Commands {
		fmt.Fprintln(t.out, t.paint(dim, "$ "+clean(cmd.Text)))
		if err := run(cmd); err != nil {
			fmt.Fprintln(t.out, t.paint(red, "Failed: "+clean(cmd.Text)))
			if left := len(p.Commands) - i - 1; left > 0 {
				fmt.Fprintf(t.out, "Stopped there. Not run: %d more.\n", left)
			}
			return errQuiet
		}
	}
	fmt.Fprintln(t.out, t.paint(green, "Done."))
	return nil
}
