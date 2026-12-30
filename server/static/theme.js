const daylight = document.getElementById("daylight");
const systemDark = matchMedia("(prefers-color-scheme: dark)");
const reducedMotion = matchMedia("(prefers-reduced-motion: reduce)");
const themeKey = "ocpilot.login.theme";

if (daylight) {
  const connection = navigator.connection;
  if (connection?.saveData || ["slow-2g", "2g", "3g"].includes(connection?.effectiveType)) {
    document.documentElement.classList.add("lite-globe");
  }
}

function readMode() {
  try {
    const saved = localStorage.getItem(themeKey);
    return saved === "light" || saved === "dark" ? saved : "auto";
  } catch (error) {
    console.warn("无法读取外观偏好", error);
    return "auto";
  }
}

// 在首屏绘制前确定配色，登录页和控制台共用原有偏好。
let mode = readMode();
let themeTimer;
let targetTheme;
let activeTransition;

function commitTheme() {
  const root = document.documentElement;
  if (!targetTheme || root.dataset.theme === targetTheme) return;
  const consolePage = document.body?.classList.contains("console");
  if (consolePage) root.classList.add("theme-switching");
  root.dataset.theme = targetTheme;
  document.dispatchEvent(new Event("themechange"));
  if (consolePage) {
    void document.body.offsetHeight;
    root.classList.remove("theme-switching");
  }
}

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
  if (daylight && daylight.media !== media) daylight.media = media;
  const color = dark ? "dark" : "light";
  if (targetTheme === color) return;
  // 首次切换后才保留两张底图，以便昼夜交叉淡化。
  if (daylight && targetTheme) document.documentElement.classList.add("both-globes");
  targetTheme = color;

  // 控制台使用整帧交叉淡化，避免背景与分隔线、图表网格线过渡错拍；登录页保留原有昼夜动画。
  if (
    document.body?.classList.contains("console") &&
    !document.hidden &&
    !reducedMotion.matches &&
    typeof document.startViewTransition === "function"
  ) {
    activeTransition?.skipTransition();
    const transition = document.startViewTransition(commitTheme);
    activeTransition = transition;
    const clear = () => {
      if (activeTransition === transition) activeTransition = null;
    };
    transition.ready.catch(() => {});
    transition.finished.then(clear, clear);
    return;
  }
  commitTheme();
}
applyTheme();
systemDark.addEventListener("change", applyTheme);

window.addEventListener("focus", applyTheme);
document.addEventListener("resume", applyTheme);
document.addEventListener("visibilitychange", () => {
  if (!document.hidden) applyTheme();
});

document.addEventListener("readystatechange", () => {
  if (document.readyState !== "interactive") return;
  const theme = document.querySelector('.theme-switch');
  theme.querySelector(`[value="${mode}"]`).checked = true;
  theme.hidden = false;
  function selectMode(value) {
    if (mode === value) return;
    // 跨两格时直接切换选中标记，避免滑块短暂盖住中间的月亮。
    theme.classList.toggle("skip-middle", mode !== "dark" && value !== "dark");
    mode = value;
    theme.querySelector(`[value="${mode}"]`).checked = true;
    applyTheme();
  }
  window.addEventListener("storage", event => {
    if (event.key === themeKey || event.key === null) selectMode(readMode());
  });
  window.addEventListener("pageshow", event => {
    if (event.persisted) {
      selectMode(readMode());
      applyTheme();
    }
  });
  theme.addEventListener("change", event => {
    const value = event.target.value;
    selectMode(value);
    try {
      if (value === "auto") localStorage.removeItem(themeKey);
      else localStorage.setItem(themeKey, value);
    } catch (error) {
      console.warn("无法保存外观偏好", error);
    }
  });
});
