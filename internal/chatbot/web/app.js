// Chat UI: streaming is the only format. The sidebar lists conversations and
// opens them; Cancel aborts the current in-flight LLM request (discarding the
// partial reply) and Resume restarts that same request from scratch.

const el = (id) => document.getElementById(id);
const messagesBox = el("messages");
const convoList = el("conversation-list");

let sessionId = null; // current conversation id (null => new)
let abortController = null; // controls the in-flight streaming request
let pendingMessage = null; // last user message, kept so Resume can retry it
let models = []; // model catalog for the dropdown

// A per-browser id kept in localStorage. Sent as X-User-Id so each browser only
// sees its own conversations. (Lightweight identity, not real auth.)
const USER_ID = (() => {
  let id = localStorage.getItem("user_id");
  if (!id) {
    id = crypto.randomUUID ? crypto.randomUUID() : String(Date.now()) + Math.random();
    localStorage.setItem("user_id", id);
  }
  return id;
})();

// ---- Rendering helpers ----

// renderMarkdown turns model output into sanitized HTML. Assistant replies are
// Markdown; DOMPurify prevents any HTML/script injection from the model.
function renderMarkdown(text) {
  if (window.marked && window.DOMPurify) {
    return DOMPurify.sanitize(marked.parse(text || ""));
  }
  const d = document.createElement("div");
  d.textContent = text || "";
  return d.innerHTML;
}

function addMessage(role, content) {
  const div = document.createElement("div");
  div.className = `msg ${role}`;
  div.innerHTML = `<div class="role">${role}</div>`;
  const body = document.createElement("div");
  body.className = "body";
  if (role === "assistant") body.innerHTML = renderMarkdown(content);
  else body.textContent = content; // user text stays literal
  div.appendChild(body);
  messagesBox.appendChild(div);
  messagesBox.scrollTop = messagesBox.scrollHeight;
  return div; // the .msg element (so we can remove it on cancel)
}

function clearMessages() {
  messagesBox.innerHTML = "";
  el("last-log").textContent = "";
}

function setStreaming(on) {
  el("cancel-chat").disabled = !on;
  el("send-btn").disabled = on;
  el("input").disabled = on;
  el("status-badge").textContent = on ? "streaming…" : "";
}

function setCanResume(on) {
  el("resume-chat").disabled = !on;
}

// ---- Conversation sidebar ----

async function loadConversations() {
  try {
    const res = await fetch("/api/conversations", { headers: { "X-User-Id": USER_ID } });
    const data = await res.json();
    convoList.innerHTML = "";
    (data.conversations || []).forEach((c) => {
      const li = document.createElement("li");
      if (c.id === sessionId) li.classList.add("active");
      li.innerHTML = `
        <span class="title">${c.title || "Untitled"}</span>
        <span class="sub">${c.message_count} msgs · ${c.status}</span>`;
      li.onclick = () => openConversation(c.id);
      convoList.appendChild(li);
    });
  } catch (e) {
    // list endpoint not ready yet; ignore
  }
}

async function openConversation(id) {
  const res = await fetch(`/api/conversations/${id}`, { headers: { "X-User-Id": USER_ID } });
  if (!res.ok) return;
  const data = await res.json();
  sessionId = id;
  pendingMessage = null;
  clearMessages();
  (data.messages || []).forEach((m) => addMessage(m.role, m.content));
  setCanResume(false);
  loadConversations();
}

function newConversation() {
  sessionId = null;
  pendingMessage = null;
  clearMessages();
  setCanResume(false);
  loadConversations();
}

// ---- Streaming a request ----

function payload(message) {
  const m = selectedModel();
  return {
    session_id: sessionId,
    message,
    provider: m.provider,
    model: m.model,
  };
}

// stream sends `message` and renders tokens as they arrive over SSE.
async function stream(message) {
  pendingMessage = message;
  setCanResume(false);
  setStreaming(true);

  abortController = new AbortController();
  const bubble = addMessage("assistant", "");
  const body = bubble.querySelector(".body");
  let raw = ""; // accumulated markdown, re-rendered on each token

  try {
    const res = await fetch("/api/chat/stream", {
      method: "POST",
      headers: { "Content-Type": "application/json", "X-User-Id": USER_ID },
      body: JSON.stringify(payload(message)),
      signal: abortController.signal,
    });

    // Pre-stream failures (e.g. missing API key) come back as JSON, not SSE.
    if (!res.ok) {
      const data = await res.json().catch(() => ({}));
      throw new Error(data.error || `Request failed (${res.status})`);
    }

    const reader = res.body.getReader();
    const decoder = new TextDecoder();
    let buffer = "";
    while (true) {
      const { value, done } = await reader.read();
      if (done) break;
      buffer += decoder.decode(value, { stream: true });
      const parts = buffer.split("\n\n");
      buffer = parts.pop(); // keep incomplete chunk
      for (const part of parts) {
        const line = part.replace(/^data: /, "").trim();
        if (!line) continue;
        const evt = JSON.parse(line);
        if (evt.type === "meta") sessionId = evt.session_id;
        else if (evt.type === "token") {
          raw += evt.content;
          body.innerHTML = renderMarkdown(raw);
          messagesBox.scrollTop = messagesBox.scrollHeight;
        }
      }
    }
    pendingMessage = null; // completed successfully
  } catch (err) {
    bubble.remove(); // discard the partial assistant reply
    if (err.name === "AbortError") {
      setCanResume(true); // Resume can restart this request from scratch
    } else {
      showToast(err.message);
    }
  } finally {
    setStreaming(false);
    abortController = null;
    loadConversations();
  }
}

// Show a transient toast in the top-right corner.
function showToast(message, type = "error") {
  let container = document.getElementById("toast-container");
  if (!container) {
    container = document.createElement("div");
    container.id = "toast-container";
    document.body.appendChild(container);
  }
  const toast = document.createElement("div");
  toast.className = `toast toast-${type}`;
  toast.textContent = message;
  container.appendChild(toast);
  requestAnimationFrame(() => toast.classList.add("show")); // trigger fade-in
  setTimeout(() => {
    toast.classList.remove("show");
    setTimeout(() => toast.remove(), 300); // remove after fade-out
  }, 4000);
}

// Cancel: abort the current LLM request. The server sees the dropped
// connection (request context) and stops generating.
function cancelRequest() {
  if (abortController) abortController.abort();
}

// Resume: restart the same request from scratch.
function resumeRequest() {
  if (pendingMessage) stream(pendingMessage);
}

async function handleSubmit(e) {
  e.preventDefault();
  const input = el("input");
  const message = input.value.trim();
  if (!message) return;
  input.value = "";
  addMessage("user", message);
  stream(message);
}

// ---- Init ----

async function loadModels() {
  const res = await fetch("/api/models");
  const data = await res.json();
  models = data.models || [];
  const select = el("model-select");
  select.innerHTML = "";
  models.forEach((m, i) => {
    const opt = document.createElement("option");
    opt.value = String(i);
    opt.textContent = m.label;
    if (data.default && m.provider === data.default.provider && m.model === data.default.model) {
      opt.selected = true;
    }
    select.appendChild(opt);
  });
}

function selectedModel() {
  const i = parseInt(el("model-select").value, 10) || 0;
  return models[i] || {};
}

// loadConfig wires the dashboard link to the deployment's dashboard URL, and
// hides it when none is configured (e.g. no Grafana in that environment).
async function loadConfig() {
  try {
    const res = await fetch("/api/config");
    const data = await res.json();
    const link = el("dashboard-link");
    if (data.dashboard_url) {
      link.href = data.dashboard_url;
      link.style.display = "";
    } else {
      link.style.display = "none";
    }
  } catch (e) {
    // leave the link as-is
  }
}

el("chat-form").addEventListener("submit", handleSubmit);
el("new-chat").addEventListener("click", newConversation);
el("cancel-chat").addEventListener("click", cancelRequest);
el("resume-chat").addEventListener("click", resumeRequest);

loadConfig();
loadModels();
loadConversations();
setStreaming(false);
setCanResume(false);
setInterval(loadConversations, 5000); // keep the list fresh