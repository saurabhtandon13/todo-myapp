// All API calls go to /api/* on the same origin; nginx proxies them to the backend Service.
const API = "/api/todos";

const listEl = document.getElementById("list");
const formEl = document.getElementById("new-todo");
const titleEl = document.getElementById("title");
const statusEl = document.getElementById("status");
const counterEl = document.getElementById("counter");
const clearBtn = document.getElementById("clear-done");

let todos = [];

function showStatus(msg, isError = false) {
  statusEl.textContent = msg || "";
  statusEl.className = isError ? "error" : "";
}

async function api(path, options = {}) {
  const res = await fetch(path, {
    headers: { "Content-Type": "application/json" },
    ...options,
  });
  if (!res.ok) {
    let detail = res.statusText;
    try { detail = (await res.json()).error || detail; } catch (_) { /* no body */ }
    throw new Error(`${res.status}: ${detail}`);
  }
  return res.status === 204 ? null : res.json();
}

function render() {
  listEl.replaceChildren();
  for (const t of todos) {
    const li = document.createElement("li");
    li.className = t.completed ? "done" : "";

    const cb = document.createElement("input");
    cb.type = "checkbox";
    cb.checked = t.completed;
    cb.setAttribute("aria-label", `Mark "${t.title}" as done`);
    cb.addEventListener("change", () => toggle(t));

    const span = document.createElement("span");
    span.className = "title";
    span.textContent = t.title; // textContent: no HTML injection

    const del = document.createElement("button");
    del.className = "delete";
    del.textContent = "×";
    del.setAttribute("aria-label", `Delete "${t.title}"`);
    del.addEventListener("click", () => remove(t));

    li.append(cb, span, del);
    listEl.append(li);
  }
  const open = todos.filter((t) => !t.completed).length;
  counterEl.textContent = `${open} open · ${todos.length - open} done`;
  clearBtn.hidden = todos.every((t) => !t.completed);
}

async function load() {
  try {
    todos = await api(API);
    showStatus("");
    render();
  } catch (e) {
    showStatus(`Could not load todos (${e.message})`, true);
  }
}

async function toggle(t) {
  try {
    await api(`${API}/${t.id}`, {
      method: "PATCH",
      body: JSON.stringify({ completed: !t.completed }),
    });
    await load();
  } catch (e) {
    showStatus(e.message, true);
  }
}

async function remove(t) {
  try {
    await api(`${API}/${t.id}`, { method: "DELETE" });
    await load();
  } catch (e) {
    showStatus(e.message, true);
  }
}

formEl.addEventListener("submit", async (ev) => {
  ev.preventDefault();
  const title = titleEl.value.trim();
  if (!title) return;
  try {
    await api(API, { method: "POST", body: JSON.stringify({ title }) });
    titleEl.value = "";
    await load();
  } catch (e) {
    showStatus(e.message, true);
  }
});

clearBtn.addEventListener("click", async () => {
  try {
    await Promise.all(
      todos.filter((t) => t.completed).map((t) => api(`${API}/${t.id}`, { method: "DELETE" }))
    );
    await load();
  } catch (e) {
    showStatus(e.message, true);
  }
});

load();
