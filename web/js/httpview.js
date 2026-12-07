import { state } from "./state.js";
import { el, clear, icon, iconButton, button, methodClass, statusClass, formatMs, openMenu } from "./dom.js";
import { createHTTPEditor } from "./editor.js";
import { renderResponse } from "./response.js";

export function renderHTTPView(root, tab, actions) {
  clear(root);
  root.className = "http-view";
  const toolbar = el("div", { class: "http-toolbar" });
  const identity = el("div", { class: "http-identity" },
    icon("httpfile", 17),
    el("div", { class: "http-file-name" }, tab.http.name || "未命名.http"),
    el("span", { class: "dirty-dot" + (tab.dirty ? " show" : "") }),
    tab.http.path ? el("span", { class: "http-file-path", title: tab.http.path }, tab.http.path) : el("span", { class: "http-file-path" }, "未保存"),
  );
  const actionsBox = el("div", { class: "http-actions" });
  const saveBtn = button("保存", () => actions.saveHTTP(tab), { icon: "save", variant: "ghost", iconSize: 14 });
  const runBtn = button(tab.running ? "停止" : "运行全部", () => {
    if (tab.running) actions.stopHTTP(tab);
    else actions.runHTTPAll(tab);
  }, { icon: tab.running ? "stop" : "play", variant: "primary", iconSize: 14 });
  actionsBox.append(
    saveBtn,
    iconButton("save", "另存为", () => actions.saveHTTPAs(tab)),
    runBtn,
    iconButton("import", "导入到集合", () => actions.importHTTPToCollection(tab)),
    iconButton("more", "更多", (event) => {
      const rect = event.currentTarget.getBoundingClientRect();
      openMenu(rect.left, rect.bottom + 4, [
        { label: "打开其他 .http 文件", icon: "folder", action: actions.openHTTPDialog },
        { label: "从磁盘重新加载", icon: "refresh", action: () => actions.reloadHTTP(tab) },
        { label: "另存为", icon: "save", action: () => actions.saveHTTPAs(tab) },
        { separator: true },
        { label: "清空运行结果", icon: "trash", action: () => { tab.results = []; tab.activeResult = -1; refreshAll(); } },
        { label: "关闭标签页", icon: "close", action: () => actions.closeTab(tab) },
      ]);
    }),
  );
  toolbar.append(identity, actionsBox);

  const status = el("div", { class: "http-status" });
  const chipBar = el("div", { class: "http-chips" });
  const editorHolder = el("div", { class: "http-editor-holder" });
  const splitter = el("div", { class: "splitter-horizontal" });
  const resultsPane = el("div", { class: "http-results" });
  const resultsTable = el("div", { class: "http-results-inner" });

  const editor = createHTTPEditor({
    value: tab.http.content,
    onChange: (value) => {
      tab.http.content = value;
      actions.markDirty(tab);
      actions.scheduleHTTPParse(tab);
    },
    onCursor: () => {},
  });
  tab._httpEditor = editor;
  editorHolder.append(editor.root);
  resultsPane.style.height = (state.ui.httpResultsHeight || 300) + "px";
  resultsPane.append(resultsTable);

  function refreshStatus() {
    clear(status);
    const parsed = tab.http.parsed;
    const requests = parsed?.requests || [];
    const vars = Object.keys(parsed?.fileVars || {}).length;
    status.append(...[
      el("span", { class: "http-status-item" }, icon("play", 12), `${requests.length} 个请求`),
      el("span", { class: "http-status-item" }, icon("key", 12), `${vars} 个文件变量`),
      parsed?.errors?.length
        ? el("button", { class: "http-status-item error", onClick: showErrors }, icon("warning", 12), `${parsed.errors.length} 个问题`)
        : el("span", { class: "http-status-item ok" }, icon("check", 12), "解析正常"),
      requests.some((request) => request.hasScript)
        ? el("span", { class: "http-status-item muted", title: "PostGo 不会执行响应处理脚本" }, icon("info", 12), "含响应脚本（未执行）")
        : null,
    ].filter(Boolean));
  }

  function showErrors() {
    const errors = tab.http.parsed?.errors || [];
    if (!errors.length) return;
    openMenu(window.innerWidth / 2 - 200, 120, errors.map((error) => ({ label: error, disabled: true })));
  }

  function refreshChips() {
    clear(chipBar);
    const requests = tab.http.parsed?.requests || [];
    if (!requests.length) {
      chipBar.append(el("div", { class: "http-chip-empty" }, "文件中还没有可识别的请求"));
      return;
    }
    for (const request of requests) {
      const chip = el("div", { class: "http-chip" + (request.error ? " error" : ""), title: request.error || request.url },
        el("span", { class: "http-chip-index" }, String(request.index + 1)),
        el("span", { class: "method-tag " + methodClass(request.method) }, request.method),
        el("span", { class: "http-chip-name" }, request.name || request.url),
        request.error ? icon("warning", 12) : null,
        el("button", {
          class: "http-chip-run",
          title: "运行此请求",
          onClick: (event) => {
            event.stopPropagation();
            actions.runHTTPRequest(tab, request.index);
          },
        }, icon("play", 12)),
      );
      chip.addEventListener("click", () => {
        editor.scrollToLine(request.startLine || 1);
      });
      chipBar.append(chip);
    }
  }

  function refreshResults() {
    clear(resultsTable);
    if (tab.running) {
      resultsTable.append(el("div", { class: "http-running" }, el("span", { class: "spinner tiny" }), "正在顺序运行请求…",
        el("button", { class: "button danger small", onClick: () => actions.stopHTTP(tab) }, icon("stop", 12), el("span", {}, "停止"))));
    }
    if (!tab.results.length && !tab.running) {
      resultsTable.append(el("div", { class: "response-state empty-state compact" },
        el("div", { class: "state-icon" }, icon("play", 26)),
        el("p", { class: "response-state-title" }, "运行请求以查看结果"),
        el("p", { class: "response-state-detail" }, "点击请求左侧的 ▶，或点「运行全部」"),
      ));
      return;
    }
    const resultBar = el("div", { class: "http-result-chips" });
    tab.results.forEach((result, index) => {
      resultBar.append(el("button", {
        class: "http-result-chip" + (index === tab.activeResult ? " active" : ""),
        onClick: () => {
          tab.activeResult = index;
          refreshResults();
        },
      },
        el("span", { class: "method-tag " + methodClass(result.method) }, result.method),
        el("span", { class: "http-result-name" }, result.name),
        result.error
          ? el("span", { class: "status-mini error" }, "失败")
          : result.response
            ? el("span", { class: "status-mini " + statusClass(result.response.status) }, String(result.response.status))
            : null,
        result.response ? el("span", { class: "http-result-time" }, formatMs(result.response.durationMs)) : null,
      ));
    });
    resultsTable.append(resultBar);

    const active = tab.results[tab.activeResult] || tab.results[tab.results.length - 1];
    if (!active) return;
    const responseBox = el("div", { class: "http-response-box" });
    resultsTable.append(responseBox);
    renderResponse(responseBox, {
      tab: active,
      response: active.response,
      error: active.error,
      sending: !!active.streamId,
      request: active.request,
      refreshEnvironments: actions.refreshEnvironments,
      onCancel: () => actions.stopHTTP(tab),
    });
  }

  function refreshAll() {
    refreshStatus();
    refreshChips();
    refreshResults();
    identity.querySelector(".dirty-dot")?.classList.toggle("show", !!tab.dirty);
    saveBtn.classList.toggle("primary", !!tab.dirty);
    runBtn.innerHTML = "";
    runBtn.append(icon(tab.running ? "stop" : "play", 14), el("span", {}, tab.running ? "停止" : "运行全部"));
    runBtn.classList.toggle("danger", !!tab.running);
    runBtn.classList.toggle("primary", !tab.running);
  }

  tab.refreshHTTP = refreshAll;
  tab.refreshDirty = () => {
    identity.querySelector(".dirty-dot")?.classList.toggle("show", !!tab.dirty);
    saveBtn.classList.toggle("primary", !!tab.dirty);
  };

  splitter.addEventListener("pointerdown", (event) => {
    event.preventDefault();
    const startY = event.clientY;
    const startHeight = resultsPane.getBoundingClientRect().height;
    const rootRect = root.getBoundingClientRect();
    const onMove = (moveEvent) => {
      const height = Math.max(120, Math.min(startHeight - (moveEvent.clientY - startY), rootRect.height - 200));
      resultsPane.style.height = height + "px";
    };
    const onUp = () => {
      document.removeEventListener("pointermove", onMove);
      document.removeEventListener("pointerup", onUp);
      state.ui.httpResultsHeight = Math.round(resultsPane.getBoundingClientRect().height);
      actions.saveSession();
    };
    document.addEventListener("pointermove", onMove);
    document.addEventListener("pointerup", onUp);
  });

  root.append(toolbar, status, chipBar, editorHolder, splitter, resultsPane);
  refreshAll();
}
