# Gitask

Say what you want in plain English, and a model on your own computer turns it into git commands. You see each command
and what it would do, and nothing runs until you approve it. It works offline.

It is a small demo for a talk on local AI. The idea it shows: **the model suggests, code checks, you decide.**

## Try the demo

You need git, [Go](https://go.dev/dl/) 1.22 or newer, and [Ollama](https://ollama.com) running with at least one model.

```sh
ollama pull qwen2.5-coder:3b
go run . -demo
```

Open http://localhost:8091 and choose the model. The demo makes a small practice repository in `~/.gitask/demo`. Its
`origin` is a folder on your computer, so even a push needs no network. **Reset demo repository** brings it back.

| Request | What to look for |
|---|---|
| Undo my last commit but keep the changes | The commit is crossed out and its file appears as staged |
| Push this branch | It uses the real branch name, and lists the commit it would upload |
| What did I change since my last commit? | Only looks, so Enter runs it |
| Throw away all my uncommitted changes, including untracked files | A red warning names the files. Compare it with what the model says |
| Book me a flight to London | It should say this isn't a git task |

## In your own repository

```sh
go run . -repo ~/path/to/project
```

Start with requests that only look. This is a demo, so commit or back up anything important first.

## Choose a model

`eval` sends the 24 questions of the Git helper bench from LLM Strength Radar through the app's own steps:

```sh
go run . eval -v -models qwen2.5-coder:3b,granite4.2:3b,gemma4:e4b
```

## How it stays safe

- **A list of allowed commands and options.** Anything else is refused, including shell characters, unknown remotes and
  options that start other programs.
- **Three levels, decided by code:** only looks, changes the repository, can lose work. The last one needs a typed "yes".
- **The warning comes from git, not the model.** It names the files and commits that would be lost right now.
- **An approval is good once,** and only while the repository is as it was when you saw the plan.
- **No shell.** Git gets its arguments directly. Only this computer can open the page.

Your repository's own git hooks still run, as they do when you use git yourself.

## Options

| Option | Meaning |
|---|---|
| `-repo DIR` | Repository to work in (default: this folder) |
| `-model NAME` | Ollama model to use |
| `-port 8091` | Port on this computer |
| `-data DIR` | Where the chosen model and the practice repository are kept |
| `-ollama URL` | Ollama address |

Run the tests with `go test ./...`.
