const $ = (selector) => document.querySelector(selector);
$(`nav a[href="${location.pathname}"]`).setAttribute("aria-current", "page");

let chart;
function draw() {
  const canvas = $("canvas");
  if (!canvas) return;
  const buckets = JSON.parse(canvas.dataset.values);
  if (!buckets.some(Boolean)) {
    const empty = document.createElement("p");
    empty.className = "empty";
    empty.textContent = "暂无流量数据";
    canvas.replaceWith(empty);
    chart = null;
    return;
  }
  const group = canvas.dataset.group;
  const hour = 3600000;
  const period = group || "hour";
  const format = ms => new Date(ms).toISOString().slice(0, { hour: 16, day: 10, month: 7 }[period]).replace("T", " ");
  const timestamp = label => Date.parse(label.replace(" ", "T") +
    { hour: ":00Z", day: "T00:00Z", month: "-01T00:00Z" }[period]);
  const floor = ms => period === "hour" ? Math.floor(ms / hour) * hour : timestamp(format(ms));
  const end = Number($("#time").dataset.now) * 1000;
  const start = group ? floor(Date.parse(canvas.dataset.from + "Z")) : floor(end) - 23 * hour;
  const last = group ? floor(Date.parse(canvas.dataset.to + "Z") - 1) : floor(end);
  const advance = at => {
    if (period !== "month") return at + (period === "day" ? 24 : 1) * hour;
    const date = new Date(at);
    return date.setUTCMonth(date.getUTCMonth() + 1);
  };
  const values = [], times = [];
  // One null breaks a line of any duration. Coordinates retain elapsed UTC time.
  let next = start;
  for (const bucket of group ? buckets.reverse() : buckets) {
    const at = group ? timestamp(bucket.Label) : next;
    if (at > next) {
      times.push(next);
      values.push(null);
    }
    times.push(at);
    values.push(bucket);
    next = advance(at);
  }
  const labels = times.map(format);
  const single = start === last;
  const half = (advance(start) - start) / 2;
  const tick = ms => {
    const label = format(ms);
    if (last - start >= 365 * 24 * hour) return label;
    if (period === "hour" && last - start < 24 * hour) return label.slice(11);
    return period === "month" ? label : label.slice(5);
  };
  const css = getComputedStyle(document.documentElement);
  const dataset = (label, field, color) => ({
    label,
    borderColor: color,
    backgroundColor: color,
    borderDash: field === "Up" ? [5, 3] : [],
    pointBackgroundColor: color,
    fill: false,
    tension: 0,
    spanGaps: false,
    borderWidth: 2,
    // Keep isolated samples visible even when adjacent buckets are absent.
    pointRadius: ({ dataIndex: i }) => values[i]?.[field] === 0 || (!values[i - 1] && !values[i + 1]) ? 3 : 0,
    pointHoverRadius: 4,
    data: values.map((v, i) => group ? { x: times[i], y: v?.[field] ?? null } : v?.[field] ?? null),
  });
  const magnitude = n => Math.max(0, Math.floor(Math.log2(n || 1) / 10));
  const size = (n, i = magnitude(n)) =>
    +(n / 1024 ** i).toFixed(2) + " " + ["B", "KiB", "MiB", "GiB", "TiB", "PiB", "EiB"][i];
  const max = values.reduce((n, v) => Math.max(n, v?.Up ?? 0, v?.Down ?? 0), 0);
  const scaleIndex = magnitude(max);
  const unit = 1024 ** scaleIndex;
  // Allow quarter-unit ticks near a unit boundary without fractional bytes.
  const quantum = Math.max(1, unit / 4);
  const step = Math.ceil(max / quantum / 5) * quantum;
  // Never snap across a missing bucket to an unrelated measurement.
  Chart.Interaction.modes.bucket = (chart, event, options) => {
    const items = Chart.Interaction.modes.index(chart, event, options);
    if (!items.length) return items;
    const x = chart.scales.x.getValueForPixel(event.x);
    const at = group ? x : start + x * hour;
    const radius = period === "month" ? 16 * 24 * hour : period === "day" ? 12 * hour : hour / 2;
    return Math.abs(times[items[0].index] - at) <= radius ? items : [];
  };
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
      interaction: { mode: "bucket", axis: "x", intersect: false },
      plugins: {
        legend: { display: false },
        tooltip: {
          usePointStyle: true,
          padding: 12, cornerRadius: 6, bodySpacing: 6, boxPadding: 5,
          callbacks: {
            title: items => labels[items[0].dataIndex] + " UTC",
            label: c => c.dataset.label + "  " + size(c.parsed.y),
          },
        },
      },
      scales: {
        x: {
          border: { display: false },
          grid: { display: false },
          type: group ? "linear" : "category",
          min: group ? start - (single ? half : 0) : 0,
          max: group ? last + (single ? half : 0) : 23,
          afterBuildTicks(scale) {
            if (!group) return;
            const count = Math.min(7, Math.max(1, Math.floor(scale.width / (period === "hour" ? 132 : 90))));
            const ticks = new Set([start]);
            for (let i = 1; i < count; i++) ticks.add(floor(start + (last - start) * i / count));
            ticks.add(last);
            scale.ticks = [...ticks].map(value => ({ value }));
          },
          ticks: { maxRotation: 0, padding: 8, maxTicksLimit: 8,
            callback: i => tick(group ? i : times[i]) },
        },
        y: {
          beginAtZero: true,
          suggestedMax: max || 1,
          border: { display: false },
          ticks: { padding: 8, stepSize: step || 1, maxTicksLimit: 6, callback: n => size(n, scaleIndex) },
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
  $("#count").textContent = `共 ${count} 条` + (rows.some(r => !r.hidden && r.matches(".stale")) ? "（含未更新的连接）" : "");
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

let feedbackTimer;
function feedback(message) {
  clearTimeout(feedbackTimer);
  $("#feedback").textContent = message;
  feedbackTimer = setTimeout(() => { $("#feedback").textContent = ""; }, 3000);
}

async function copyCommand(button) {
  const code = button.querySelector("code");
  try {
    await navigator.clipboard.writeText(button.dataset.id);
    feedback("已复制命令 ID");
  } catch {
    code.textContent = button.dataset.id;
    window.getSelection().selectAllChildren(code);
    feedback("自动复制失败，已选中文本，请手动复制");
  }
}

function positionMenu() {
  const menu = $(".menu[open]");
  if (!menu) return;
  const rect = menu.querySelector("summary").getBoundingClientRect();
  const form = menu.querySelector("form");
  const bounds = menu.closest(".scroll").getBoundingClientRect();
  if (rect.bottom < Math.max(0, bounds.top) || rect.top > Math.min(innerHeight, bounds.bottom)) {
    menu.open = false;
    return;
  }
  form.style.left = Math.max(8, rect.right - form.offsetWidth) + "px";
  form.style.top = (rect.bottom + form.offsetHeight + 8 < innerHeight ?
    rect.bottom + 4 : rect.top - form.offsetHeight - 4) + "px";
}
window.addEventListener("resize", positionMenu);
document.addEventListener("scroll", positionMenu, true);
document.addEventListener("toggle", e => {
  if (e.target.matches(".menu[open]")) positionMenu();
}, true);
document.addEventListener("focusin", e => {
  const menu = $(".menu[open]");
  if (menu && !menu.contains(e.target) && !submitting) menu.open = false;
});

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
    if (document.hidden || busy()) return;
    const live = $("#live"), next = doc.querySelector("#live");
    if (!next || !doc.querySelector("#time")) throw Error();
    const focus = document.activeElement;
    const sortIndex = focus.matches(".sort") ? focus.parentElement.cellIndex : -1;
    const detail = focus.closest("details[id]");
    const action = focus.closest('form[action="/operations"], .epoch form');
    const keyed = focus.matches(".expand,.copy") ? focus.id : "";
    const session = focus.closest("tr")?.querySelector(".menu")?.id;
    const links = root => [...root.querySelectorAll("a")].filter(a =>
      a.href === focus.href && a.closest("tr")?.querySelector(".menu")?.id === session);
    const linkIndex = focus.matches("a") && live.contains(focus) ? links(live).indexOf(focus) : -1;
    const x = scrollX, y = scrollY;
    const offsets = [...live.querySelectorAll(".scroll")].map(el => [el.scrollLeft, el.scrollTop, el === focus]);
    for (const open of live.querySelectorAll('.expand[aria-expanded="true"]')) {
      const toggle = doc.getElementById(open.id);
      if (toggle) expand(toggle, true);
    }
    if (search) {
      const select = search.elements.node;
      const options = doc.querySelector("#search select");
      if (!select.isEqualNode(options)) {
        const selected = select.value;
        select.replaceChildren(...options.children);
        select.value = selected;
        if (select.selectedIndex < 0) select.selectedIndex = 0;
      }
    }
    chart?.destroy();
    live.replaceWith(next);
    $("#time").replaceWith(doc.querySelector("#time"));
    connections();
    draw();
    next.querySelectorAll(".scroll").forEach((el, i) => {
      const [left, top, focused] = offsets[i] ?? [0, 0];
      el.scrollTo(left, top);
      if (focused) el.focus({ preventScroll: true });
    });
    if (linkIndex >= 0) links(next)[linkIndex]?.focus({ preventScroll: true });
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
    $("#time").classList.add("warn");
    $("#time").textContent = "刷新失败，当前显示上次更新的数据";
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
if (token) {
  const [details, command] = token.querySelectorAll("pre");
  const [copyToken, copyCommand] = token.querySelectorAll("button");
  async function copy(button, value) {
    try {
      await navigator.clipboard.writeText(value);
      button.textContent = "已复制";
    } catch {
      button.textContent = "请手动复制";
    }
  }
  copyToken.onclick = () => copy(copyToken, details.textContent.split("token: ")[1]);
  copyCommand.onclick = () => copy(copyCommand, command.textContent);
  token.addEventListener("close", () => {
    details.textContent = command.textContent = "";
    copyToken.textContent = "复制 Token";
    copyCommand.textContent = "复制命令";
    refresh();
  });
}

function showToken(text, action) {
  const [details, command] = token.querySelectorAll("pre");
  details.textContent = text;
  const match = /^node_id: ([1-9]\d*)\ntoken: ([\w-]{43})$/.exec(text);
  const version = token.dataset.version;
  const origin = location.origin;
  // 参数通过标准输入交给 Bash，避免 sudo 记录 Token。
  if (match && /^\d+\.\d+\.\d+$/.test(version) && /^https:\/\/[a-zA-Z0-9.\-:\[\]_]+$/.test(origin)) {
    const flag = action === "rotate" ? "--update-token" : "--token";
    const url = `https://raw.githubusercontent.com/GentleKingson/ocserv-pilot/v${version}/install.sh`;
    command.textContent = `{ printf '%s\\n' 'set -- agent --version ${version} --server "${origin}" --node-id ${match[1]} ${flag} ${match[2]}'; curl -fsSL ${url} || echo 'exit 1'; } | sudo bash`;
  }
  command.parentElement.hidden = $("#copy-command").hidden = !command.textContent;
  token.showModal();
}
async function confirmAction(button, message) {
  const dialog = $("#confirm");
  dialog.querySelector("h2").textContent = button.dataset.title;
  dialog.querySelector("[value=ok]").textContent = button.textContent;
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
  const node = form.dataset.nodeName;
  submitting = true;
  try {
    if (operations) {
      if (!button.dataset.confirm || !await confirmAction(button,
        `将在节点 ${node} 上${button.dataset.confirm}。命令 60 秒内有效，提交后可在操作记录中查看结果。`)) return;
      const action = document.createElement("input");
      action.type = "hidden";
      action.name = "action";
      action.value = button.value;
      form.append(action);
      form.submit();
      action.remove();
      return;
    }
    const warning = {
      rotate: `将为节点 ${node} 生成新 Token，旧 Token 会立即失效。`,
      revoke: `节点 ${node} 将立即失去上报权限，需轮换 Token 才能恢复。`,
      confirm: `将节点 ${node} 切换至新世代 ${data.get("epoch")}。旧世代的历史数据将保留，之后不再接收新数据。`,
    }[button.value];
    if (warning && !await confirmAction(button, warning)) return;
    if (register.open) register.querySelector(".secondary").disabled = true;
    button.disabled = true;
    $("#error").textContent = "";
    const res = await fetch("/nodes", { method: "POST", body: data });
    if (res.redirected) return location.replace("/login");
    const text = await res.text();
    if (register.open) register.close();
    if (!res.ok) {
      $("#error").textContent = res.headers.get("Content-Type")?.startsWith("text/plain")
        ? text.trim() : "服务端处理失败，请稍后重试";
      return;
    }
    if (text) {
      showToken(text, button.value);
    } else {
      feedback(button.value === "revoke" ? `已吊销 ${node} 的 Token` : `已为 ${node} 启用新世代`);
    }
  } catch {
    if (register?.open) register.close();
    $("#error").textContent = "请求未收到响应，请刷新页面确认状态。";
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
