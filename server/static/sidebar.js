// 控制台所有页面（含修改密码）在首屏布局前恢复侧栏宽度。
const sidebarKey = "ocpilot.sidebar";
const narrowDesktop = matchMedia("(max-width: 1050px)");
const root = document.documentElement;
const mobileNav = matchMedia("(max-width: 760px)");
root.classList.add("drawer-ready");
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

// DOM 解析完就显示顶栏，不等 defer 的图表和页面脚本。
document.addEventListener("readystatechange", () => {
  if (document.readyState !== "interactive") return;
  setupDrawer();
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

// 手机与桌面共用导航和退出表单，抽屉开合不写入桌面偏好。
function setupDrawer() {
  const drawer = document.querySelector("#drawer");
  const sidebar = document.querySelector("#sidebar");
  const toggle = document.querySelector(".drawer-toggle");
  const account = document.querySelector(".account");
  const form = account.querySelector("form");
  let drag;

  function layout() {
    drawer.close();
    resetDrag();
    if (mobileNav.matches) {
      drawer.append(sidebar);
      sidebar.append(form);
    } else {
      drawer.after(sidebar);
      account.append(form);
    }
  }
  layout();
  mobileNav.addEventListener("change", layout);

  toggle.addEventListener("click", () => {
    drawer.showModal();
    sidebar.scrollTop = 0;
    toggle.setAttribute("aria-expanded", "true");
  });
  drawer.addEventListener("close", () => {
    if (!drawer.open) toggle.setAttribute("aria-expanded", "false");
    resetDrag();
  });
  drawer.addEventListener("click", event => {
    if (event.target === drawer || event.target.closest(".drawer-close, a")) drawer.close();
  });
  window.addEventListener("pagehide", () => drawer.close());

  function resetDrag() {
    drag = null;
    sidebar.style.transform = "";
    drawer.style.removeProperty("--shade");
    drawer.classList.remove("dragging");
  }

  sidebar.addEventListener("pointerdown", event => {
    if (!event.isPrimary || event.pointerType === "mouse") return;
    drag = { id: event.pointerId, x: event.clientX, y: event.clientY, time: event.timeStamp };
  });
  sidebar.addEventListener("pointermove", event => {
    if (event.pointerId !== drag?.id) return;
    const dx = drag.x - event.clientX;
    if (!drawer.classList.contains("dragging")) {
      if (Math.abs(dx) < 8) return;
      if (dx < 0 || dx < Math.abs(event.clientY - drag.y)) {
        drag = null;
        return;
      }
      // 只在确认左滑后接管指针，让轻触链接和垂直滚动保持原生行为。
      sidebar.setPointerCapture(event.pointerId);
      drawer.classList.add("dragging");
    }
    const distance = Math.max(0, dx);
    sidebar.style.transform = `translateX(-${distance}px)`;
    drawer.style.setProperty("--shade", Math.max(0, 1 - distance / sidebar.offsetWidth));
  });
  sidebar.addEventListener("pointerup", event => {
    if (event.pointerId !== drag?.id) return;
    const distance = drag.x - event.clientX;
    const fast = distance > 24 && distance > (event.timeStamp - drag.time) * 0.6;
    if (drawer.classList.contains("dragging") && (distance > sidebar.offsetWidth / 3 || fast)) {
      drawer.close();
    }
    resetDrag();
  });
  sidebar.addEventListener("pointercancel", resetDrag);
}
