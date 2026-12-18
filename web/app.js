"use strict";

const $ = (id) => document.getElementById(id);
const ESC = { "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" };
const esc = (value) => String(value ?? "").replace(/[&<>"']/g, (char) => ESC[char]);
const REACTIONS = ["👍", "❤️", "🔥", "😂", "🎉", "👀", "🙏", "💯"];
const ICONS = {
  reply: '<svg viewBox="0 0 24 24"><path d="m9 17-5-5 5-5"/><path d="M20 18v-2a4 4 0 0 0-4-4H4"/></svg>',
  react: '<svg viewBox="0 0 24 24"><circle cx="12" cy="12" r="10"/><path d="M8 14s1.5 2 4 2 4-2 4-2M9 9h.01M15 9h.01"/></svg>',
  edit: '<svg viewBox="0 0 24 24"><path d="M12 20h9"/><path d="M16.5 3.5a2.12 2.12 0 0 1 3 3L7 19l-4 1 1-4Z"/></svg>',
  trash: '<svg viewBox="0 0 24 24"><path d="M3 6h18M8 6V4h8v2M19 6l-1 14H6L5 6"/></svg>',
  copy: '<svg viewBox="0 0 24 24"><rect x="9" y="9" width="13" height="13" rx="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/></svg>',
  file: '<svg viewBox="0 0 24 24"><path d="M14.5 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7.5Z"/><path d="M14 2v6h6"/></svg>'
};

let token = localStorage.getItem("museng_token") || "";
let me = null;
let rooms = [];
let members = [];
let activeRoomId = null;
let messages = [];
let messageMap = new Map();
let lastSeq = 0;
let hasMore = true;
let isSearch = false;
let replyTo = null;
let editingId = null;
let pendingFile = null;
let submitting = false;
let es = null;
let reconnectTimer = null;
let readTimer = null;
let readPending = 0;
let openSeq = 0;
let roomEditId = null;
let searchTimer = null;
let toastTimer = null;

function fmtTime(ts) {
  return new Date(ts).toLocaleTimeString("id-ID", { hour: "2-digit", minute: "2-digit" }).replace(".", ":");
}

function fmtDay(ts) {
  const date = new Date(ts);
  const today = new Date();
  const same = (a, b) => a.toDateString() === b.toDateString();
  if (same(date, today)) return "Hari ini";
  const yesterday = new Date(today);
  yesterday.setDate(today.getDate() - 1);
  if (same(date, yesterday)) return "Kemarin";
  return date.toLocaleDateString("id-ID", { day: "numeric", month: "short", year: "numeric" });
}

function fmtSeen(ts) {
  if (!ts) return "belum pernah";
  const diff = Date.now() - ts;
  if (diff < 60000) return "baru saja";
  if (diff < 3600000) return `${Math.floor(diff / 60000)} mnt lalu`;
  if (diff < 86400000) return `${Math.floor(diff / 3600000)} jam lalu`;
  return new Date(ts).toLocaleDateString("id-ID", { day: "numeric", month: "short" });
}

function fmtSize(bytes) {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1048576) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / 1048576).toFixed(1)} MB`;
}

function initials(name) {
  return String(name || "?").trim().split(/\s+/).slice(0, 2).map((part) => part.charAt(0)).join("").toUpperCase() || "?";
}

function snippet(text, max = 80) {
  const clean = String(text || "").replace(/\s+/g, " ").trim();
  return clean.length > max ? `${clean.slice(0, max - 1)}…` : clean;
}

function formatBody(body) {
  return String(body).split(/(@[A-Za-z0-9_.-]+)/g).map((part) => (
    part.startsWith("@") ? `<span class="mention">${esc(part)}</span>` : esc(part)
  )).join("");
}

function fileUrl(file) {
  return `/api/files/${file.id}?token=${encodeURIComponent(token)}`;
}

function toast(text) {
  const box = $("toast");
  box.textContent = text;
  box.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => {
    box.hidden = true;
  }, 2600);
}

async function api(path, options = {}) {
  const method = options.method || "GET";
  const auth = options.auth !== false;
  const headers = Object.assign({}, options.headers || {});
  if (auth && token) headers.Authorization = `Bearer ${token}`;
  let body;
  if (options.raw !== undefined) {
    body = options.raw;
  } else if (options.body !== undefined) {
    headers["Content-Type"] = "application/json";
    body = JSON.stringify(options.body);
  }
  const response = await fetch(path, { method, headers, body });
  let data = {};
  try {
    data = await response.json();
  } catch (_) {
    data = {};
  }
  if (!response.ok) {
    if (response.status === 401 && auth && me) forceLogout("Sesi berakhir, silakan masuk lagi");
    const error = new Error(data.error || `HTTP ${response.status}`);
    error.status = response.status;
    throw error;
  }
  return data;
}

function applyTheme(theme) {
  document.documentElement.dataset.theme = theme;
  localStorage.setItem("museng_theme", theme);
  const meta = document.querySelector('meta[name="theme-color"]');
  if (meta) meta.content = theme === "light" ? "#fbfbfb" : "#0c0c0c";
}

function initTheme() {
  const saved = localStorage.getItem("museng_theme");
  const prefersLight = window.matchMedia && window.matchMedia("(prefers-color-scheme: light)").matches;
  applyTheme(saved || (prefersLight ? "light" : "dark"));
}

function showAuth(isSetup, message = "") {
  $("app").hidden = true;
  $("auth").hidden = false;
  $("setup-field").hidden = !isSetup;
  $("token-field").hidden = isSetup;
  $("auth-sub").textContent = isSetup ? "buat admin pertama untuk server ini" : "masuk dengan token akses";
  $("auth-submit").textContent = isSetup ? "Buat server" : "Masuk";
  const error = $("auth-error");
  error.textContent = message;
  error.hidden = !message;
  const focusEl = isSetup ? $("auth-name") : $("auth-token");
  setTimeout(() => focusEl.focus(), 30);
}

function forceLogout(message = "") {
  token = "";
  localStorage.removeItem("museng_token");
  if (es) {
    es.close();
    es = null;
  }
  clearTimeout(reconnectTimer);
  clearTimeout(readTimer);
  me = null;
  activeRoomId = null;
  messages = [];
  messageMap = new Map();
  showAuth(false, message);
}

async function enter() {
  const state = await api("/api/state");
  me = state.me;
  rooms = state.rooms;
  members = state.members;
  lastSeq = state.seq || 0;
  $("auth").hidden = true;
  $("app").hidden = false;
  renderMe();
  renderRooms();
  renderMembers();
  updateNotifyButton();
  const saved = Number(localStorage.getItem("museng_room"));
  const room = rooms.find((item) => item.id === saved) || rooms[0];
  if (room) await openRoom(room.id);
  else openRoomDialog();
  connectEvents();
}

function renderMe() {
  if (!me) return;
  $("my-avatar").textContent = initials(me.name);
  $("my-name").textContent = me.name;
  $("my-role").textContent = me.role;
  $("manage").hidden = me.role !== "admin";
}

function currentRoom() {
  return rooms.find((room) => room.id === activeRoomId) || null;
}

function updateTitle() {
  const total = rooms.reduce((sum, room) => sum + (room.unread || 0), 0);
  document.title = `${total ? `(${total > 99 ? "99+" : total}) ` : ""}museng`;
}

function renderRooms() {
  $("rooms").innerHTML = rooms.map((room) => {
    const badge = room.unread ? `<span class="badge">${room.unread > 99 ? "99+" : room.unread}</span>` : "";
    return `<button class="room-row ${room.id === activeRoomId ? "active" : ""}" type="button" data-room="${room.id}"><span class="hash">#</span><span class="name">${esc(room.name)}</span>${badge}</button>`;
  }).join("");
  updateTitle();
}

function renderMembers() {
  $("member-count").textContent = `(${members.length})`;
  $("members").innerHTML = members.map((member) => {
    const title = member.online ? "online" : `terakhir terlihat ${fmtSeen(member.last_seen)}`;
    return `<div class="member-row" title="${esc(title)}"><span class="dot ${member.online ? "on" : ""}"></span><span class="avatar sm">${esc(initials(member.name))}</span><span class="name">${esc(member.name)}</span>${member.role === "admin" ? '<span class="tag mono">admin</span>' : ""}</div>`;
  }).join("");
}

function renderRoomHead() {
  const room = currentRoom();
  $("room-title").textContent = room ? room.name : "";
  $("room-topic").textContent = room ? room.topic : "";
}

function closeSidebar() {
  $("sidebar").classList.remove("open");
  $("backdrop").classList.remove("open");
}

function openSidebar() {
  $("sidebar").classList.add("open");
  $("backdrop").classList.add("open");
}

function latestId() {
  let max = 0;
  for (const message of messages) if (message.id > max) max = message.id;
  return max;
}

function markRead(lastId, immediate = false) {
  if (!activeRoomId || !lastId) return;
  const room = rooms.find((item) => item.id === activeRoomId);
  if (room && room.unread) {
    room.unread = 0;
    renderRooms();
  }
  readPending = Math.max(readPending, lastId);
  clearTimeout(readTimer);
  if (immediate) flushRead();
  else readTimer = setTimeout(flushRead, 250);
}

async function flushRead() {
  if (!activeRoomId || !readPending) return;
  const roomId = activeRoomId;
  const lastId = readPending;
  readPending = 0;
  try {
    await api("/api/reads", { method: "POST", body: { room_id: roomId, last_id: lastId } });
  } catch (_) {
    return;
  }
}

function nearBottom() {
  const box = $("messages");
  return box.scrollHeight - box.scrollTop - box.clientHeight < 140;
}

function scrollToBottom() {
  const box = $("messages");
  box.scrollTop = box.scrollHeight;
}

function renderLoadMore() {
  $("load-more-wrap").hidden = isSearch || !hasMore;
}

async function openRoom(roomId) {
  activeRoomId = roomId;
  localStorage.setItem("museng_room", String(roomId));
  closeSidebar();
  clearMode();
  editingId = null;
  $("input").value = "";
  autosize();
  pendingFile = null;
  $("file-input").value = "";
  renderFileChip();
  isSearch = false;
  $("search-bar").hidden = true;
  $("search-input").value = "";
  $("search-count").textContent = "";
  clearTimeout(searchTimer);
  renderRooms();
  renderRoomHead();
  const seq = ++openSeq;
  try {
    const data = await api(`/api/rooms/${roomId}/messages?limit=100`);
    if (seq !== openSeq) return;
    messages = data.messages;
    messageMap = new Map(messages.map((message) => [message.id, message]));
    hasMore = messages.length >= 100;
    renderMessages();
    renderLoadMore();
    scrollToBottom();
    const last = latestId();
    if (last) markRead(last);
  } catch (error) {
    if (error.status !== 401) toast(error.message);
  }
}

async function reloadActive() {
  if (!activeRoomId || isSearch) return;
  const roomId = activeRoomId;
  try {
    const data = await api(`/api/rooms/${roomId}/messages?limit=100`);
    if (roomId !== activeRoomId || isSearch) return;
    messages = data.messages;
    messageMap = new Map(messages.map((message) => [message.id, message]));
    hasMore = messages.length >= 100;
    renderMessages();
    renderLoadMore();
    scrollToBottom();
  } catch (_) {
    return;
  }
}

async function refreshMeta() {
  try {
    const state = await api("/api/state");
    rooms = state.rooms;
    members = state.members;
    me = state.me;
    if (activeRoomId && !rooms.some((room) => room.id === activeRoomId)) {
      renderMe();
      renderRooms();
      renderMembers();
      if (rooms[0]) await openRoom(rooms[0].id);
      return;
    }
    if (activeRoomId && document.visibilityState === "visible" && messages.length) {
      const active = rooms.find((room) => room.id === activeRoomId);
      if (active) active.unread = 0;
    }
    renderMe();
    renderRooms();
    renderMembers();
    renderRoomHead();
  } catch (_) {
    return;
  }
}

function quoteText(replyId) {
  const target = messageMap.get(replyId);
  if (!target) return "balasan";
  const body = target.body || (target.file ? `Lampiran: ${target.file.name}` : "");
  return `↳ ${target.sender}: ${snippet(body)}`;
}

function renderFile(file) {
  const url = esc(fileUrl(file));
  const isImage = /^image\//.test(file.mime) && file.mime !== "image/svg+xml";
  if (isImage) {
    return `<button type="button" class="img-wrap" data-action="zoom" data-src="${url}" aria-label="Perbesar ${esc(file.name)}"><img src="${url}" alt="${esc(file.name)}" loading="lazy"></button>`;
  }
  return `<a class="file-link" href="${url}" target="_blank" rel="noopener" download="${esc(file.name)}">${ICONS.file}<span class="fname">${esc(file.name)}</span><span class="fsize mono">${fmtSize(file.size)}</span></a>`;
}

function renderReactions(message) {
  const entries = Object.entries(message.reactions || {});
  if (!entries.length) return "";
  return `<div class="reactions">${entries.map(([emoji, ids]) => (
    `<button class="reaction ${ids.includes(me.id) ? "mine" : ""}" type="button" data-action="toggle-react" data-emoji="${esc(emoji)}" title="${ids.length} reaksi">${esc(emoji)} <span>${ids.length}</span></button>`
  )).join("")}</div>`;
}

function renderMessage(message) {
  const own = message.member_id === me.id;
  const canDelete = own || me.role === "admin";
  const quote = message.reply_id ? `<button type="button" class="quote" data-action="jump" data-target="${message.reply_id}">${esc(quoteText(message.reply_id))}</button>` : "";
  const body = message.body ? `<div class="msg-body">${formatBody(message.body)}</div>` : "";
  const file = message.file ? renderFile(message.file) : "";
  const actions = [
    `<button class="icon" type="button" data-action="reply" title="Balas" aria-label="Balas">${ICONS.reply}</button>`,
    `<button class="icon" type="button" data-action="react" title="Reaksi" aria-label="Reaksi">${ICONS.react}</button>`,
    message.body ? `<button class="icon" type="button" data-action="copy" title="Salin" aria-label="Salin">${ICONS.copy}</button>` : "",
    own && message.body ? `<button class="icon" type="button" data-action="edit" title="Edit" aria-label="Edit">${ICONS.edit}</button>` : "",
    canDelete ? `<button class="icon" type="button" data-action="delete" title="Hapus" aria-label="Hapus">${ICONS.trash}</button>` : ""
  ].join("");
  return `<article class="msg ${own ? "own" : ""}" data-id="${message.id}">
    <span class="avatar" aria-hidden="true">${esc(initials(message.sender))}</span>
    <div class="msg-main">
      <div class="msg-head">
        <span class="msg-sender">${esc(message.sender)}</span>
        ${own ? '<span class="tag mono">kamu</span>' : ""}
        <time class="msg-time mono">${fmtTime(message.created_at)}</time>
        ${message.edited_at ? '<span class="msg-time mono">diedit</span>' : ""}
        <div class="msg-actions">${actions}</div>
      </div>
      ${quote}
      ${body}
      ${file}
      ${renderReactions(message)}
    </div>
  </article>`;
}

function renderMessages() {
  const list = $("message-list");
  const empty = $("empty");
  if (!messages.length) {
    list.innerHTML = "";
    empty.textContent = isSearch ? "tidak ada hasil" : "belum ada pesan";
    empty.hidden = false;
    return;
  }
  empty.hidden = true;
  let lastDay = "";
  const parts = [];
  for (const message of messages) {
    const day = fmtDay(message.created_at);
    if (day !== lastDay) {
      parts.push(`<div class="day-sep mono muted"><span>${esc(day)}</span></div>`);
      lastDay = day;
    }
    parts.push(renderMessage(message));
  }
  list.innerHTML = parts.join("");
}

function upsertLocal(message) {
  const existing = messageMap.has(message.id);
  messageMap.set(message.id, message);
  if (message.room_id !== activeRoomId || isSearch) return;
  if (existing) {
    messages = messages.map((item) => item.id === message.id ? message : item);
  } else {
    messages.push(message);
    messages.sort((a, b) => a.id - b.id);
  }
  renderMessages();
  if (!existing) scrollToBottom();
}

function handleEvent(event) {
  if (event.seq && event.seq > lastSeq) lastSeq = event.seq;
  if (event.type === "message") {
    const message = event.message;
    const existed = messageMap.has(message.id);
    const isNew = !existed;
    const room = rooms.find((item) => item.id === message.room_id);
    if (message.room_id === activeRoomId && !isSearch) {
      const stick = nearBottom() || message.member_id === me.id;
      if (existed) {
        messages = messages.map((item) => item.id === message.id ? message : item);
      } else {
        messages.push(message);
        messages.sort((a, b) => a.id - b.id);
      }
      messageMap.set(message.id, message);
      renderMessages();
      if (stick) scrollToBottom();
    } else {
      messageMap.set(message.id, message);
    }
    if (room) room.last_id = Math.max(room.last_id || 0, message.id);
    if (isNew && message.member_id !== me.id) {
      const focused = document.visibilityState === "visible" && document.hasFocus();
      if (message.room_id === activeRoomId && focused) {
        markRead(message.id);
      } else {
        if (room) room.unread = (room.unread || 0) + 1;
        notify(message, room);
      }
    } else if (isNew && message.room_id === activeRoomId) {
      markRead(message.id);
    }
    renderRooms();
  } else if (event.type === "message_delete") {
    messageMap.delete(event.id);
    if (event.room_id === activeRoomId && !isSearch) {
      messages = messages.filter((item) => item.id !== event.id);
      renderMessages();
    }
  } else if (event.type === "members") {
    refreshMeta();
  } else if (event.type === "rooms") {
    refreshMeta();
  } else if (event.type === "presence") {
    const member = members.find((item) => item.id === event.member_id);
    if (member) {
      member.online = event.online;
      member.last_seen = event.last_seen || member.last_seen;
      renderMembers();
    }
  } else if (event.type === "read") {
    if (event.member_id === me.id) {
      const room = rooms.find((item) => item.id === event.room_id);
      if (room && (room.last_id || 0) <= event.last_id) {
        room.unread = 0;
        renderRooms();
      }
    }
  } else if (event.type === "reset") {
    refreshMeta().then(() => reloadActive());
  }
}

function connectEvents() {
  if (es) {
    es.close();
    es = null;
  }
  clearTimeout(reconnectTimer);
  const source = new EventSource(`/api/events?token=${encodeURIComponent(token)}&since=${lastSeq}`);
  es = source;
  source.onopen = () => $("live").classList.add("on");
  source.onerror = () => {
    $("live").classList.remove("on");
    if (es === source) {
      source.close();
      es = null;
    }
    if (!token) return;
    reconnectTimer = setTimeout(async () => {
      try {
        await refreshMeta();
      } catch (_) {
        return;
      }
      if (!token) return;
      connectEvents();
    }, 1500);
  };
  source.onmessage = (event) => {
    let data;
    try {
      data = JSON.parse(event.data);
    } catch (_) {
      return;
    }
    handleEvent(data);
  };
}

async function loadMore() {
  if (!activeRoomId || !hasMore || isSearch || !messages.length) return;
  const roomId = activeRoomId;
  const first = messages[0];
  const box = $("messages");
  const prevHeight = box.scrollHeight;
  const prevTop = box.scrollTop;
  try {
    const data = await api(`/api/rooms/${roomId}/messages?before=${first.id}&limit=100`);
    if (roomId !== activeRoomId) return;
    if (!data.messages.length) {
      hasMore = false;
      renderLoadMore();
      return;
    }
    for (const message of data.messages) {
      if (!messageMap.has(message.id)) {
        messageMap.set(message.id, message);
        messages.push(message);
      }
    }
    messages.sort((a, b) => a.id - b.id);
    hasMore = data.messages.length >= 100;
    renderMessages();
    renderLoadMore();
    box.scrollTop = box.scrollHeight - prevHeight + prevTop;
  } catch (error) {
    toast(error.message);
  }
}

function clearMode() {
  replyTo = null;
  if (editingId) {
    $("input").value = "";
    autosize();
  }
  editingId = null;
  $("mode-bar").hidden = true;
}

function showMode(text) {
  $("mode-text").textContent = text;
  $("mode-bar").hidden = false;
}

function startReply(message) {
  editingId = null;
  replyTo = message;
  const body = message.body || (message.file ? `Lampiran: ${message.file.name}` : "");
  showMode(`Balas ${message.sender}: ${snippet(body, 60)}`);
  $("input").focus();
}

function startEdit(message) {
  replyTo = null;
  editingId = message.id;
  $("input").value = message.body;
  autosize();
  showMode("Edit pesan");
  $("input").focus();
  $("input").setSelectionRange($("input").value.length, $("input").value.length);
}

async function deleteMessage(message) {
  if (!confirm("Hapus pesan ini?")) return;
  try {
    await api(`/api/messages/${message.id}`, { method: "DELETE" });
    messageMap.delete(message.id);
    messages = messages.filter((item) => item.id !== message.id);
    renderMessages();
    if (editingId === message.id) clearMode();
  } catch (error) {
    toast(error.message);
  }
}

async function toggleReaction(messageId, emoji) {
  try {
    const data = await api(`/api/messages/${messageId}/reactions`, { method: "POST", body: { emoji } });
    upsertLocal(data.message);
  } catch (error) {
    toast(error.message);
  }
}

async function copyText(text) {
  try {
    await navigator.clipboard.writeText(text);
    toast("Disalin");
  } catch (_) {
    toast("Gagal menyalin");
  }
}

function openReactPop(anchor, messageId) {
  const pop = $("react-pop");
  pop.innerHTML = REACTIONS.map((emoji) => `<button type="button" data-emoji="${emoji}" data-id="${messageId}">${emoji}</button>`).join("");
  pop.hidden = false;
  const rect = anchor.getBoundingClientRect();
  const width = pop.offsetWidth;
  const height = pop.offsetHeight;
  const left = Math.min(window.innerWidth - width - 8, Math.max(8, rect.left));
  let top = rect.bottom + 6;
  if (top + height > window.innerHeight - 8) top = rect.top - height - 6;
  pop.style.left = `${left}px`;
  pop.style.top = `${Math.max(8, top)}px`;
}

function jumpTo(messageId) {
  const element = document.querySelector(`.msg[data-id="${messageId}"]`);
  if (!element) {
    toast("Pesan tidak ada di riwayat yang dimuat");
    return;
  }
  element.scrollIntoView({ block: "center", behavior: "smooth" });
  element.classList.remove("highlight");
  void element.offsetWidth;
  element.classList.add("highlight");
}

function openLightbox(src) {
  $("lightbox-img").src = src;
  $("lightbox").hidden = false;
}

function updateNotifyButton() {
  const enabled = localStorage.getItem("museng_notify") === "1"
    && "Notification" in window
    && Notification.permission === "granted";
  $("notify").classList.toggle("active", enabled);
}

function notify(message, room) {
  if (localStorage.getItem("museng_notify") !== "1") return;
  if (!("Notification" in window) || Notification.permission !== "granted") return;
  if (document.visibilityState === "visible" && document.hasFocus() && message.room_id === activeRoomId) return;
  const body = message.body || (message.file ? `Lampiran: ${message.file.name}` : "Pesan baru");
  const title = `${message.sender} · #${room ? room.name : "ruang"}`;
  try {
    const note = new Notification(title, { body: snippet(body, 140), tag: `museng-${message.room_id}`, icon: "/icon-192.png" });
    note.onclick = () => {
      window.focus();
      if (room) openRoom(room.id);
      note.close();
    };
  } catch (_) {
    return;
  }
}

function renderFileChip() {
  const chip = $("file-chip");
  if (!pendingFile) {
    chip.hidden = true;
    chip.innerHTML = "";
    return;
  }
  chip.hidden = false;
  chip.innerHTML = `<span class="ellipsis">${esc(pendingFile.name)} · ${fmtSize(pendingFile.size)}</span><button class="icon xs" type="button" aria-label="Hapus lampiran"><svg viewBox="0 0 24 24"><path d="M18 6 6 18M6 6l12 12"/></svg></button>`;
}

function autosize() {
  const input = $("input");
  input.style.height = "auto";
  input.style.height = `${Math.min(input.scrollHeight, 160)}px`;
}

function openRoomDialog(room = null) {
  const admin = me.role === "admin";
  roomEditId = room ? room.id : null;
  $("room-dialog-title").textContent = room ? "Info ruang" : "Ruang baru";
  $("room-name").value = room ? room.name : "";
  $("room-topic-input").value = room ? room.topic : "";
  $("room-name").disabled = room ? !admin : false;
  $("room-topic-input").disabled = room ? !admin : false;
  $("room-save").hidden = room ? !admin : false;
  $("room-delete").hidden = !(room && admin && rooms.length > 1);
  $("room-error").hidden = true;
  $("dlg-room").showModal();
  if (!room) setTimeout(() => $("room-name").focus(), 30);
}

function renderManageList() {
  $("members-manage").innerHTML = members.map((member) => {
    const self = member.id === me.id;
    const nextRole = member.role === "admin" ? "member" : "admin";
    return `<div class="manage-row">
      <span class="dot ${member.online ? "on" : ""}"></span>
      <span class="name">${esc(member.name)} ${self ? '<span class="tag mono">kamu</span>' : ""}</span>
      <span class="tag mono">${member.role}</span>
      <button class="btn ghost sm" type="button" data-member-action="role" data-id="${member.id}" data-role="${nextRole}">${member.role === "admin" ? "Jadikan member" : "Jadikan admin"}</button>
      ${self ? "" : `<button class="btn ghost sm" type="button" data-member-action="token" data-id="${member.id}">Reset token</button>`}
    </div>`;
  }).join("");
}

async function openMembersDialog() {
  await refreshMeta();
  $("token-box").hidden = true;
  $("member-error").hidden = true;
  $("member-name").value = "";
  renderManageList();
  $("dlg-members").showModal();
}

async function runSearch(query) {
  const roomId = activeRoomId;
  if (!roomId) return;
  try {
    const data = await api(`/api/rooms/${roomId}/messages?q=${encodeURIComponent(query)}&limit=100`);
    if (roomId !== activeRoomId) return;
    if ($("search-input").value.trim() !== query) return;
    isSearch = true;
    messages = data.messages;
    messageMap = new Map(messages.map((message) => [message.id, message]));
    hasMore = false;
    $("search-count").textContent = `${messages.length} hasil`;
    renderMessages();
    renderLoadMore();
    $("messages").scrollTop = 0;
  } catch (_) {
    return;
  }
}

function closeSearch() {
  $("search-bar").hidden = true;
  $("search-input").value = "";
  $("search-count").textContent = "";
  clearTimeout(searchTimer);
  if (isSearch && activeRoomId) {
    isSearch = false;
    openRoom(activeRoomId);
  }
}

$("auth-form").addEventListener("submit", async (event) => {
  event.preventDefault();
  const errorBox = $("auth-error");
  errorBox.hidden = true;
  const isSetup = !$("setup-field").hidden;
  const submit = $("auth-submit");
  submit.disabled = true;
  try {
    if (isSetup) {
      const name = $("auth-name").value.trim();
      if (!name) throw new Error("Nama wajib diisi");
      const data = await api("/api/setup", { method: "POST", body: { name }, auth: false });
      token = data.token;
    } else {
      const value = $("auth-token").value.trim();
      if (!value) throw new Error("Token wajib diisi");
      token = value;
    }
    await enter();
  } catch (error) {
    token = "";
    localStorage.removeItem("museng_token");
    errorBox.textContent = error.message;
    errorBox.hidden = false;
  } finally {
    submit.disabled = false;
  }
});

$("theme").addEventListener("click", () => {
  applyTheme(document.documentElement.dataset.theme === "dark" ? "light" : "dark");
});

$("logout").addEventListener("click", () => {
  if (confirm("Keluar dari perangkat ini?")) forceLogout();
});

$("notify").addEventListener("click", async () => {
  if (!("Notification" in window)) {
    toast("Browser tidak mendukung notifikasi");
    return;
  }
  if (localStorage.getItem("museng_notify") === "1") {
    localStorage.setItem("museng_notify", "0");
    updateNotifyButton();
    toast("Notifikasi dimatikan");
    return;
  }
  const permission = Notification.permission === "granted" ? "granted" : await Notification.requestPermission();
  if (permission !== "granted") {
    toast("Izin notifikasi ditolak");
    return;
  }
  localStorage.setItem("museng_notify", "1");
  updateNotifyButton();
  toast("Notifikasi aktif");
});

$("menu").addEventListener("click", openSidebar);
$("backdrop").addEventListener("click", closeSidebar);

$("rooms").addEventListener("click", (event) => {
  const button = event.target.closest("[data-room]");
  if (button) openRoom(Number(button.dataset.room));
});

$("new-room").addEventListener("click", () => openRoomDialog());
$("info-btn").addEventListener("click", () => {
  const room = currentRoom();
  if (room) openRoomDialog(room);
});

$("room-form").addEventListener("submit", async (event) => {
  event.preventDefault();
  const errorBox = $("room-error");
  errorBox.hidden = true;
  const name = $("room-name").value.trim();
  const topic = $("room-topic-input").value.trim();
  try {
    if (roomEditId) {
      const data = await api(`/api/rooms/${roomEditId}`, { method: "PATCH", body: { name, topic } });
      const room = rooms.find((item) => item.id === roomEditId);
      if (room) {
        room.name = data.room.name;
        room.topic = data.room.topic;
      }
      renderRooms();
      renderRoomHead();
    } else {
      if (!name) throw new Error("Nama ruang wajib diisi");
      await api("/api/rooms", { method: "POST", body: { name, topic } });
      await refreshMeta();
    }
    $("dlg-room").close();
  } catch (error) {
    errorBox.textContent = error.message;
    errorBox.hidden = false;
  }
});

$("room-delete").addEventListener("click", async () => {
  const room = rooms.find((item) => item.id === roomEditId);
  if (!room) return;
  if (!confirm(`Hapus ruang #${room.name}? Semua pesan di dalamnya ikut terhapus.`)) return;
  try {
    await api(`/api/rooms/${room.id}`, { method: "DELETE" });
    $("dlg-room").close();
    const deleted = room.id;
    await refreshMeta();
    if (activeRoomId === deleted && rooms[0]) await openRoom(rooms[0].id);
  } catch (error) {
    $("room-error").textContent = error.message;
    $("room-error").hidden = false;
  }
});

$("manage").addEventListener("click", openMembersDialog);

$("members-manage").addEventListener("click", async (event) => {
  const button = event.target.closest("[data-member-action]");
  if (!button) return;
  const id = Number(button.dataset.id);
  const errorBox = $("member-error");
  errorBox.hidden = true;
  try {
    if (button.dataset.memberAction === "role") {
      await api(`/api/members/${id}`, { method: "PATCH", body: { role: button.dataset.role } });
      await refreshMeta();
      renderManageList();
    } else if (button.dataset.memberAction === "token") {
      if (!confirm("Reset token anggota ini? Token lama langsung tidak berlaku.")) return;
      const data = await api(`/api/members/${id}/token`, { method: "POST" });
      $("token-value").textContent = data.token;
      $("token-box").hidden = false;
    }
  } catch (error) {
    errorBox.textContent = error.message;
    errorBox.hidden = false;
  }
});

$("member-form").addEventListener("submit", async (event) => {
  event.preventDefault();
  const errorBox = $("member-error");
  errorBox.hidden = true;
  const name = $("member-name").value.trim();
  const role = $("member-role").value;
  try {
    if (!name) throw new Error("Nama wajib diisi");
    const data = await api("/api/members", { method: "POST", body: { name, role } });
    $("member-name").value = "";
    $("token-value").textContent = data.token;
    $("token-box").hidden = false;
    await refreshMeta();
    renderManageList();
  } catch (error) {
    errorBox.textContent = error.message;
    errorBox.hidden = false;
  }
});

$("token-copy").addEventListener("click", () => copyText($("token-value").textContent));

$("message-list").addEventListener("click", (event) => {
  const button = event.target.closest("[data-action]");
  if (!button) return;
  const article = button.closest(".msg");
  const message = article ? messageMap.get(Number(article.dataset.id)) : null;
  const action = button.dataset.action;
  if (action === "jump") {
    jumpTo(Number(button.dataset.target));
  } else if (action === "zoom") {
    openLightbox(button.dataset.src);
  } else if (!message) {
    return;
  } else if (action === "reply") {
    startReply(message);
  } else if (action === "react") {
    openReactPop(button, message.id);
  } else if (action === "toggle-react") {
    toggleReaction(message.id, button.dataset.emoji);
  } else if (action === "edit") {
    startEdit(message);
  } else if (action === "delete") {
    deleteMessage(message);
  } else if (action === "copy") {
    copyText(message.body || (message.file ? message.file.name : ""));
  }
});

document.addEventListener("click", (event) => {
  const pop = $("react-pop");
  const popButton = event.target.closest("#react-pop button");
  if (popButton) {
    toggleReaction(Number(popButton.dataset.id), popButton.dataset.emoji);
    pop.hidden = true;
    return;
  }
  if (!pop.hidden && !event.target.closest('[data-action="react"]')) pop.hidden = true;
  const close = event.target.closest("[data-close]");
  if (close) {
    const dialog = close.closest("dialog");
    if (dialog) dialog.close();
  }
});

$("lightbox").addEventListener("click", () => {
  $("lightbox").hidden = true;
  $("lightbox-img").src = "";
});

document.addEventListener("keydown", (event) => {
  if (event.key !== "Escape") return;
  $("react-pop").hidden = true;
  if (!$("lightbox").hidden) {
    $("lightbox").hidden = true;
    $("lightbox-img").src = "";
  }
  if (!$("search-bar").hidden) closeSearch();
});

$("load-more").addEventListener("click", loadMore);

$("mode-cancel").addEventListener("click", clearMode);

$("attach").addEventListener("click", () => $("file-input").click());

$("file-input").addEventListener("change", () => {
  const file = $("file-input").files[0];
  if (!file) return;
  if (file.size > 10 * 1024 * 1024) {
    toast("File maksimal 10 MB");
    $("file-input").value = "";
    return;
  }
  pendingFile = file;
  renderFileChip();
});

$("file-chip").addEventListener("click", (event) => {
  if (!event.target.closest("button")) return;
  pendingFile = null;
  $("file-input").value = "";
  renderFileChip();
});

$("input").addEventListener("input", autosize);

$("input").addEventListener("keydown", (event) => {
  if (event.key === "Enter" && !event.shiftKey && !event.isComposing) {
    event.preventDefault();
    $("composer").requestSubmit();
  }
});

$("composer").addEventListener("submit", async (event) => {
  event.preventDefault();
  if (submitting || !activeRoomId) return;
  const input = $("input");
  const body = input.value.trim();
  if (editingId) {
    if (!body) {
      toast("Pesan kosong");
      return;
    }
    submitting = true;
    $("send").disabled = true;
    try {
      const data = await api(`/api/messages/${editingId}`, { method: "PATCH", body: { body } });
      upsertLocal(data.message);
      editingId = null;
      clearMode();
    } catch (error) {
      toast(error.message);
    } finally {
      submitting = false;
      $("send").disabled = false;
    }
    return;
  }
  if (!body && !pendingFile) return;
  submitting = true;
  $("send").disabled = true;
  try {
    let fileId = null;
    if (pendingFile) {
      const file = pendingFile;
      const data = await api(`/api/files?name=${encodeURIComponent(file.name)}`, {
        method: "POST",
        raw: file,
        headers: { "Content-Type": file.type || "application/octet-stream" }
      });
      fileId = data.file.id;
    }
    const payload = { body };
    if (fileId) payload.file_id = fileId;
    if (replyTo) payload.reply_id = replyTo.id;
    const data = await api(`/api/rooms/${activeRoomId}/messages`, { method: "POST", body: payload });
    upsertLocal(data.message);
    input.value = "";
    autosize();
    pendingFile = null;
    $("file-input").value = "";
    renderFileChip();
    clearMode();
  } catch (error) {
    toast(error.message);
  } finally {
    submitting = false;
    $("send").disabled = false;
  }
});

$("search-btn").addEventListener("click", () => {
  $("search-bar").hidden = false;
  $("search-input").focus();
});

$("search-close").addEventListener("click", closeSearch);

$("search-input").addEventListener("input", () => {
  const query = $("search-input").value.trim();
  clearTimeout(searchTimer);
  if (!query) {
    $("search-count").textContent = "";
    if (isSearch) closeSearch();
    return;
  }
  searchTimer = setTimeout(() => runSearch(query), 250);
});

$("search-input").addEventListener("keydown", (event) => {
  if (event.key === "Escape") closeSearch();
});

setInterval(() => {
  if (token) api("/api/ping", { method: "POST" }).catch(() => {});
}, 25000);

document.addEventListener("visibilitychange", () => {
  if (document.hidden || !activeRoomId) return;
  if (!isSearch) {
    const last = latestId();
    if (last) markRead(last, true);
  }
  if (!es) connectEvents();
});

async function boot() {
  initTheme();
  try {
    const info = await api("/api/info", { auth: false });
    if (info.setup) {
      showAuth(true);
    } else if (token) {
      try {
        await enter();
      } catch (_) {
        token = "";
        localStorage.removeItem("museng_token");
        showAuth(false);
      }
    } else {
      showAuth(false);
    }
  } catch (_) {
    showAuth(false, "Tidak dapat terhubung ke server");
  }
  if ("serviceWorker" in navigator) navigator.serviceWorker.register("/sw.js").catch(() => {});
}

boot();
