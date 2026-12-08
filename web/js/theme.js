const media = window.matchMedia ? window.matchMedia("(prefers-color-scheme: dark)") : null;
let current = "system";

// The fallback chain is always appended so a missing custom font still
// resolves to a platform-appropriate monospace font.
export const MONO_FALLBACK = '"SF Mono", Consolas, "DuoCode", "PingFang SC", "Microsoft YaHei", "Noto Sans Mono CJK SC", "Noto Sans CJK SC", monospace';

export function applyCodeFont(font) {
  const custom = String(font || "")
    .split(",")
    .map((name) => name.trim().replace(/^["']+|["']+$/g, "").replace(/[";{}\\<>\n\r]/g, "").trim())
    .filter(Boolean)
    .map((name) => `"${name}"`);
  const stack = custom.length ? `${custom.join(", ")}, ${MONO_FALLBACK}` : MONO_FALLBACK;
  document.documentElement.style.setProperty("--font-mono", stack);
}

export function applyTheme(theme) {
  current = ["light", "dark", "system"].includes(theme) ? theme : "system";
  const dark = current === "dark" || (current === "system" && !!media?.matches);
  document.documentElement.dataset.theme = dark ? "dark" : "light";
  document.documentElement.style.colorScheme = dark ? "dark" : "light";
}

media?.addEventListener?.("change", () => {
  if (current === "system") applyTheme("system");
});
