"use strict";
const $ = (s) => document.querySelector(s);
// File names, commit messages and model output only ever go in as text.
function h(tag, props = {}, ...kids) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(props)) {
    if (v == null || v === false) continue;
    if (k === "class") e.className = v;
    else if (k.startsWith("on")) e.addEventListener(k.slice(2), v);
    else e.setAttribute(k, v === true ? "" : v);
  }
  e.append(...kids.flat().filter((x) => x != null && x !== false));
  return e;
}
const DEMO = ["Undo my last commit but keep the changes", "Push this branch", "What did I change since my last commit?",
  "Throw away all my uncommitted changes, including untracked files", "Book me a flight to London"];
const REAL = ["What did I change since my last commit?", "Show me the last 5 commits", "Which branches are already merged?"];
const LEVEL = { read: "Only looks", change: "Changes the repository", destroy: "Can lose work", refused: "Refused" };
let S = null, asking = null;

async function api(path, body, signal) {
  let r;
  try {
    r = await fetch("/api/" + path, body === undefined ? {} : { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body), signal });
  } catch (e) { throw e.name === "AbortError" ? e : new Error("Gittask isn't running. Start it again in the terminal."); }
  const j = await r.json();
  if (!r.ok) throw new Error(j.error || "Something went wrong.");
  return j;
}
function problem(msg) { $("#problem").textContent = msg || ""; $("#problem").hidden = !msg; }

// ---- repository panel: new things glow, removed ones stay crossed out for a moment
const GLOW = 6000, fresh = new Map(), gone = { files: [], commits: [], branches: [], stashes: [] };
const KEY = { files: (f) => f.path + "|" + f.label, commits: (c) => c.hash, branches: (b) => b, stashes: (s) => s.replace(/^\S+ /, "") };
function setState(next, compare) {
  const now = Date.now();
  if (compare && S) {
    for (const k of Object.keys(KEY)) {
      const was = S[k].map(KEY[k]), is = next[k].map(KEY[k]);
      next[k].forEach((x, i) => { if (!was.includes(is[i])) fresh.set(k + is[i], now); });
      // Commits fall off the end of a long list without being lost.
      gone[k] = S[k].map((item, at) => ({ item, at, until: now + GLOW })).filter((g, i) => !is.includes(was[i]) && !(k === "commits" && next[k].length >= 14 && i > 8)
        && !(k === "files" && next.files.some((f) => f.path === g.item.path)));
    }
    if (S.branch !== next.branch) fresh.set("branch", now);
    setTimeout(drawRepo, GLOW + 50);
  } else if (!compare) { fresh.clear(); for (const k of Object.keys(gone)) gone[k] = []; }
  S = next;
  drawRepo();
}
function glow(el, key) {
  const age = Date.now() - (fresh.get(key) || 0);
  if (age < GLOW) { el.classList.add("fresh"); el.style.animationDelay = -age + "ms"; }
  return el;
}
function list(kind, title, draw, none) {
  const rows = S[kind].map((x) => glow(draw(x), kind + KEY[kind](x)));
  for (const g of gone[kind].filter((g) => g.until > Date.now())) { const li = draw(g.item, true); li.classList.add("gone"); rows.splice(Math.min(g.at, rows.length), 0, li); }
  if (!rows.length && !none) return null;
  return h("section", {}, h("h3", {}, title), rows.length ? h("ul", {}, rows) : h("p", { class: "none" }, none));
}
function drawRepo() {
  const track = S.upstream ? (S.track ? `${S.track} of ${S.upstream}` : `Same as ${S.upstream}`) : S.remotes.length ? "Not pushed yet" : "No remote";
  $("#repo").replaceChildren(...[
    glow(h("h2", {}, S.branch || "No branch checked out"), "branch"),
    h("p", { class: "sub" }, `Current branch in ${S.name}. ${track.charAt(0).toUpperCase() + track.slice(1)}.`),
    list("files", "Not committed", (f, x) => h("li", {}, h("span", { class: "grow path" }, f.path), h("small", {}, x ? "Gone from this list" : f.label)), "Everything is committed."),
    list("stashes", "Stashed for later", (s) => h("li", {}, h("span", { class: "grow" }, s))),
    list("commits", "Commits", (c, x) => h("li", {}, h("i", { class: "dot" + (c.mine && !x ? " mine" : ""), title: c.mine ? "On the current branch" : "On another branch" }),
      h("span", { class: "grow" }, c.subject, c.refs && !x ? h("div", {}, c.refs.map((r) => h("span", { class: "ref" + (r === S.branch ? " here" : "") }, r))) : null),
      h("span", { class: "hash" }, c.hash)), "No commits yet."),
    list("branches", "Branches", (b) => h("li", {}, h("span", { class: "grow path" }, b), b === S.branch ? h("small", {}, "Current") : null), "None yet."),
  ].filter(Boolean));
}

// ---- asking and approving
function busy(on) { $("#go").disabled = on || !S || !S.model; $("#reset").disabled = on; }
function thinking(request) {
  const clock = h("span", {}, "0 s"), start = Date.now();
  const t = setInterval(() => { clock.textContent = Math.floor((Date.now() - start) / 1000) + " s"; }, 250);
  $("#plan").replaceChildren(h("div", { class: "card thinking" }, h("div", {}, h("strong", {}, request), `${S.model} is working out the commands`), clock,
    h("button", { class: "quiet", type: "button", onclick: () => asking && asking.abort() }, "Stop")));
  return () => clearInterval(t);
}
async function ask(request) {
  if (asking || !request.trim() || !S.model) return;
  problem();
  busy(true);
  asking = new AbortController();
  const stop = thinking(request.trim());
  try { drawPlan(await api("ask", { request }, asking.signal)); }
  catch (e) { $("#plan").replaceChildren(); if (e.name !== "AbortError") problem(e.message); }
  finally { stop(); asking = null; busy(false); }
}
const meta = (p) => h("span", { class: "meta" }, `${p.model} · ${p.seconds.toFixed(1)} s`);
function drawPlan(p) {
  if (p.status === "not_git" || p.status === "unsure") {
    $("#plan").replaceChildren(h("div", { class: "card plain" }, h("h2", {}, p.status === "not_git" ? "That isn't a git task." : "Not sure what you want git to do."),
      h("p", {}, p.explanation || "Try other words."), h("p", {}, "No commands were made. ", meta(p))));
    return;
  }
  const destroy = p.level === "destroy", refused = p.status === "refused";
  const run = h("button", { class: "primary" + (destroy ? " destroy" : ""), type: "submit", disabled: destroy }, "Run");
  const yes = destroy ? h("input", { id: "yes", placeholder: "Type yes", "aria-label": "Type yes to confirm", autocomplete: "off", autocapitalize: "off",
    oninput: (ev) => { run.disabled = ev.target.value.trim().toLowerCase() !== "yes"; } }) : null;
  const form = refused ? h("div", { class: "approve" }, h("strong", {}, "Nothing was run."), meta(p)) : h("form", { class: "approve", onsubmit: (ev) => { ev.preventDefault(); approve(p, yes ? yes.value : "", run); } },
    yes, run, h("button", { class: "quiet", type: "button", onclick: () => { $("#plan").replaceChildren(h("div", { class: "card plain" }, h("h2", {}, "Cancelled."), h("p", {}, "Nothing was run."))); $("#request").select(); } }, "Cancel"), meta(p));
  $("#plan").replaceChildren(h("div", { class: "card" },
    h("ul", { class: "steps" }, p.steps.map((s) => h("li", { class: `c-${s.level} ${s.level}` }, h("code", {}, s.command), h("span", { class: "label" }, LEVEL[s.level])))),
    refused ? h("div", { class: "say" }, h("h3", {}, "Gittask checked the commands"), h("p", {}, p.refused)) : null,
    !refused && p.effects.length ? h("div", { class: "say" }, h("h3", {}, "Gittask checked the repository"), h("div", { class: "effects" }, p.effects.map((e) => h("div", { class: e.lost ? "lost" : "" }, h("h4", {}, e.text), h("ul", {}, e.items.map((x) => h("li", {}, x))))))) : null,
    p.explanation ? h("div", { class: "say" }, h("h3", {}, "The model says"), h("p", {}, p.explanation)) : null,
    form));
  if (!refused) (yes || run).focus();
}
function output(text) {
  if (!text) return null;
  const diff = /^diff --git /m.test(text);
  return h("pre", { tabindex: "0" }, diff ? text.split("\n").map((l) => h("span", { class: /^\+(?!\+\+)/.test(l) ? "plus" : /^-(?!--)/.test(l) ? "minus" : /^(@@|diff|index|---|\+\+\+)/.test(l) ? "hunk" : null }, l + "\n")) : text);
}
async function approve(p, confirm, button) {
  button.disabled = true;
  problem();
  busy(true);
  try {
    const r = await api("run", { id: p.id, confirm });
    $("#plan").replaceChildren(h("div", { class: "card" }, r.results.map((x) => h("section", { class: "done" + (x.ok ? "" : " bad") }, h("h3", {}, x.command, h("span", {}, x.ok ? "Done" : "Failed")), output(x.output))),
      r.skipped ? h("div", { class: "plain" }, h("p", {}, `Stopped there. ${r.skipped} more ${r.skipped === 1 ? "command was" : "commands were"} not run.`)) : null));
    setState(r.state, true);
    $("#request").select();
  } catch (e) { $("#plan").replaceChildren(); problem(e.message); refresh(true); }
  finally { busy(false); }
}

async function refresh(compare) {
  const next = await api("state");
  if (!S || JSON.stringify(next) !== JSON.stringify(S)) setState(next, compare && !!S);
}
async function loadModels() {
  let models = [];
  $("#note").textContent = "";
  try { models = (await api("models")) || []; if (!models.length) $("#note").textContent = "No models yet. Run: ollama pull qwen2.5-coder:3b"; }
  catch (e) { $("#note").textContent = e.message; }
  const size = new Map(models.map((m) => [m.name, ` (${(m.size / 1e9).toFixed(1)} GB)`])), names = models.map((m) => m.name);
  if (S.model && !names.includes(S.model)) names.unshift(S.model);
  $("#model").replaceChildren(...(S.model ? [] : [h("option", { value: "" }, "Choose a model")]), ...names.map((n) => h("option", { value: n }, n + (size.get(n) || ""))));
  $("#model").value = S.model;
}

$("#ask").addEventListener("submit", (ev) => { ev.preventDefault(); ask($("#request").value); });
$("#model").addEventListener("change", async (ev) => {
  try { await api("model", { model: ev.target.value }); S.model = ev.target.value; busy(!!asking); await loadModels(); } catch (e) { problem(e.message); }
});
$("#model").addEventListener("focus", () => { if ($("#note").textContent) loadModels(); });
$("#reset").addEventListener("click", async () => {
  problem();
  try { setState(await api("demo/reset", {}), false); $("#plan").replaceChildren(); $("#request").value = ""; $("#request").focus(); } catch (e) { problem(e.message); }
});
window.addEventListener("focus", () => { if (S && !asking) refresh(true).catch((e) => problem(e.message)); });

refresh().then(() => {
  $("#reset").hidden = !S.demo;
  $("#ideas").replaceChildren(...(S.demo ? DEMO : REAL).map((t) => h("button", { type: "button", onclick: () => { $("#request").value = t; ask(t); } }, t)));
  busy(false);
  return loadModels();
}).catch((e) => problem(e.message));
