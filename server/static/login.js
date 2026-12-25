const daylight = document.querySelector('link[href="/static/login-light.css"]');
const themeMedia = { light: "all", dark: "not all", auto: "(prefers-color-scheme: light)" };
const themeKey = "ocpilot.login.theme";

let saved;
try {
  saved = localStorage.getItem(themeKey);
} catch (error) {
  console.warn("无法读取登录页主题", error);
}
// 在解析登录页内容前确定主题，避免刷新时从系统配色过渡到手动配色。
const initialTheme = saved === "light" || saved === "dark" ? saved : "auto";
daylight.media = themeMedia[initialTheme];

document.addEventListener("DOMContentLoaded", () => {
  const theme = document.querySelector('.login-theme');
  theme.querySelector(`[value="${initialTheme}"]`).checked = true;
  theme.hidden = false;
  theme.addEventListener("change", event => {
    const value = event.target.value;
    daylight.media = themeMedia[value];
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
