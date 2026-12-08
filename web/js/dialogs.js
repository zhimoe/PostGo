import { state, newRow } from "./state.js";
import { call } from "./api.js";
import {
  el, clear, icon, iconButton, button, field, input, textarea, select, modal,
  toast, confirmDialog, methodClass, copyText,
} from "./dom.js";
import { applyTheme, applyCodeFont, MONO_FALLBACK } from "./theme.js";

export function openSettings(actions) {
  const settings = { ...state.settings };
  const timeout = input(String(settings.timeoutSec || 30), { type: "number" });
  const maxHistory = input(String(settings.maxHistory || 200), { type: "number" });
  const proxy = input(settings.proxyUrl || "", { placeholder: "http://127.0.0.1:7890" });
  const follow = el("input", { type: "checkbox", checked: !!settings.followRedirects });
  const verify = el("input", { type: "checkbox", checked: !!settings.verifyTLS });
  const theme = select([
    { value: "system", label: "跟随系统" },
    { value: "light", label: "浅色" },
    { value: "dark", label: "深色" },
  ], settings.theme || "system", () => {});
  const codeFont = input(settings.codeFont || "", { placeholder: "例如 Fira Code、JetBrains Mono" });
  const dataDirInput = input(state.dataDir || "", { readonly: "readonly" });

  const body = el("div", { class: "settings" },
    el("h3", { class: "settings-heading" }, "外观"),
    el("div", { class: "form-grid two" },
      field("主题", theme, "也可以从标题栏快速切换"),
      field("历史记录上限", maxHistory, "保留最近多少条请求记录"),
    ),
    el("div", { class: "form-grid" },
      field("代码字体", codeFont, `留空使用默认：${MONO_FALLBACK}。填写本机已安装的字体名，缺失时自动回退。`),
    ),
    el("h3", { class: "settings-heading" }, "网络"),
    el("div", { class: "form-grid two" },
      field("默认超时（秒）", timeout),
      field("HTTP 代理", proxy, "留空使用系统代理，例如 http://127.0.0.1:7890"),
      field("跟随重定向", el("label", { class: "checkbox-row" }, follow, el("span", {}, "默认跟随 3xx 重定向")), "也可以在单个请求中覆盖"),
      field("校验 TLS 证书", el("label", { class: "checkbox-row" }, verify, el("span", {}, "关闭后允许自签名证书")), "仅在你信任目标服务时关闭"),
      field("自定义 TLS", button("管理证书…", openTLSProfiles), "按 HTTPS 源配置自定义 CA 和客户端证书"),
    ),
    el("h3", { class: "settings-heading" }, "数据"),
    el("div", { class: "form-grid" },
      field("数据目录", el("div", { class: "inline-field" }, dataDirInput,
        button("打开", async () => {
          try { await call("OpenDataDir"); } catch (err) { toast(err.message, "error"); }
        })),
        "集合、环境、历史都保存在本机，不经过任何服务器"),
      field("工作区备份", el("div", { class: "inline-field" },
        button("导出加密备份…", () => openWorkspaceBackup(actions, false)),
        button("从备份恢复…", () => openWorkspaceBackup(actions, true))),
        "备份包含集合、环境、历史、Cookie 和标签页草稿。请保管备份密码。"),
      field("Cookie", button("管理 Cookie…", openCookieManager)),
    ),
    el("p", { class: "muted small" }, `PostGo ${state.version || ""} · 本地优先的 API 调试客户端`),
  );

  const dialog = modal({
    title: "设置",
    subtitle: "PostGo 设置保存在本机",
    width: "620px",
    body,
    actions: [
      { label: "取消" },
      {
        label: "保存",
        variant: "primary",
        onClick: async ({ close }) => {
          const next = {
            ...settings,
            timeoutSec: Math.max(1, Math.round(Number(timeout.value) || 30)),
            maxHistory: Math.max(20, Math.round(Number(maxHistory.value) || 200)),
            proxyUrl: proxy.value.trim(),
            followRedirects: follow.checked,
            verifyTLS: verify.checked,
            theme: theme.value,
            codeFont: codeFont.value.trim(),
          };
          try {
            await call("SaveSettings", next);
            state.settings = next;
            applyTheme(next.theme);
            applyCodeFont(next.codeFont);
            actions.refreshTitlebar?.();
            toast("设置已保存", "success");
            close();
          } catch (err) {
            toast(err.message || "保存失败", "error");
          }
        },
      },
    ],
  });
  return dialog;
}

function openWorkspaceBackup(actions, restore) {
  const password = input("", { type: "password", autocomplete: restore ? "current-password" : "new-password" });
  const repeat = restore ? null : input("", { type: "password", autocomplete: "new-password" });
  const error = el("p", { class: "field-error", role: "status" });
  let busy = false;
  modal({
    title: restore ? "恢复工作区备份" : "导出工作区备份",
    body: el("div", { class: "form" },
      restore ? el("p", {}, "恢复将替换当前工作区、历史和草稿。") : null,
      field("备份密码", password),
      repeat ? field("再次输入密码", repeat) : null,
      error),
    actions: [{
      label: restore ? "选择备份并恢复…" : "选择备份位置…",
      variant: restore ? "danger" : "primary",
      onClick: async ({ close, event }) => {
        if (busy) return;
        if (!password.value || repeat && (new TextEncoder().encode(password.value).length < 8 || repeat.value !== password.value)) {
          error.textContent = restore ? "请输入备份密码" : "密码至少需要 8 字节，且两次输入须一致";
          return;
        }
        const submit = event.currentTarget;
        busy = submit.disabled = true;
        error.textContent = "";
        try {
          if (await actions.workspaceBackup(restore, password.value)) {
            password.value = "";
            if (repeat) repeat.value = "";
            close();
            if (!restore) toast("工作区备份已导出", "success");
          }
        } catch (err) {
          error.textContent = err.message || "备份操作失败";
        } finally {
          busy = submit.disabled = false;
        }
      },
    }, { label: "取消" }],
  });
}

function openCookieManager() {
  const domain = select([{ value: "", label: "全部域" }], "", render);
  const list = el("div");
  let cookies = [];

  async function refresh() {
    try {
      cookies = (await call("CookieEntries")) || [];
      const selected = domain.value;
      clear(domain);
      domain.append(el("option", { value: "" }, "全部域"));
      for (const name of [...new Set(cookies.map((cookie) => cookie.domain))].sort()) {
        domain.append(el("option", { value: name }, name));
      }
      domain.value = [...domain.options].some((option) => option.value === selected) ? selected : "";
      render();
    } catch (err) {
      list.textContent = err.message || "无法读取 Cookie";
    }
  }

  async function change(cookie, response) {
    try {
      await call(response ? "EditCookie" : "DeleteCookie", cookie.domain, cookie.path, cookie.name,
        ...(response ? [response.value] : []));
      await refresh();
    } catch (err) {
      toast(err.message || "无法更新 Cookie", "error");
    }
  }

  function render() {
    clear(list);
    const visible = cookies.filter((cookie) => !domain.value || cookie.domain === domain.value);
    if (!visible.length) {
      list.append(el("p", { class: "muted" }, "没有 Cookie。"));
      return;
    }
    const table = el("table", { class: "data-table cookie-manager-table" },
      el("thead", {}, el("tr", {}, ...["名称", "域", "路径", "值", "操作"].map((label) => el("th", {}, label)))));
    const rows = el("tbody");
    for (const cookie of visible) {
      const value = input(cookie.value, { type: "text", "aria-label": `${cookie.name} 的值` });
      rows.append(el("tr", {},
        el("td", { class: "mono wrap" }, cookie.name),
        el("td", { class: "mono wrap" }, cookie.domain),
        el("td", { class: "mono wrap" }, cookie.path),
        el("td", {}, value),
        el("td", {}, el("div", { class: "inline-field" },
          button("保存", () => change(cookie, value), { variant: "ghost" }),
          button("删除", () => change(cookie, null), { variant: "ghost" })))));
    }
    table.append(rows);
    list.append(table);
  }

  modal({
    title: "管理 Cookie",
    width: "820px",
    body: el("div", { class: "form" },
      el("div", { class: "inline-field" },
        field("域", domain),
        button("清空全部", async () => {
          if (!cookies.length) return;
          if (!(await confirmDialog({ title: "清空 Cookie", message: "确定清空全部已保存的 Cookie 吗？", confirmText: "清空", danger: true }))) return;
          try {
            await call("ClearCookies");
            toast("已清空全部 Cookie", "info");
            await refresh();
          } catch (err) {
            toast(err.message || "无法清空 Cookie", "error");
          }
        }, { variant: "ghost" })),
      list),
    actions: [{ label: "关闭" }],
  });
  refresh();
}

async function openTLSProfiles() {
  let profiles;
  try {
    profiles = await call("TLSProfiles") || [];
  } catch (err) {
    toast(err.message || "无法读取 TLS 配置", "error");
    return;
  }
  const form = el("div", { class: "form" });
  const rows = el("div", { class: "form" });
  const error = el("p", { class: "field-error", role: "status" });
  form.append(rows, button("添加 HTTPS 源", () => { profiles.push({}); render(); }), error);

  function render() {
    clear(rows);
    for (const profile of profiles) {
      const origin = input(profile.origin || "", { placeholder: "https://api.example.com:8443" });
      const ca = textarea(profile.ca || "", { rows: 3, spellcheck: false });
      const cert = textarea(profile.clientCertificate || "", { rows: 3, spellcheck: false });
      const key = textarea(profile.clientKey || "", { rows: 3, spellcheck: false });
      function sync() {
        profile.origin = origin.value.trim();
        profile.ca = ca.value.trim();
        profile.clientCertificate = cert.value.trim();
        profile.clientKey = key.value.trim();
      }
      for (const field of [origin, ca, cert, key]) field.addEventListener("input", sync);
      rows.append(el("fieldset", { class: "form" },
        field("HTTPS 源", origin),
        field("CA 证书 PEM", ca),
        field("客户端证书链 PEM", cert),
        field("客户端私钥 PEM", key),
        button("移除此配置", () => { profiles = profiles.filter((item) => item !== profile); render(); }, { variant: "ghost" })));
    }
  }

  render();
  modal({
    title: "自定义 TLS 证书",
    width: "680px",
    body: form,
    actions: [
      { label: "取消" },
      { label: "保存", variant: "primary", onClick: async ({ close, event }) => {
        const submit = event.currentTarget;
        submit.disabled = true;
        try {
          await call("SaveTLSProfiles", profiles);
          toast("TLS 配置已保存", "success");
          close();
        } catch (err) {
          error.textContent = err.message || "保存失败";
        } finally {
          submit.disabled = false;
        }
      } },
    ],
  });
}

export function openEnvironmentEditor(env, actions) {
  const existing = !!env;
  const data = existing
    ? { id: env.id, name: env.name, variables: env.variables.map((row) => ({ ...row })) }
    : { id: "", name: "新环境", variables: [] };
  const name = input(data.name);
  const tablet = variableTable(data.variables);
  const body = el("div", { class: "settings" },
    field("环境名称", name),
    el("div", { class: "panel-toolbar" },
      el("span", { class: "panel-toolbar-title" }, "变量"),
      el("span", { class: "panel-hint" }, "在请求中使用 {{变量名}} 引用"),
    ),
    tablet.node,
  );
  const actionsList = [
    { label: "取消" },
    {
      label: "保存",
      variant: "primary",
      onClick: async ({ close }) => {
        try {
          const saved = await call("SaveEnvironment", {
            id: data.id,
            name: name.value.trim() || "新环境",
            variables: tablet.rows,
          });
          await actions.refreshEnvironments();
          toast(`环境「${saved.name}」已保存`, "success");
          close();
        } catch (err) {
          toast(err.message || "保存失败", "error");
        }
      },
    },
  ];
  if (existing) {
    actionsList.unshift({
      label: "删除",
      variant: "danger",
      onClick: async ({ close }) => {
        if (!(await confirmDialog({ title: "删除环境", message: `确定删除环境「${data.name}」吗？`, confirmText: "删除", danger: true }))) return;
        try {
          await call("DeleteEnvironment", data.id);
          await actions.refreshEnvironments();
          toast("环境已删除", "success");
          close();
        } catch (err) {
          toast(err.message || "删除失败", "error");
        }
      },
    });
  }
  return modal({
    title: existing ? "编辑环境" : "新建环境",
    width: "660px",
    body,
    actions: actionsList,
  });
}

export function openGlobals(actions) {
  const rows = state.globals.map((row) => ({ ...row }));
  const tablet = variableTable(rows);
  const body = el("div", { class: "settings" },
    el("p", { class: "muted" }, "全局变量在所有环境中可用，优先级低于环境和集合变量。"),
    tablet.node,
  );
  return modal({
    title: "全局变量",
    width: "640px",
    body,
    actions: [
      { label: "取消" },
      {
        label: "保存",
        variant: "primary",
        onClick: async ({ close }) => {
          try {
            await call("SaveGlobals", tablet.rows);
            await actions.refreshEnvironments();
            toast("全局变量已保存", "success");
            close();
          } catch (err) {
            toast(err.message || "保存失败", "error");
          }
        },
      },
    ],
  });
}

export function openCollectionEditor(collection, actions) {
  const data = {
    ...collection,
    variables: (collection.variables || []).map((row) => ({ ...row })),
  };
  const name = input(data.name);
  const description = textarea(data.description || "", { rows: 3, placeholder: "集合说明（可选）" });
  const tablet = variableTable(data.variables);
  const body = el("div", { class: "settings" },
    el("div", { class: "form-grid two" },
      field("集合名称", name),
      field("说明", description),
    ),
    el("div", { class: "panel-toolbar" },
      el("span", { class: "panel-toolbar-title" }, "集合变量"),
      el("span", { class: "panel-hint" }, "优先级：环境 > 集合 > 全局"),
    ),
    tablet.node,
  );
  return modal({
    title: "编辑集合",
    width: "660px",
    body,
    actions: [
      { label: "取消" },
      {
        label: "保存",
        variant: "primary",
        onClick: async ({ close }) => {
          try {
            await call("UpdateCollection", {
              ...data,
              name: name.value.trim() || data.name,
              description: description.value,
              variables: tablet.rows,
            });
            await actions.refreshCollections();
            toast("集合已保存", "success");
            close();
          } catch (err) {
            toast(err.message || "保存失败", "error");
          }
        },
      },
    ],
  });
}

export function chooseTarget({ title = "选择位置", showName = true, name = "", defaultCollectionID = "", defaultParentID = "" } = {}) {
  return new Promise((resolve) => {
    let collections = state.collections;
    let settled = false;
    const nameInput = input(name, { placeholder: "请求名称" });
    const collectionSelect = el("select", { class: "select" });
    const folderSelect = el("select", { class: "select" });
    const error = el("p", { class: "field-error" });
    const emptyBox = el("div", { class: "target-empty" });

    function fillCollections(selectID) {
      clear(collectionSelect);
      for (const collection of collections) {
        collectionSelect.append(el("option", { value: collection.id, selected: collection.id === selectID }, collection.name));
      }
      const current = collections.find((collection) => collection.id === collectionSelect.value) || collections[0];
      fillFolders(current, defaultParentID);
    }

    function fillFolders(collection, parentID) {
      clear(folderSelect);
      folderSelect.append(el("option", { value: "" }, "集合根目录"));
      if (!collection) return;
      function walk(items, depth) {
        for (const item of items || []) {
          if (item.kind === "folder") {
            folderSelect.append(el("option", { value: item.id, selected: item.id === parentID }, "　".repeat(depth) + item.name));
            walk(item.items, depth + 1);
          }
        }
      }
      walk(collection.items, 0);
      if (parentID && ![...folderSelect.options].some((option) => option.value === parentID)) {
        folderSelect.value = "";
      }
    }

    collectionSelect.addEventListener("change", () => {
      const collection = collections.find((item) => item.id === collectionSelect.value);
      fillFolders(collection, "");
    });

    if (collections.length) {
      fillCollections(defaultCollectionID);
      emptyBox.style.display = "none";
    } else {
      collectionSelect.style.display = "none";
      folderSelect.style.display = "none";
      emptyBox.append(
        el("p", { class: "muted" }, "还没有集合。先创建一个集合来保存请求。"),
        button("新建集合", async () => {
          try {
            const collection = await call("CreateCollection", "我的集合");
            state.collections.push(collection);
            collections = state.collections;
            collectionSelect.style.display = "";
            folderSelect.style.display = "";
            emptyBox.style.display = "none";
            fillCollections(collection.id);
          } catch (err) {
            toast(err.message || "创建失败", "error");
          }
        }, { variant: "primary" }),
      );
    }

    const body = el("div", { class: "form" },
      showName ? field("请求名称", nameInput) : null,
      el("div", { class: "form-grid two" },
        field("集合", collectionSelect),
        field("文件夹", folderSelect),
      ),
      emptyBox,
      error,
    );

    const dialog = modal({
      title,
      width: "520px",
      body,
      actions: [
        { label: "取消", onClick: ({ close }) => { settled = true; close(); resolve(null); } },
        {
          label: "确定",
          variant: "primary",
          onClick: ({ close }) => {
            if (!collections.length) {
              error.textContent = "请先创建集合";
              return;
            }
            if (showName && !nameInput.value.trim()) {
              error.textContent = "请求名称不能为空";
              nameInput.focus();
              return;
            }
            settled = true;
            const target = {
              collectionID: collectionSelect.value,
              parentID: folderSelect.value,
              name: showName ? nameInput.value.trim() : name,
            };
            close();
            resolve(target);
          },
        },
      ],
      onClose: () => { if (!settled) resolve(null); },
    });
    setTimeout(() => (showName ? nameInput : collectionSelect).focus(), 50);
    return dialog;
  });
}

export function openCurlImport(text, currentTab, actions) {
  let parsed = null;
  const area = el("textarea", {
    class: "textarea code-input curl-import-text",
    spellcheck: "false",
    placeholder: "curl 'https://api.example.com/users' -H 'Accept: application/json'",
    value: text || "",
  });
  const preview = el("div", { class: "curl-preview" });
  const warningBox = el("div", { class: "curl-warnings" });
  const errorBox = el("p", { class: "field-error" });
  const importNew = { label: "导入为新请求", variant: "primary", icon: "plus", disabled: true };
  const replace = { label: "替换当前请求", icon: "refresh", disabled: !currentTab };

  const dialog = modal({
    title: "导入 cURL",
    subtitle: "支持 bash / zsh / Windows CMD 复制出来的命令",
    width: "720px",
    body: el("div", { class: "form" },
      field("cURL 命令", area),
      el("div", { class: "curl-toolbar" },
        button("解析命令", () => parse(), { variant: "ghost", icon: "play", iconSize: 14 }),
        el("span", { class: "muted small" }, "粘贴后按 Ctrl/⌘ + Enter 也可解析"),
      ),
      errorBox,
      preview,
      warningBox,
    ),
    actions: [
      { label: "取消" },
      { ...replace, onClick: async ({ close }) => {
        if (!parsed || !currentTab) return;
        actions.replaceWithCurl(currentTab, parsed.request);
        close();
      } },
      { ...importNew, onClick: async ({ close }) => {
        if (!parsed) return;
        actions.openCurlRequest(parsed.request);
        close();
      } },
    ],
  });

  async function parse() {
    errorBox.textContent = "";
    const raw = area.value.trim();
    if (!raw) {
      errorBox.textContent = "请粘贴 cURL 命令";
      return;
    }
    try {
      const result = await call("ParseCurl", raw);
      parsed = result;
      renderPreview(result);
    } catch (err) {
      parsed = null;
      clear(preview);
      clear(warningBox);
      errorBox.textContent = err.message || "解析失败";
      if (dialog.footer) {
        dialog.footer.children[2].disabled = true;
        dialog.footer.children[1].disabled = true;
      }
    }
  }

  function renderPreview(result) {
    clear(preview);
    clear(warningBox);
    const request = result.request;
    preview.append(el("div", { class: "curl-preview-card" },
      el("div", { class: "curl-preview-line" },
        el("span", { class: "method-tag " + methodClass(request.method) }, request.method),
        el("span", { class: "mono curl-url" }, request.url || "(无 URL)"),
      ),
      el("div", { class: "curl-preview-meta" },
        `${(request.headers || []).filter((h) => h.enabled).length} 个请求头`,
        request.body?.type && request.body.type !== "none" ? ` · Body: ${request.body.type}` : "",
        request.auth?.type && request.auth.type !== "none" ? ` · Auth: ${request.auth.type}` : "",
        (request.params || []).length ? ` · ${request.params.length} 个参数` : "",
      ),
    ));
    if (result.warnings?.length) {
      warningBox.append(el("div", { class: "warning-title" }, icon("warning", 14), "导入提示"));
      for (const warning of result.warnings) warningBox.append(el("div", { class: "warning-line" }, warning));
    }
    // The modal action labels are stateful objects; update the buttons.
    const buttons = dialog.footer?.querySelectorAll("button");
    if (buttons?.length >= 3) {
      buttons[1].disabled = !currentTab;
      buttons[2].disabled = false;
    }
  }

  area.addEventListener("input", () => {
    parsed = null;
    clear(preview);
    clear(warningBox);
    errorBox.textContent = "";
    if (dialog.footer?.children.length >= 3) {
      dialog.footer.children[1].disabled = true;
      dialog.footer.children[2].disabled = true;
    }
  });
  area.addEventListener("keydown", (event) => {
    if ((event.metaKey || event.ctrlKey) && event.key === "Enter") {
      event.preventDefault();
      parse();
    }
  });
  if (text) setTimeout(parse, 80);
  return dialog;
}

export function openCurlExport(request, collectionID, actions, fileVars = {}, itemId = "", environmentOverride) {
  const options = { shell: "bash", resolve: false, defaults: false };
  const shell = select([
    { value: "bash", label: "Bash / zsh" },
    { value: "cmd", label: "Windows CMD" },
    { value: "powershell", label: "PowerShell" },
  ], options.shell, () => {});
  const resolve = el("input", { type: "checkbox", checked: false });
  const defaults = el("input", { type: "checkbox", checked: false });
  const output = el("textarea", { class: "textarea code-input curl-output", readonly: "readonly", spellcheck: "false" });
  const error = el("p", { class: "field-error" });

  let generation = 0;
  async function generate() {
    error.textContent = "";
    const mine = ++generation;
    try {
      const text = await call("GenerateCurl", request, {
        itemId,
        collectionId: collectionID || "",
        environmentId: environmentOverride ?? (state.activeEnvironment || ""),
        exactEnvironment: true,
        fileVars,
        resolve: resolve.checked,
        defaults: defaults.checked,
        shell: shell.value,
      });
      if (mine === generation) output.value = text;
    } catch (err) {
      if (mine === generation) error.textContent = err.message || "生成失败";
    }
  }
  shell.addEventListener("change", generate);
  resolve.addEventListener("change", generate);
  defaults.addEventListener("change", generate);

  const dialog = modal({
    title: "复制为 cURL",
    width: "720px",
    body: el("div", { class: "form" },
      el("div", { class: "form-grid three" },
        field("Shell", shell),
        field("变量", el("label", { class: "checkbox-row" }, resolve, el("span", {}, "解析 {{变量}}"))),
        field("默认头", el("label", { class: "checkbox-row" }, defaults, el("span", {}, "包含 Accept / 压缩"))),
      ),
      el("label", { class: "field" }, el("span", { class: "field-label" }, "命令"), output),
      error,
    ),
    actions: [
      { label: "关闭" },
      { label: "复制", variant: "primary", icon: "copy", onClick: () => copyOutput() },
    ],
  });

  async function copyOutput() {
    const ok = await copyText(output.value);
    toast(ok ? "cURL 命令已复制" : "复制失败", ok ? "success" : "error");
  }
  setTimeout(generate, 40);
  return dialog;
}

export function openAPIImport(actions, format = "postman") {
  const labels = {
    postman: ["Postman", "支持 Collection v2.1、Environment 和「Export Data」JSON"],
    openapi: ["OpenAPI / Swagger", "支持 OpenAPI 3.x 和 Swagger 2.0 的 YAML 或 JSON"],
    har: ["HAR", "导入捕获的请求。文件可能包含 Cookie 和授权头。"],
    insomnia: ["Insomnia", "导入 JSON v4 的工作区、文件夹、请求和环境。"],
  };
  const [name, description] = labels[format];
  const area = el("textarea", {
    class: "textarea code-input postman-import-text",
    spellcheck: "false",
    placeholder: "粘贴文档内容，或从文件导入",
  });
  const resultBox = el("div", { class: "import-result" });
  const error = el("p", { class: "field-error" });
  let imported = false;

  const dialog = modal({
    title: "导入 " + name,
    subtitle: description,
    width: "720px",
    body: el("div", { class: "form" },
      el("div", { class: "inline-actions" },
        button("选择文件…", async () => {
          try {
            const opened = await call("OpenFile", format);
            if (opened.path) {
              area.value = opened.content;
              error.textContent = "";
              resultBox.textContent = "已读取 " + opened.path;
            }
          } catch (err) {
            toast(err.message || "读取失败", "error");
          }
        }, { variant: "ghost", icon: "folder" }),
        el("span", { class: "muted small" }, "或直接粘贴内容"),
      ),
      area,
      error,
      resultBox,
    ),
    actions: [
      { label: "取消" },
      {
        label: "导入",
        variant: "primary",
        icon: "import",
        onClick: async ({ close, event }) => {
          if (imported) {
            close();
            return;
          }
          error.textContent = "";
          if (!area.value.trim()) {
            error.textContent = "请选择文件或粘贴内容";
            return;
          }
          const submit = event.currentTarget;
          submit.disabled = true;
          try {
            const result = format === "postman"
              ? await call("ImportPostmanText", area.value)
              : await call("ImportSpecification", format, area.value);
            const count = (result.collections?.length || 0) + (result.environments?.length || 0);
            if (!count) {
              error.textContent = "没有导入任何内容";
              return;
            }
            imported = true;
            await actions.afterImport(result);
            resultBox.textContent = `已导入 ${result.collections?.length || 0} 个集合、${result.environments?.length || 0} 个环境` +
              (result.warnings?.length ? `，${result.warnings.length} 条提示` : "");
            if (result.warnings?.length) {
              resultBox.append(el("div", { class: "warning-title" }, icon("warning", 14), "提示"));
              for (const warning of result.warnings) resultBox.append(el("div", { class: "warning-line" }, warning));
              dialog.footer.lastElementChild.textContent = "完成";
            } else {
              toast(name + " 数据已导入", "success");
              dialog.close();
            }
          } catch (err) {
            error.textContent = err.message || "导入失败";
          } finally {
            submit.disabled = false;
          }
        },
      },
    ],
  });
  return dialog;
}

export function openHelp() {
  const shortcuts = [
    ["⌘/Ctrl + Enter", "发送当前请求"],
    ["⌘/Ctrl + S", "保存请求或 .http 文件"],
    ["⌘/Ctrl + N", "新建请求"],
    ["⌘/Ctrl + Shift + N", "新建 .http 文件"],
    ["⌘/Ctrl + O", "打开 .http 文件"],
    ["⌘/Ctrl + K", "聚焦侧栏搜索"],
    ["⌘/Ctrl + W", "关闭当前标签页"],
    ["⌘/Ctrl + ,", "打开设置"],
  ];
  const body = el("div", { class: "settings" },
    el("h3", { class: "settings-heading" }, "键盘快捷键"),
    el("table", { class: "data-table" },
      el("tbody", {}, shortcuts.map(([key, label]) => el("tr", {}, el("td", { class: "mono short-key" }, key), el("td", {}, label)))),
    ),
    el("h3", { class: "settings-heading" }, ".http 文件"),
    el("div", { class: "help-list" },
      el("p", {}, "用 ### 分隔请求，# @name 命名，@var = value 定义文件变量，{{var}} 引用变量。"),
      el("p", {}, "请求体前后留一个空行；支持 < file.json 从文件读取请求体。"),
      el("p", {}, "支持 # @no-redirect、# @no-cookie-jar、# @no-log、# @timeout 5000、# @insecure。"),
      el("p", {}, "响应处理脚本 > {% ... %} 会被保留但不执行。"),
    ),
    el("h3", { class: "settings-heading" }, "变量"),
    el("div", { class: "help-list" },
      el("p", {}, "优先级：文件变量 > 环境 > 集合 > 全局。支持 {{$uuid}}、{{$timestamp}}、{{$randomInt}} 等动态变量。"),
    ),
  );
  return modal({ title: "帮助", width: "620px", body, actions: [{ label: "关闭", variant: "primary" }] });
}

function variableTable(rows) {
  const wrap = el("div", { class: "var-editor" });
  const table = el("table", { class: "kv-table" },
    el("thead", {}, el("tr", {},
      el("th", { class: "kv-check" }, ""),
      el("th", {}, "变量名"),
      el("th", {}, "值"),
      el("th", {}, "机密"),
      el("th", { class: "kv-actions" }, ""),
    )),
  );
  const tbody = el("tbody");
  table.append(tbody);
  for (const row of rows) addRow(row);
  const add = button("添加变量", () => {
    const row = newRow({ enabled: true });
    rows.push(row);
    addRow(row);
  }, { variant: "ghost", icon: "plus", iconSize: 14 });
  wrap.append(table, el("div", { class: "var-add" }, add));

  function addRow(row) {
    const tr = el("tr", { class: "kv-row" + (row.enabled ? "" : " disabled") });
    const check = el("input", {
      type: "checkbox",
      checked: row.enabled,
      onChange: (event) => {
        row.enabled = event.target.checked;
        tr.classList.toggle("disabled", !row.enabled);
      },
    });
    const key = input(row.key || "", { class: "kv-input mono", placeholder: "变量名" });
    key.addEventListener("input", () => { row.key = key.value; });
    const value = input(row.value || "", { class: "kv-input mono", placeholder: "值",
      type: row.secret ? "password" : "text", autocomplete: row.secret ? "new-password" : "off" });
    value.addEventListener("input", () => { row.value = value.value; });
    const reveal = iconButton("eye", "显示或隐藏机密值", () => {
      value.type = value.type === "password" ? "text" : "password";
    }, { disabled: !row.secret });
    const secret = el("input", {
      type: "checkbox", checked: !!row.secret, "aria-label": "标记为机密变量",
      onChange: (event) => {
        row.secret = event.target.checked;
        reveal.disabled = !row.secret;
        value.type = row.secret ? "password" : "text";
      },
    });
    tr.append(
      el("td", { class: "kv-check" }, check),
      el("td", {}, key),
      el("td", {}, el("div", { class: "inline-field" }, value, reveal)),
      el("td", { class: "kv-check" }, secret),
      el("td", { class: "kv-actions" }, iconButton("close", "删除变量", () => {
        const index = rows.indexOf(row);
        if (index >= 0) rows.splice(index, 1);
        tr.remove();
      })),
    );
    tbody.append(tr);
  }
  return { node: wrap, rows };
}
