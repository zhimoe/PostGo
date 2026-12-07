const media = window.matchMedia ? window.matchMedia("(prefers-color-scheme: dark)") : null;
let current = "system";

export function applyTheme(theme) {
  current = ["light", "dark", "system"].includes(theme) ? theme : "system";
  const dark = current === "dark" || (current === "system" && !!media?.matches);
  document.documentElement.dataset.theme = dark ? "dark" : "light";
  document.documentElement.style.colorScheme = dark ? "dark" : "light";
}

media?.addEventListener?.("change", () => {
  if (current === "system") applyTheme("system");
});

export function themeLabel(theme) {
  return theme === "light" ? "浅色" : theme === "dark" ? "深色" : "跟随系统";
}

export function resolvedDark() {
  return document.documentElement.dataset.theme === "dark";
}
