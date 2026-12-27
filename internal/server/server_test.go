package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/MoniruzzamanMoni/gittask/internal/ollama"
	"github.com/MoniruzzamanMoni/gittask/internal/repo"
)

type harness struct {
	t    *testing.T
	url  string
	dir  string
	next string // the model's next reply
}

func setup(t *testing.T) *harness {
	h := &harness{t: t}
	ai := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"message": map[string]string{"content": h.next}, "done_reason": "stop"})
	}))
	t.Cleanup(ai.Close)
	base := filepath.Join(t.TempDir(), "demo")
	fresh := func() (*repo.Repo, error) { return repo.Demo(base) }
	r, err := fresh()
	if err != nil {
		t.Fatal(err)
	}
	h.dir = r.Dir
	srv := httptest.NewServer(New(Config{Repo: r, Ollama: ollama.New(ai.URL), Web: fstest.MapFS{}, Model: "m", NewDemo: fresh}))
	t.Cleanup(srv.Close)
	h.url = srv.URL
	return h
}

func (h *harness) post(path string, body any) (int, map[string]any) {
	b, _ := json.Marshal(body)
	r, err := http.Post(h.url+path, "application/json", strings.NewReader(string(b)))
	if err != nil {
		h.t.Fatal(err)
	}
	defer r.Body.Close()
	var m map[string]any
	_ = json.NewDecoder(r.Body).Decode(&m)
	return r.StatusCode, m
}

func (h *harness) ask(commands ...string) map[string]any {
	b, _ := json.Marshal(map[string]any{"status": "ok", "commands": commands, "explanation": "x"})
	h.next = string(b)
	code, m := h.post("/api/ask", map[string]string{"request": "do it"})
	if code != 200 {
		h.t.Fatal(code, m)
	}
	return m
}

func (h *harness) exists(name string) bool {
	_, err := os.Stat(filepath.Join(h.dir, name))
	return err == nil
}

func TestApproveOnce(t *testing.T) {
	h := setup(t)
	p := h.ask("git add notes.txt")
	code, m := h.post("/api/run", map[string]any{"id": p["id"]})
	if code != 200 {
		t.Fatal(code, m)
	}
	if code, _ := h.post("/api/run", map[string]any{"id": p["id"]}); code != http.StatusConflict {
		t.Error("a plan ran twice")
	}
}

func TestDestroyNeedsYes(t *testing.T) {
	h := setup(t)
	p := h.ask("git clean -fd")
	if p["level"] != "destroy" {
		t.Fatal(p)
	}
	for _, c := range []string{"", "y", "no"} {
		if code, _ := h.post("/api/run", map[string]any{"id": p["id"], "confirm": c}); code != http.StatusConflict || !h.exists("notes.txt") {
			t.Errorf("ran with %q", c)
		}
	}
	if code, m := h.post("/api/run", map[string]any{"id": p["id"], "confirm": "Yes"}); code != 200 || h.exists("notes.txt") {
		t.Error(code, m)
	}
	if code, _ := h.post("/api/demo/reset", map[string]any{}); code != 200 || !h.exists("notes.txt") {
		t.Error("reset didn't bring the demo back")
	}
}

func TestChangedRepoStopsPlan(t *testing.T) {
	h := setup(t)
	p := h.ask("git clean -fd")
	os.WriteFile(filepath.Join(h.dir, "new.txt"), []byte("important"), 0o600)
	if code, _ := h.post("/api/run", map[string]any{"id": p["id"], "confirm": "yes"}); code != http.StatusConflict || !h.exists("new.txt") {
		t.Error("deleted a file the person was never told about")
	}
}

func TestRefusedAndNotGitNeverRun(t *testing.T) {
	h := setup(t)
	p := h.ask("git add notes.txt", "git clean -fd; rm -rf .")
	if p["status"] != "refused" {
		t.Fatal(p)
	}
	if code, _ := h.post("/api/run", map[string]any{"id": p["id"], "confirm": "yes"}); code != http.StatusConflict {
		t.Error("ran part of a refused plan")
	}
	h.next = `{"status":"not_git","commands":["git clean -fd"],"explanation":"x"}`
	_, m := h.post("/api/ask", map[string]string{"request": "book a flight"})
	if m["status"] != "not_git" || len(m["steps"].([]any)) != 0 {
		t.Error(m)
	}
}

func TestStopsAtFirstFailure(t *testing.T) {
	h := setup(t)
	p := h.ask("git switch nowhere", "git add notes.txt")
	_, m := h.post("/api/run", map[string]any{"id": p["id"]})
	if r := m["results"].([]any); len(r) != 1 || m["skipped"] != 1.0 {
		t.Error(m)
	}
}

func TestOtherSitesAreRefused(t *testing.T) {
	h := setup(t)
	for _, set := range []func(*http.Request){
		func(r *http.Request) { r.Host = "evil.example" },
		func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") },
		func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") },
	} {
		r, _ := http.NewRequest("POST", h.url+"/api/demo/reset", strings.NewReader("{}"))
		r.Header.Set("Content-Type", "application/json")
		set(r)
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode < 400 {
			t.Errorf("got %d", resp.StatusCode)
		}
	}
}
