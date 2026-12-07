import { call } from "./api.js";
import { statusClass, formatBytes, formatMs, highlightJSON, prettyJSON, prettyXML, el, clear, icon, toast, copyText, modal, field, input, select } from "./dom.js";
import { state as workspace } from "./state.js";

export function renderResponse(root, opts) {
  const { tab, response, error, sending, request, onCancel, refreshEnvironments } = opts;
  clear(root);
  root.className = "response-pane";

  const state = tab || {};

  const header = el("div", { class: "response-header" });
  const title = el("div", { class: "response-title" }, icon("send", 14), el("span", {}, "响应"));
  header.append(title);

  const meta = el("div", { class: "response-meta" });
  if (response) {
    meta.append(...[
      el("span", { class: "status-pill " + statusClass(response.status), title: response.protocol || "" },
        String(response.status), response.statusText ? " " + response.statusText : ""),
      response.protocol ? el("span", { class: "meta-item", title: "协议" }, response.protocol) : null,
      el("span", { class: "meta-item", title: "耗时" }, icon("clock", 12), formatMs(response.durationMs)),
      el("span", { class: "meta-item", title: "大小" }, formatBytes(response.size)),
      response.truncated ? el("span", { class: "meta-warning" }, "已截断") : null,
      response.redirects?.length ? el("span", { class: "meta-item", title: response.redirects.join("\n") }, icon("refresh", 12), response.redirects.length + " 次重定向") : null,
    ].filter(Boolean));
  } else if (sending) {
    meta.append(el("span", { class: "meta-item sending-meta" }, el("span", { class: "spinner tiny" }), "请求中"));
  } else if (error) {
    meta.append(el("span", { class: "status-pill status-server" }, "错误"));
  } else {
    meta.append(el("span", { class: "meta-item muted" }, "尚未发送"));
  }
  header.append(meta);

  const actions = el("div", { class: "response-actions" });
  if (sending) {
    actions.append(el("button", { class: "button danger", onClick: onCancel }, icon("stop", 14), el("span", {}, "取消")));
  }
  if (response?.body && !sending && !response.truncated && refreshEnvironments &&
      (response.contentType?.toLowerCase().includes("json") || /^[\s]*[{[]/.test(response.body))) {
    actions.append(el("button", {
      class: "icon-button", title: "从 JSON 保存环境变量", onClick: () => extractVariable(response, refreshEnvironments),
    }, icon("environment", 15)));
  }
  if (response && !response.savedTo && (!response.isBinary || response.bodyBase64)) {
    actions.append(el("button", {
      class: "icon-button", title: "复制响应体", onClick: async () => {
        const ok = await copyText(response.isBinary ? response.bodyBase64 : response.body);
        toast(ok ? "响应体已复制" : "复制失败", ok ? "success" : "error");
      },
    }, icon("copy", 15)));
    actions.append(el("button", {
      class: "icon-button", title: "保存响应体", onClick: () => saveResponse(response),
    }, icon("download", 15)));
  }
  header.append(actions);
  root.append(header);

  if (sending && response) root.append(el("div", { class: "response-warning" }, "正在接收事件流"));
  if (response?.warnings?.length) {
    root.append(el("div", { class: "response-warning" }, icon("warning", 14),
      el("div", {}, response.warnings.map((warning) => el("div", {}, warning)))));
  }
  if (response?.redirects?.length) {
    root.append(el("div", { class: "redirect-chain" }, icon("refresh", 13),
      el("span", { class: "redirect-label" }, "重定向："),
      el("span", { class: "redirect-urls" }, [...response.redirects, response.url].join(" → "))));
  }

  if (sending && !response) {
    const started = Date.now();
    const body = el("div", { class: "response-state" },
      el("div", { class: "spinner" }),
      el("p", { class: "response-state-title" }, "正在发送请求"),
      el("p", { class: "response-state-detail elapsed" }, "0.0 s"),
      el("button", { class: "button", onClick: onCancel }, icon("stop", 14), el("span", {}, "取消请求")),
    );
    const timer = setInterval(() => {
      if (!body.isConnected) {
        clearInterval(timer);
        return;
      }
      const elapsed = body.querySelector(".elapsed");
      if (elapsed) elapsed.textContent = ((Date.now() - started) / 1000).toFixed(1) + " s";
    }, 100);
    root.append(body);
    return;
  }

  if (error) {
    root.append(el("div", { class: "response-state error-state" },
      el("div", { class: "state-icon error" }, icon("warning", 28)),
      el("p", { class: "response-state-title" }, "请求失败"),
      el("pre", { class: "error-message" }, error),
      request?.url ? el("p", { class: "response-state-detail" }, request.method + " " + request.url) : null,
      el("div", { class: "error-hints" },
        el("div", {}, "检查 URL、网络连接和目标服务是否可用。"),
        el("div", {}, "TLS 证书问题可在请求「设置」中关闭校验。"),
        el("div", {}, "超时可在「设置」中调整。"),
      ),
    ));
    return;
  }

  if (!response) {
    root.append(el("div", { class: "response-state empty-state" },
      el("div", { class: "state-icon" }, icon("send", 30)),
      el("p", { class: "response-state-title" }, "发送请求以查看响应"),
      el("p", { class: "response-state-detail" }, "⌘/Ctrl + Enter 发送当前请求"),
    ));
    return;
  }

  const tabs = el("div", { class: "response-tabs" });
  const tabBody = responseTabButton("body", "响应体", null, state, root, opts);
  const tabHeaders = responseTabButton("headers", "响应头", response.headers?.length, state, root, opts);
  const tabCookies = responseTabButton("cookies", "Cookies", response.cookies?.length, state, root, opts);
  tabs.append(tabBody, tabHeaders, tabCookies);
  root.append(tabs);

  const content = el("div", { class: "response-content" });
  root.append(content);
  if (state.responseTab === "headers") renderHeaders(content, response);
  else if (state.responseTab === "cookies") renderCookies(content, response, request, root, opts);
  else renderBody(content, response, state, root, opts);
}

function extractVariable(response, refreshEnvironments) {
  if (!workspace.environments.length) {
    toast("请先创建环境", "error");
    return;
  }
  const options = workspace.environments.map((env) => ({ value: env.id, label: env.name }));
  const environment = select(options, workspace.activeEnvironment || options[0].value, () => {});
  const pointer = input("", { placeholder: "/data/access_token" });
  const key = input("", { placeholder: "access_token" });
  const error = el("p", { class: "field-error", role: "status" });
  modal({
    title: "从 JSON 保存环境变量",
    body: el("div", { class: "form" },
      field("环境", environment),
      field("JSON 指针", pointer, "留空使用完整响应，/items/0 表示数组的第一项"),
      field("变量名", key), error),
    actions: [{ label: "取消" }, {
      label: "保存变量", variant: "primary", onClick: async ({ event, close }) => {
        const button = event.currentTarget;
        button.disabled = true;
        try {
          await call("ExtractResponseVariable", response.body, pointer.value, environment.value, key.value);
          await refreshEnvironments();
          toast("环境变量已保存", "success");
          close();
        } catch (err) {
          error.textContent = err.message || "无法保存变量";
        } finally {
          button.disabled = false;
        }
      },
    }],
  });
}

function responseTabButton(id, label, count, state, root, opts) {
  return el("button", {
    class: "response-tab" + ((state.responseTab || "body") === id ? " active" : ""),
    onClick: () => {
      state.responseTab = id;
      renderResponse(root, opts);
    },
  }, label, count ? el("span", { class: "tab-count" }, String(count)) : null);
}

function renderBody(content, response, state, root, opts) {
  if (response.savedTo) {
    content.append(el("p", { class: "muted pad wrap" }, "已保存到 " + response.savedTo));
    return;
  }
  const body = response.isBinary ? "" : response.body || "";
  const contentType = (response.contentType || "").toLowerCase();
  const isJSON = !response.isBinary && (contentType.includes("json") || looksJSON(body));
  const isHTML = !response.isBinary && (contentType.includes("html") || /^\s*<!doctype html/i.test(body));
  const isXML = !response.isBinary && !isHTML && (contentType.includes("xml") || (!isJSON && /^\s*<[A-Za-z]/.test(body)));
  const isImage = contentType.startsWith("image/") && (!response.isBinary || !!response.bodyBase64);

  const toolbar = el("div", { class: "body-toolbar" });
  const views = el("div", { class: "segmented" });
  const available = [["pretty", "Pretty"], ["raw", "Raw"]];
  if (isHTML || isImage || contentType.includes("xml")) available.push(["preview", "Preview"]);
  let view = state.responseView || "pretty";
  if (!available.some(([id]) => id === view)) {
    view = "pretty";
    state.responseView = view;
  }
  for (const [id, label] of available) {
    views.append(el("button", {
      class: "segment" + (view === id ? " active" : ""),
      onClick: () => {
        state.responseView = id;
        renderResponse(root, opts);
      },
    }, label));
  }
  toolbar.append(views);
  toolbar.append(el("span", { class: "body-hint" },
    response.truncated ? "当前正文为截断后的快照" : contentType ? contentType.split(";")[0] : "text"));
  content.append(toolbar);

  if (view === "preview") {
    content.append(renderPreview(response, isImage, isHTML));
    return;
  }
  if (response.isBinary) {
    content.append(el("div", { class: "binary-state" },
      icon("file", 30),
      el("p", {}, "二进制响应"),
      el("p", { class: "muted" }, formatBytes(response.size) + " · " + (response.contentType || "application/octet-stream")),
      el("p", { class: "muted" }, response.bodyBase64 ? (isImage ? "可切换到 Preview 查看图片，或点击右上角保存。" : "点击右上角保存二进制响应。") : "历史记录未保留二进制正文，请重新发送请求。"),
    ));
    return;
  }
  if (view === "pretty") {
    if (isJSON) {
      const pretty = body.length > (3 << 20) ? body : prettyJSON(body);
      const pre = el("pre", { class: "response-code json" });
      if (pretty.length > 3 << 20) pre.textContent = pretty;
      else pre.innerHTML = highlightJSON(pretty);
      content.append(pre);
      return;
    }
    if (isXML && body.length < (3 << 20)) {
      content.append(el("pre", { class: "response-code xml" }, prettyXML(body)));
      return;
    }
    if (body.length > 3 << 20) {
      content.append(el("div", { class: "body-hint big-file" }, "文本较大，已按原始内容显示。"));
    }
  }
  content.append(el("pre", { class: "response-code" }, body || "(空响应体)"));
}

function renderHeaders(content, response) {
  const headers = response.headers || [];
  if (headers.length === 0) {
    content.append(el("div", { class: "response-state small" }, icon("info", 22), el("p", {}, "没有响应头")));
    return;
  }
  const table = el("table", { class: "data-table headers-table" },
    el("thead", {}, el("tr", {}, el("th", {}, "名称"), el("th", {}, "值"))),
  );
  const tbody = el("tbody");
  for (const header of headers) {
    for (const value of header.values) {
      tbody.append(el("tr", {},
        el("td", { class: "mono" }, header.name),
        el("td", { class: "mono wrap" }, value),
      ));
    }
  }
  table.append(tbody);
  content.append(table);
}

function renderCookies(content, response, request, root, opts) {
  const responseCookies = response.cookies || [];
  content.append(el("h3", { class: "section-title" }, "响应 Set-Cookie", el("span", { class: "tab-count" }, String(responseCookies.length))));
  if (responseCookies.length) {
    const table = el("table", { class: "data-table" },
      el("thead", {}, el("tr", {}, ...[
        "名称", "值", "域", "路径", "过期", "安全", "HttpOnly", "SameSite",
      ].map((h) => el("th", {}, h)))),
    );
    const tbody = el("tbody");
    for (const cookie of responseCookies) {
      tbody.append(el("tr", {},
        el("td", { class: "mono" }, cookie.name),
        el("td", { class: "mono wrap" }, cookie.value),
        el("td", { class: "mono" }, cookie.domain || ""),
        el("td", { class: "mono" }, cookie.path || ""),
        el("td", { class: "mono" }, cookie.expires || ""),
        el("td", {}, cookie.secure ? "是" : ""),
        el("td", {}, cookie.httpOnly ? "是" : ""),
        el("td", {}, cookie.sameSite || ""),
      ));
    }
    table.append(tbody);
    content.append(table);
  } else {
    content.append(el("p", { class: "muted pad" }, "此响应没有 Set-Cookie。"));
  }

  const jarTitle = el("h3", { class: "section-title" }, "Cookie Jar（当前 URL）");
  const jarBox = el("div", { class: "cookie-jar" }, el("p", { class: "muted" }, "加载中…"));
  content.append(jarTitle, jarBox);
  const url = response.url || request?.url;
  call("ListCookies", url).then((cookies) => {
    if (!jarBox.isConnected) return;
    clear(jarBox);
    if (!cookies.length) {
      jarBox.append(el("p", { class: "muted" }, "Cookie Jar 中当前 URL 没有 Cookie。"));
      return;
    }
    const table = el("table", { class: "data-table" },
      el("thead", {}, el("tr", {}, ...[ "名称", "值", "域", "路径", "HttpOnly" ].map((h) => el("th", {}, h)))),
    );
    const tbody = el("tbody");
    for (const cookie of cookies) {
      tbody.append(el("tr", {},
        el("td", { class: "mono" }, cookie.name),
        el("td", { class: "mono wrap" }, cookie.value),
        el("td", { class: "mono" }, cookie.domain || ""),
        el("td", { class: "mono" }, cookie.path || ""),
        el("td", {}, cookie.httpOnly ? "是" : ""),
      ));
    }
    table.append(tbody);
    jarBox.append(table);
  }).catch(() => {
    if (jarBox.isConnected) jarBox.textContent = "Cookie Jar 不可用";
  });
  content.append(el("div", { class: "cookie-actions" },
    el("button", {
      class: "button ghost small",
      onClick: async () => {
        try {
          await call("ClearCookies");
          toast("Cookie Jar 已清空", "success");
          renderResponse(root, opts);
        } catch (err) {
          toast(err.message || "清空失败", "error");
        }
      },
    }, icon("trash", 13), el("span", {}, "清空 Cookie Jar")),
  ));
}

function renderPreview(response, isImage, isHTML) {
  const wrap = el("div", { class: "preview-wrap" });
  const type = (response.contentType || "").toLowerCase();
  if (isImage) {
    if (type.includes("svg") && !response.isBinary) {
      const data = "data:image/svg+xml;charset=utf-8," + encodeURIComponent(response.body);
      wrap.append(el("img", { class: "preview-image", src: data, alt: "响应图片" }));
      return wrap;
    }
    if (response.bodyBase64) {
      const mediaType = (type.split(";")[0] || "application/octet-stream").trim();
      wrap.append(el("img", { class: "preview-image", src: `data:${mediaType};base64,${response.bodyBase64}`, alt: "响应图片" }));
      return wrap;
    }
  }
  if (isHTML) {
    const blob = new Blob([response.body], { type: "text/html;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    const frame = el("iframe", { class: "preview-frame", sandbox: "", src: url });
    frame.addEventListener("load", () => URL.revokeObjectURL(url), { once: true });
    wrap.append(frame);
    return wrap;
  }
  if (type.includes("xml") || type.includes("svg")) {
    wrap.append(el("pre", { class: "response-code xml" }, prettyXML(response.body || "")));
    return wrap;
  }
  wrap.append(el("div", { class: "response-state small" }, icon("info", 22), el("p", {}, "该响应没有可预览的格式")));
  return wrap;
}

function looksJSON(body) {
  const trimmed = body.trim();
  return (trimmed.startsWith("{") && trimmed.endsWith("}")) || (trimmed.startsWith("[") && trimmed.endsWith("]"));
}

async function saveResponse(response) {
  const name = defaultFileName(response);
  try {
    if (response.isBinary && response.bodyBase64) {
      const path = await call("SaveBytesFile", name, response.bodyBase64);
      if (path) toast("已保存到 " + path, "success");
    } else if (!response.isBinary) {
      const path = await call("SaveTextFile", name, response.body);
      if (path) toast("已保存到 " + path, "success");
    }
  } catch (err) {
    toast(err.message || "保存失败", "error");
  }
}

function defaultFileName(response) {
  let name = "response";
  try {
    const url = new URL(response.url);
    name = decodeURIComponent(url.pathname.split("/").filter(Boolean).pop() || "response");
    if (name.includes(".")) return name;
  } catch {
    // A URL with variables is not a URL object; use the fallback name.
  }
  const type = (response.contentType || "").toLowerCase();
  if (type.includes("json")) return name + ".json";
  if (type.includes("html")) return name + ".html";
  if (type.includes("xml")) return name + ".xml";
  if (type.startsWith("image/png")) return name + ".png";
  if (type.startsWith("image/jpeg")) return name + ".jpg";
  if (type.startsWith("image/gif")) return name + ".gif";
  if (type.startsWith("image/webp")) return name + ".webp";
  if (type.startsWith("image/svg")) return name + ".svg";
  return name + ".txt";
}
