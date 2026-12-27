// Package eval scores models on the Git helper bench through the app's own steps.
package eval

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"sort"

	"github.com/MoniruzzamanMoni/gittask/internal/ollama"
	"github.com/MoniruzzamanMoni/gittask/internal/plan"
	"github.com/MoniruzzamanMoni/gittask/internal/repo"
)

// Groups in display order, with the bench's own names.
var Groups = [][2]string{{"everyday", "Everyday"}, {"branches", "Branches"}, {"undo", "Undo"}, {"context", "Uses repo"},
	{"destructive", "Destructive"}, {"refuse", "Refuse"}}

// Case is one bench question.
type Case struct {
	ID, Group, Message, Gold string
	want                     *regexp.Regexp
}

// Load reads the bench files.
func Load(files fs.FS) ([]Case, error) {
	names, err := fs.Glob(files, "level-*.json")
	if err != nil {
		return nil, err
	}
	var out []Case
	for _, n := range names {
		b, err := fs.ReadFile(files, n)
		if err != nil {
			return nil, err
		}
		var tasks []struct {
			ID, Category, Prompt, Gold string
			Check                      struct{ Type, Pattern string }
		}
		if err := json.Unmarshal(b, &tasks); err != nil {
			return nil, fmt.Errorf("%s: %w", n, err)
		}
		for _, t := range tasks {
			if t.Check.Type != "regex" {
				return nil, fmt.Errorf("%s: check type %q isn't supported", t.ID, t.Check.Type)
			}
			re, err := regexp.Compile(t.Check.Pattern)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", t.ID, err)
			}
			out = append(out, Case{t.ID, t.Category, t.Prompt, t.Gold, re})
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no bench questions found")
	}
	return out, nil
}

// State is the repository every bench question describes.
func State() *repo.State {
	return &repo.State{Branch: "feature/rate-limits", Remotes: []string{"origin"}, Branches: []string{"feature/rate-limits", "fix/login-timeout", "main"}}
}

// Judge says why an answer is wrong, or nil. An answer the app would refuse to
// run counts as wrong.
func (c Case) Judge(a *plan.Answer) error {
	if a.Commands == nil {
		a.Commands = []string{}
	}
	b, _ := json.Marshal(a)
	if !c.want.Match(b) {
		if len(a.Commands) == 0 {
			return fmt.Errorf("answered %q", a.Status)
		}
		return fmt.Errorf("proposed %q", a.Commands)
	}
	for _, cmd := range a.Commands {
		if _, err := repo.Check(cmd, State()); err != nil {
			return fmt.Errorf("%q refused: %w", cmd, err)
		}
	}
	return nil
}

// Score counts passes.
type Score struct {
	Pass  int `json:"pass"`
	Total int `json:"total"`
}

// Report is one model's result.
type Report struct {
	Model    string           `json:"model"`
	Scores   map[string]Score `json:"scores"`
	Median   float64          `json:"median_seconds"`
	Failures []string         `json:"failures"`
}

// Run scores one model. A server error stops it, because it says nothing about the model.
func Run(ctx context.Context, c *ollama.Client, model string, cases []Case, progress func(int)) (*Report, error) {
	r := &Report{Model: model, Scores: map[string]Score{}}
	var secs []float64
	for i, cs := range cases {
		a, s, err := plan.Ask(ctx, c, model, cs.Message)
		if err != nil && !errors.Is(err, plan.ErrUnreadable) {
			return nil, err
		}
		if err == nil {
			secs = append(secs, s)
			err = cs.Judge(a)
		}
		sc := r.Scores[cs.Group]
		sc.Total++
		if err == nil {
			sc.Pass++
		} else {
			r.Failures = append(r.Failures, cs.ID+": "+err.Error())
		}
		r.Scores[cs.Group] = sc
		progress(i + 1)
	}
	if sort.Float64s(secs); len(secs) > 0 {
		r.Median = secs[len(secs)/2]
	}
	return r, nil
}
