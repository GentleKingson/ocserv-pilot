const $ = (selector) => document.querySelector(selector);
$(`nav a[href="${location.pathname}"]`).setAttribute("aria-current", "page");

let chart;
function draw() {
  const canvas = $("canvas");
  if (!canvas) return;
  const buckets = JSON.parse(canvas.dataset.values);
  const group = canvas.dataset.group;
  const labels = [], values = [];
  if (group) {
    // Periods is newest first. Break the line at gaps without allocating
    // one entry per missing hour for unbounded date ranges.
    const suffix = { hour: ":00Z", day: "T00:00Z", month: "-01T00:00Z" };
    let next;
    for (const bucket of buckets.reverse()) {
      const date = new Date(bucket.Label.replace(" ", "T") + suffix[group]);
      if (next && date.getTime() !== next) {
        labels.push("…");
        values.push(null);
      }
      labels.push(bucket.Label);
      values.push(bucket);
      next = group === "month" ? date.setUTCMonth(date.getUTCMonth() + 1) :
        date.setUTCHours(date.getUTCHours() + (group === "day" ? 24 : 1));
    }
  } else {
    buckets.forEach((bucket, i) => {
      labels.push(String((Number(canvas.dataset.hour) + i + 1) % 24).padStart(2, "0") + ":00");
      values.push(bucket);
    });
  }
  const css = getComputedStyle(document.documentElement);
  const dataset = (label, field, color) => ({
    label,
    borderColor: color,
    backgroundColor: color + "0a",
    pointBackgroundColor: color,
    fill: true,
    tension: 0,
    spanGaps: false,
    borderWidth: 2,
    // Keep isolated samples visible even when adjacent buckets are absent.
    pointRadius: ({ dataIndex: i }) => !values[i - 1] && !values[i + 1] ? 2 : 0,
    pointHoverRadius: 4,
    data: values.map((v) => v?.[field] ?? null),
  });
  const size = (n) => {
    const i = n > 0 ? Math.max(0, Math.floor(Math.log2(n) / 10)) : 0;
    return (
      +(n / 1024 ** i).toFixed(2) +
      " " +
      ["B", "KiB", "MiB", "GiB", "TiB", "PiB", "EiB"][i]
    );
  };
  const max = values.reduce((n, v) => Math.max(n, v?.Up ?? 0, v?.Down ?? 0), 0);
  const unit = 1024 ** Math.max(0, Math.floor(Math.log2(max || 1) / 10));
  // Allow quarter-unit ticks near a unit boundary without fractional bytes.
  const quantum = Math.max(1, unit / 4);
  const step = Math.ceil(max / quantum / 5) * quantum;
  chart = new Chart(canvas, {
    type: "line",
    data: {
      labels,
      datasets: [
        dataset("上传", "Up", css.getPropertyValue("--chart-up").trim()),
        dataset("下载", "Down", css.getPropertyValue("--chart-down").trim()),
      ],
    },
    options: {
      animation: false,
      color: css.getPropertyValue("--muted").trim(),
      font: { family: getComputedStyle(canvas).fontFamily },
      layout: { padding: { top: 6, right: 8 } },
      maintainAspectRatio: false,
      interaction: { mode: "index", intersect: false },
      plugins: {
        legend: { display: false },
        tooltip: {
          usePointStyle: true,
          padding: 10,
          callbacks: { label: (c) => c.dataset.label + " " + size(c.raw) },
        },
      },
      scales: {
        x: {
          border: { display: false },
          grid: { display: false },
          ticks: { maxRotation: 0, maxTicksLimit: 8, callback(i) {
            return group === "hour" ? labels[i].slice(values.length > 24 ? 5 : -5) : labels[i];
          } },
        },
        y: {
          beginAtZero: true,
          border: { display: false },
          ticks: { padding: 8, stepSize: step || 1, maxTicksLimit: 6, callback: size },
          grid: { color: "rgba(0,0,0,0.07)" },
        },
      },
    },
  });
}

draw();
const search = $("#search");
let column = -1, direction = 1;
const collator = new Intl.Collator("zh-CN", { numeric: true });
function connections() {
  if (!search) return;
  const table = $("#connections");
  const rows = [...table.querySelectorAll("tr[data-node]")];
  const { node, user, ip } = search.elements;
  for (const item of document.querySelectorAll(".snapshot")) {
    item.hidden = node.value && item.dataset.node !== node.value;
  }
  let count = 0;
  for (const row of rows) {
    row.hidden = (node.value && row.dataset.node !== node.value) ||
      !row.dataset.user.toLowerCase().includes(user.value.toLowerCase()) ||
      ![1, 2].some(i => row.cells[i].textContent.toLowerCase().includes(ip.value.toLowerCase()));
    if (!row.hidden) count++;
  }
  $("#count").textContent = count + " 条记录" + (rows.some(r => !r.hidden && r.matches(".stale")) ? "（含陈旧快照）" : "");
  $("#noMatch").hidden = count > 0;
  if (column < 0) return;
  table.querySelector("[aria-sort]")?.removeAttribute("aria-sort");
  table.rows[0].cells[column].ariaSort = direction === 1 ? "ascending" : "descending";
  function value(row) {
    const cell = row.cells[column];
    if (column === 0) return row.dataset.user;
    if (column === 8) return cell.firstChild.textContent;
    if (column < 3) return cell.textContent;
    if (cell.textContent === "—") return null;
    return Number(cell.dataset.value ?? cell.title.split(" ")[0]);
  }
  rows.sort((a, b) => {
    const x = value(a), y = value(b);
    if (x === null || y === null) return (x === null) - (y === null);
    return direction * (typeof x === "string" ? collator.compare(x, y) : x - y);
  });
  const sorted = document.createDocumentFragment();
  for (const row of rows) sorted.append(row);
  table.tBodies[0].prepend(sorted);
}
connections();
search?.addEventListener("input", connections);
search?.addEventListener("reset", () => requestAnimationFrame(connections));
search?.addEventListener("submit", e => e.preventDefault());

function range(hours) {
  const end = (Math.floor(Number($("#time").dataset.now) / 3600) + 1) * 3600000;
  const hour = ms => new Date(ms).toISOString().slice(0, 16);
  // Include the current UTC day without adding an extra partial day.
  const start = end - hours * 3600000;
  const day = 86400000;
  return { from: hour(hours === 24 ? start : Math.ceil(start / day) * day),
    to: hour(end), group: hours === 24 ? "hour" : "day" };
}
for (const button of document.querySelectorAll("[data-hours]")) {
  const preset = range(Number(button.dataset.hours));
  if (Object.entries(preset).every(([key, value]) => $(".filters").elements[key].value === value)) {
    button.classList.add("current");
    button.setAttribute("aria-pressed", "true");
  }
}

function expand(button, open) {
  button.setAttribute("aria-expanded", String(open));
  button.ownerDocument.getElementById(button.getAttribute("aria-controls")).hidden = !open;
}

async function copyCommand(button) {
  const code = button.querySelector("code");
  const short = button.dataset.id.slice(0, 8) + "…";
  try {
    await navigator.clipboard.writeText(button.dataset.id);
    code.textContent = "已复制";
    setTimeout(() => { code.textContent = short; }, 1500);
  } catch {
    code.textContent = button.dataset.id;
    window.getSelection().selectAllChildren(code);
  }
}

document.addEventListener("click", e => {
  const copy = e.target.closest(".copy");
  if (copy) copyCommand(copy);
  const toggle = e.target.closest(".expand");
  if (toggle) expand(toggle, toggle.getAttribute("aria-expanded") !== "true");
  for (const menu of document.querySelectorAll(".menu[open]")) {
    if (!menu.contains(e.target)) menu.open = false;
  }
  if (e.target.matches(".sort")) {
    const index = e.target.parentElement.cellIndex;
    direction = column === index ? -direction : 1;
    column = index;
    connections();
  }
  if (e.target.matches("[data-hours]")) {
    const form = $(".filters");
    for (const [key, value] of Object.entries(range(Number(e.target.dataset.hours)))) {
      form.elements[key].value = value;
    }
    form.requestSubmit();
  }
});
document.addEventListener("keydown", e => {
  if (e.key === "Escape") {
    const menu = $(".menu[open]");
    if (menu) {
      menu.open = false;
      menu.querySelector("summary").focus();
    }
  }
});

let refreshing = false, submitting = false;
function busy() {
  return submitting || $("dialog[open], .menu[open], #live :active") ||
    !window.getSelection().isCollapsed;
}
async function refresh() {
  if (refreshing || document.hidden || busy()) return;
  refreshing = true;
  try {
    const res = await fetch(location.href, { signal: AbortSignal.timeout(9000) });
    if (res.redirected) return location.replace("/login");
    if (!res.ok) throw Error();
    const doc = new DOMParser().parseFromString(await res.text(), "text/html");
    if (busy()) return;
    const live = $("#live"), next = doc.querySelector("#live");
    const focus = document.activeElement;
    const sortIndex = focus.matches(".sort") ? focus.parentElement.cellIndex : -1;
    const detail = focus.closest("details[id]");
    const action = focus.closest('form[action="/operations"], .epoch form');
    const keyed = focus.matches(".expand,.copy") ? focus.id : "";
    const scroller = focus.matches(".scroll") && live.contains(focus);
    if (live.contains(focus) && sortIndex < 0 && !detail && !action && !keyed && !scroller) return;
    const x = scrollX, y = scrollY;
    const offsets = [...live.querySelectorAll(".scroll")].map(el => [el.scrollLeft, el.scrollTop, el === focus]);
    for (const open of live.querySelectorAll('.expand[aria-expanded="true"]')) {
      const toggle = doc.getElementById(open.id);
      if (toggle) expand(toggle, true);
    }
    if (search) {
      const select = search.elements.node;
      const options = doc.querySelector("#search select");
      if (options.length !== select.length && focus !== select) {
        options.value = select.value;
        select.replaceChildren(...options.children);
      }
    }
    chart?.destroy();
    live.replaceWith(next);
    $("#time").textContent = doc.querySelector("#time").textContent;
    connections();
    draw();
    next.querySelectorAll(".scroll").forEach((el, i) => {
      const [left, top, focused] = offsets[i] ?? [0, 0];
      el.scrollTo(left, top);
      if (focused) el.focus({ preventScroll: true });
    });
    if (keyed) document.getElementById(keyed)?.focus({ preventScroll: true });
    if (sortIndex >= 0) next.querySelectorAll(".sort")[sortIndex].focus({preventScroll:true});
    if (detail && focus.matches("summary")) {
      document.getElementById(detail.id)?.querySelector("summary").focus({ preventScroll: true });
    } else if (action || (detail && focus.matches("button"))) {
      const key = button => ["id", "epoch", "ip"].map(k => button.form.elements[k]?.value).join("/");
      const match = [...next.querySelectorAll("form button")].find(button =>
        button.value === focus.value && key(button) === key(focus));
      match?.focus({ preventScroll: true });
    }
    scrollTo(x, y);
  } catch {
    $("#time").textContent = "刷新失败，当前数据已陈旧";
  } finally {
    refreshing = false;
  }
}
if ($("#live")) {
  $("#refresh").addEventListener("click", refresh);
  setInterval(refresh, 10000);
}

const register = $("#register");
$("#add-node")?.addEventListener("click", () => register.showModal());
register?.querySelector(".secondary").addEventListener("click", () => register.close());
register?.addEventListener("close", () => register.querySelector("form").reset());
register?.addEventListener("cancel", e => {
  if (submitting) e.preventDefault();
});

const token = $("#token");
token?.addEventListener("close", () => {
  token.querySelector("pre").textContent = "";
  refresh();
});
async function confirmAction(message) {
  const dialog = $("#confirm");
  dialog.querySelector("p").textContent = message;
  dialog.returnValue = "";
  dialog.showModal();
  await new Promise(resolve => dialog.addEventListener("close", resolve, {once:true}));
  return dialog.returnValue === "ok";
}
document.addEventListener("submit", async event => {
  const form = event.target;
  const operations = form.matches('form[action="/operations"]');
  if (!operations && !form.matches(".action")) return;
  event.preventDefault();
  if (submitting || !event.submitter) return;
  const button = event.submitter;
  const data = new URLSearchParams(new FormData(form, button));
  const warning = {
    rotate: "轮换后旧 Token 立即失效。",
    revoke: "吊销后节点将停止上报。",
    confirm: "确认后旧世代将永久退休。",
  }[data.get("action")];
  submitting = true;
  try {
    if (operations) {
      if (!button.dataset.confirm || !await confirmAction(
        `节点 #${data.get("id")}：确认${button.dataset.confirm}？指令将异步下发。`)) return;
      const action = document.createElement("input");
      action.type = "hidden";
      action.name = "action";
      action.value = button.value;
      form.append(action);
      form.submit();
      action.remove();
      return;
    }
    if (warning && !await confirmAction(`节点 #${data.get("id")}：${warning}继续操作？`)) return;
    if (register.open) register.querySelector(".secondary").disabled = true;
    button.disabled = true;
    $("#error").textContent = "";
    const res = await fetch("/nodes", { method: "POST", body: data });
    if (res.redirected) return location.replace("/login");
    if (!res.ok) throw Error();
    const text = await res.text();
    if (register.open) register.close();
    if (text) {
      token.querySelector("pre").textContent = text;
      token.showModal();
    }
  } catch {
    if (register?.open) register.close();
    $("#error").textContent = "未能确认操作结果，请刷新页面后核对。";
  } finally {
    submitting = false;
    button.disabled = false;
    if (register) register.querySelector(".secondary").disabled = false;
    const menu = form.closest(".menu");
    if (menu) {
      menu.open = false;
      if (!token?.open) menu.querySelector("summary").focus({ preventScroll: true });
    }
    if (!operations && !token.open) refresh();
  }
});
