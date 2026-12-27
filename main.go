// Gittask turns plain English into git commands with a model on your own
// computer, and runs them only after you approve:
//
//	gittask "undo my last commit but keep the changes"
package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/MoniruzzamanMoni/gittask/internal/eval"
	"github.com/MoniruzzamanMoni/gittask/internal/ollama"
	"github.com/MoniruzzamanMoni/gittask/internal/repo"
	"github.com/MoniruzzamanMoni/gittask/internal/server"
)

//go:embed web
var webFiles embed.FS

//go:embed bench
var benchFiles embed.FS

func main() {
	err := dispatch(os.Args[1:])
	if err == nil || errors.Is(err, flag.ErrHelp) {
		return
	}
	if !errors.Is(err, errQuiet) {
		fmt.Fprintln(os.Stderr, "gittask:", err)
	}
	os.Exit(1)
}

// dispatch picks what to do. A word like "web" is only a subcommand on its own
// or before options, so "gittask model the data on main" is still a request.
func dispatch(args []string) error {
	if len(args) == 0 {
		fmt.Print(usage)
		return nil
	}
	alone := len(args) == 1 || strings.HasPrefix(args[1], "-")
	switch {
	case args[0] == "help" && len(args) == 1, args[0] == "-h", args[0] == "--help", args[0] == "-help":
		fmt.Print(usage)
		return nil
	case args[0] == "eval" && alone:
		return runEval(args[1:])
	case args[0] == "web" && alone:
		return serve(args[1:])
	case args[0] == "demo" && len(args) == 1:
		return makeDemo()
	case args[0] == "model" && len(args) <= 2:
		return chooseModel(args[1:])
	}
	return request(args)
}

func ollamaURL() string {
	h := os.Getenv("OLLAMA_HOST")
	switch {
	case h == "" || strings.HasPrefix(h, "0.0.0.0"):
		return "http://localhost:11434"
	case strings.Contains(h, "://"):
		return h
	case !strings.Contains(h, ":"):
		return "http://" + h + ":11434"
	}
	return "http://" + h
}

func serve(args []string) error {
	f := flag.NewFlagSet("gittask web", flag.ContinueOnError)
	demo := f.Bool("demo", false, "use a fresh practice repository")
	dir := f.String("repo", ".", "the repository to work in")
	model := f.String("model", "", "Ollama model to use")
	port := f.Int("port", 8091, "port on this computer")
	base := f.String("ollama", ollamaURL(), "Ollama address")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() > 0 {
		return fmt.Errorf("unexpected %q. Start the app, then type your request on the page", f.Arg(0))
	}
	data, err := dataDir()
	if err != nil {
		return err
	}
	cfg := server.Config{Ollama: ollama.New(*base), Model: *model, Save: filepath.Join(data, "model")}
	if cfg.Model == "" {
		cfg.Model = savedModel(data)
	}
	if *demo {
		cfg.NewDemo = func() (*repo.Repo, error) { return repo.Demo(filepath.Join(data, "demo")) }
		cfg.Repo, err = cfg.NewDemo()
	} else {
		cfg.Repo, err = repo.Open(*dir)
	}
	if err != nil {
		return err
	}
	cfg.Web, _ = fs.Sub(webFiles, "web")
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", *port)) // only this computer can connect
	if err != nil {
		return err
	}
	fmt.Printf("Repository: %s\nGittask is open at http://localhost:%d (Ctrl+C to stop)\n", cfg.Repo.Dir, *port)
	srv := &http.Server{Handler: server.New(cfg), ReadHeaderTimeout: 10 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	go func() { <-ctx.Done(); srv.Close() }()
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func runEval(args []string) error {
	f := flag.NewFlagSet("gittask eval", flag.ContinueOnError)
	models := f.String("models", "", "Ollama models to score, separated by commas")
	verbose := f.Bool("v", false, "list every miss")
	out := f.String("out", "", "also save the results to this JSON file")
	base := f.String("ollama", ollamaURL(), "Ollama address")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *models == "" {
		return errors.New("say which models to score, for example: gittask eval -models qwen2.5-coder:3b,gemma4:e4b")
	}
	sub, _ := fs.Sub(benchFiles, "bench")
	cases, err := eval.Load(sub)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	var reports []*eval.Report
	for _, m := range strings.Split(*models, ",") {
		m = strings.TrimSpace(m)
		r, err := eval.Run(ctx, ollama.New(*base), m, cases, func(n int) {
			fmt.Fprintf(os.Stderr, "\r%s: %d of %d requests", m, n, len(cases))
		})
		fmt.Fprintln(os.Stderr)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", m, err)
			continue
		}
		reports = append(reports, r)
	}
	if len(reports) == 0 {
		return errors.New("no model could be scored")
	}
	fmt.Printf("\n%-24s", "Model")
	for _, g := range eval.Groups {
		fmt.Printf("%-13s", g[1])
	}
	fmt.Printf("%-9s%s\n", "Total", "Per request")
	for _, r := range reports {
		fmt.Printf("%-24s", r.Model)
		pass, total := 0, 0
		for _, g := range eval.Groups {
			s := r.Scores[g[0]]
			pass, total = pass+s.Pass, total+s.Total
			fmt.Printf("%-13s", fmt.Sprintf("%d/%d", s.Pass, s.Total))
		}
		fmt.Printf("%-9s%.1f s\n", fmt.Sprintf("%d/%d", pass, total), r.Median)
	}
	if *verbose {
		for _, r := range reports {
			if len(r.Failures) == 0 {
				continue
			}
			fmt.Printf("\n%s missed:\n", r.Model)
			for _, x := range r.Failures {
				fmt.Println("  " + x)
			}
		}
	}
	if *out != "" {
		b, err := json.MarshalIndent(reports, "", "  ")
		if err != nil {
			return err
		}
		return os.WriteFile(*out, b, 0o644)
	}
	return nil
}
