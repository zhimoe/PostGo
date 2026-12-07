import { el, escapeHTML, highlightJSON } from "./dom.js";

// createHTTPEditor is a textarea over a highlighted, synchronized layer.
export function createHTTPEditor({ value = "", onChange, onCursor } = {}) {
  const gutter = el("div", { class: "editor-gutter", "aria-hidden": "true" });
  const code = el("code");
  const highlight = el("pre", { class: "editor-highlight", "aria-hidden": "true" }, code);
  const scroller = el("div", { class: "editor-scroller" }, highlight);
  const area = el("textarea", {
    class: "editor-input",
    spellcheck: "false",
    autocapitalize: "off",
    autocomplete: "off",
    autocorrect: "off",
    wrap: "off",
    "aria-label": "HTTP 文件编辑器",
  });
  const root = el("div", { class: "code-editor" }, gutter, scroller, area);
  area.value = value;

  function paint() {
    const text = area.value;
    code.innerHTML = highlightHTTP(text) + "\n";
    const lines = text.split("\n").length;
    gutter.textContent = Array.from({ length: lines }, (_, index) => String(index + 1)).join("\n");
    syncScroll();
  }

  function syncScroll() {
    highlight.scrollTop = area.scrollTop;
    highlight.scrollLeft = area.scrollLeft;
    gutter.scrollTop = area.scrollTop;
  }

  area.addEventListener("scroll", syncScroll, { passive: true });
  area.addEventListener("input", () => {
    paint();
    onChange?.(area.value);
  });
  area.addEventListener("click", () => onCursor?.(area.selectionStart));
  area.addEventListener("keyup", () => onCursor?.(area.selectionStart));
  area.addEventListener("keydown", (event) => {
    if (event.key === "Tab" && !event.metaKey && !event.ctrlKey) {
      event.preventDefault();
      const start = area.selectionStart;
      const end = area.selectionEnd;
      area.setRangeText("  ", start, end, "end");
      paint();
      onChange?.(area.value);
    }
  });

  function setValue(next) {
    area.value = next;
    paint();
  }

  function scrollToLine(lineNumber) {
    const lines = area.value.split("\n");
    const line = Math.max(1, Math.min(lineNumber || 1, lines.length));
    let offset = 0;
    for (let i = 0; i < line - 1; i++) offset += lines[i].length + 1;
    area.focus();
    area.setSelectionRange(offset, offset + (lines[line - 1]?.length || 0));
    const style = getComputedStyle(area);
    const lineHeight = parseFloat(style.lineHeight) || 20;
    const paddingTop = parseFloat(style.paddingTop) || 12;
    area.scrollTop = Math.max(0, paddingTop + (line - 1) * lineHeight - area.clientHeight * 0.3);
    syncScroll();
  }

  function cursorLine() {
    return area.value.slice(0, area.selectionStart).split("\n").length;
  }

  requestAnimationFrame(paint);
  return {
    root,
    textarea: area,
    get value() { return area.value; },
    setValue,
    scrollToLine,
    cursorLine,
    focus: () => area.focus(),
  };
}

function highlightHTTP(text) {
  const lines = text.split("\n");
  let mode = "pre";
  let jsonBody = false;
  const output = [];
  for (const line of lines) {
    const trimmed = line.trim();
    if (trimmed.startsWith("###")) {
      mode = "pre";
      jsonBody = false;
      output.push(`<span class="syn-separator">${escapeHTML(line)}</span>`);
      continue;
    }
    if (trimmed.startsWith(">")) {
      mode = "script";
      output.push(`<span class="syn-script">${escapeHTML(line)}</span>`);
      continue;
    }
    if (mode === "script") {
      output.push(`<span class="syn-script">${escapeHTML(line)}</span>`);
      continue;
    }
    if (mode === "pre") {
      if (!trimmed) {
        output.push("");
        continue;
      }
      if (trimmed.startsWith("#") || trimmed.startsWith("//")) {
        output.push(`<span class="syn-comment">${escapeHTML(line)}</span>`);
        continue;
      }
      const variable = trimmed.match(/^@([A-Za-z0-9_.-]+)\s*=\s*(.*)$/);
      if (variable) {
        output.push(`<span class="syn-variable">@${escapeHTML(variable[1])}</span> = ${escapeHTML(variable[2])}`);
        continue;
      }
      const request = trimmed.match(/^([A-Za-z]+)\s+(.*)$/);
      if (request && isMethod(request[1])) {
        output.push(`<span class="syn-method ${methodClass(request[1])}">${escapeHTML(request[1].toUpperCase())}</span> <span class="syn-url">${escapeHTML(request[2])}</span>`);
        mode = "headers";
        continue;
      }
      output.push(escapeHTML(line));
      continue;
    }
    if (mode === "headers") {
      if (!trimmed) {
        mode = "body";
        jsonBody = false;
        output.push("");
        continue;
      }
      if (trimmed.startsWith("#") || trimmed.startsWith("//")) {
        output.push(`<span class="syn-comment">${escapeHTML(line)}</span>`);
        continue;
      }
      const header = trimmed.match(/^([^\s:]+)\s*:\s*(.*)$/);
      if (header) {
        if (header[1].toLowerCase() === "content-type" && /json/i.test(header[2])) jsonBody = true;
        output.push(`<span class="syn-header-name">${escapeHTML(header[1])}</span><span class="syn-punct">:</span> <span class="syn-header-value">${escapeHTML(header[2])}</span>`);
        continue;
      }
      mode = "body";
      jsonBody = jsonBody || trimmed.startsWith("{") || trimmed.startsWith("[");
      output.push(jsonBody ? highlightJSON(line) : escapeHTML(line));
      continue;
    }
    if (mode === "body") {
      if (!jsonBody && (trimmed.startsWith("{") || trimmed.startsWith("["))) jsonBody = true;
      output.push(jsonBody ? highlightJSON(line) : escapeHTML(line));
    }
  }
  return output.join("\n");
}

function isMethod(value) {
  return ["GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS", "TRACE", "CONNECT"].includes(value.toUpperCase());
}

function methodClass(method) {
  return "method-" + String(method).toLowerCase();
}
