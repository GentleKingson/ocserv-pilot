(() => {
  const dialog = document.querySelector("#server-update");
  const rc = dialog.querySelector("input");
  const status = dialog.querySelector("[role=status]");
  const error = dialog.querySelector("[role=alert]");
  const info = dialog.querySelector(".release-info");
  const install = dialog.querySelector("#install-update");
  const check = document.querySelector("#check-update");
  const diagnosis = "请在中心主机运行 sudo journalctl -u 'ocservpilot-server-upgrade@*' -b 和 sudo ocpilot doctor server。";
  let timer, watching, target = "", busy = false;

  async function request(action) {
    const body = new URLSearchParams({ action, csrf: dialog.dataset.csrf, rc: rc.checked ? "1" : "0", version: target });
    const response = await fetch("/server-upgrade", { method: "POST", body, signal: AbortSignal.timeout(12000) });
    if (response.redirected || response.status === 403) {
      if (action !== "notice") location.assign("/login");
      throw new Error("请重新登录。");
    }
    if (!response.ok) {
      const message = response.headers.get("Content-Type")?.startsWith("text/plain") && await response.text();
      throw new Error(message || "中心暂时不可用，请稍后重试。");
    }
    return response.json();
  }

  function showNotice(version) {
    check.textContent = version ? `新版 v${version}` : "检查更新";
    check.classList.toggle("has-update", Boolean(version));
    for (const toggle of document.querySelectorAll(".drawer-toggle, .sidebar-toggle")) {
      if (version) toggle.setAttribute("aria-description", `中心有新版本 v${version}`);
      else toggle.removeAttribute("aria-description");
    }
  }

  async function refreshNotice() {
    if (document.hidden || dialog.open) return;
    try {
      const result = await request("notice");
      if (!dialog.open) showNotice(result.Version);
    } catch (err) {
      console.warn("无法获取中心更新提醒", err);
    }
  }
  refreshNotice();
  document.addEventListener("visibilitychange", refreshNotice);
  setInterval(refreshNotice, 15 * 60000);

  function fail(message) {
    watching = null;
    status.textContent = "";
    error.textContent = message;
    rc.disabled = false;
    install.hidden = false;
    install.textContent = "重新检查";
    target = "";
  }

  function watch(task, deadline = Date.now() + 20 * 60000) {
    status.textContent = `正在升级至 v${task.Version}，中心重启后将自动刷新。关闭窗口不会中止升级。`;
    timer = setTimeout(async () => {
      if (Date.now() >= deadline) return fail("未能确认升级结果。" + diagnosis);
      let result;
      try {
        result = await request("status");
      } catch (err) {
        if (dialog.open && task === watching) {
          watch(task, deadline);
          status.textContent = "等待中心恢复连接…";
        }
        return;
      }
      if (!dialog.open || task !== watching) return;
      if (result.ID !== task.ID || result.Version !== task.Version) return fail("升级任务已变化。" + diagnosis);
      if (result.State === "success") return location.reload();
      if (result.State === "running") return watch(task, deadline);
      fail((result.State === "failed" ? "升级失败。" : "未能确认运行版本。") + diagnosis);
    }, 3000);
  }

  async function update(start) {
    if (busy || watching) return;
    busy = rc.disabled = install.hidden = info.hidden = true;
    error.textContent = "";
    status.textContent = start ? "正在提交升级请求…" : "正在检查更新…";
    try {
      const task = await request(start ? "start" : "status");
      if (!dialog.open) return;
      if (task.State === "running") {
        watching = task;
        watch(task);
        return;
      }
      if (task.State === "failed") error.textContent = `上次升级至 v${task.Version} 失败。` + diagnosis;
      if (task.State === "unknown") error.textContent = "上次升级结果未确认。" + diagnosis;
      const result = await request("check");
      if (!rc.checked) showNotice(result.State === "available" ? result.Version : "");
      rc.disabled = false;
      if (result.State === "current") {
        status.textContent = `没有更高版本。最新发布为 v${result.Version}。`;
        return;
      }
      target = result.Version;
      status.textContent = `发现新版本 v${target}`;
      info.querySelector(".release-notes").textContent = result.Notes || "此版本未提供更新说明。";
      install.textContent = `确认升级至 v${target}`;
      info.hidden = install.hidden = false;
    } catch (err) {
      fail(err.message + (start ? " 请先核对任务状态，勿重复提交。" : ""));
    } finally {
      busy = false;
    }
  }

  check.addEventListener("click", () => {
    document.querySelector("#drawer").close();
    dialog.showModal();
    if (!busy) rc.checked = false;
    update(false);
  });
  rc.addEventListener("change", () => update(false));
  install.addEventListener("click", () => update(Boolean(target)));
  dialog.querySelector(".secondary").addEventListener("click", () => dialog.close());
  dialog.addEventListener("close", () => {
    clearTimeout(timer);
    watching = null;
  });
})();
