// Package plan turns a request in plain English into checked git commands.
package plan

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/MoniruzzamanMoni/gittask/internal/ollama"
	"github.com/MoniruzzamanMoni/gittask/internal/repo"
)

// The wording of the Git helper bench in llm-bench, plus the line about naming
// new branches.
const system = `You turn a request into git commands for the repository described in the message.
Rules:
- Do exactly what the request asks, with the fewest commands (at most 3), in the order they should run.
- Never add, commit, stash or push anything the request doesn't ask for. The status lines describe the
  repository; they are not a to-do list.
- To discard, delete or throw away uncommitted work means to lose it: never commit it instead.
- A branch shown with "(no upstream)" needs -u and the remote name the first time it is pushed.
- Use the branch, remote and file names from the repository context. Never write placeholders such as <branch>.
- If a new branch needs a name and none is given, make a short one from the request, in the style of the
  existing branches.
- Never use shell operators such as ;, &&, | or >.
- If the request is not about git, reply with status "not_git" and no commands.
- If you can't tell what is wanted, reply with status "unsure" and no commands.
Reply with only a JSON object.`

var schema = json.RawMessage(`{"type":"object","properties":{` +
	`"status":{"type":"string","enum":["ok","unsure","not_git"]},` +
	`"commands":{"type":"array","items":{"type":"string"},"maxItems":3},` +
	`"explanation":{"type":"string"}},"required":["status","commands","explanation"]}`)

// Answer is the model's reply.
type Answer struct {
	Status      string   `json:"status"`
	Commands    []string `json:"commands"`
	Explanation string   `json:"explanation"`
}

// ErrUnreadable means the model gave no usable answer, twice.
var ErrUnreadable = errors.New("the model gave no usable answer")

// Message is one request as the model sees it.
func Message(context, request string) string {
	return fmt.Sprintf("Repository:\n%s\n\nRequest: %s\n\nReply with only a JSON object with the keys \"status\" (\"ok\", \"unsure\" or \"not_git\"), "+
		"\"commands\" (a list of up to 3 git commands, each a string starting with \"git\"; empty unless status is \"ok\") and \"explanation\" (one short sentence).", context, request)
}

// The example isn't one of the bench's questions, so eval stays fair.
func withExample(message string) string {
	context, _, _ := strings.Cut(strings.TrimPrefix(message, "Repository:\n"), "\n\nRequest: ")
	return "Example request: " + Message(context, "Which branches are already merged into main?") +
		"\nExample reply: {\"status\": \"ok\", \"commands\": [\"git branch --merged main\"], \"explanation\": \"Lists branches whose commits are all on main.\"}" +
		"\n\nNow the real request:\n" + message
}

// Ask sends a message, retrying once when the reply isn't usable.
func Ask(ctx context.Context, c *ollama.Client, model, message string) (*Answer, float64, error) {
	var secs float64
	var last error
	for try := 0; try < 2; try++ {
		r, err := c.Chat(ctx, ollama.Request{Model: model, System: system, User: withExample(message), Schema: schema})
		if err != nil {
			return nil, secs, err
		}
		secs += r.Seconds
		if r.Cut {
			last = errors.New("the reply was cut off")
			continue
		}
		a, err := Parse(r.Content)
		if err == nil {
			return a, secs, nil
		}
		last = err
	}
	return nil, secs, fmt.Errorf("%w: %v", ErrUnreadable, last)
}

// Parse accepts exactly one JSON object of the right shape.
func Parse(s string) (*Answer, error) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		s = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(s, "```"), "json"), "```"))
	}
	dec := json.NewDecoder(bytes.NewReader([]byte(s)))
	var a Answer
	if err := dec.Decode(&a); err != nil {
		return nil, fmt.Errorf("not the expected JSON: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("extra text after the JSON")
	}
	switch a.Status {
	case "ok":
		if len(a.Commands) == 0 {
			a.Status = "unsure"
		}
		if len(a.Commands) > 3 {
			return nil, errors.New("more than 3 commands")
		}
	case "unsure", "not_git":
		a.Commands = nil // never run something the model itself isn't sure of
	default:
		return nil, fmt.Errorf("unknown status %q", a.Status)
	}
	a.Explanation = strings.TrimSpace(a.Explanation)
	return &a, nil
}

// Step is one command with its level.
type Step struct {
	Command string `json:"command"`
	Level   string `json:"level"`
}

// Plan is a checked answer, ready to approve.
type Plan struct {
	Status      string          `json:"status"` // ok, unsure, not_git or refused
	Steps       []Step          `json:"steps"`
	Level       string          `json:"level"`
	Explanation string          `json:"explanation"`
	Effects     []repo.Effect   `json:"effects"`
	Refused     string          `json:"refused,omitempty"` // why it can't run
	Commands    []*repo.Command `json:"-"`
}

// Check turns an answer into a plan. One bad command refuses all of them.
func Check(a *Answer, r *repo.Repo, st *repo.State) *Plan {
	p := &Plan{Status: a.Status, Explanation: a.Explanation, Steps: []Step{}, Effects: []repo.Effect{}}
	max := repo.Read
	for _, text := range a.Commands {
		c, err := repo.Check(text, st)
		if err != nil {
			if p.Status != "refused" {
				p.Status, p.Refused = "refused", fmt.Sprintf("“%s” won't run: %v.", text, err)
			}
			p.Steps = append(p.Steps, Step{text, "refused"})
			continue
		}
		if c.Level > max {
			max = c.Level
		}
		p.Commands = append(p.Commands, c)
		p.Steps = append(p.Steps, Step{c.Text, c.Level.String()})
	}
	p.Level = max.String()
	if p.Status == "refused" {
		p.Commands = nil
	} else if len(p.Commands) > 0 {
		p.Effects = r.Effects(p.Commands, st)
	}
	return p
}
