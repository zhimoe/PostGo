import { call, callWith, on } from "./js/api.js";
import {
  state, makeRequestTab, makeHTTPTab, newRequest, normalizeRequest, clone,
  activeTab, findCollection, findItem, tabForItem, tabForHTTP,
  requestFromHistory, saveTargetFor, parentOf,
} from "./js/state.js";
import {
  el, clear, icon, iconButton, button, openMenu, closeMenu, confirmDialog,
  promptDialog, toast, fileBaseName, requestDisplayName, methodClass, uid,
  debounce, modal,
} from "./js/dom.js";
import { renderSidebar, updateHistorySidebar } from "./js/sidebar.js";
import { renderRequestView, syncParams } from "./js/requestview.js";
import { renderHTTPView } from "./js/httpview.js";
import {
  openSettings, openEnvironmentEditor, openGlobals, openCollectionEditor,
  chooseTarget, openCurlImport, openCurlExport, openAPIImport, openHelp,
} from "./js/dialogs.js";
import { applyTheme, applyCodeFont } from "./js/theme.js";
import { captureSession, sessionDelta } from "./js/session.js";
import { openCollectionRunner } from "./js/runner.js";
import { openSocket } from "./js/socket.js";
import { openGRPC } from "./js/grpc.js";

const app = document.getElementById("app");
let titlebarEl;
let sidebarEl;
let resizerEl;
let tabbarEl;
let contentEl;
let statusbarEl;
let mainEl;

const saveSession = debounce(saveSessionNow, 450);
let sessionWrite = Promise.resolve(true);
let sessionWarning = false;
let latestSession;
let acknowledgedSession;
let closing = false;
let restoringBackup = false;

function saveSessionNow() {
  if (!state.ready || restoringBackup) return sessionWrite;
  const captured = captureSession(state, latestSession);
  latestSession = captured;
  sessionWrite = sessionWrite.then(async () => {
    try {
      const delta = sessionDelta(captured, acknowledgedSession);
      if (delta) await call("UpdateSession", delta);
      acknowledgedSession = captured;
      if (sessionWarning) {
        sessionWarning = false;
        renderStatusbar();
      }
      return true;
    } catch (err) {
      if (!sessionWarning) toast("无法保存会话：" + (err.message || err), "error");
      sessionWarning = true;
      renderStatusbar();
      return false;
    }
  });
  return sessionWrite;
}

const actions = {
  saveSession,
  workspaceBackup,
  openMenu,
  refreshTabs: renderTabs,
  rerenderSidebar: renderSidebarView,
  refreshTitlebar: renderTitlebar,
  markDirty(tab) {
    tab.dirty = true;
    tab.editVersion = (tab.editVersion || 0) + 1;
    tab.refreshDirty?.();
    renderTabs();
    renderStatusbar();
    saveSession();
  },
  newCollection,
  newRequest: newRequestTab,
  newFolder,
  editCollection: (collection) => openCollectionEditor(collection, actions),
  runCollection(collectionID, folder) {
    const collection = findCollection(collectionID);
    if (collection) openCollectionRunner(collection, folder?.id, state.activeEnvironment, sendWithApproval, refreshHistory);
  },
  deleteCollection,
  exportPostman,
  exportOpenAPI,
  exportHTTP,
  exportRequestHTTP,
  renameItem,
  duplicateItem,
  deleteItem,
  copyCurl,
  importCurl: (text, tab) => openCurlImport(text || "", tab && tab.kind === "request" ? tab : null, actions),
  importPostman: () => openAPIImport(actions),
  importOpenAPI: () => openAPIImport(actions, "openapi"),
  importHAR: () => openAPIImport(actions, "har"),
  importInsomnia: () => openAPIImport(actions, "insomnia"),
  openHTTPDialog,
  newHTTP,
  openHTTP,
  removeRecent,
  newEnvironment: () => openEnvironmentEditor(null, actions),
  editEnvironment: (env) => openEnvironmentEditor(env, actions),
  editGlobals: () => openGlobals(actions),
  setActiveEnvironment,
  deleteEnvironment,
  clearHistory,
  confirmClearHistory: () => confirmDialog({
    title: "清空历史",
    message: "确定清空全部请求历史吗？此操作不可撤销。",
    confirmText: "清空",
    danger: true,
  }),
  deleteHistory,
  openHistory,
  refreshHistory,
  loadMoreHistory: () => refreshHistory(true),
  searchHistory: debounce(() => refreshHistory(), 220),
  copyHistoryCurl,
  moveItem,
  saveRequest,
  saveRequestAs,
  duplicateTab,
  closeTab,
  deleteRequest,
  sendRequest,
  cancelRequest,
  saveHTTP,
  saveHTTPAs,
  runHTTPAll,
  runHTTPRequest,
  stopHTTP,
  importHTTPToCollection,
  reloadHTTP,
  scheduleHTTPParse,
  replaceWithCurl,
  openCurlRequest,
  refreshCollections,
  refreshEnvironments,
  afterImport,
  openRequest,
};

async function workspaceBackup(restore, password) {
  if (!restore) {
    if (!await saveSessionNow()) throw new Error("会话保存失败，无法将当前草稿纳入备份");
    return call("ExportWorkspaceBackup", password);
  }
  if (restoringBackup || closing || state.tabs.some((tab) => tab.sending || tab.running)) {
    throw new Error("请等待当前操作结束后再恢复备份");
  }
  restoringBackup = true;
  try {
    await sessionWrite;
    const restored = await call("RestoreWorkspaceBackup", password);
    if (restored) {
      state.ready = false;
      location.reload();
    }
    return restored;
  } finally {
    restoringBackup = false;
    if (state.ready) saveSession();
  }
}

async function boot() {
  try {
    const boot = await call("Bootstrap");
    state.boot = boot;
    state.version = boot.version || "";
    state.platform = boot.platform || "darwin";
    state.dataDir = boot.dataDir || "";
    const ws = boot.workspace || {};
    state.collections = ws.collections || [];
    state.environments = ws.environments || [];
    state.activeEnvironment = ws.activeEnvironment || "";
    state.globals = ws.globals || [];

    state.recentHTTP = ws.recentHttp || [];
    state.settings = ws.settings || state.settings;
    for (const collection of state.collections) {
      if (state.ui.expanded[collection.id] === undefined) state.ui.expanded[collection.id] = true;
    }
    applyTheme(state.settings.theme || "system");
    applyCodeFont(state.settings.codeFont);
    await restoreSession();
    mount();
    state.ready = true;
    renderAll();
    installShortcuts();
    installErrorLogging();
    on("sessionClosing", finishWindowClose);
    on("responseStream", receiveStream);
    await call("SessionReady");
    refreshHistory();
    on("openHTTPFile", (path) => openHTTP(path));
    try {
      const pending = await call("TakePendingFiles");
      for (const path of pending || []) await openHTTP(path);
    } catch {
      // No files were queued.
    }
  } catch (err) {
    showFatal(err);
  }
}

async function finishWindowClose() {
  if (closing || restoringBackup) return;
  closing = true;
  try {
    const saved = await saveSession.flush();
    if (!saved && !(await confirmDialog({
      title: "会话保存失败",
      message: "退出后可能无法恢复当前草稿。仍要退出吗？",
      confirmText: "退出",
      danger: true,
    }))) return;
    await call("SessionCloseReady");
  } catch (err) {
    toast(err?.message || "关闭窗口失败", "error");
  } finally {
    closing = false;
  }
}

async function restoreSession() {
  let raw = "";
  try {
    raw = await call("LoadSession");
  } catch (err) {
    toast(err?.message || "会话恢复失败", "error");
    return;
  }
  if (!raw) return;
  let data;
  try {
    data = JSON.parse(raw);
  } catch {
    toast("无法读取已保存的会话", "error");
    return;
  }
  if (!data || !Array.isArray(data.tabs)) return;
  if (data.ui) {
    state.ui.section = ["collections", "history", "environments", "httpfiles"].includes(data.ui.section) ? data.ui.section : "collections";
    state.ui.sidebarWidth = clampNumber(data.ui.sidebarWidth, 220, 520, 300);
    state.ui.responseHeight = clampNumber(data.ui.responseHeight, 140, 1200, 300);
    state.ui.httpResultsHeight = clampNumber(data.ui.httpResultsHeight, 120, 1200, 300);
    if (data.ui.expanded && typeof data.ui.expanded === "object") state.ui.expanded = data.ui.expanded;
  }
  for (const saved of data.tabs) {
    if (!saved || !saved.id) continue;
    if (saved.kind === "request" && saved.request) {
      const collection = saved.collectionID ? findCollection(saved.collectionID) : null;
      const item = collection && saved.itemID ? findItem(collection.items, saved.itemID) : null;
      const tab = makeRequestTab(!saved.dirty && item?.request ? item.request : saved.request, {
        collectionID: item ? saved.collectionID : "",
        itemID: item ? saved.itemID : "",
        origin: saved.origin || (item ? "collection" : "draft"),
        dirty: !!saved.dirty,
      });
      tab.id = saved.id;
      tab.historyContext = saved.historyContext;
      tab.title = !saved.dirty && item?.request ? item.name : saved.title || tab.request.name || "请求";
      state.tabs.push(tab);
    } else if (saved.kind === "http" && saved.http) {
      let parsed = null;
      let diskRevision = saved.http.diskRevision || "";
      let dirty = !!saved.dirty;
      try {
        if (saved.http.path && (!dirty || !diskRevision)) {
          const disk = await call("ReadHTTPFile", saved.http.path);
          if (!dirty) parsed = disk;
          else if (disk.content === saved.http.content) diskRevision = disk.diskRevision;
          else diskRevision = "unknown";
        }
      } catch {
        dirty = true;
        diskRevision ||= "unknown";
        toast("磁盘文件无法读取，已恢复会话中的副本", "error");
      }
      if (!parsed) {
        try {
          parsed = await call("ParseHTTPText", saved.http.content || "", saved.http.path || "");
        } catch (err) {
          toast(err?.message || "无法解析恢复的 HTTP 文件", "error");
        }
      }
      const tab = makeHTTPTab({
        path: saved.http.path || "",
        name: saved.http.name || "未命名.http",
        content: saved.http.content || "",
        variables: [],
        fileVars: {},
        requests: [],
        errors: [],
        ...(parsed || {}),
        diskRevision: parsed?.diskRevision || diskRevision,
      }, { dirty });
      tab.id = saved.id;
      tab.title = saved.title || tab.http.name;
      state.tabs.push(tab);
    }
  }
  if (state.tabs.some((tab) => tab.id === data.activeTabId)) state.activeTabId = data.activeTabId;
  else if (state.tabs.length) state.activeTabId = state.tabs[0].id;
}

function clampNumber(value, min, max, fallback) {
  const number = Number(value);
  if (!Number.isFinite(number)) return fallback;
  return Math.min(max, Math.max(min, Math.round(number)));
}

function mount() {
  app.className = "app";
  app.dataset.platform = state.platform;
  titlebarEl = el("header", { class: "titlebar" });
  sidebarEl = el("aside", { class: "sidebar" });
  sidebarEl.style.width = state.ui.sidebarWidth + "px";
  resizerEl = el("div", { class: "sidebar-resizer" });
  tabbarEl = el("div", { class: "tabbar" });
  contentEl = el("div", { class: "tab-content" });
  mainEl = el("main", { class: "main" }, tabbarEl, contentEl);
  statusbarEl = el("footer", { class: "statusbar" });
  const workspace = el("div", { class: "workspace" }, sidebarEl, resizerEl, mainEl);
  app.append(titlebarEl, workspace, statusbarEl);
  setupSidebarResizer();
}

function renderAll() {
  renderTitlebar();
  renderSidebarView();
  renderTabs();
  renderMain();
  renderStatusbar();
}

function renderTitlebar() {
  clear(titlebarEl);
  const brand = el("div", { class: "titlebar-brand" },
    el("img", { class: "brand-icon", src: "/icons/postgo.png", alt: "", draggable: "false" }),
    el("span", { class: "brand-name" }, "PostGo"),
  );
  const spacer = el("div", { class: "titlebar-spacer" });
  const envName = currentEnvironment()?.name || "无环境";
  const envButton = el("button", {
    class: "titlebar-button env-button",
    title: "切换环境",
    onClick: (event) => openEnvironmentMenu(event.currentTarget),
  }, icon("environment", 14), el("span", {}, envName));
  const importButton = el("button", {
    class: "titlebar-button",
    title: "导入",
    onClick: (event) => openImportMenu(event.currentTarget),
  }, icon("import", 15), el("span", {}, "导入"));
  const theme = state.settings.theme || "system";
  const protocols = iconButton("code", "协议工具", (event) => {
    const bounds = event.currentTarget.getBoundingClientRect();
    openMenu(bounds.left, bounds.bottom + 4, [
      { label: "WebSocket", icon: "code", action: openSocket },
      { label: "gRPC", icon: "code", action: openGRPC },
    ]);
  });
  const themeButton = iconButton(theme === "dark" ? "moon" : theme === "light" ? "sun" : "contrast", "切换主题（" + (theme === "dark" ? "深色" : theme === "light" ? "浅色" : "跟随系统") + "）", cycleTheme);
  const settingsButton = iconButton("settings", "设置（⌘/Ctrl+,）", () => openSettings(actions));
  const helpButton = iconButton("info", "帮助与快捷键", () => openHelp());
  const right = el("div", { class: "titlebar-actions" }, envButton, importButton, protocols, themeButton, settingsButton, helpButton);
  titlebarEl.append(brand, spacer, right);
}

function openImportMenu(anchor) {
  const rect = anchor.getBoundingClientRect();
  openMenu(rect.left, rect.bottom + 4, [
    { label: "导入 cURL 命令", icon: "terminal", action: () => actions.importCurl("") },
    { label: "导入 Postman 集合 / 环境", icon: "import", action: () => actions.importPostman() },
    { label: "导入 OpenAPI / Swagger", icon: "import", action: actions.importOpenAPI },
    { label: "导入 HAR", icon: "import", action: actions.importHAR },
    { label: "导入 Insomnia", icon: "import", action: actions.importInsomnia },
    { separator: true },
    { label: "打开 .http 文件", icon: "httpfile", action: openHTTPDialog },
    { label: "新建 .http 文件", icon: "plus", action: newHTTP },
  ]);
}

function openEnvironmentMenu(anchor) {
  const rect = anchor.getBoundingClientRect();
  const items = [];
  items.push({
    label: "无环境",
    icon: state.activeEnvironment ? null : "check",
    action: () => setActiveEnvironment(""),
  });
  for (const env of state.environments) {
    items.push({
      label: env.name,
      icon: env.id === state.activeEnvironment ? "check" : null,
      action: () => setActiveEnvironment(env.id),
    });
  }
  items.push({ separator: true });
  items.push({ label: "管理环境…", icon: "settings", action: () => { state.ui.section = "environments"; renderSidebarView(); saveSession(); } });
  items.push({ label: "编辑全局变量…", icon: "variables", action: () => openGlobals(actions) });
  openMenu(rect.right - 220, rect.bottom + 4, items);
}

async function cycleTheme() {
  const order = ["system", "light", "dark"];
  const index = order.indexOf(state.settings.theme || "system");
  const next = order[(index + 1) % order.length];
  const settings = { ...state.settings, theme: next };
  try {
    await call("SaveSettings", settings);
    state.settings = settings;
    applyTheme(next);
    renderTitlebar();
    toast("主题：" + (next === "dark" ? "深色" : next === "light" ? "浅色" : "跟随系统"), "info");
  } catch (err) {
    toast(err.message || "设置失败", "error");
  }
}

function renderSidebarView() {
  if (!sidebarEl) return;
  const scrollTop = sidebarEl.querySelector(".sidebar-content")?.scrollTop || 0;
  renderSidebar(sidebarEl, actions);
  const content = sidebarEl.querySelector(".sidebar-content");
  if (content) content.scrollTop = scrollTop;
}

function renderTabs() {
  if (!tabbarEl) return;
  clear(tabbarEl);
  const scroller = el("div", { class: "tab-scroller" });
  for (const tab of state.tabs) {
    const isActive = tab.id === state.activeTabId;
    const title = tab.kind === "request" ? (tab.request.name || "请求") : (tab.http.name || "未命名.http");
    const tabEl = el("div", {
      class: "tab" + (isActive ? " active" : "") + (tab.kind === "http" ? " http-tab" : ""),
      title: tab.kind === "request" ? tab.request.url || title : tab.http.path || title,
      onClick: () => setActiveTab(tab.id),
      onAuxClick: (event) => {
        if (event.button === 1) {
          event.preventDefault();
          closeTab(tab);
        }
      },
    },
      tab.kind === "request"
        ? el("span", { class: "method-tag " + methodClass(tab.request.method) }, tab.request.method || "GET")
        : icon("httpfile", 14),
      el("span", { class: "tab-title" }, title),
      tab.dirty ? el("span", { class: "tab-dirty", title: "未保存" }) : null,
      el("button", {
        class: "tab-close",
        title: "关闭",
        onClick: (event) => {
          event.stopPropagation();
          closeTab(tab);
        },
      }, icon("close", 12)),
    );
    scroller.append(tabEl);
  }
  tabbarEl.append(scroller);
  tabbarEl.append(el("button", { class: "tab-new", title: "新建请求（⌘/Ctrl+N）", onClick: () => newRequestTab() }, icon("plus", 14)));
  requestAnimationFrame(() => {
    tabbarEl.querySelector(".tab.active")?.scrollIntoView({ block: "nearest", inline: "nearest" });
  });
  document.title = activeTab()
    ? (activeTab().kind === "request" ? activeTab().request.name || "请求" : activeTab().http.name) + " — PostGo"
    : "PostGo";
}

function renderMain() {
  if (!contentEl) return;
  clear(contentEl);
  const tab = activeTab();
  if (!tab) {
    renderWelcome(contentEl);
    return;
  }
  if (tab.kind === "request") renderRequestView(contentEl, tab, actions);
  else renderHTTPView(contentEl, tab, actions);
  renderStatusbar();
}

function renderStatusbar() {
  if (!statusbarEl) return;
  clear(statusbarEl);
  const tab = activeTab();
  const left = el("div", { class: "statusbar-left" });
  if (tab?.kind === "request") {
    left.append(el("span", { class: "method-tag " + methodClass(tab.request.method) }, tab.request.method),
      el("span", { class: "status-url", title: tab.request.url }, tab.request.url || "（未填写 URL）"));
  } else if (tab?.kind === "http") {
    left.append(icon("httpfile", 12), el("span", { class: "status-url" }, tab.http.path || tab.http.name || "未命名.http"));
  } else {
    left.append(el("span", { class: "muted" }, "就绪"));
  }
  const right = el("div", { class: "statusbar-right" },
    sessionWarning ? el("span", {
      class: "status-session-error",
      role: "status",
      title: "会话草稿保存失败（可能超过 16 MiB 上限），请精简标签页后重试",
    }, "草稿未保存") : null,
    el("button", {
      class: "status-button",
      title: "打开数据目录",
      onClick: () => call("OpenDataDir").catch((err) => toast(err.message, "error")),
    }, icon("folder", 12), el("span", {}, "本地数据")),
    el("span", { class: "status-version" }, `v${state.version || "0.1.0"}`),
  );
  statusbarEl.append(left, right);
}

function renderWelcome(root) {
  const wrap = el("div", { class: "welcome" });
  wrap.append(el("img", { class: "welcome-logo", src: "/icons/postgo.png", alt: "" }));
  wrap.append(el("h1", {}, "PostGo"));
  wrap.append(el("p", { class: "welcome-subtitle" }, "本地优先的 API 调试客户端 · 用 Go 和 MyGo 构建"));
  const cards = el("div", { class: "welcome-cards" },
    welcomeCard("plus", "新建请求", "从一个空白请求开始", () => newRequestTab()),
    welcomeCard("terminal", "粘贴 cURL", "从浏览器或终端导入命令", () => openCurlImport("", null, actions)),
    welcomeCard("httpfile", "新建 .http", "IDEA HTTP Client 风格", () => newHTTP()),
    welcomeCard("import", "导入 Postman", "集合与环境一键迁移", actions.importPostman),
  );
  wrap.append(cards);
  const recent = state.recentHTTP.slice(0, 5);
  if (recent.length) {
    const box = el("div", { class: "welcome-recent" }, el("h3", {}, "最近打开的 .http 文件"));
    for (const path of recent) {
      box.append(el("button", { class: "welcome-recent-row", title: path, onClick: () => openHTTP(path) },
        icon("httpfile", 14), el("span", {}, fileBaseName(path)), el("span", { class: "muted small" }, path)));
    }
    wrap.append(box);
  }
  wrap.append(el("p", { class: "welcome-hint muted" }, "提示：集合、环境、历史都保存在本机；支持 cURL、Postman、OpenAPI、HAR 与 Insomnia 导入。"));
  root.append(wrap);
}

function welcomeCard(iconName, title, detail, action) {
  return el("button", { class: "welcome-card", onClick: action },
    el("span", { class: "welcome-card-icon" }, icon(iconName, 20)),
    el("span", { class: "welcome-card-title" }, title),
    el("span", { class: "welcome-card-detail" }, detail),
  );
}

function setActiveTab(id) {
  if (!id) return;
  state.activeTabId = id;
  renderTabs();
  renderMain();
  renderSidebarView();
  saveSession();
}

function runHTTPAtCursor(tab) {
  const line = tab._httpEditor?.cursorLine?.() || 1;
  return runHTTP(tab, (requests) => {
    const matching = requests.find((request) => line >= request.startLine && line <= request.endLine);
    return matching ? [matching] : [];
  }, true);
}

function receiveStream(update) {
  const tab = state.tabs.find((candidate) => candidate.streamId === update.id ||
    candidate.kind === "http" && candidate.running && candidate.results.at(-1)?.streamId === update.id);
  if (!tab || !tab.sending && !tab.running) return;
  const target = tab.kind === "http" ? tab.results.at(-1) : tab;
  if (update.response) {
    target.response = { ...update.response, body: "" };
    target.responseTab = "body";
    target.responseView = "raw";
  }
  if (update.chunk && target.response) {
    target.response.body += update.chunk;
    target.response.size = (target.response.size || 0) + new TextEncoder().encode(update.chunk).length;
  }
  if (!target.streamRender) target.streamRender = setTimeout(() => {
    target.streamRender = null;
    if (tab.running) tab.refreshHTTP?.();
    if (tab.sending) tab.refresh?.();
  }, 80);
}

async function sendRequest(tab, method = "Send") {
  if (!tab || tab.sending) return;
  if (!(tab.request.url || "").trim()) {
    toast("请先填写请求 URL", "error");
    return;
  }
  const controller = new AbortController();
  tab.sending = true;
  tab.abort = controller;
  tab.error = "";
  if (method !== "DownloadResponse") tab.response = null;
  tab.streamId = method === "Send" ? uid("stream") : "";
  tab.refresh?.();
  try {
    syncParams(tab);
    const context = tab.historyContext;
    if (context?.redacted && !(await confirmDialog({
      title: "确认重发历史请求",
      message: "历史记录已移除部分凭据或敏感字段。请检查当前请求内容后再发送。",
      confirmText: "发送当前内容",
    }))) return;
    const request = clone(tab.request);
    if (context?.environmentId && !state.environments.some((env) => env.id === context.environmentId)) {
      throw new Error("历史请求的环境已删除，可另存为新请求后使用当前环境");
    }
    const fileContext = context ? await historyFileContext(context) : {};
    const options = {
      environmentId: context?.hasScope ? context.environmentId || "" : state.activeEnvironment || "",
      exactEnvironment: true,
      collectionId: tab.collectionID || context?.collectionId || "",
      itemId: tab.itemID || context?.itemId || "",
      source: context?.filePath || context?.sourceTabId ? "http" : "request",
      streamId: tab.streamId,
      ...fileContext,
    };
    const response = await sendWithApproval(request, options, controller.signal, method);
    if (!response?.status) return;
    tab.response = response;
    tab.responseTab = "body";
    tab.responseView = response.contentType?.toLowerCase().startsWith("text/event-stream") ? "raw" : "pretty";
  } catch (err) {
    if (controller.signal.aborted || err?.name === "AbortError") {
      toast("请求已取消", "info");
    } else {
      const message = err?.message || String(err);
      if (tab.response) tab.response.warnings = [...(tab.response.warnings || []), message];
      else tab.error = message;
    }
  } finally {
    tab.sending = false;
    tab.streamId = "";
    clearTimeout(tab.streamRender);
    tab.streamRender = null;
    tab.abort = null;
    tab.refresh?.();
    refreshHistory();
  }
}

function cancelRequest(tab) {
  try {
    tab?.abort?.abort();
  } catch {
    // The request already finished.
  }
}

async function newRequestTab(collectionID = "", parentID = "") {
  const request = newRequest({ name: "新建请求" });
  const tab = makeRequestTab(request, {
    origin: "draft",
    saveTarget: collectionID ? saveTargetFor(collectionID, parentID) : null,
    dirty: false,
  });
  state.tabs.push(tab);
  state.activeTabId = tab.id;
  if (collectionID) state.ui.expanded[collectionID] = true;
  if (parentID) state.ui.expanded[parentID] = true;
  renderAll();
  saveSession();
  setTimeout(() => contentEl.querySelector(".url-input")?.focus(), 30);
}

function openRequest(collectionID, itemID) {
  const existing = tabForItem(collectionID, itemID);
  if (existing) {
    setActiveTab(existing.id);
    return;
  }
  const collection = findCollection(collectionID);
  const item = collection ? findItem(collection.items, itemID) : null;
  if (!item || !item.request) {
    toast("请求不存在，可能已被删除", "error");
    return;
  }
  const tab = makeRequestTab(item.request, {
    collectionID,
    itemID,
    origin: "collection",
    dirty: false,
  });
  tab.title = item.name;
  state.tabs.push(tab);
  state.activeTabId = tab.id;
  renderAll();
  saveSession();
}

async function openHistory(summary) {
  try {
    const entry = await call("HistoryEntry", summary.id);
    const request = requestFromHistory(entry);
    const tab = makeRequestTab(request, { origin: "history", collectionID: entry.collectionId, dirty: false });
    tab.historyContext = {
      redacted: entry.redacted,
      hasScope: entry.hasScope,
      environmentId: entry.environmentId,
      collectionId: entry.collectionId,
      itemId: entry.itemId,
      filePath: entry.filePath,
      sourceTabId: entry.sourceTabId,
    };
    tab.title = request.name || "历史请求";
    tab.response = entry.response ? clone(entry.response) : null;
    tab.error = entry.error || "";
    state.tabs.push(tab);
    state.activeTabId = tab.id;
    renderAll();
    saveSession();
  } catch (err) {
    toast(err?.message || "无法打开历史记录", "error");
  }
}

async function historyFileContext(context) {
  const source = state.tabs.find((tab) => tab.kind === "http" && tab.id === context.sourceTabId);
  if (source) {
    const parsed = await call("ParseHTTPText", source.http.content, source.http.path);
    return { fileVars: parsed.fileVars, filePath: source.http.path, sourceTabId: source.id };
  }
  if (context.filePath) {
    const file = await call("ReadHTTPFile", context.filePath);
    return { fileVars: file.fileVars, filePath: file.path };
  }
  if (context.sourceTabId) throw new Error("原 HTTP 草稿已关闭，请重新打开原文件或补齐变量");
  return {};
}

async function sendWithApproval(request, options, signal, method = "Send") {
  signal.throwIfAborted();
  let runId = options.runId;
  try {
    runId ||= await call("BeginRun", options);
    const sendOptions = { ...options, runId };
    const paths = await call("AttachmentPaths", request, sendOptions);
    signal.throwIfAborted();
    if (paths?.length && !(await confirmDialog({
      title: "确认发送本地文件",
      message: "此请求会读取并发送以下文件：" + "\n" + paths.join("\n"),
      confirmText: "发送",
    }))) {
      throw new DOMException("已取消文件发送", "AbortError");
    }
    signal.throwIfAborted();
    return await callWith(method, [request, { ...sendOptions, approvedFiles: paths || [] }], { signal });
  } finally {
    if (runId && !options.runId) await call("EndRun", runId).catch(() => {});
  }
}

async function openHTTP(path, opts = {}) {
  if (!path) return;
  const existing = tabForHTTP(path);
  if (existing) {
    if (!opts.silent) setActiveTab(existing.id);
    return existing;
  }
  try {
    const file = await call("ReadHTTPFile", path);
    addRecent(path);
    const tab = makeHTTPTab(file);
    state.tabs.push(tab);
    state.activeTabId = tab.id;
    renderAll();
    saveSession();
    return tab;
  } catch (err) {
    toast(err.message || "无法打开文件", "error");
    return null;
  }
}

async function openHTTPDialog() {
  try {
    const file = await call("OpenHTTPFile");
    if (!file.path) return;
    const existing = tabForHTTP(file.path);
    if (existing) {
      if (existing.dirty && !(await confirmDialog({
        title: "打开文件",
        message: "该文件已在标签页中打开并有未保存的修改，重新打开会丢弃它们。继续吗？",
        confirmText: "重新打开",
        danger: true,
      }))) return;
      existing.http.content = file.content;
      existing.http.parsed = file;
      existing.http.diskRevision = file.diskRevision || "";
      existing.dirty = false;
      setActiveTab(existing.id);
      renderMain();
      return;
    }
    addRecent(file.path);
    const tab = makeHTTPTab(file);
    state.tabs.push(tab);
    state.activeTabId = tab.id;
    renderAll();
    saveSession();
  } catch (err) {
    toast(err.message || "无法打开文件", "error");
  }
}

async function newHTTP() {
  try {
    const file = await call("NewHTTPFile");
    const tab = makeHTTPTab(file, { dirty: false });
    state.tabs.push(tab);
    state.activeTabId = tab.id;
    renderAll();
    saveSession();
    setTimeout(() => tab._httpEditor?.focus(), 40);
  } catch (err) {
    toast(err.message || "无法新建文件", "error");
  }
}

async function reloadHTTP(tab) {
  if (!tab.http.path) {
    toast("文件尚未保存", "info");
    return;
  }
  if (tab.dirty && !(await confirmDialog({
    title: "重新加载",
    message: "文件有未保存的修改，重新加载会丢弃它们。继续吗？",
    confirmText: "重新加载",
    danger: true,
  }))) return;
  try {
    const revision = tab.editVersion;
    const file = await call("ReadHTTPFile", tab.http.path);
    if (tab.editVersion !== revision) return;
    clearTimeout(tab._parseTimer);
    tab._parseSeq = (tab._parseSeq || 0) + 1;
    tab.http.content = file.content;
    tab.http.parsed = file;
    tab.http.name = file.name;
    tab.http.diskRevision = file.diskRevision;
    tab.dirty = false;
    renderMain();
    renderTabs();
    saveSession();
    toast("已从磁盘重新加载", "success");
  } catch (err) {
    toast(err.message || "重新加载失败", "error");
  }
}

async function saveHTTP(tab, saveAs = false) {
  if (!tab || tab.kind !== "http" || tab.saving) return;
  const revision = tab.editVersion;
  const path = saveAs ? "" : tab.http.path;
  const expected = path ? tab.http.diskRevision : "";
  tab.saving = true;
  try {
    const file = await call("SaveHTTPFile", path, tab.http.content, expected);
    if (!file.path) return;
    tab.http.path = file.path;
    tab.http.name = file.name;
    tab.http.diskRevision = file.diskRevision;
    tab.title = file.name;
    if (tab.editVersion === revision) {
      clearTimeout(tab._parseTimer);
      tab._parseSeq = (tab._parseSeq || 0) + 1;
      tab.http.content = file.content;
      tab.http.parsed = file;
      tab.dirty = false;
    } else {
      scheduleHTTPParse(tab);
    }
    addRecent(file.path);
    renderMain();
    renderTabs();
    saveSession();
    toast("已保存 " + file.path, "success");
  } catch (err) {
    toast(err.message || "保存失败", "error");
  } finally {
    tab.saving = false;
  }
}

function saveHTTPAs(tab) {
  return saveHTTP(tab, true);
}

async function saveRequest(tab) {
  if (!tab || tab.kind !== "request" || tab.saving) return false;
  tab.saving = true;
  syncParams(tab);
  if (!tab.request.name || !tab.request.name.trim()) tab.request.name = requestDisplayName(tab.request);
  try {
    if (tab.collectionID && tab.itemID) {
      const revision = tab.editVersion;
      await call("UpdateRequest", tab.collectionID, tab.itemID, clone(tab.request));
      if (tab.editVersion === revision) tab.dirty = false;
      tab.refreshDirty?.();
      toast("请求已保存", "success");
    } else {
      const target = await chooseTarget({
        title: "保存请求",
        showName: true,
        name: tab.request.name,
        defaultCollectionID: tab.saveTarget?.collectionID || "",
        defaultParentID: tab.saveTarget?.parentID || "",
      });
      if (!target) return false;
      const request = clone(tab.request);
      request.name = target.name || request.name;
      const revision = tab.editVersion;
      const created = await call("CreateRequest", target.collectionID, target.parentID, request);
      const oldName = tab.request.name;
      tab.collectionID = target.collectionID;
      tab.itemID = created.itemId;
      if (tab.editVersion === revision) {
        tab.request = normalizeRequest(created.request);
        tab.dirty = false;
      }
      tab.title = tab.request.name;
      tab.origin = "collection";
      tab.saveTarget = null;
      tab.historyContext = null;
      state.ui.expanded[target.collectionID] = true;
      if (target.parentID) state.ui.expanded[target.parentID] = true;
      toast("请求已保存到集合", "success");
      if (oldName !== tab.request.name) renderMain();
    }
    await refreshCollections();
    renderTabs();
    tab.refreshDirty?.();
    saveSession();
    return true;
  } catch (err) {
    toast(err.message || "保存失败", "error");
    return false;
  } finally {
    tab.saving = false;
  }
}

async function saveRequestAs(tab) {
  if (!tab || tab.kind !== "request") return;
  const name = (tab.request.name || "请求") + " 副本";
  const target = await chooseTarget({
    title: "另存为新请求",
    showName: true,
    name,
    defaultCollectionID: tab.collectionID || "",
    defaultParentID: tab.itemID ? parentOf(tab.itemID) || "" : "",
  });
  if (!target) return;
  try {
    const request = clone(tab.request);
    request.name = target.name || name;
    delete request.id;
    const created = await call("CreateRequest", target.collectionID, target.parentID, request);
    await refreshCollections();
    const newTab = makeRequestTab(created.request, {
      collectionID: target.collectionID,
      itemID: created.itemId,
      origin: "collection",
    });
    state.tabs.push(newTab);
    state.activeTabId = newTab.id;
    renderAll();
    saveSession();
    toast("已另存为新请求", "success");
  } catch (err) {
    toast(err.message || "保存失败", "error");
  }
}

async function duplicateTab(tab) {
  if (!tab || tab.kind !== "request") return;
  const request = clone(tab.request);
  request.name = (request.name || "请求") + " 副本";
  delete request.id;
  const copy = makeRequestTab(request, {
    origin: "draft",
    saveTarget: tab.collectionID ? saveTargetFor(tab.collectionID, parentOf(tab.itemID) || "") : null,
    dirty: true,
  });
  state.tabs.push(copy);
  state.activeTabId = copy.id;
  renderAll();
  saveSession();
}

async function deleteRequest(tab) {
  if (!tab?.collectionID || !tab?.itemID) return;
  const ok = await confirmDialog({
    title: "删除请求",
    message: `确定删除「${tab.request.name || "此请求"}」吗？`,
    confirmText: "删除",
    danger: true,
  });
  if (!ok) return;
  try {
    await call("DeleteItem", tab.collectionID, tab.itemID);
    forceCloseTab(tab);
    await refreshCollections();
    toast("请求已删除", "success");
  } catch (err) {
    toast(err.message || "删除失败", "error");
  }
}

async function closeTab(tab) {
  if (!tab) return;
  if (tab.dirty) {
    const ok = await confirmDialog({
      title: "关闭标签页",
      message: `「${tab.kind === "request" ? tab.request.name || "请求" : tab.http.name}」有未保存的修改，仍要关闭吗？`,
      confirmText: "关闭",
      danger: true,
    });
    if (!ok) return;
  }
  forceCloseTab(tab);
}

function forceCloseTab(tab) {
  if (tab.kind === "http") stopHTTP(tab);
  else cancelRequest(tab);
  const index = state.tabs.indexOf(tab);
  if (index < 0) return;
  state.tabs.splice(index, 1);
  if (state.activeTabId === tab.id) {
    const next = state.tabs[index] || state.tabs[index - 1] || null;
    state.activeTabId = next?.id || null;
  }
  renderAll();
  saveSession();
}

async function newCollection() {
  const name = await promptDialog({ title: "新建集合", label: "集合名称", value: "我的集合", placeholder: "例如：用户服务" });
  if (!name) return;
  try {
    const collection = await call("CreateCollection", name);
    state.ui.expanded[collection.id] = true;
    await refreshCollections();
    toast("集合已创建", "success");
  } catch (err) {
    toast(err.message || "创建失败", "error");
  }
}

async function newFolder(collectionID, parentID) {
  const name = await promptDialog({ title: "新建文件夹", label: "文件夹名称", value: "新建文件夹" });
  if (!name) return;
  try {
    const folder = await call("CreateFolder", collectionID, parentID, name);
    state.ui.expanded[collectionID] = true;
    if (parentID) state.ui.expanded[parentID] = true;
    if (folder.id) state.ui.expanded[folder.id] = true;
    await refreshCollections();
  } catch (err) {
    toast(err.message || "创建失败", "error");
  }
}

async function renameItem(collectionID, item) {
  const name = await promptDialog({ title: "重命名", label: "名称", value: item.name });
  if (!name) return;
  try {
    await call("RenameItem", collectionID, item.id, name);
    let renamedActive = false;
    for (const tab of state.tabs) {
      if (tab.kind === "request" && tab.collectionID === collectionID && tab.itemID === item.id) {
        tab.request.name = name;
        tab.title = name;
        if (tab.id === state.activeTabId) renamedActive = true;
      }
    }
    await refreshCollections();
    renderTabs();
    if (renamedActive) renderMain();
    saveSession();
  } catch (err) {
    toast(err.message || "重命名失败", "error");
  }
}

async function duplicateItem(collectionID, item) {
  try {
    await call("DuplicateItem", collectionID, item.id);
    await refreshCollections();
    toast("已复制", "success");
  } catch (err) {
    toast(err.message || "复制失败", "error");
  }
}

async function deleteItem(collectionID, item) {
  const message = item.kind === "folder"
    ? `确定删除文件夹「${item.name}」及其中的所有请求吗？`
    : `确定删除请求「${item.name}」吗？`;
  const ok = await confirmDialog({ title: "删除", message, confirmText: "删除", danger: true });
  if (!ok) return;
  const ids = new Set();
  collectItemIDs(item, ids);
  try {
    await call("DeleteItem", collectionID, item.id);
    for (const tab of [...state.tabs]) {
      if (tab.kind === "request" && tab.collectionID === collectionID && ids.has(tab.itemID)) forceCloseTab(tab);
    }
    await refreshCollections();
    toast("已删除", "success");
  } catch (err) {
    toast(err.message || "删除失败", "error");
  }
}

function collectItemIDs(item, ids) {
  ids.add(item.id);
  for (const child of item.items || []) collectItemIDs(child, ids);
}

async function deleteCollection(collection) {
  const ok = await confirmDialog({
    title: "删除集合",
    message: `确定删除集合「${collection.name}」及其中所有请求吗？`,
    confirmText: "删除",
    danger: true,
  });
  if (!ok) return;
  const ids = new Set();
  for (const item of collection.items || []) collectItemIDs(item, ids);
  try {
    await call("DeleteCollection", collection.id);
    for (const tab of [...state.tabs]) {
      if (tab.kind === "request" && tab.collectionID === collection.id) forceCloseTab(tab);
      else if (tab.kind === "request" && ids.has(tab.itemID)) forceCloseTab(tab);
    }
    await refreshCollections();
    toast("集合已删除", "success");
  } catch (err) {
    toast(err.message || "删除失败", "error");
  }
}

async function moveItem(srcCollectionID, itemID, dstCollectionID, parentID, index) {
  try {
    await call("MoveItem", srcCollectionID, itemID, dstCollectionID, parentID, index);
    state.ui.expanded[dstCollectionID] = true;
    if (parentID) state.ui.expanded[parentID] = true;
    await refreshCollections();
  } catch (err) {
    toast(err.message || "移动失败", "error");
  }
}

async function setActiveEnvironment(id) {
  try {
    await call("SetActiveEnvironment", id || "");
    await refreshEnvironments();
    toast(id ? "已切换环境" : "已取消环境", "info");
  } catch (err) {
    toast(err.message || "切换失败", "error");
  }
}

async function deleteEnvironment(env) {
  const ok = await confirmDialog({
    title: "删除环境",
    message: `确定删除环境「${env.name}」吗？`,
    confirmText: "删除",
    danger: true,
  });
  if (!ok) return;
  try {
    await call("DeleteEnvironment", env.id);
    await refreshEnvironments();
    toast("环境已删除", "success");
  } catch (err) {
    toast(err.message || "删除失败", "error");
  }
}

async function clearHistory() {
  try {
    await call("ClearHistory");
    await refreshHistory();
    toast("历史已清空", "success");
  } catch (err) {
    toast(err.message || "清空失败", "error");
  }
}

async function deleteHistory(entry) {
  try {
    await call("DeleteHistory", entry.id);
    await refreshHistory();
  } catch (err) {
    toast(err.message || "删除失败", "error");
  }
}

function copyCurl(request, collectionID, fileVars, itemId) {
  openCurlExport(clone(request), collectionID, actions, fileVars || {}, itemId);
}

function replaceWithCurl(tab, request) {
  tab.request = normalizeRequest(clone(request));
  tab.request.name = tab.request.name || requestDisplayName(tab.request);
  tab.title = tab.request.name;
  tab.requestTab = "params";
  tab.response = null;
  tab.error = "";
  tab.dirty = true;
  renderAll();
  saveSession();
}

function openCurlRequest(request) {
  const normalized = normalizeRequest(clone(request));
  normalized.name = normalized.name || requestDisplayName(normalized);
  const tab = makeRequestTab(normalized, { origin: "curl", dirty: true });
  tab.title = normalized.name;
  state.tabs.push(tab);
  state.activeTabId = tab.id;
  renderAll();
  saveSession();
}

async function importHTTPToCollection(tab) {
  if (!tab || tab.kind !== "http") return;
  const parsed = await reparseHTTP(tab);
  if (!parsed?.requests?.length) {
    toast("文件中没有可导入的请求", "error");
    return;
  }
  const target = await chooseTarget({ title: "导入 .http 到集合", showName: false });
  if (!target) return;
  try {
    const folder = await call("ImportHTTPToCollection", target.collectionID, target.parentID, parsed);
    state.ui.expanded[target.collectionID] = true;
    if (target.parentID) state.ui.expanded[target.parentID] = true;
    if (folder.id) state.ui.expanded[folder.id] = true;
    await refreshCollections();
    toast(`已导入 ${folder.items?.length || 0} 个请求`, "success");
  } catch (err) {
    toast(err.message || "导入失败", "error");
  }
}

function scheduleHTTPParse(tab) {
  clearTimeout(tab._parseTimer);
  tab._parseTimer = setTimeout(async () => {
    const sequence = (tab._parseSeq || 0) + 1;
    tab._parseSeq = sequence;
    try {
      const parsed = await call("ParseHTTPText", tab.http.content, tab.http.path || "");
      if (tab._parseSeq !== sequence) return;
      tab.http.parsed = parsed;
      tab.refreshHTTP?.();
      saveSession();
    } catch (err) {
      try { await call("Log", "parse http: " + (err.message || err)); } catch { /* logging is best effort */ }
    }
  }, 350);
}

async function reparseHTTP(tab) {
  clearTimeout(tab._parseTimer);
  const sequence = (tab._parseSeq || 0) + 1;
  tab._parseSeq = sequence;
  try {
    const parsed = await call("ParseHTTPText", tab.http.content, tab.http.path || "");
    if (tab._parseSeq !== sequence) return tab.http.parsed;
    tab.http.parsed = parsed;
    tab.refreshHTTP?.();
    return parsed;
  } catch (err) {
    toast(err.message || "解析失败", "error");
    return tab.http.parsed;
  }
}

function runHTTPAll(tab) {
  return runHTTP(tab, (requests) => requests);
}

function runHTTPRequest(tab, index) {
  return runHTTP(tab, (requests) => requests.filter((request) => request.index === index), true);
}

async function runHTTP(tab, selectRequests, stream = false) {
  if (!tab || tab.kind !== "http" || tab.running) return;
  const controller = new AbortController();
  tab.running = true;
  tab.runAbort = controller;
  tab.refreshHTTP?.();
  const environmentId = state.activeEnvironment || "";
  const { content, path } = tab.http;
  let runId;
  try {
    const parsed = await call("ParseHTTPText", content, path);
    controller.signal.throwIfAborted();
    const requests = selectRequests(parsed.requests || []).filter((request) => request.request?.url && !request.error);
    if (!requests.length) {
      toast("没有可运行的请求", "error");
      return;
    }
    const options = { environmentId, exactEnvironment: true, fileVars: parsed.fileVars || {}, filePath: path, source: "http", sourceTabId: tab.id };
    runId = await call("BeginRun", options);
    for (const parsedRequest of requests) {
      controller.signal.throwIfAborted();
      const result = makeHTTPResult(tab, parsedRequest);
      result.streamId = stream ? uid("stream") : "";
      tab.results.push(result);
      tab.activeResult = tab.results.length - 1;
      tab.refreshHTTP?.();
      try {
        result.response = await sendWithApproval(parsedRequest.request, { ...options, runId, streamId: result.streamId }, controller.signal);
      } catch (err) {
        if (controller.signal.aborted || err?.name === "AbortError") {
          if (!result.response) result.error = "已取消";
          break;
        }
        const message = err?.message || String(err);
        if (result.response) result.response.warnings = [...(result.response.warnings || []), message];
        else result.error = message;
      } finally {
        result.streamId = "";
        clearTimeout(result.streamRender);
        result.streamRender = null;
      }
      tab.refreshHTTP?.();
    }
  } catch (err) {
    if (!controller.signal.aborted) toast(err?.message || "运行失败", "error");
  } finally {
    if (runId) await call("EndRun", runId).catch(() => {});
    tab.running = false;
    tab.runAbort = null;
    tab.refreshHTTP?.();
    refreshHistory();
    saveSession();
  }
}

function makeHTTPResult(tab, parsedRequest) {
  return {
    id: uid("result"),
    name: parsedRequest.name,
    method: parsedRequest.method,
    url: parsedRequest.request?.url || parsedRequest.url,
    request: clone(parsedRequest.request),
    response: null,
    error: "",
    responseTab: "body",
    responseView: "pretty",
  };
}

function stopHTTP(tab) {
  try {
    tab?.runAbort?.abort();
  } catch {
    // Already stopped.
  }
}

async function refreshCollections() {
  try {
    state.collections = await call("Collections");
    for (const collection of state.collections) {
      if (state.ui.expanded[collection.id] === undefined) state.ui.expanded[collection.id] = true;
    }
    for (const tab of state.tabs) {
      if (tab.kind !== "request" || !tab.itemID) continue;
      const owner = state.collections.find((collection) => findItem(collection.items, tab.itemID));
      if (owner) tab.collectionID = owner.id;
    }
    renderSidebarView();
    renderTabs();
    saveSession();
  } catch (err) {
    toast(err.message || "刷新集合失败", "error");
  }
}

async function refreshEnvironments() {
  try {
    const data = await call("EnvironmentData");
    state.environments = data.environments || [];
    state.activeEnvironment = data.active || "";
    state.globals = data.globals || [];
    renderSidebarView();
    renderTitlebar();
    renderStatusbar();
    activeTab()?.refreshVars?.();
  } catch (err) {
    toast(err.message || "刷新环境失败", "error");
  }
}

let historyVersion = 0;

async function refreshHistory(append = false) {
  const version = ++historyVersion;
  const search = state.ui.historySearch;
  const offset = append ? state.history.length : 0;
  try {
    const page = await call("HistoryPage", offset, search);
    if (version !== historyVersion || search !== state.ui.historySearch) return;
    if (!search) state.historyTotal = page.total;
    state.historyMatchTotal = page.total;
    const byId = new Map((append ? state.history : []).map((entry) => [entry.id, entry]));
    for (const entry of page.entries || []) byId.set(entry.id, entry);
    state.history = [...byId.values()];
    if (state.ui.section === "history") updateHistorySidebar(sidebarEl, actions);
    else if (!search) renderSidebarView();
  } catch (err) {
    if (version === historyVersion && state.ui.section === "history") {
      toast(err?.message || "无法读取历史记录", "error");
    }
  }
}

async function copyHistoryCurl(summary) {
  try {
    const entry = await call("HistoryEntry", summary.id);
    const file = await historyFileContext(entry);
    openCurlExport(entry.request, entry.collectionId, actions, file.fileVars, entry.itemId, entry.hasScope ? entry.environmentId || "" : undefined);
  } catch (err) {
    toast(err?.message || "无法打开历史记录", "error");
  }
}

async function exportPostman(id, kind) {
  try {
    if (kind === "environment") {
      const env = state.environments.find((item) => item.id === id);
      const content = await call("ExportEnvironmentPostman", id);
      const path = await call("SaveTextFile", `${env?.name || "environment"}.postman_environment.json`, content);
      if (path) toast("已导出 " + path, "success");
      return;
    }
    const collection = findCollection(id);
    const content = await call("ExportCollectionPostman", id);
    const path = await call("SaveTextFile", `${collection?.name || "collection"}.postman_collection.json`, content);
    if (path) toast("已导出 " + path, "success");
  } catch (err) {
    toast(err.message || "导出失败", "error");
  }
}

async function exportHTTP(collectionID) {
  try {
    const collection = findCollection(collectionID);
    const content = await call("ExportCollectionHTTP", collectionID);
    const path = await call("SaveTextFile", `${collection?.name || "collection"}.http`, content);
    if (path) toast("已导出 " + path, "success");
  } catch (err) {
    toast(err.message || "导出失败", "error");
  }
}

async function exportOpenAPI(id) {
  try {
    const collection = findCollection(id);
    const result = await call("ExportCollectionOpenAPI", id);
    const path = await call("SaveTextFile", `${collection?.name || "collection"}.openapi.json`, result.content);
    if (!path) return;
    if (result.warnings?.length) {
      modal({
        title: "OpenAPI 已导出",
        body: el("ul", {}, result.warnings.map((warning) => el("li", {}, warning))),
        actions: [{ label: "关闭" }],
      });
    } else {
      toast("已导出 " + path, "success");
    }
  } catch (err) {
    toast(err.message || "导出失败", "error");
  }
}

async function exportRequestHTTP(collectionID, item) {
  try {
    const content = await call("ExportItemHTTP", collectionID, item.id);
    const path = await call("SaveTextFile", `${item.name || "request"}.http`, content);
    if (path) toast("已导出 " + path, "success");
  } catch (err) {
    toast(err.message || "导出失败", "error");
  }
}

async function removeRecent(path) {
  try {
    await call("RemoveHTTPRecent", path);
    state.recentHTTP = state.recentHTTP.filter((item) => item !== path);
    renderSidebarView();
  } catch (err) {
    toast(err.message || "移除失败", "error");
  }
}

function addRecent(path) {
  if (!path) return;
  state.recentHTTP = [path, ...state.recentHTTP.filter((item) => item !== path)];
  if (state.ui.section === "httpfiles") renderSidebarView();
}

async function afterImport(result) {
  await refreshCollections();
  await refreshEnvironments();
  if (result.collections?.length) {
    state.ui.section = "collections";
    const first = result.collections[0];
    state.ui.expanded[first.id] = true;
    renderSidebarView();
    saveSession();
  }
  toast(`导入完成：${result.collections?.length || 0} 个集合、${result.environments?.length || 0} 个环境`, "success");
}

function currentEnvironment() {
  return state.environments.find((env) => env.id === state.activeEnvironment) || null;
}

function setupSidebarResizer() {
  resizerEl.addEventListener("pointerdown", (event) => {
    event.preventDefault();
    document.body.classList.add("resizing-sidebar");
    const onMove = (moveEvent) => {
      const width = Math.max(220, Math.min(520, moveEvent.clientX - sidebarEl.getBoundingClientRect().left));
      sidebarEl.style.width = width + "px";
      state.ui.sidebarWidth = width;
    };
    const onUp = () => {
      document.body.classList.remove("resizing-sidebar");
      document.removeEventListener("pointermove", onMove);
      document.removeEventListener("pointerup", onUp);
      saveSession();
    };
    document.addEventListener("pointermove", onMove);
    document.addEventListener("pointerup", onUp);
  });
}

function installShortcuts() {
  document.addEventListener("paste", (event) => {
    if (event.defaultPrevented) return;
    const target = event.target;
    if (target instanceof Element && target.closest("input, textarea, select, [contenteditable]")) return;
    const text = event.clipboardData?.getData("text") || "";
    if (/^\s*curl(\.exe)?\s/i.test(text)) {
      event.preventDefault();
      actions.importCurl(text);
    }
  });
  document.addEventListener("keydown", (event) => {
    const mod = event.metaKey || event.ctrlKey;
    if (event.key === "Escape") {
      closeMenu();
      return;
    }
    if (document.querySelector(".modal-overlay")) return;
    if (mod && event.key === "Enter") {
      const tab = activeTab();
      if (tab?.kind === "request") {
        event.preventDefault();
        if (!tab.sending) sendRequest(tab);
      } else if (tab?.kind === "http") {
        event.preventDefault();
        runHTTPAtCursor(tab);
      }
      return;
    }
    if (mod && event.key.toLowerCase() === "s") {
      event.preventDefault();
      const tab = activeTab();
      if (tab?.kind === "request") saveRequest(tab);
      else if (tab?.kind === "http") saveHTTP(tab);
      return;
    }
    if (mod && !event.shiftKey && event.key.toLowerCase() === "n") {
      event.preventDefault();
      newRequestTab();
      return;
    }
    if (mod && event.shiftKey && event.key.toLowerCase() === "n") {
      event.preventDefault();
      newHTTP();
      return;
    }
    if (mod && event.key.toLowerCase() === "o") {
      event.preventDefault();
      openHTTPDialog();
      return;
    }
    if (mod && event.key.toLowerCase() === "k") {
      event.preventDefault();
      const search = document.getElementById("sidebar-search-input");
      search?.focus();
      search?.select();
      return;
    }
    if (mod && event.key.toLowerCase() === "w") {
      const tab = activeTab();
      if (tab) {
        event.preventDefault();
        closeTab(tab);
      }
      return;
    }
    if (mod && event.key === ",") {
      event.preventDefault();
      openSettings(actions);
    }
  });
}

function installErrorLogging() {
  const log = (message) => {
    try {
      call("Log", message);
    } catch {
      // The bridge may be gone while the window closes.
    }
  };
  window.addEventListener("error", (event) => {
    log(`page error: ${event.message} @ ${event.filename}:${event.lineno}:${event.colno}`);
  });
  window.addEventListener("unhandledrejection", (event) => {
    const reason = event.reason;
    log(`unhandled rejection: ${reason?.stack || reason?.message || reason}`);
  });
}

function showFatal(err) {
  clear(app);
  app.className = "app fatal";
  app.append(el("div", { class: "fatal-box" },
    el("img", { class: "fatal-logo", src: "/icons/postgo.png", alt: "" }),
    el("h1", {}, "PostGo 无法启动"),
    el("p", { class: "muted" }, err?.message || String(err)),
    el("p", { class: "muted small" }, "如果从浏览器打开，请使用 go run . 或打包后的 PostGo 应用。"),
    el("button", { class: "button primary", onClick: () => location.reload() }, "重试"),
  ));
}

boot();
