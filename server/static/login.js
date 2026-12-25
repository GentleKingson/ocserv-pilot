const daylight = document.querySelector('link[href="/static/login-light.css"]');
const systemDark = matchMedia("(prefers-color-scheme: dark)");
const themeKey = "ocpilot.login.theme";

let saved;
try {
  saved = localStorage.getItem(themeKey);
} catch (error) {
  console.warn("无法读取登录页主题", error);
}
// 在解析登录页内容前确定主题，避免刷新时从系统配色过渡到手动配色。
let mode = saved === "light" || saved === "dark" ? saved : "auto";
let themeTimer;

function applyTheme() {
  clearTimeout(themeTimer);
  let dark = mode === "dark";
  if (mode === "auto") {
    const now = new Date();
    const hour = now.getHours();
    const daytime = hour >= 6 && hour < 18;
    dark = systemDark.matches || !daytime;

    // 用本地日历确定下一次切换时间，跨夏令时也按当地钟点触发。
    const next = new Date(now);
    if (hour >= 18) next.setDate(next.getDate() + 1);
    next.setHours(daytime ? 18 : 6, 0, 0, 0);
    themeTimer = setTimeout(applyTheme, next - now);
  }
  const media = dark ? "not all" : "all";
  if (daylight.media !== media) daylight.media = media;
}
applyTheme();
systemDark.addEventListener("change", applyTheme);
window.addEventListener("pageshow", applyTheme);
window.addEventListener("focus", applyTheme);
document.addEventListener("resume", applyTheme);
document.addEventListener("visibilitychange", () => {
  if (!document.hidden) applyTheme();
});

document.addEventListener("DOMContentLoaded", () => {
  const theme = document.querySelector('.login-theme');
  theme.querySelector(`[value="${mode}"]`).checked = true;
  theme.hidden = false;
  theme.addEventListener("change", event => {
    const value = event.target.value;
    // 跨两格时直接切换选中标记，避免滑块短暂盖住中间的月亮。
    theme.classList.toggle("skip-middle", mode !== "dark" && value !== "dark");
    mode = value;
    applyTheme();
    try {
      if (value === "auto") localStorage.removeItem(themeKey);
      else localStorage.setItem(themeKey, value);
    } catch (error) {
      console.warn("无法保存登录页主题", error);
    }
  });

  const password = document.querySelector('[name="password"]');
  if (!password) return;
  const toggle = document.querySelector('.login-field button');

  function showPassword(visible) {
    password.type = visible ? "text" : "password";
    toggle.setAttribute("aria-pressed", visible);
  }

  toggle.hidden = false;
  toggle.addEventListener("click", () => showPassword(password.type === "password"));
  password.form.addEventListener("submit", () => showPassword(false));
  window.addEventListener("pagehide", () => showPassword(false));
});
