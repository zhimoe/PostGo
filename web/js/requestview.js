import { state, newRow, displayVariable } from "./state.js";
import {
  el, clear, icon, iconButton, button, field, input, textarea, select, modal,
  methodClass, parseQuery, buildURL, toast,
} from "./dom.js";
import { renderResponse } from "./response.js";
import { call } from "./api.js";

const methods = ["GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"];
const requestTabs = [
  { id: "params", label: "Params" },
  { id: "auth", label: "Authorization" },
  { id: "headers", label: "Headers" },
  { id: "body", label: "Body" },
  { id: "settings", label: "设置" },
];

export function renderRequestView(root, tab, actions) {
  clear(root);
  root.className = "request-view";
  if (!tab.requestTab) tab.requestTab = "params";

  const header = el("div", { class: "request-header" });
  const nameInput = el("input", {
    class: "request-name-input",
    value: tab.request.name || "",
    placeholder: "请求名称",
    spellcheck: "false",
    onInput: () => {
      tab.request.name = nameInput.value;
      tab.title = nameInput.value || "请求";
      actions.markDirty(tab);
      actions.refreshTabs();
    },
  });
  const dirtyDot = el("span", { class: "dirty-dot", title: "有未保存的修改" });
  const saveButton = button("保存", () => actions.saveRequest(tab), { icon: "save", variant: "ghost", iconSize: 14 });
  const moreButton = iconButton("more", "更多操作", (event) => {
    const rect = event.currentTarget.getBoundingClientRect();
    actions.openMenu(rect.left, rect.bottom + 4, [
      { label: "保存", icon: "save", shortcut: "⌘S", action: () => actions.saveRequest(tab) },
      { label: "另存为新请求…", icon: "copy", action: () => actions.saveRequestAs(tab) },
      { separator: true },
      { label: "发送并保存响应…", icon: "download", disabled: tab.sending, action: () => actions.sendRequest(tab, "DownloadResponse") },
      { label: "复制为 cURL", icon: "terminal", action: () => actions.copyCurl(tab.request, tab.collectionID, undefined, tab.itemID) },
      { label: "复制请求", icon: "copy", action: () => actions.duplicateTab(tab) },
      { separator: true },
      { label: "关闭标签页", icon: "close", shortcut: "⌘W", action: () => actions.closeTab(tab) },
      { label: "删除请求", icon: "trash", danger: true, disabled: !tab.collectionID || !tab.itemID, action: () => actions.deleteRequest(tab) },
    ]);
  });
  const nameRow = el("div", { class: "request-name-row" },
    nameInput,
    dirtyDot,
    el("div", { class: "request-name-actions" }, saveButton, moreButton),
  );
  const methodSelect = el("select", {
    class: "method-select " + methodClass(tab.request.method),
    value: tab.request.method,
    onChange: () => {
      tab.request.method = methodSelect.value;
      methodSelect.className = "method-select " + methodClass(methodSelect.value);
      actions.markDirty(tab);
      actions.refreshTabs();
    },
  }, methods.map((method) => el("option", { value: method, selected: method === tab.request.method }, method)));

  const urlInput = el("input", {
    class: "url-input",
    value: tab.request.url || "",
    placeholder: "https://api.example.com/users 或 {{baseUrl}}/users",
    spellcheck: "false",
    autocomplete: "off",
    onInput: () => {
      tab.request.url = urlInput.value;
      if (syncParams(tab) && tab.requestTab === "params") renderContent();
      actions.markDirty(tab);
      updateVarHint();
    },
    onBlur: (event) => {
      const changed = syncParams(tab);
      const intoContent = event.relatedTarget && event.relatedTarget.closest?.(".request-content");
      if (tab.requestTab === "params" && changed && !intoContent) renderContent();
    },
    onKeyDown: (event) => {
      if (event.key === "Enter" && !event.shiftKey) {
        event.preventDefault();
        const changed = syncParams(tab);
        if (tab.requestTab === "params" && changed) renderContent();
        actions.sendRequest(tab);
      }
    },
  });
  urlInput.addEventListener("paste", (event) => {
    const text = event.clipboardData?.getData("text") || "";
    if (/^\s*curl(\.exe)?\s/i.test(text)) {
      event.preventDefault();
      actions.importCurl(text, tab);
    }
  });

  const sendButton = el("button", {
    class: "send-button" + (tab.sending ? " cancel" : ""),
    title: tab.sending ? "取消请求" : "发送请求（⌘/Ctrl+Enter）",
    onClick: () => {
      if (tab.sending) actions.cancelRequest(tab);
      else actions.sendRequest(tab);
    },
  }, icon(tab.sending ? "stop" : "send", 15), el("span", {}, tab.sending ? "取消" : "发送"));
  const curlButton = iconButton("terminal", "复制为 cURL", () => actions.copyCurl(tab.request, tab.collectionID, undefined, tab.itemID));

  const urlRow = el("div", { class: "url-row" }, methodSelect, urlInput, curlButton, sendButton);
  const varHint = el("div", { class: "url-vars" });
  header.append(nameRow, urlRow, varHint);

  function updateVarHint() {
    clear(varHint);
    const names = [...new Set([...(tab.request.url || "").matchAll(/\{\{\s*([^{}\s]+)\s*\}\}/g)].map((match) => match[1]))]
      .filter((name) => !name.startsWith("$"));
    if (!names.length) {
      varHint.style.display = "none";
      return;
    }
    varHint.style.display = "flex";
    const env = state.environments.find((item) => item.id === state.activeEnvironment) || null;
    const collection = state.collections.find((item) => item.id === tab.collectionID) || null;
    const sources = [env?.variables, collection?.variables, state.globals].filter(Boolean);
    varHint.append(el("span", { class: "url-vars-label" }, icon("key", 11), "变量"));
    for (const name of names) {
      const found = displayVariable(sources, name);
      varHint.append(el("button", {
        class: "url-var-chip" + (found.defined ? "" : " missing"),
        title: found.defined ? `${name} = ${found.value}` : `变量 ${name} 未定义`,
        onClick: () => {
          if (env) actions.editEnvironment(env);
          else actions.editGlobals();
        },
      }, el("span", { class: "url-var-name" }, name), found.defined ? el("span", { class: "url-var-value" }, found.value) : el("span", { class: "url-var-value" }, "未定义")));
    }
  }
  tab.refreshVars = updateVarHint;

  const tabsBar = el("div", { class: "request-tabs" });
  const content = el("div", { class: "request-content" });
  const responsePane = el("div", { class: "response-wrap" });
  const splitter = el("div", { class: "splitter-horizontal" });

  function updateDirty() {
    dirtyDot.classList.toggle("show", !!tab.dirty);
    saveButton.classList.toggle("primary", !!tab.dirty);
  }
  function renderContent() {
    clear(content);
    clear(tabsBar);
    const paramsCount = (tab.request.params || []).filter((row) => row.enabled && row.key).length;
    const headersCount = (tab.request.headers || []).filter((row) => row.enabled && row.key).length;
    for (const item of requestTabs) {
      let dot = "";
      if (item.id === "body" && tab.request.body.type !== "none") dot = "•";
      if (item.id === "auth" && tab.request.auth.type !== "none") dot = "•";
      tabsBar.append(el("button", {
        class: "request-tab" + (tab.requestTab === item.id ? " active" : ""),
        onClick: () => {
          tab.requestTab = item.id;
          renderContent();
        },
      },
        el("span", {}, item.label),
        item.id === "params" && paramsCount ? el("span", { class: "tab-count" }, String(paramsCount)) : null,
        item.id === "headers" && headersCount ? el("span", { class: "tab-count" }, String(headersCount)) : null,
        dot ? el("span", { class: "tab-dot" }) : null,
      ));
    }
    const panel = el("div", { class: "request-panel" });
    switch (tab.requestTab) {
      case "params": panel.append(renderParams(tab, actions, renderContent, urlInput)); break;
      case "auth": panel.append(renderAuth(tab, actions, renderContent)); break;
      case "headers": panel.append(renderHeaders(tab, actions, renderContent)); break;
      case "body": panel.append(renderBody(tab, actions, renderContent)); break;
      case "settings": panel.append(renderSettings(tab, actions)); break;
    }
    content.append(panel);
  }

  renderContent();

  responsePane.style.height = (state.ui.responseHeight || 300) + "px";
  renderResponse(responsePane, {
    tab,
    response: tab.response,
    error: tab.error,
    sending: tab.sending,
    request: tab.request,
    refreshEnvironments: actions.refreshEnvironments,
    onCancel: () => actions.cancelRequest(tab),
  });

  splitter.addEventListener("pointerdown", (event) => {
    event.preventDefault();
    splitter.setPointerCapture?.(event.pointerId);
    const startY = event.clientY;
    const startHeight = responsePane.getBoundingClientRect().height;
    const rootRect = root.getBoundingClientRect();
    const onMove = (moveEvent) => {
      const height = Math.max(140, Math.min(startHeight - (moveEvent.clientY - startY), rootRect.height - 230));
      responsePane.style.height = height + "px";
    };
    const onUp = () => {
      document.removeEventListener("pointermove", onMove);
      document.removeEventListener("pointerup", onUp);
      state.ui.responseHeight = Math.round(responsePane.getBoundingClientRect().height);
      actions.saveSession();
    };
    document.addEventListener("pointermove", onMove);
    document.addEventListener("pointerup", onUp);
  });

  updateDirty();
  updateVarHint();
  tab.refreshDirty = updateDirty;
  tab.refresh = () => {
    updateDirty();
    sendButton.innerHTML = "";
    sendButton.append(icon(tab.sending ? "stop" : "send", 15), el("span", {}, tab.sending ? "取消" : "发送"));
    sendButton.classList.toggle("cancel", !!tab.sending);
    renderResponse(responsePane, {
      tab,
      response: tab.response,
      error: tab.error,
      sending: tab.sending,
      request: tab.request,
      refreshEnvironments: actions.refreshEnvironments,
      onCancel: () => actions.cancelRequest(tab),
    });
  };
  root.append(header, tabsBar, content, splitter, responsePane);
}

export function syncParams(tab) {
  const parsed = parseQuery(tab.request.url || "");
  const before = tab.request.params || [];
  const used = new Set();
  const rows = parsed.map(({ key, value }) => {
    const same = before.find((row) => row.enabled && !used.has(row) && row.key === key && row.value === value);
    const existing = same || before.find((row) => row.enabled && !used.has(row) && row.key === key);
    if (!existing) return newRow({ key, value });
    used.add(existing);
    return existing.value === value ? existing : { ...existing, value };
  });
  const enabled = before.filter((row) => row.enabled);
  if (rows.length === enabled.length && rows.every((row, index) => row === enabled[index])) return false;
  tab.request.params = [...rows, ...before.filter((row) => !row.enabled)];
  return true;
}

function renderParams(tab, actions, rerender, urlInput) {
  const wrap = el("div", { class: "panel-inner" });
  wrap.append(panelToolbar("查询参数", "URL 中的 query string 会与此表格双向同步", [
    button("批量编辑", () => bulkEdit(tab.request.params, "批量编辑查询参数", (rows) => {
      tab.request.params = rows;
      updateURLFromParams(tab, urlInput);
      actions.markDirty(tab);
      rerender();
    }), { variant: "ghost", class: "small" }),
  ]));
  wrap.append(kvTable(tab.request.params, {
    keyPlaceholder: "参数名",
    valuePlaceholder: "参数值",
    onChange: () => {
      updateURLFromParams(tab, urlInput);
      actions.markDirty(tab);
    },
    onCountChange: () => actions.refreshTabs(),
  }));
  return wrap;
}

function updateURLFromParams(tab, urlInput) {
  tab.request.url = buildURL(tab.request.url || "", tab.request.params || []);
  if (urlInput) urlInput.value = tab.request.url;
}

function renderHeaders(tab, actions, rerender) {
  const wrap = el("div", { class: "panel-inner" });
  wrap.append(panelToolbar("请求头", "同名 Header 会覆盖 Auth 自动生成的请求头", [
    button("批量编辑", () => bulkEdit(tab.request.headers, "批量编辑请求头", (rows) => {
      tab.request.headers = rows;
      actions.markDirty(tab);
      rerender();
    }), { variant: "ghost", class: "small" }),
  ]));
  wrap.append(kvTable(tab.request.headers, {
    keyPlaceholder: "Header",
    valuePlaceholder: "值",
    onChange: () => actions.markDirty(tab),
    onCountChange: () => actions.refreshTabs(),
  }));
  return wrap;
}

function renderAuth(tab, actions, rerender) {
  const wrap = el("div", { class: "panel-inner" });
  wrap.append(panelToolbar("认证", "Auth 会自动添加 Authorization 或自定义 Header"));
  const auth = tab.request.auth;
  const update = () => {
    actions.markDirty(tab);
    actions.refreshTabs();
  };
  const typeSelect = select([
    { value: "inherit", label: "继承集合或文件夹认证" },
    { value: "none", label: "无认证" },
    { value: "basic", label: "Basic Auth" },
    { value: "digest", label: "Digest Auth" },
    { value: "ntlm", label: "NTLM v2" },
    { value: "bearer", label: "Bearer Token" },
    { value: "apikey", label: "API Key" },
    { value: "awsv4", label: "AWS Signature V4" },
  ], auth.type, (value) => {
    auth.type = value;
    update();
    rerender();
  }, { class: "auth-type" });
  const box = el("div", { class: "auth-box" },
    el("div", { class: "auth-header" }, el("span", { class: "auth-icon" }, icon("key", 16)), typeSelect),
  );
  if (["basic", "digest", "ntlm"].includes(auth.type)) {
    box.append(el("div", { class: "form-grid two" },
      field("用户名", input(auth.username || "", {
        placeholder: auth.type === "ntlm" ? "DOMAIN\\username" : "username",
        onInput: (event) => { auth.username = event.target.value; update(); },
      })),
      field("密码", input(auth.password || "", {
        type: "password",
        placeholder: "password",
        onInput: (event) => { auth.password = event.target.value; update(); },
      })),
    ));
  } else if (auth.type === "awsv4") {
    const credential = (label, key, placeholder, type = "text") => field(label, input(auth[key] || "", {
      type, placeholder, onInput: (event) => { auth[key] = event.target.value; update(); },
    }));
    box.append(el("div", { class: "form-grid two" },
      credential("Access Key ID", "username", "{{awsAccessKey}}"),
      credential("Secret Access Key", "password", "{{awsSecretKey}}", "password"),
      credential("Region", "region", "us-east-1"),
      credential("Service", "service", "execute-api"),
      credential("Session Token（可选）", "token", "{{awsSessionToken}}", "password"),
    ));
  } else if (auth.type === "bearer") {
    box.append(field("Token", input(auth.token || "", {
      placeholder: "{{token}}",
      onInput: (event) => { auth.token = event.target.value; update(); },
    }), "发送时添加 Authorization: Bearer <token>"));
  } else if (auth.type === "apikey") {
    box.append(el("div", { class: "form-grid two" },
      field("Key", input(auth.key || "", {
        placeholder: "X-API-Key",
        onInput: (event) => { auth.key = event.target.value; update(); },
      })),
      field("Value", input(auth.value || "", {
        placeholder: "{{apiKey}}",
        onInput: (event) => { auth.value = event.target.value; update(); },
      })),
      field("添加到", select([
        { value: "header", label: "Header" },
        { value: "query", label: "Query 参数" },
      ], auth.in || "header", (value) => { auth.in = value; update(); })),
    ));
  } else if (auth.type === "inherit") {
    box.append(el("p", { class: "muted" }, "发送时按请求所在位置解析父级认证。"));
  } else {
    box.append(el("p", { class: "muted" }, "此请求不添加认证信息。"));
  }
  wrap.append(box);
  return wrap;
}

function renderBody(tab, actions, rerender) {
  const wrap = el("div", { class: "panel-inner" });
  const body = tab.request.body;
  const change = () => {
    actions.markDirty(tab);
    actions.refreshTabs();
  };
  const modes = [
    ["none", "none"],
    ["formdata", "form-data"],
    ["urlencoded", "x-www-form-urlencoded"],
    ["raw", "raw"],
    ["binary", "binary"],
    ["graphql", "GraphQL"],
  ];
  if (body.type === "curl-data") modes.push(["curl-data", "cURL 文件数据"]);
  const toolbar = el("div", { class: "body-modes" });
  for (const [value, label] of modes) {
    toolbar.append(el("button", {
      class: "body-mode" + (body.type === value ? " active" : ""),
      onClick: () => {
        if (body.type === value) return;
        body.type = value;
        if (value === "formdata" && !body.formData?.length) body.formData = [];
        if (value === "urlencoded" && !body.urlEncoded?.length) body.urlEncoded = [];
        if (value === "raw" && (!body.lang || body.lang === "text") && !body.raw) body.lang = "json";
        change();
        rerender();
      },
    }, label));
  }
  wrap.append(el("div", { class: "body-toolbar-row" }, toolbar));

  if (body.type === "none") {
    wrap.append(el("div", { class: "body-placeholder" }, icon("info", 18), el("span", {}, "此请求不发送 Body")));
    return wrap;
  }
  if (body.type === "curl-data") {
    wrap.append(el("div", { class: "body-hint-row" }, body.dataInQuery ? "文件内容用于 Query" : "发送时读取以下本地文件"));
    for (const part of body.data || []) {
      if (part.path) wrap.append(el("div", { class: "body-hint-row mono" }, part.path));
    }
    return wrap;
  }
  if (body.type === "raw") {
    const lang = select([
      { value: "json", label: "JSON" },
      { value: "text", label: "Text" },
      { value: "xml", label: "XML" },
      { value: "html", label: "HTML" },
      { value: "javascript", label: "JavaScript" },
    ], body.lang || "json", (value) => { body.lang = value; change(); rerender(); });
    const tools = el("div", { class: "body-tools" }, lang);
    if (body.lang === "json") {
      tools.append(button("格式化", () => {
        try {
          body.raw = JSON.stringify(JSON.parse(body.raw || "{}"), null, 2);
          actions.markDirty(tab);
          rerender();
        } catch {
          toast("JSON 格式不正确", "error");
        }
      }, { variant: "ghost", class: "small" }));
    }
    tools.append(el("span", { class: "muted small" }, "Content-Type 会自动推断"));
    const area = el("textarea", {
      class: "body-textarea code-input",
      spellcheck: "false",
      placeholder: body.lang === "json" ? '{\n  "key": "value"\n}' : "请求体",
      value: body.raw || "",
      onInput: (event) => { body.raw = event.target.value; change(); },
    });
    wrap.append(el("div", { class: "body-raw-head" }, tools), area);
    return wrap;
  }
  if (body.type === "urlencoded") {
    wrap.append(el("div", { class: "body-hint-row" }, "application/x-www-form-urlencoded"));
    wrap.append(kvTable(body.urlEncoded, {
      keyPlaceholder: "字段",
      valuePlaceholder: "值",
      onChange: change,
    }));
    return wrap;
  }
  if (body.type === "formdata") {
    wrap.append(el("div", { class: "body-hint-row" }, "multipart/form-data，可混合文本字段和文件"));
    wrap.append(formDataTable(body.formData, actions, rerender, change));
    return wrap;
  }
  if (body.type === "binary") {
    const pathInput = el("input", { class: "input mono", value: body.file || "", readonly: "readonly", placeholder: "未选择文件" });
    wrap.append(el("div", { class: "binary-body" },
      icon("file", 20),
      pathInput,
      button("选择文件", async () => {
        try {
          const path = await call("PickFile", "选择二进制请求体文件");
          if (path) {
            body.file = path;
            body.fileMode = "";
            pathInput.value = path;
            change();
            rerender();
          }
        } catch (err) {
          toast(err.message || "无法选择文件", "error");
        }
      }, { variant: "ghost" }),
      body.file ? iconButton("close", "清除文件", () => { body.file = ""; pathInput.value = ""; change(); rerender(); }) : null,
    ));
    return wrap;
  }
  if (body.type === "graphql") {
    const query = el("textarea", {
      class: "body-textarea code-input graphql-query",
      spellcheck: "false",
      placeholder: "query {\n  viewer {\n    login\n  }\n}",
      value: body.graphql?.query || "",
      onInput: (event) => {
        body.graphql = body.graphql || { query: "", variables: "" };
        body.graphql.query = event.target.value;
        change();
      },
    });
    const variables = el("textarea", {
      class: "body-textarea code-input graphql-vars",
      spellcheck: "false",
      placeholder: '{\n  "id": 1\n}',
      value: body.graphql?.variables || "",
      onInput: (event) => {
        body.graphql = body.graphql || { query: "", variables: "" };
        body.graphql.variables = event.target.value;
        change();
      },
    });
    wrap.append(el("div", { class: "form-grid graphql-grid" },
      field("Query", query),
      field("Variables (JSON)", variables),
    ));
    return wrap;
  }
  return wrap;
}

function renderSettings(tab, actions) {
  const settings = tab.request.settings || {};
  const wrap = el("div", { class: "panel-inner" });
  wrap.append(panelToolbar("请求设置", "留空则使用全局设置"));
  const update = () => {
    actions.markDirty(tab);
    actions.refreshTabs();
  };
  const tri = (label, keyName, globalText) => {
    const value = settings[keyName] === true ? "true" : settings[keyName] === false ? "false" : "global";
    return field(label, select([
      { value: "global", label: "使用全局（" + globalText + "）" },
      { value: "true", label: "是" },
      { value: "false", label: "否" },
    ], value, (next) => {
      if (next === "global") delete settings[keyName];
      else settings[keyName] = next === "true";
      update();
    }));
  };
  const timeout = input(settings.timeoutMs ? String(settings.timeoutMs) : "", {
    type: "number",
    placeholder: `全局 ${state.settings.timeoutSec} 秒`,
    onInput: (event) => {
      const ms = Number(event.target.value);
      if (ms > 0) settings.timeoutMs = Math.round(ms);
      else delete settings.timeoutMs;
      update();
    },
  });
  wrap.append(el("div", { class: "form-grid two" },
    tri("跟随重定向", "followRedirects", state.settings.followRedirects ? "跟随" : "不跟随"),
    tri("校验 TLS 证书", "verifyTLS", state.settings.verifyTLS ? "校验" : "不校验"),
    field("超时（毫秒）", timeout, "0 或留空使用全局超时"),
    field("Cookie Jar", el("label", { class: "checkbox-row" },
      el("input", {
        type: "checkbox",
        checked: !settings.noCookieJar,
        onChange: (event) => { settings.noCookieJar = !event.target.checked; update(); },
      }),
      el("span", {}, "使用 Cookie Jar 自动收发 Cookie"),
    )),
  ));
  wrap.append(el("div", { class: "form-grid" },
    field("历史记录", el("label", { class: "checkbox-row" },
      el("input", {
        type: "checkbox",
        checked: !settings.noLog,
        onChange: (event) => { settings.noLog = !event.target.checked; update(); },
      }),
      el("span", {}, "发送后记录到历史"),
    )),
    field("描述", textarea(tab.request.description || "", {
      rows: 3,
      placeholder: "给这个请求加一段说明",
      onInput: (event) => { tab.request.description = event.target.value; update(); },
    })),
  ));
  wrap.append(el("p", { class: "muted small pad" },
    `全局：超时 ${state.settings.timeoutSec} 秒 · ${state.settings.followRedirects ? "跟随重定向" : "不跟随重定向"} · ${state.settings.verifyTLS ? "校验 TLS" : "不校验 TLS"}${state.settings.proxyUrl ? " · 代理 " + state.settings.proxyUrl : ""}`));
  return wrap;
}

function panelToolbar(title, hint, actionsNodes = []) {
  return el("div", { class: "panel-toolbar" },
    el("div", { class: "panel-toolbar-title" },
      el("span", {}, title),
      hint ? el("span", { class: "panel-hint" }, hint) : null,
    ),
    el("div", { class: "panel-toolbar-actions" }, actionsNodes),
  );
}

function kvTable(rows, opts = {}) {
  const wrap = el("div", { class: "kv-table-wrap" });
  const table = el("table", { class: "kv-table" });
  const head = el("thead", {}, el("tr", {},
    el("th", { class: "kv-check" }, ""),
    el("th", {}, opts.keyPlaceholder || "Key"),
    el("th", {}, "Value"),
    el("th", { class: "kv-desc" }, "描述"),
    el("th", { class: "kv-actions" }, ""),
  ));
  const tbody = el("tbody");
  table.append(head, tbody);

  function buildRow(holder, isBlank) {
    const tr = el("tr", { class: "kv-row" + (isBlank ? " blank" : "") + (!isBlank && holder.row?.enabled === false ? " disabled" : "") });
    const check = el("input", {
      type: "checkbox",
      checked: isBlank ? true : holder.row?.enabled !== false,
      onChange: (event) => {
        const row = ensure(holder, tr);
        row.enabled = event.target.checked;
        tr.classList.toggle("disabled", !row.enabled);
        opts.onChange?.({ url: true });
      },
    });
    const key = el("input", {
      class: "kv-input mono",
      value: isBlank ? "" : holder.row?.key || "",
      placeholder: isBlank ? (opts.keyPlaceholder || "Key") : "",
      spellcheck: "false",
      onInput: (event) => {
        const row = ensure(holder, tr);
        row.key = event.target.value;
        opts.onChange?.({ url: true });
      },
    });
    const value = el("input", {
      class: "kv-input mono",
      value: isBlank ? "" : holder.row?.value || "",
      placeholder: isBlank ? (opts.valuePlaceholder || "Value") : "",
      spellcheck: "false",
      onInput: (event) => {
        const row = ensure(holder, tr);
        row.value = event.target.value;
        opts.onChange?.({ url: true });
      },
    });
    const description = el("input", {
      class: "kv-input kv-description",
      value: isBlank ? "" : holder.row?.description || "",
      placeholder: isBlank ? "描述（可选）" : "",
      spellcheck: "false",
      onInput: (event) => {
        const row = ensure(holder, tr);
        row.description = event.target.value;
        opts.onChange?.({ url: false });
      },
    });
    const remove = iconButton("close", "删除此行", () => {
      if (holder.row) {
        const index = rows.indexOf(holder.row);
        if (index >= 0) rows.splice(index, 1);
        opts.onCountChange?.();
      }
      tr.remove();
      opts.onChange?.({ url: true });
    });
    remove.classList.add("kv-remove");
    if (isBlank) remove.style.visibility = "hidden";
    tr.append(el("td", { class: "kv-check" }, check), el("td", {}, key), el("td", {}, value), el("td", { class: "kv-desc" }, description), el("td", { class: "kv-actions" }, remove));
    return tr;
  }

  function ensure(holder, tr) {
    if (!holder.row) {
      holder.row = newRow({ enabled: true });
      if (!rows.some((row) => row.id === holder.row.id)) rows.push(holder.row);
      tr.classList.remove("blank");
      tr.classList.remove("disabled");
      const check = tr.querySelector("input[type=checkbox]");
      if (check) check.checked = true;
      const remove = tr.querySelector(".kv-remove");
      if (remove) remove.style.visibility = "";
      opts.onCountChange?.();
      opts.onChange?.({ url: true });
      addBlank();
    }
    return holder.row;
  }

  function addBlank() {
    const holder = { row: null };
    tbody.append(buildRow(holder, true));
  }

  for (const row of rows) {
    const tr = buildRow({ row }, false);
    tbody.append(tr);
  }
  addBlank();
  wrap.append(table);
  return wrap;
}

function formDataTable(rows, actions, rerender, onChange) {
  const wrap = el("div", { class: "kv-table-wrap" });
  const table = el("table", { class: "kv-table formdata-table" });
  table.append(el("thead", {}, el("tr", {},
    el("th", { class: "kv-check" }, ""),
    el("th", { class: "kv-kind" }, "类型"),
    el("th", {}, "Key"),
    el("th", {}, "Value"),
    el("th", { class: "kv-actions" }, ""),
  )));
  const tbody = el("tbody");
  table.append(tbody);

  function buildRow(holder, isBlank) {
    const tr = el("tr", { class: "kv-row" + (isBlank ? " blank" : "") });
    const row = holder.row;
    const check = el("input", {
      type: "checkbox",
      checked: isBlank ? true : row?.enabled !== false,
      onChange: (event) => {
        const r = ensure(holder, tr);
        r.enabled = event.target.checked;
        tr.classList.toggle("disabled", !r.enabled);
        onChange();
      },
    });
    const kind = el("select", {
      class: "kv-select",
      value: isBlank ? "text" : row?.kind || "text",
      onChange: (event) => {
        const r = ensure(holder, tr);
        r.kind = event.target.value;
        rerender();
        onChange();
      },
    }, el("option", { value: "text" }, "文本"), el("option", { value: "file" }, "文件"));
    const key = el("input", {
      class: "kv-input mono",
      value: isBlank ? "" : row?.key || "",
      placeholder: isBlank ? "字段名" : "",
      spellcheck: "false",
      onInput: (event) => {
        const r = ensure(holder, tr);
        r.key = event.target.value;
        onChange();
      },
    });
    let value;
    if (!isBlank && (row?.kind === "file" || row?.kind === "file-text")) {
      const pathInput = el("input", { class: "kv-input mono", value: row.value || "", readonly: "readonly", placeholder: "未选择文件" });
      const choose = iconButton("folder", "选择文件", async () => {
        try {
          const path = await call("PickFile", "选择 form-data 文件");
          if (path) {
            row.value = path;
            pathInput.value = path;
            onChange();
          }
        } catch (err) {
          toast(err.message || "无法选择文件", "error");
        }
      });
      value = el("div", { class: "file-field" }, pathInput, choose);
    } else {
      value = el("input", {
        class: "kv-input mono",
        value: isBlank ? "" : row?.value || "",
        placeholder: isBlank ? "值" : "",
        spellcheck: "false",
        onInput: (event) => {
          const r = ensure(holder, tr);
          r.value = event.target.value;
          onChange();
        },
      });
    }
    const remove = iconButton("close", "删除此行", () => {
      if (holder.row) {
        const index = rows.indexOf(holder.row);
        if (index >= 0) rows.splice(index, 1);
      }
      tr.remove();
      onChange();
    });
    remove.classList.add("kv-remove");
    if (isBlank) remove.style.visibility = "hidden";
    tr.append(
      el("td", { class: "kv-check" }, check),
      el("td", { class: "kv-kind" }, kind),
      el("td", {}, key),
      el("td", {}, value),
      el("td", { class: "kv-actions" }, remove),
    );
    return tr;
  }

  function ensure(holder, tr) {
    if (!holder.row) {
      holder.row = newRow({ enabled: true, kind: "text" });
      rows.push(holder.row);
      tr.classList.remove("blank");
      const check = tr.querySelector("input[type=checkbox]");
      if (check) check.checked = true;
      const remove = tr.querySelector(".kv-remove");
      if (remove) remove.style.visibility = "";
      addBlank();
      onChange();
    }
    return holder.row;
  }
  function addBlank() {
    tbody.append(buildRow({ row: null }, true));
  }
  for (const row of rows) tbody.append(buildRow({ row }, false));
  addBlank();
  wrap.append(table);
  return wrap;
}

function bulkEdit(rows, title, apply) {
  const dialog = modal({
    title,
    subtitle: "每行一个，格式 key: value。以 // 开头的行表示禁用；应用后替换当前表格。",
    width: "560px",
    body: el("textarea", {
      class: "textarea code-input bulk-textarea",
      spellcheck: "false",
      value: rows.map((row) => (row.enabled ? "" : "// ") + row.key + ": " + row.value).join("\n"),
    }),
    actions: [
      { label: "取消" },
      {
        label: "应用",
        variant: "primary",
        onClick: ({ close }) => {
          const text = dialog.body.querySelector("textarea").value;
          const next = [];
          for (const line of text.split("\n")) {
            const trimmed = line.trim();
            if (!trimmed) continue;
            let disabled = false;
            let content = trimmed;
            if (content.startsWith("//")) {
              disabled = true;
              content = content.slice(2).trim();
            }
            let index = content.indexOf(":");
            if (index < 0) index = content.indexOf("=");
            let key = index >= 0 ? content.slice(0, index).trim() : content;
            let value = index >= 0 ? content.slice(index + 1).trim() : "";
            if (!key && !value) continue;
            next.push(newRow({ key, value, enabled: !disabled }));
          }
          apply(next);
          close();
        },
      },
    ],
  });
  return dialog;
}
