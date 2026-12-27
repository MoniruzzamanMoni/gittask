// Package server is the local web interface.
package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/MoniruzzamanMoni/gittask/internal/ollama"
	"github.com/MoniruzzamanMoni/gittask/internal/plan"
	"github.com/MoniruzzamanMoni/gittask/internal/repo"
)

// Config sets up a Server.
type Config struct {
	Repo    *repo.Repo
	Ollama  *ollama.Client
	Web     fs.FS
	Model   string
	Save    string                     // file that remembers the model
	NewDemo func() (*repo.Repo, error) // set in demo mode
}

// Server serves the page.
type Server struct {
	cfg Config
	mux *http.ServeMux

	mu      sync.Mutex // held while commands run, so nothing overlaps
	id      string     // the one plan that may still be approved
	plan    *plan.Plan
	planned string // the repository's fingerprint when it was made
}

// New returns a ready Server.
func New(cfg Config) *Server {
	s := &Server{cfg: cfg, mux: http.NewServeMux()}
	s.mux.Handle("GET /", http.FileServerFS(cfg.Web))
	s.mux.HandleFunc("GET /api/state", s.state)
	s.mux.HandleFunc("GET /api/models", s.models)
	s.mux.HandleFunc("POST /api/model", s.setModel)
	s.mux.HandleFunc("POST /api/ask", s.ask)
	s.mux.HandleFunc("POST /api/run", s.run)
	if cfg.NewDemo != nil {
		s.mux.HandleFunc("POST /api/demo/reset", s.reset)
	}
	return s
}

// ServeHTTP lets only this computer's own page in. Other websites can't start
// a command, even by pointing their name at 127.0.0.1.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !isLocal(r.Host) {
		http.Error(w, "open this app at http://localhost", http.StatusForbidden)
		return
	}
	if o := r.Header.Get("Origin"); o != "" {
		if u, err := url.Parse(o); err != nil || u.Host != r.Host {
			http.Error(w, "other websites can't use this app", http.StatusForbidden)
			return
		}
	}
	if r.Method == http.MethodPost && !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		http.Error(w, "send JSON", http.StatusUnsupportedMediaType)
		return
	}
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	s.mux.ServeHTTP(w, r)
}

func isLocal(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

func read(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(v); err != nil {
		fail(w, http.StatusBadRequest, errors.New("the request isn't valid JSON"))
		return false
	}
	return true
}

type view struct {
	*repo.State
	Demo  bool   `json:"demo"`
	Model string `json:"model"`
}

func (s *Server) view() (*view, error) {
	st, err := s.cfg.Repo.State()
	if err != nil {
		return nil, err
	}
	return &view{st, s.cfg.NewDemo != nil, s.cfg.Model}, nil
}

func (s *Server) sendState(w http.ResponseWriter) {
	v, err := s.view()
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	reply(w, v)
}

func (s *Server) state(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sendState(w)
}

func (s *Server) models(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	list, err := s.cfg.Ollama.Models(ctx)
	if err != nil {
		fail(w, http.StatusBadGateway, errors.New("Ollama isn't answering. Start Ollama, then try again."))
		return
	}
	reply(w, list)
}

func (s *Server) setModel(w http.ResponseWriter, r *http.Request) {
	var in struct{ Model string }
	if !read(w, r, &in) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg.Model = strings.TrimSpace(in.Model)
	if s.cfg.Save != "" {
		_ = os.WriteFile(s.cfg.Save, []byte(s.cfg.Model), 0o600) // only a convenience
	}
	reply(w, map[string]bool{"ok": true})
}

// ask gets a plan from the model. Nothing runs here.
func (s *Server) ask(w http.ResponseWriter, r *http.Request) {
	var in struct{ Request string }
	if !read(w, r, &in) {
		return
	}
	in.Request = strings.Join(strings.Fields(in.Request), " ")
	if in.Request == "" || len(in.Request) > 1000 {
		fail(w, http.StatusBadRequest, errors.New("write what you want git to do, in up to 1,000 characters"))
		return
	}
	s.mu.Lock()
	s.id, s.plan = "", nil
	model := s.cfg.Model
	rp := s.cfg.Repo
	st, err := rp.State()
	s.mu.Unlock()
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	if model == "" {
		fail(w, http.StatusConflict, errors.New("choose a model first"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	a, secs, err := plan.Ask(ctx, s.cfg.Ollama, model, plan.Message(st.Describe(), in.Request))
	if r.Context().Err() != nil {
		return // cancelled on the page
	}
	if errors.Is(err, plan.ErrUnreadable) || ctx.Err() != nil {
		fail(w, http.StatusBadGateway, errors.New("the model couldn't answer that. Try other words or another model."))
		return
	}
	if err != nil {
		fail(w, http.StatusBadGateway, err)
		return
	}
	p := plan.Check(a, rp, st)
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	id := hex.EncodeToString(b)
	s.mu.Lock()
	s.id, s.plan, s.planned = id, p, st.Print
	s.mu.Unlock()
	reply(w, struct {
		*plan.Plan
		ID      string  `json:"id"`
		Request string  `json:"request"`
		Model   string  `json:"model"`
		Seconds float64 `json:"seconds"`
	}{p, id, in.Request, model, secs})
}

type result struct {
	Command string `json:"command"`
	Output  string `json:"output"`
	OK      bool   `json:"ok"`
}

// run runs an approved plan, once, and only if the repository is as it was
// when the person saw the plan.
func (s *Server) run(w http.ResponseWriter, r *http.Request) {
	var in struct{ ID, Confirm string }
	if !read(w, r, &in) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.plan == nil || in.ID == "" || in.ID != s.id || len(s.plan.Commands) == 0 {
		fail(w, http.StatusConflict, errors.New("this plan can't run any more. Ask again."))
		return
	}
	if s.plan.Level == repo.Destroy.String() && strings.ToLower(strings.TrimSpace(in.Confirm)) != "yes" {
		fail(w, http.StatusConflict, errors.New("type yes to confirm. This can lose work."))
		return
	}
	st, err := s.cfg.Repo.State()
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	cmds := s.plan.Commands
	s.id, s.plan = "", nil
	if st.Print != s.planned {
		fail(w, http.StatusConflict, errors.New("the repository has changed since this plan was made. Ask again."))
		return
	}
	results := []result{}
	for _, c := range cmds {
		// Not tied to the page: closing it must not stop git halfway.
		out, err := s.cfg.Repo.Run(context.Background(), c)
		if err != nil && out == "" {
			out = err.Error()
		}
		results = append(results, result{c.Text, out, err == nil})
		if err != nil {
			break
		}
	}
	v, err := s.view()
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	reply(w, map[string]any{"results": results, "state": v, "skipped": len(cmds) - len(results)})
}

func (s *Server) reset(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.id, s.plan = "", nil
	rp, err := s.cfg.NewDemo()
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	s.cfg.Repo = rp
	s.sendState(w)
}
