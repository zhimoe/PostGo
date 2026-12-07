import { icon } from "./icons.js";

export { icon };

export function el(tag, props, ...children) {
  const node = document.createElement(tag);
  if (props) {
    for (const [key, value] of Object.entries(props)) {
      if (value === undefined || value === null || value === false) continue;
      if (key === "class") node.className = value;
      else if (key === "text") node.textContent = value;
      else if (key === "html") node.innerHTML = value;
      else if (key === "dataset") Object.assign(node.dataset, value);
      else if (key === "style" && typeof value === "object") Object.assign(node.style, value);
      else if (key.startsWith("on") && typeof value === "function") {
        node.addEventListener(key.slice(2).toLowerCase(), value);
      } else if (key === "value" || key === "checked" || key === "disabled" || key === "selected") {
        node[key] = value;
      } else {
        node.setAttribute(key, value);
      }
    }
  }
  append(node, children);
  return node;
}

function append(node, children) {
  for (const child of children) {
    if (child === undefined || child === null || child === false) continue;
    if (Array.isArray(child)) append(node, child);
    else if (child instanceof Node) node.append(child);
    else node.append(document.createTextNode(String(child)));
  }
}

export function clear(node) {
  while (node.firstChild) node.removeChild(node.firstChild);
}

export function iconButton(name, title, onClick, opts = {}) {
  return el("button", {
    class: "icon-button" + (opts.class ? " " + opts.class : ""),
    title,
    "aria-label": title,
    disabled: opts.disabled,
    onClick: (event) => {
      event.stopPropagation();
      onClick?.(event);
    },
  }, icon(name, opts.size || 16));
}

export function button(label, onClick, opts = {}) {
  const node = el("button", {
    class: "button" + (opts.variant ? " " + opts.variant : "") + (opts.class ? " " + opts.class : ""),
    title: opts.title || label,
    disabled: opts.disabled,
    onClick,
  }, opts.icon ? icon(opts.icon, opts.iconSize || 15) : null, label ? el("span", {}, label) : null);
  return node;
}

export function field(label, input, hint) {
  return el("label", { class: "field" },
    el("span", { class: "field-label" }, label),
    input,
    hint ? el("span", { class: "field-hint" }, hint) : null,
  );
}

export function input(value = "", opts = {}) {
  return el("input", {
    class: "input" + (opts.class ? " " + opts.class : ""),
    type: opts.type || "text",
    value,
    placeholder: opts.placeholder || "",
    spellcheck: "false",
    autocomplete: opts.autocomplete || "off",
    "aria-label": opts["aria-label"],
    disabled: opts.disabled,
    readonly: opts.readonly,
    min: opts.min,
    max: opts.max,
    step: opts.step,
    onInput: opts.onInput,
    onChange: opts.onChange,
    onBlur: opts.onBlur,
    onFocus: opts.onFocus,
    onKeyDown: opts.onKeyDown,
    onPaste: opts.onPaste,
  });
}

export function textarea(value = "", opts = {}) {
  return el("textarea", {
    class: "textarea" + (opts.class ? " " + opts.class : ""),
    placeholder: opts.placeholder || "",
    spellcheck: "false",
    value,
    rows: opts.rows || 6,
    readonly: opts.readonly,
    onInput: opts.onInput,
    onChange: opts.onChange,
    onBlur: opts.onBlur,
    onKeyDown: opts.onKeyDown,
  });
}

export function select(options, value, onChange, opts = {}) {
  const node = el("select", {
    class: "select" + (opts.class ? " " + opts.class : ""),
    onChange: (event) => onChange?.(event.target.value),
    disabled: opts.disabled,
  });
  for (const option of options) {
    const { value: v, label } = typeof option === "string" ? { value: option, label: option } : option;
    node.append(el("option", { value: v, selected: v === value }, label));
  }
  return node;
}

export function toast(message, type = "info") {
  const root = document.getElementById("toast-root");
  if (!root) return;
  const node = el("div", { class: "toast toast-" + type },
    icon(type === "error" ? "warning" : type === "success" ? "check" : "info", 15),
    el("span", {}, message),
  );
  node.addEventListener("click", () => node.remove());
  root.append(node);
  requestAnimationFrame(() => node.classList.add("show"));
  setTimeout(() => {
    node.classList.remove("show");
    setTimeout(() => node.remove(), 220);
  }, type === "error" ? 5200 : 3200);
}

export function copyText(text) {
  if (navigator.clipboard && window.isSecureContext) {
    return navigator.clipboard.writeText(text).then(() => true).catch(() => fallbackCopy(text));
  }
  return Promise.resolve(fallbackCopy(text));
}

function fallbackCopy(text) {
  const area = el("textarea", { class: "clipboard-area", value: text });
  document.body.append(area);
  area.select();
  let ok = false;
  try {
    ok = document.execCommand("copy");
  } catch {
    ok = false;
  }
  area.remove();
  return ok;
}

export function modal({ title, subtitle, body, actions = [], width = "560px", onClose, danger = false } = {}) {
  const overlay = el("div", { class: "modal-overlay" });
  const closeButton = iconButton("close", "关闭", () => close());
  const footer = el("div", { class: "modal-footer" });
  const dialog = el("div", { class: "modal" + (danger ? " modal-danger" : ""), style: { width } },
    el("div", { class: "modal-header" },
      el("div", { class: "modal-title-wrap" },
        el("h2", { class: "modal-title" }, title || ""),
        subtitle ? el("p", { class: "modal-subtitle" }, subtitle) : null,
      ),
      closeButton,
    ),
    el("div", { class: "modal-body" }, body),
    actions.length ? footer : null,
  );
  for (const action of actions) {
    const btn = button(action.label, (event) => {
      if (action.onClick) action.onClick({ close, event });
      else close();
    }, { variant: action.variant, icon: action.icon, disabled: action.disabled });
    if (action.id) btn.id = action.id;
    footer.append(btn);
  }
  if (actions.length) dialog.querySelector(".modal-body").after(footer);
  overlay.append(dialog);
  document.getElementById("modal-root").append(overlay);
  requestAnimationFrame(() => overlay.classList.add("show"));

  function onKey(event) {
    if (event.key === "Escape") {
      event.preventDefault();
      close();
    }
  }
  document.addEventListener("keydown", onKey);
  overlay.addEventListener("mousedown", (event) => {
    if (event.target === overlay) close();
  });

  let closed = false;
  function close() {
    if (closed) return;
    closed = true;
    document.removeEventListener("keydown", onKey);
    overlay.classList.remove("show");
    setTimeout(() => overlay.remove(), 160);
    onClose?.();
  }
  const focusable = dialog.querySelector(".modal-body input, .modal-body textarea, .modal-body select, .modal-body button") ||
    dialog.querySelector(".modal-footer button.primary") || dialog.querySelector("button");
  setTimeout(() => focusable?.focus(), 40);

  return { overlay, dialog, body: dialog.querySelector(".modal-body"), footer, close };
}

export function confirmDialog({ title = "确认", message, confirmText = "确定", cancelText = "取消", danger = false }) {
  return new Promise((resolve) => {
    const dialog = modal({
      title,
      body: el("p", { class: "confirm-message" }, message || ""),
      actions: [
        { label: cancelText, onClick: ({ close }) => { resolve(false); close(); } },
        { label: confirmText, variant: danger ? "danger" : "primary", onClick: ({ close }) => { resolve(true); close(); } },
      ],
      onClose: () => resolve(false),
    });
    setTimeout(() => dialog.footer.lastElementChild?.focus(), 60);
  });
}

export function promptDialog({ title = "输入", label = "", value = "", placeholder = "", confirmText = "确定", validate } = {}) {
  return new Promise((resolve) => {
    const inputEl = input(value, { placeholder });
    const error = el("p", { class: "field-error" });
    const dialog = modal({
      title,
      body: el("div", { class: "form" }, field(label, inputEl), error),
      actions: [
        { label: "取消", onClick: ({ close }) => { resolve(null); close(); } },
        { label: confirmText, variant: "primary", onClick: ({ close }) => {
          const v = inputEl.value.trim();
          if (validate && !validate(v)) {
            error.textContent = "名称不能为空";
            inputEl.focus();
            return;
          }
          resolve(v);
          close();
        } },
      ],
      onClose: () => resolve(null),
    });
    inputEl.addEventListener("keydown", (event) => {
      if (event.key === "Enter") {
        event.preventDefault();
        dialog.footer.lastElementChild?.click();
      }
    });
    setTimeout(() => { inputEl.focus(); inputEl.select(); }, 50);
  });
}

let menuCloser = null;

export function openMenu(x, y, items) {
  closeMenu();
  const menu = el("div", { class: "menu" });
  for (const item of items) {
    if (item.separator) {
      menu.append(el("div", { class: "menu-separator" }));
      continue;
    }
    const row = el("button", {
      class: "menu-item" + (item.danger ? " danger" : ""),
      disabled: item.disabled,
      onClick: () => {
        closeMenu();
        item.action?.();
      },
    },
      item.icon ? icon(item.icon, 15) : el("span", { class: "menu-icon-space" }),
      el("span", { class: "menu-label" }, item.label),
      item.shortcut ? el("span", { class: "menu-shortcut" }, item.shortcut) : null,
    );
    menu.append(row);
  }
  document.body.append(menu);
  const rect = menu.getBoundingClientRect();
  const left = Math.min(x, window.innerWidth - rect.width - 8);
  const top = Math.min(y, window.innerHeight - rect.height - 8);
  menu.style.left = Math.max(8, left) + "px";
  menu.style.top = Math.max(8, top) + "px";
  requestAnimationFrame(() => menu.classList.add("show"));

  const close = (event) => {
    if (event && menu.contains(event.target)) return;
    closeMenu();
  };
  menuCloser = close;
  setTimeout(() => {
    document.addEventListener("mousedown", close, true);
    document.addEventListener("contextmenu", close, true);
    window.addEventListener("blur", closeMenu, { once: true });
  }, 0);
}

export function closeMenu() {
  const existing = document.querySelector(".menu");
  if (existing) existing.remove();
  if (menuCloser) {
    document.removeEventListener("mousedown", menuCloser, true);
    document.removeEventListener("contextmenu", menuCloser, true);
    menuCloser = null;
  }
}

export function relativeTime(iso) {
  if (!iso) return "";
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return "";
  const now = new Date();
  const diff = (now - date) / 1000;
  if (diff < 60) return "刚刚";
  if (diff < 3600) return Math.floor(diff / 60) + " 分钟前";
  const sameDay = date.toDateString() === now.toDateString();
  if (sameDay) return date.toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit" });
  const yesterday = new Date(now);
  yesterday.setDate(now.getDate() - 1);
  if (date.toDateString() === yesterday.toDateString()) {
    return "昨天 " + date.toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit" });
  }
  if (date.getFullYear() === now.getFullYear()) {
    return date.toLocaleDateString("zh-CN", { month: "2-digit", day: "2-digit" }) + " " +
      date.toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit" });
  }
  return date.toLocaleDateString("zh-CN");
}

export function dateGroup(iso) {
  const date = new Date(iso);
  const now = new Date();
  if (date.toDateString() === now.toDateString()) return "今天";
  const yesterday = new Date(now);
  yesterday.setDate(now.getDate() - 1);
  if (date.toDateString() === yesterday.toDateString()) return "昨天";
  return date.toLocaleDateString("zh-CN", { year: "numeric", month: "2-digit", day: "2-digit" });
}

export function formatBytes(bytes) {
  if (!bytes) return "0 B";
  if (bytes < 1024) return bytes + " B";
  if (bytes < 1024 * 1024) return (bytes / 1024).toFixed(1) + " KB";
  return (bytes / 1024 / 1024).toFixed(2) + " MB";
}

export function formatMs(ms) {
  if (ms === undefined || ms === null) return "";
  if (ms < 1) return "<1 ms";
  if (ms < 1000) return Math.round(ms) + " ms";
  return (ms / 1000).toFixed(2) + " s";
}

export function methodClass(method) {
  return "method-" + String(method || "GET").toLowerCase();
}

export function statusClass(status) {
  if (!status) return "status-none";
  if (status < 200) return "status-info";
  if (status < 300) return "status-success";
  if (status < 400) return "status-redirect";
  if (status < 500) return "status-client";
  return "status-server";
}

export function highlightJSON(text) {
  const escaped = escapeHTML(text);
  return escaped.replace(
    /("(?:\\.|[^"\\])*"(\s*:)?|\btrue\b|\bfalse\b|\bnull\b|-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?)/g,
    (match) => {
      let cls = "json-number";
      if (match.startsWith('"')) cls = match.trimEnd().endsWith(":") ? "json-key" : "json-string";
      else if (match === "true" || match === "false") cls = "json-boolean";
      else if (match === "null") cls = "json-null";
      return `<span class="${cls}">${match}</span>`;
    },
  );
}

export function escapeHTML(text) {
  return String(text)
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;");
}

export function prettyJSON(text) {
  try {
    JSON.parse(text);
  } catch {
    return text;
  }
  const tokens = text.matchAll(/"(?:\\.|[^"\\])*"|[^\s{}\[\],:]+|[{}\[\],:]/g);
  const lines = [];
  let depth = 0;
  let previous = "";
  let line = "";
  const write = (token) => {
    if (line === "") line = "  ".repeat(depth);
    line += token;
  };
  const nextLine = () => {
    if (line) lines.push(line);
    line = "";
  };
  for (const [token] of tokens) {
    if (token === "}" || token === "]") {
      depth--;
      if (previous !== "{" && previous !== "[") nextLine();
      write(token);
    } else {
      if (previous === "{" || previous === "[" || previous === ",") nextLine();
      write(token === ":" ? ": " : token);
      if (token === "{" || token === "[") depth++;
      if (depth > 128) return text;
    }
    previous = token;
  }
  nextLine();
  return lines.join("\n");
}

export function prettyXML(text) {
  try {
    const doc = new DOMParser().parseFromString(text, "application/xml");
    if (doc.querySelector("parsererror")) return text;
    const lines = [];
    const indent = (depth) => "  ".repeat(depth);
    function walk(node, depth) {
      if (node.nodeType === Node.TEXT_NODE || node.nodeType === Node.CDATA_SECTION_NODE) {
        const value = (node.nodeValue || "").trim();
        if (value) lines.push(indent(depth) + value);
        return;
      }
      if (node.nodeType === Node.COMMENT_NODE) {
        lines.push(indent(depth) + "<!--" + node.nodeValue + "-->");
        return;
      }
      if (node.nodeType !== Node.ELEMENT_NODE) return;
      const attrs = [...node.attributes].map((attr) => ` ${attr.name}="${attr.value}"`).join("");
      const children = [...node.childNodes].filter((child) =>
        child.nodeType === Node.ELEMENT_NODE ||
        ((child.nodeType === Node.TEXT_NODE || child.nodeType === Node.CDATA_SECTION_NODE) && (child.nodeValue || "").trim()));
      const tag = node.nodeName;
      if (children.length === 0) {
        lines.push(`${indent(depth)}<${tag}${attrs}/>`);
        return;
      }
      if (children.length === 1 && (children[0].nodeType === Node.TEXT_NODE || children[0].nodeType === Node.CDATA_SECTION_NODE)) {
        lines.push(`${indent(depth)}<${tag}${attrs}>${(children[0].nodeValue || "").trim()}</${tag}>`);
        return;
      }
      lines.push(`${indent(depth)}<${tag}${attrs}>`);
      for (const child of children) walk(child, depth + 1);
      lines.push(`${indent(depth)}</${tag}>`);
    }
    if (doc.documentElement) walk(doc.documentElement, 0);
    return lines.join("\n") || text;
  } catch {
    return text;
  }
}

export function splitURL(url) {
  const hashIndex = url.indexOf("#");
  const hash = hashIndex >= 0 ? url.slice(hashIndex) : "";
  const withoutHash = hashIndex >= 0 ? url.slice(0, hashIndex) : url;
  const queryIndex = withoutHash.indexOf("?");
  return {
    base: queryIndex >= 0 ? withoutHash.slice(0, queryIndex) : withoutHash,
    query: queryIndex >= 0 ? withoutHash.slice(queryIndex + 1) : "",
    hash,
  };
}

export function decodePart(value) {
  try {
    return decodeURIComponent(value.replaceAll("+", " "));
  } catch {
    return value;
  }
}

export function encodePart(value) {
  return String(value)
    .split(/(\{\{[^{}]+\}\})/g)
    .map((part, index) => (index % 2 ? part : encodeURIComponent(part)))
    .join("");
}

export function parseQuery(url) {
  const { query } = splitURL(url);
  if (!query) return [];
  return query.split("&").filter(Boolean).map((pair) => {
    const index = pair.indexOf("=");
    const key = index >= 0 ? pair.slice(0, index) : pair;
    const value = index >= 0 ? pair.slice(index + 1) : "";
    return { key: decodePart(key), value: decodePart(value) };
  });
}

export function buildURL(url, params) {
  const { base, hash } = splitURL(url);
  const query = params
    .filter((row) => row.enabled && row.key)
    .map((row) => encodePart(row.key) + "=" + encodePart(row.value))
    .join("&");
  return base + (query ? "?" + query : "") + hash;
}

export function uid(prefix = "id") {
  if (window.crypto?.randomUUID) return prefix + "_" + crypto.randomUUID().slice(0, 13).replaceAll("-", "");
  return prefix + "_" + Math.random().toString(36).slice(2, 12);
}

export function debounce(fn, delay = 250) {
  let timer = null;
  const wrapped = (...args) => {
    clearTimeout(timer);
    timer = setTimeout(() => fn(...args), delay);
  };
  wrapped.flush = (...args) => {
    clearTimeout(timer);
    return fn(...args);
  };
  wrapped.cancel = () => clearTimeout(timer);
  return wrapped;
}

export function requestDisplayName(request) {
  if (request.name) return request.name;
  const url = request.url || "";
  try {
    const parsed = new URL(url.includes("://") ? url : "http://" + url);
    const path = parsed.pathname === "/" ? parsed.host : parsed.pathname;
    return (request.method || "GET") + " " + path;
  } catch {
    return (request.method || "GET") + " " + (url || "新建请求");
  }
}

export function fileBaseName(path) {
  if (!path) return "";
  const parts = String(path).split(/[\\/]/);
  return parts[parts.length - 1] || path;
}
