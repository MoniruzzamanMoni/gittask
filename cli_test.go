package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MoniruzzamanMoni/gittask/internal/ollama"
	"github.com/MoniruzzamanMoni/gittask/internal/repo"
)

// say runs one request with a simulated model and typed answer.
func say(t *testing.T, status string, cmds []string, typed string, dry, asks bool, before func(dir string)) (out string, ran []string) {
	t.Helper()
	ai := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		c, _ := json.Marshal(map[string]any{"status": status, "commands": cmds, "explanation": "words \x1b[2J here"})
		_ = json.NewEncoder(w).Encode(map[string]any{"message": map[string]string{"content": string(c)}, "done_reason": "stop"})
	}))
	defer ai.Close()
	r, err := repo.Demo(filepath.Join(t.TempDir(), "demo"))
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	in := &hook{Reader: strings.NewReader(typed), f: func() {
		if before != nil {
			before(r.Dir)
		}
	}}
	term := &terminal{in: bufio.NewReader(in), out: &b, asks: asks}
	err = term.handle(r, ollama.New(ai.URL), "m", "x", dry, func(c *repo.Command) error { ran = append(ran, c.Text); return nil })
	if err != nil {
		b.WriteString(err.Error())
	}
	return b.String(), ran
}

// hook runs f when the answer is read, so after the plan was shown.
type hook struct {
	*strings.Reader
	f func()
}

func (h *hook) Read(p []byte) (int, error) { h.f(); return h.Reader.Read(p) }

func TestConfirm(t *testing.T) {
	look, change, destroy := []string{"git status"}, []string{"git switch -c feature/add-button"}, []string{"git clean -fd"}
	for _, x := range []struct {
		cmds  []string
		typed string
		runs  bool
	}{
		{look, "\n", true}, {look, "n\n", false}, {look, "", false},
		{change, "y\n", true}, {change, "YES\n", true}, {change, "\n", false}, {change, "n\n", false}, {change, "", false},
		{destroy, "yes\n", true}, {destroy, "y\n", false}, {destroy, "\n", false}, {destroy, "", false},
	} {
		if out, ran := say(t, "ok", x.cmds, x.typed, false, true, nil); (len(ran) == 1) != x.runs {
			t.Errorf("%v with %q ran %v\n%s", x.cmds, x.typed, ran, out)
		}
	}
}

func TestNeverRunsWithoutApproval(t *testing.T) {
	add := []string{"git add notes.txt"}
	if out, ran := say(t, "ok", add, "y\n", true, true, nil); ran != nil {
		t.Error("dry run ran", out)
	}
	if out, ran := say(t, "ok", add, "y\n", false, false, nil); ran != nil {
		t.Error("ran without a terminal", out)
	}
	if out, ran := say(t, "not_git", add, "y\n", false, true, nil); ran != nil || !strings.Contains(out, "isn't a git task") {
		t.Error(ran, out)
	}
	if out, ran := say(t, "ok", []string{"git add notes.txt", "git status; id"}, "y\n", false, true, nil); ran != nil || !strings.Contains(out, "refused") {
		t.Error(ran, out)
	}
	if out, ran := say(t, "ok", []string{"git clean -fd"}, "yes\n", false, true, func(d string) {
		os.WriteFile(filepath.Join(d, "new.txt"), []byte("x"), 0o600)
	}); ran != nil || !strings.Contains(out, "changed while") {
		t.Error("ran on a changed repository", ran, out)
	}
}

func TestOutputCantControlTheTerminal(t *testing.T) {
	if out, _ := say(t, "ok", []string{"git status"}, "n\n", false, true, nil); strings.Contains(out, "\x1b") || !strings.Contains(out, "words") {
		t.Errorf("%q", out)
	}
}

func TestWarningNamesFiles(t *testing.T) {
	out, _ := say(t, "ok", []string{"git checkout -- ."}, "\n", false, true, nil)
	for _, want := range []string{"can lose work", "Changes that will be lost:\n    app.py", "Not touched:\n    notes.txt", "Cancelled"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}
