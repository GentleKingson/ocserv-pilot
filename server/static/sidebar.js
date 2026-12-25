// 控制台所有页面（含修改密码）在首屏布局前恢复侧栏宽度。
const sidebarKey = "ocpilot.sidebar";
const narrowDesktop = matchMedia("(max-width: 1050px)");
const root = document.documentElement;
let preference;
try {
  preference = localStorage.getItem(sidebarKey);
} catch (error) {
  console.warn("无法读取侧栏偏好", error);
}

function updateSidebar() {
  const compact = preference === "compact" || (preference !== "expanded" && narrowDesktop.matches);
  root.classList.toggle("compact", compact);
  const toggle = document.querySelector(".sidebar-toggle");
  if (!toggle) return;
  toggle.setAttribute("aria-expanded", String(!compact));
  toggle.title = compact ? "展开侧栏" : "收起侧栏";
  toggle.setAttribute("aria-label", toggle.title);
  toggle.hidden = false;
}
updateSidebar();
narrowDesktop.addEventListener("change", updateSidebar);

document.addEventListener("DOMContentLoaded", () => {
  updateSidebar();
  document.querySelector(".sidebar-toggle").addEventListener("click", () => {
    preference = root.classList.contains("compact") ? "expanded" : "compact";
    updateSidebar();
    try {
      localStorage.setItem(sidebarKey, preference);
    } catch (error) {
      console.warn("无法保存侧栏偏好", error);
    }
  });

  for (const link of document.querySelectorAll("#sidebar nav a")) {
    link.addEventListener("mouseenter", () => link.classList.remove("dismissed"));
    link.addEventListener("focus", () => link.classList.remove("dismissed"));
  }
  document.addEventListener("keydown", event => {
    if (event.key === "Escape") {
      document.querySelectorAll(".compact nav a:is(:hover,:focus-visible)").forEach(link => link.classList.add("dismissed"));
    }
  });
});
