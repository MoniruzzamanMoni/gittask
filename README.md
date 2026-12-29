# Gittask

> **Gittask has moved.** It is now the git plugin of [Private AI CLI](https://github.com/MoniruzzamanMoni/private-ai-cli), where new work happens. This repo stays as it is.

Say what you want in plain English. A model on your own computer suggests the git commands, and they run after you
confirm. It works offline.

```text
$ gittask "create a branch for adding a button"

  git switch -c feature/add-button   changes the repository

  Model: Creates a branch for the button and switches to it.

  Run? [y/N] y

$ git switch -c feature/add-button
Switched to a new branch 'feature/add-button'
Done.
```

It is a small demo for a talk on local AI. The idea it shows: **the model suggests, code checks, you decide.**

## Install

You need git, [Go](https://go.dev/dl/) 1.22 or newer, and [Ollama](https://ollama.com) running with at least one model.

```sh
git clone https://github.com/MoniruzzamanMoni/gittask.git
cd gittask
go install .
```

Go puts the program in its own `bin` folder, which your terminal may not look in yet. Add it once (this is for zsh, the
Mac's default):

```sh
echo 'export PATH="$PATH:$(go env GOPATH)/bin"' >> ~/.zshrc && source ~/.zshrc
```

Then choose a model. A small one is enough to start:

```sh
ollama pull qwen2.5-coder:3b
gittask model
```

### Shorter: `gt`

To type `gt` instead of `gittask`, add an alias once:

```sh
echo 'alias gt="gittask"' >> ~/.zshrc && source ~/.zshrc
gt "create a branch for adding a button"
```

The Graphite tool also uses the name `gt`. Run `type gt` first to check that it's free.

### Update

```sh
git pull && go install .
```

### If it doesn't work

| Message | What to do |
|---|---|
| `command not found: gittask` | Add Go's folder to your path, as above. In a terminal that was already open, run `source ~/.zshrc` |
| `command not found: gt` | Add the alias, as above |
| `Ollama isn't answering` | Start Ollama |
| `this folder isn't inside a git repository` | Go to a project first, or run `gittask demo` for a practice one |

## Try the demo

`gittask demo` makes a small practice repository in `~/.gittask/demo` and prints how to go there. Its `origin` is a
folder on your computer, so even a push needs no network. Run it again to reset everything.

| Request | What to look for |
|---|---|
| create a branch for adding a button | The model makes up a fitting branch name |
| undo my last commit but keep the changes | One orange command; `y` runs it |
| push this branch | It uses the real branch name, and lists the commit it would upload |
| throw away all my uncommitted changes, including untracked files | A red warning names the files. Compare it with what the model says |
| book me a flight to London | It should say this isn't a git task |

## Confirming

| Label | Examples | To run it |
|---|---|---|
| only looks | `status`, `diff`, `log` | Enter |
| changes the repository | `switch`, `commit`, `push` | `y` |
| can lose work | `reset --hard`, `clean`, a forced push | the word `yes` |

Anything else cancels. With `-dry-run` nothing runs at all. This is a demo, so commit or back up anything important
before using it in a real project.

## Choose a model

`eval` sends the 24 questions of the Git helper bench from LLM Strength Radar through the app's own steps:

```sh
gittask eval -v -models qwen2.5-coder:3b,granite4.2:3b,gemma4:e4b
```

## How it stays safe

- **A list of allowed commands and options.** Anything else is refused, including shell characters, unknown remotes and
  options that start other programs.
- **Three levels, decided by code:** only looks, changes the repository, can lose work. The last one needs a typed "yes".
- **The warning comes from git, not the model.** It names the files and commits that would be lost right now.
- **An approval is good once,** and only while the repository is as it was when you saw the plan.
- **No shell.** Git gets its arguments directly.
- **Never without you.** In a script or a pipe, where nobody can answer, it only shows the commands.

Your repository's own git hooks still run, as they do when you use git yourself.

## Options

Options go before the request: `gittask -dry-run "push this branch"`.

| Option | Meaning |
|---|---|
| `-dry-run` | Show the commands, never run them |
| `-model NAME` | Use this Ollama model once |
| `-ollama URL` | Ollama address |

`gittask web -demo` shows the same thing as a page in the browser, with the repository drawn next to it.

Run the tests with `go test ./...`.
