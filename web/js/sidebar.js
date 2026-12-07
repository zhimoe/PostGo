import { state, findCollection, tabForItem } from "./state.js";
import {
  el, clear, icon, iconButton, button, openMenu, relativeTime, dateGroup, statusClass,
  methodClass, fileBaseName,
} from "./dom.js";

const sections = [
  { id: "collections", label: "集合", icon: "collection" },
  { id: "history", label: "历史", icon: "history" },
  { id: "environments", label: "环境", icon: "environment" },
  { id: "httpfiles", label: "HTTP 文件", icon: "httpfile" },
];

export function renderSidebar(root, actions) {
  clear(root);
  const nav = el("nav", { class: "sidebar-nav" });
  for (const section of sections) {
    const count = countFor(section.id);
    nav.append(el("button", {
      class: "nav-item" + (state.ui.section === section.id ? " active" : ""),
      "data-section": section.id,
      onClick: () => {
        state.ui.section = section.id;
        renderSidebar(root, actions);
        if (section.id === "history") actions.refreshHistory();
        actions.saveSession?.();
      },
    }, icon(section.icon, 16), el("span", { class: "nav-label" }, section.label), count ? el("span", { class: "nav-count" }, String(count)) : null));
  }
  root.append(nav);

  const searchWrap = el("div", { class: "sidebar-search" }, icon("search", 14));
  const search = el("input", {
    class: "sidebar-search-input",
    type: "search",
    placeholder: sectionSearchPlaceholder(),
    value: state.ui.section === "history" ? state.ui.historySearch : state.ui.search,
    spellcheck: "false",
    id: "sidebar-search-input",
  });
  search.addEventListener("input", () => {
    if (state.ui.section === "history") {
      state.ui.historySearch = search.value;
      actions.searchHistory();
      return;
    }
    state.ui.search = search.value;
    renderContent(content, actions);
  });
  search.addEventListener("keydown", (event) => {
    if (event.key === "Escape") {
      search.value = "";
      search.dispatchEvent(new Event("input"));
    }
  });
  searchWrap.append(search);
  root.append(searchWrap);

  const content = el("div", { class: "sidebar-content" });
  root.append(content);
  renderContent(content, actions);
}

function renderContent(content, actions) {
  clear(content);
  switch (state.ui.section) {
    case "collections": renderCollections(content, actions); break;
    case "history": renderHistory(content, actions); break;
    case "environments": renderEnvironments(content, actions); break;
    case "httpfiles": renderHTTPFiles(content, actions); break;
  }
}

function countFor(id) {
  if (id === "collections") return state.collections.length;
  if (id === "history") return state.historyTotal;
  if (id === "environments") return state.environments.length;
  if (id === "httpfiles") return state.recentHTTP.length;
  return 0;
}

function sectionSearchPlaceholder() {
  if (state.ui.section === "history") return "搜索历史请求";
  if (state.ui.section === "environments") return "搜索环境";
  if (state.ui.section === "httpfiles") return "搜索文件名";
  return "搜索集合和请求";
}

function sectionHeader(title, actionsNodes) {
  return el("div", { class: "sidebar-section-header" },
    el("span", { class: "sidebar-section-title" }, title),
    el("div", { class: "sidebar-section-actions" }, actionsNodes),
  );
}

function emptyState(text, sub) {
  return el("div", { class: "sidebar-empty" },
    el("div", { class: "sidebar-empty-icon" }, icon("search", 22)),
    el("p", {}, text),
    sub ? el("p", { class: "muted" }, sub) : null,
  );
}

function renderCollections(content, actions) {
  const toolbar = sectionHeader("集合", [
    iconButton("plus", "新建集合", actions.newCollection),
    iconButton("import", "导入", (event) => showImportMenu(event, actions)),
    iconButton("more", "更多", (event) => {
      const rect = event.currentTarget.getBoundingClientRect();
      openMenu(rect.left, rect.bottom + 4, [
        { label: "导入 cURL", icon: "terminal", action: actions.importCurl },
        { label: "导入 Postman", icon: "import", action: actions.importPostman },
        { label: "导入 OpenAPI / Swagger", icon: "import", action: actions.importOpenAPI },
        { label: "导入 HAR", icon: "import", action: actions.importHAR },
        { label: "导入 Insomnia", icon: "import", action: actions.importInsomnia },
        { separator: true },
        { label: "打开 .http 文件", icon: "httpfile", action: actions.openHTTPDialog },
        { label: "新建 .http 文件", icon: "plus", action: actions.newHTTP },
      ]);
    }),
  ]);
  content.append(toolbar);
  content.append(el("button", { class: "new-request-row", onClick: () => actions.newRequest() },
    icon("plus", 15), el("span", {}, "新建请求"), el("span", { class: "shortcut-hint" }, "⌘N")));

  const query = state.ui.search.trim().toLowerCase();
  const collections = query
    ? state.collections
      .map((collection) => ({ collection, items: filterItems(collection.items, query, collection.name.toLowerCase().includes(query)) }))
      .filter(({ collection, items }) => collection.name.toLowerCase().includes(query) || items.length)
    : state.collections.map((collection) => ({ collection, items: collection.items }));

  if (collections.length === 0) {
    content.append(emptyState(query ? "没有匹配的请求" : "还没有集合", query ? "" : "新建集合或导入 Postman / .http"));
    return;
  }
  const tree = el("div", { class: "collection-tree" });
  for (const { collection, items } of collections) {
    tree.append(collectionNode(collection, items, query, actions));
  }
  content.append(tree);
}

function showImportMenu(event, actions) {
  const rect = event.currentTarget.getBoundingClientRect();
  openMenu(rect.left, rect.bottom + 4, [
    { label: "导入 cURL 命令", icon: "terminal", action: actions.importCurl },
    { label: "导入 Postman 集合 / 环境", icon: "import", action: actions.importPostman },
    { label: "导入 OpenAPI / Swagger", icon: "import", action: actions.importOpenAPI },
    { label: "导入 HAR", icon: "import", action: actions.importHAR },
    { label: "导入 Insomnia", icon: "import", action: actions.importInsomnia },
    { separator: true },
    { label: "打开 .http 文件", icon: "httpfile", action: actions.openHTTPDialog },
    { label: "新建 .http 文件", icon: "plus", action: actions.newHTTP },
  ]);
}

function collectionNode(collection, items, query, actions) {
  const expanded = query ? true : state.ui.expanded[collection.id] !== false;
  const node = el("div", { class: "tree-collection" });
  const count = countRequests(collection.items);
  const row = el("div", {
    class: "tree-row tree-collection-row",
    draggable: "false",
    dataset: { collectionId: collection.id, kind: "collection-root" },
    onDragOver: (event) => allowDrop(event),
    onDrop: (event) => handleDrop(event, collection.id, "", -1, actions),
  },
  el("button", {
    class: "tree-chevron",
    onClick: (event) => {
      event.stopPropagation();
      state.ui.expanded[collection.id] = !expanded;
      actions.rerenderSidebar();
      actions.saveSession?.();
    },
  }, icon(expanded ? "chevronDown" : "chevronRight", 14)),
  el("span", { class: "collection-dot" }),
  el("span", { class: "tree-label", title: collection.name }, collection.name),
  el("span", { class: "tree-count" }, String(count)),
  el("span", { class: "tree-row-actions" },
    iconButton("plus", "新建请求", (event) => {
      event.stopPropagation();
      actions.newRequest(collection.id, "");
    }),
    iconButton("more", "更多", (event) => {
      event.stopPropagation();
      collectionMenu(event, collection, actions);
    }),
  ));
  row.addEventListener("click", () => {
    state.ui.expanded[collection.id] = !expanded;
    actions.rerenderSidebar();
    actions.saveSession?.();
  });
  row.addEventListener("contextmenu", (event) => {
    event.preventDefault();
    collectionMenu(event, collection, actions);
  });
  node.append(row);
  if (expanded) {
    const children = el("div", { class: "tree-children" });
    if (items.length === 0) {
      children.append(el("div", { class: "tree-empty" }, query ? "无匹配项" : "空集合"));
    } else {
      for (let index = 0; index < items.length; index++) {
        children.append(itemNode(collection.id, items[index], "", index, query, actions));
      }
    }
    node.append(children);
  }
  return node;
}

function itemNode(collectionID, item, parentID, index, query, actions) {
  if (item.kind === "folder") {
    const expanded = query ? true : state.ui.expanded[item.id] === true;
    const node = el("div", { class: "tree-folder" });
    const row = el("div", {
      class: "tree-row tree-folder-row",
      draggable: "true",
      dataset: { collectionId: collectionID, itemId: item.id, parentId: parentID, index: String(index), kind: "folder" },
      onDragStart: (event) => startDrag(event, collectionID, item.id),
      onDragOver: allowFolderDrop,
      onDragLeave: clearDrop,
      onDrop: (event) => handleFolderDrop(event, collectionID, parentID, index, item.id, actions),
    },
    el("button", {
      class: "tree-chevron",
      onClick: (event) => {
        event.stopPropagation();
        state.ui.expanded[item.id] = !expanded;
        actions.rerenderSidebar();
        actions.saveSession?.();
      },
    }, icon(expanded ? "chevronDown" : "chevronRight", 14)),
    icon("folder", 14),
    el("span", { class: "tree-label", title: item.name }, item.name),
    el("span", { class: "tree-row-actions" },
      iconButton("plus", "在此文件夹中新建请求", (event) => {
        event.stopPropagation();
        actions.newRequest(collectionID, item.id);
      }),
      iconButton("more", "更多", (event) => {
        event.stopPropagation();
        itemMenu(event, collectionID, item, actions);
      }),
    ));
    row.addEventListener("click", (event) => {
      if (event.target.closest("button")) return;
      state.ui.expanded[item.id] = !expanded;
      actions.rerenderSidebar();
      actions.saveSession?.();
    });
    row.addEventListener("contextmenu", (event) => {
      event.preventDefault();
      itemMenu(event, collectionID, item, actions);
    });
    node.append(row);
    if (expanded) {
      const children = el("div", { class: "tree-children" });
      for (let i = 0; i < (item.items || []).length; i++) {
        children.append(itemNode(collectionID, item.items[i], item.id, i, query, actions));
      }
      node.append(children);
    }
    return node;
  }

  const request = item.request || {};
  const active = state.tabs.some((tab) => tab.id === state.activeTabId && tab.kind === "request" && tab.collectionID === collectionID && tab.itemID === item.id);
  const row = el("div", {
    class: "tree-row tree-request-row" + (active ? " active" : ""),
    draggable: "true",
    title: request.url || "",
    dataset: { collectionId: collectionID, itemId: item.id, parentId: parentID, index: String(index), kind: "request" },
    onDragStart: (event) => startDrag(event, collectionID, item.id),
    onDragOver: (event) => allowDrop(event, "between"),
    onDragLeave: clearDrop,
    onDrop: (event) => handleItemDrop(event, collectionID, parentID, index, actions),
  },
  el("span", { class: "method-tag " + methodClass(request.method) }, request.method || "GET"),
  el("span", { class: "tree-label", title: item.name }, item.name),
  el("span", { class: "tree-row-actions" },
    iconButton("more", "更多", (event) => {
      event.stopPropagation();
      itemMenu(event, collectionID, item, actions);
    }),
  ));
  row.addEventListener("click", (event) => {
    if (event.target.closest("button")) return;
    actions.openRequest(collectionID, item.id);
  });
  row.addEventListener("contextmenu", (event) => {
    event.preventDefault();
    itemMenu(event, collectionID, item, actions);
  });
  return row;
}

function collectionMenu(event, collection, actions) {
  openMenu(event.clientX, event.clientY, [
    { label: "新建请求", icon: "plus", action: () => actions.newRequest(collection.id, "") },
    { label: "新建文件夹", icon: "folder", action: () => actions.newFolder(collection.id, "") },
    { label: "编辑集合…", icon: "edit", action: () => actions.editCollection(collection) },
    { label: "运行集合…", icon: "send", action: () => actions.runCollection(collection.id) },
    { separator: true },
    { label: "导出为 Postman 集合", icon: "export", action: () => actions.exportPostman(collection.id, "collection") },
    { label: "导出为 OpenAPI", icon: "export", action: () => actions.exportOpenAPI(collection.id) },
    { label: "导出为 .http 文件", icon: "httpfile", action: () => actions.exportHTTP(collection.id) },
    { separator: true },
    { label: "删除集合", icon: "trash", danger: true, action: () => actions.deleteCollection(collection) },
  ]);
}

function itemMenu(event, collectionID, item, actions) {
  if (item.kind === "folder") {
    openMenu(event.clientX, event.clientY, [
      { label: "新建请求", icon: "plus", action: () => actions.newRequest(collectionID, item.id) },
      { label: "新建文件夹", icon: "folder", action: () => actions.newFolder(collectionID, item.id) },
      { label: "运行文件夹…", icon: "send", action: () => actions.runCollection(collectionID, item) },
      { label: "重命名", icon: "edit", action: () => actions.renameItem(collectionID, item) },
      { label: "复制", icon: "copy", action: () => actions.duplicateItem(collectionID, item) },
      { separator: true },
      { label: "删除文件夹", icon: "trash", danger: true, action: () => actions.deleteItem(collectionID, item) },
    ]);
    return;
  }
  openMenu(event.clientX, event.clientY, [
    { label: "打开", icon: "request", action: () => actions.openRequest(collectionID, item.id) },
    { label: "重命名", icon: "edit", action: () => actions.renameItem(collectionID, item) },
    { label: "复制请求", icon: "copy", action: () => actions.duplicateItem(collectionID, item) },
    { separator: true },
    { label: "复制为 cURL", icon: "terminal", action: () => actions.copyCurl(item.request, collectionID, undefined, item.id) },
    { label: "导出为 .http 文件", icon: "httpfile", action: () => actions.exportRequestHTTP(collectionID, item) },
    { separator: true },
    { label: "删除请求", icon: "trash", danger: true, action: () => actions.deleteItem(collectionID, item) },
  ]);
}

function filterItems(items, query, force) {
  const out = [];
  for (const item of items || []) {
    if (force) {
      out.push(item);
      continue;
    }
    const name = (item.name || "").toLowerCase();
    const request = item.request;
    const match = name.includes(query) ||
      (request && ((request.url || "").toLowerCase().includes(query) ||
        (request.method || "").toLowerCase().includes(query)));
    if (item.kind === "folder") {
      const children = filterItems(item.items, query, false);
      if (match || children.length) out.push({ ...item, items: match ? item.items : children });
    } else if (match) {
      out.push(item);
    }
  }
  return out;
}

function countRequests(items) {
  let count = 0;
  for (const item of items || []) {
    if (item.kind === "request") count++;
    else count += countRequests(item.items);
  }
  return count;
}

export function updateHistorySidebar(root, actions) {
  if (!root) return;
  const content = root.querySelector(".sidebar-content");
  if (!content) return;
  const scrollTop = content.scrollTop;
  renderContent(content, actions);
  content.scrollTop = scrollTop;
  const nav = root.querySelector('[data-section="history"]');
  if (!nav) return;
  nav.querySelector(".nav-count")?.remove();
  if (state.historyTotal) nav.append(el("span", { class: "nav-count" }, String(state.historyTotal)));
}

function renderHistory(content, actions) {
  content.append(sectionHeader("历史记录", [
    iconButton("refresh", "刷新", actions.refreshHistory),
    iconButton("trash", "清空历史", async () => {
      if (await actions.confirmClearHistory()) actions.clearHistory();
    }),
  ]));
  const query = (state.ui.historySearch || "").trim().toLowerCase();
  const entries = state.history;
  if (entries.length === 0) {
    content.append(emptyState(query ? "没有匹配的历史" : "还没有历史记录", query ? "" : "发送请求后会自动记录在这里"));
    return;
  }
  let currentGroup = "";
  const list = el("div", { class: "history-list" });
  for (const entry of entries) {
    const group = dateGroup(entry.at);
    if (group !== currentGroup) {
      currentGroup = group;
      list.append(el("div", { class: "history-group" }, group));
    }
    const response = entry.response;
    const row = el("div", { class: "history-row", onClick: () => actions.openHistory(entry) },
      el("span", { class: "method-tag " + methodClass(entry.request.method) }, entry.request.method || "GET"),
      el("div", { class: "history-main" },
        el("div", { class: "history-name" }, entry.request.name || entry.request.url || "请求"),
        el("div", { class: "history-url" }, entry.request.url || ""),
      ),
      el("div", { class: "history-meta" },
        entry.error
          ? el("span", { class: "status-mini error" }, "失败")
          : response
            ? el("span", { class: "status-mini " + statusClass(response.status) }, String(response.status))
            : null,
        el("span", { class: "history-time" }, relativeTime(entry.at)),
      ),
    );
    row.addEventListener("contextmenu", (event) => {
      event.preventDefault();
      openMenu(event.clientX, event.clientY, [
        { label: "打开", icon: "request", action: () => actions.openHistory(entry) },
        { label: "复制为 cURL", icon: "terminal", action: () => actions.copyHistoryCurl(entry) },
        { separator: true },
        { label: "删除此记录", icon: "trash", danger: true, action: () => actions.deleteHistory(entry) },
      ]);
    });
    list.append(row);
  }
  content.append(list);
  if (entries.length < state.historyMatchTotal) {
    content.append(button("加载更多历史", actions.loadMoreHistory, { variant: "ghost" }));
  }
}

function renderEnvironments(content, actions) {
  content.append(sectionHeader("环境", [
    iconButton("plus", "新建环境", actions.newEnvironment),
    iconButton("key", "全局变量", actions.editGlobals),
  ]));
  if (state.globals.length) {
    content.append(el("div", { class: "env-globals", onClick: actions.editGlobals },
      icon("key", 15),
      el("div", { class: "env-main" },
        el("div", { class: "env-name" }, "全局变量"),
        el("div", { class: "env-count" }, `${state.globals.length} 个变量`),
      ),
      icon("chevronRight", 14),
    ));
  }
  const query = state.ui.search.trim().toLowerCase();
  const environments = state.environments.filter((env) => !query || env.name.toLowerCase().includes(query));
  if (environments.length === 0) {
    content.append(emptyState(query ? "没有匹配的环境" : "还没有环境", query ? "" : "环境用于保存 baseUrl、token 等变量"));
    return;
  }
  const list = el("div", { class: "env-list" });
  for (const env of environments) {
    const active = env.id === state.activeEnvironment;
    const row = el("div", { class: "env-row" + (active ? " active" : ""), onClick: () => actions.setActiveEnvironment(active ? "" : env.id) },
      el("span", { class: "env-radio" + (active ? " checked" : "") }, active ? icon("check", 12) : null),
      el("div", { class: "env-main" },
        el("div", { class: "env-name" }, env.name),
        el("div", { class: "env-count" }, `${(env.variables || []).filter((v) => v.enabled).length} 个变量`),
      ),
      el("div", { class: "env-actions" },
        iconButton("edit", "编辑环境", (event) => {
          event.stopPropagation();
          actions.editEnvironment(env);
        }),
        iconButton("more", "更多", (event) => {
          event.stopPropagation();
          openMenu(event.clientX, event.clientY, [
            { label: "编辑环境", icon: "edit", action: () => actions.editEnvironment(env) },
            { label: active ? "取消激活" : "设为激活", icon: "check", action: () => actions.setActiveEnvironment(active ? "" : env.id) },
            { separator: true },
            { label: "导出为 Postman 环境", icon: "export", action: () => actions.exportPostman(env.id, "environment") },
            { label: "删除环境", icon: "trash", danger: true, action: () => actions.deleteEnvironment(env) },
          ]);
        }),
      ),
    );
    list.append(row);
  }
  content.append(list);
}

function renderHTTPFiles(content, actions) {
  content.append(sectionHeader("HTTP 文件", [
    iconButton("plus", "新建 .http 文件", actions.newHTTP),
    iconButton("import", "打开 .http 文件", actions.openHTTPDialog),
  ]));
  const query = state.ui.search.trim().toLowerCase();
  const files = state.recentHTTP.filter((path) => !query || path.toLowerCase().includes(query));
  if (files.length === 0) {
    content.append(emptyState(query ? "没有匹配的文件" : "还没有打开过 .http 文件", "支持 .http 和 .rest，双击文件即可用 PostGo 打开"));
    return;
  }
  const list = el("div", { class: "httpfile-list" });
  for (const path of files) {
    const name = fileBaseName(path);
    const row = el("div", { class: "httpfile-row", onClick: () => actions.openHTTP(path), title: path },
      icon("httpfile", 16),
      el("div", { class: "httpfile-main" },
        el("div", { class: "httpfile-name" }, name),
        el("div", { class: "httpfile-path" }, path),
      ),
      iconButton("close", "从列表移除", (event) => {
        event.stopPropagation();
        actions.removeRecent(path);
      }),
    );
    row.addEventListener("contextmenu", (event) => {
      event.preventDefault();
      openMenu(event.clientX, event.clientY, [
        { label: "打开", icon: "httpfile", action: () => actions.openHTTP(path) },
        { label: "从列表移除", icon: "close", action: () => actions.removeRecent(path) },
      ]);
    });
    list.append(row);
  }
  content.append(list);
}

// --- Drag and drop ---

function startDrag(event, collectionID, itemID) {
  event.dataTransfer.setData("application/x-postgo-item", JSON.stringify({ collectionID, itemID }));
  event.dataTransfer.effectAllowed = "move";
  event.currentTarget.classList.add("dragging");
  setTimeout(() => event.currentTarget.classList.remove("dragging"), 0);
}

function allowDrop(event, kind = "") {
  event.preventDefault();
  event.stopPropagation();
  event.dataTransfer.dropEffect = "move";
  const row = event.currentTarget;
  document.querySelectorAll(".tree-row.drop-into, .tree-row.drop-before, .tree-row.drop-after").forEach((node) => {
    if (node !== row) node.classList.remove("drop-into", "drop-before", "drop-after");
  });
  if (kind === "into") row.classList.add("drop-into");
  else if (kind === "between") {
    const rect = row.getBoundingClientRect();
    const before = event.clientY < rect.top + rect.height / 2;
    row.classList.add(before ? "drop-before" : "drop-after");
  }
}

function clearDrop(event) {
  event.currentTarget.classList.remove("drop-into", "drop-before", "drop-after");
}

function allowFolderDrop(event) {
  event.preventDefault();
  event.stopPropagation();
  event.dataTransfer.dropEffect = "move";
  const row = event.currentTarget;
  const rect = row.getBoundingClientRect();
  const ratio = (event.clientY - rect.top) / Math.max(1, rect.height);
  document.querySelectorAll(".tree-row.drop-into, .tree-row.drop-before, .tree-row.drop-after").forEach((node) => {
    if (node !== row) node.classList.remove("drop-into", "drop-before", "drop-after");
  });
  row.classList.remove("drop-into", "drop-before", "drop-after");
  if (ratio < 0.3) row.classList.add("drop-before");
  else if (ratio > 0.7) row.classList.add("drop-after");
  else row.classList.add("drop-into");
}

function handleFolderDrop(event, collectionID, parentID, index, folderID, actions) {
  event.preventDefault();
  event.stopPropagation();
  const row = event.currentTarget;
  const into = row.classList.contains("drop-into");
  const before = row.classList.contains("drop-before");
  row.classList.remove("drop-into", "drop-before", "drop-after");
  const data = readDrag(event);
  if (!data) return;
  if (into) {
    actions.moveItem(data.collectionID, data.itemID, collectionID, folderID, -1);
    return;
  }
  actions.moveItem(data.collectionID, data.itemID, collectionID, parentID, before ? index : index + 1);
}

function readDrag(event) {
  const raw = event.dataTransfer.getData("application/x-postgo-item");
  if (!raw) return null;
  try {
    return JSON.parse(raw);
  } catch {
    return null;
  }
}

function handleDrop(event, collectionID, parentID, index, actions) {
  event.preventDefault();
  event.stopPropagation();
  event.currentTarget.classList.remove("drop-into", "drop-before", "drop-after");
  const data = readDrag(event);
  if (!data) return;
  actions.moveItem(data.collectionID, data.itemID, collectionID, parentID, index);
}

function handleItemDrop(event, collectionID, parentID, index, actions) {
  event.preventDefault();
  event.stopPropagation();
  const row = event.currentTarget;
  const before = row.classList.contains("drop-before");
  const after = row.classList.contains("drop-after");
  row.classList.remove("drop-into", "drop-before", "drop-after");
  const data = readDrag(event);
  if (!data) return;
  const targetIndex = before ? index : index + 1;
  actions.moveItem(data.collectionID, data.itemID, collectionID, parentID, targetIndex);
}
