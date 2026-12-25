const theme = document.querySelector('.login-theme');
const daylight = document.querySelector('link[href="/static/login-light.css"]');
const themeMedia = { light: "all", dark: "not all", auto: daylight.media };
const themeKey = "ocpilot.login.theme";

let saved;
try {
  saved = localStorage.getItem(themeKey);
} catch (error) {
  console.warn("无法读取登录页主题", error);
}
if (saved === "light" || saved === "dark") {
  theme.querySelector(`[value="${saved}"]`).checked = true;
  daylight.media = themeMedia[saved];
}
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

document.addEventListener("DOMContentLoaded", () => {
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
