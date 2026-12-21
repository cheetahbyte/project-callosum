"use strict";

const el = (id) => document.getElementById(id);
let bearer = "";
let revision = null;
let readGeneration = 0;
let timer;
let sending = false;

function status(text) {
  if (el("status").textContent !== text) el("status").textContent = text;
}

async function call(path, body) {
  const options = {headers: {Authorization: `Bearer ${bearer}`}, cache: "no-store", credentials: "omit", redirect: "error"};
  if (body) {
    options.method = "POST";
    options.headers["Content-Type"] = "application/json";
    options.body = JSON.stringify(body);
  }
  const response = await fetch(path, options);
  const data = await response.json();
  if (!response.ok) throw new Error(data.error.message);
  return data;
}

function canSend(allowed) {
  el("message").disabled = !allowed;
  el("send").disabled = !allowed;
}

function render(snapshot) {
  revision = snapshot;
  el("view").hidden = false;
  el("compose").hidden = false;
  el("conversation-id").textContent = snapshot.conversation_id;
  el("revision").textContent = snapshot.run_id;
  const ended = snapshot.status === "ended";
  el("state").textContent = ended ? (snapshot.result?.outcome || "ended") : (snapshot.state || snapshot.status);
  el("answer").textContent = snapshot.text || (ended ? "No answer recorded." : "Waiting for output…");
  canSend(ended && !sending);
}

function stopReading() {
  clearTimeout(timer);
  readGeneration += 1;
  revision = null;
  canSend(false);
  return readGeneration;
}

async function observe(id, generation) {
  let snapshot;
  try {
    snapshot = await call(`/api/conversations/${encodeURIComponent(id)}`);
  } catch (error) {
    if (generation === readGeneration) status(`Could not open conversation. ${error.message}`);
    return;
  }
  if (generation !== readGeneration) return;
  render(snapshot);
  if (snapshot.status === "ended") {
    status("Run ended. Review its revision before sending a next turn.");
  } else {
    status("Watching this conversation. Closing this page will not stop its run.");
    timer = setTimeout(() => observe(id, generation), 1000);
  }
}

el("open").addEventListener("submit", (event) => {
  event.preventDefault();
  if (sending) return;
  const generation = stopReading();
  const id = el("conversation").value.trim();
  // Keep the credential in this page's memory only, never in URLs or storage.
  bearer = el("token").value.trim() || bearer;
  el("token").value = "";
  el("token").required = false;
  el("lock").hidden = false;
  if (el("conversation-id").textContent !== id) el("message").value = "";
  el("view").hidden = true;
  el("compose").hidden = true;
  status("Opening conversation…");
  void observe(id, generation);
});

el("lock").addEventListener("click", () => {
  stopReading();
  bearer = "";
  el("token").value = "";
  el("token").required = true;
  el("conversation").value = "";
  el("conversation-id").textContent = "";
  el("revision").textContent = "";
  el("state").textContent = "";
  el("answer").textContent = "";
  el("message").value = "";
  el("view").hidden = true;
  el("compose").hidden = true;
  el("lock").hidden = true;
  status("Locked. Enter a browser token to continue.");
  el("token").focus();
});

el("compose").addEventListener("submit", async (event) => {
  event.preventDefault();
  if (sending || revision?.status !== "ended" || !el("message").value.trim()) return;
  const request = {
    conversation_id: revision.conversation_id,
    expected_run_id: revision.run_id,
    prompt: el("message").value,
    request_id: crypto.randomUUID(),
  };
  const generation = stopReading();
  sending = true;
  el("open-button").disabled = true;
  el("lock").disabled = true;
  status("Sending one request…");
  try {
    const receipt = await call("/api/continue", request);
    el("message").value = "";
    render(receipt.run);
    status("Accepted. Reading current progress…");
    void observe(request.conversation_id, generation);
  } catch (error) {
    // Never replay: the server may have accepted the message despite the error.
    status(`No confirmed continuation. ${error.message} Open the conversation again before sending.`);
  } finally {
    sending = false;
    el("open-button").disabled = false;
    el("lock").disabled = false;
  }
});
