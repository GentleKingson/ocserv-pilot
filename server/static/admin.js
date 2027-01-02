const $ = (selector) => document.querySelector(selector);
const currentPage = $(`nav a[href="${location.pathname}"]`);
currentPage.setAttribute("aria-current", "page");
if (currentPage.parentElement.scrollWidth > currentPage.parentElement.clientWidth) {
  currentPage.scrollIntoView({ block: "nearest", inline: "nearest" });
}

const overview = $(".overview") !== null;
const phone = matchMedia("(max-width: 760px)");
const tz = (() => {
  const name = document.documentElement.dataset.tz || "UTC";
  try {
    new Intl.DateTimeFormat("en-CA", { timeZone: name });
    return name;
  } catch {
    return "UTC";
  }
})();
const dtf = new Intl.DateTimeFormat("en-CA", {
  timeZone: tz,
  year: "numeric",
  month: "2-digit",
  day: "2-digit",
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
  hourCycle: "h23",
});
const offsetDtf = new Intl.DateTimeFormat("en-US", {
  timeZone: tz,
  timeZoneName: "shortOffset",
});
function timeParts(ms) {
  const out = {};
  for (const { type, value } of dtf.formatToParts(new Date(ms))) {
    if (type !== "literal") out[type] = value;
  }
  return out;
}
function zoneOffset(ms) {
  const raw = offsetDtf.formatToParts(new Date(ms)).find(p => p.type === "timeZoneName")?.value;
  if (!raw || raw === "GMT" || raw === "UTC") return "UTC";
  const label = raw.replace(/^GMT/, "UTC").replace(/^UTC([+-])0(\d)/, "UTC$1$2").replace(/:00$/, "");
  return label === "UTC+0" || label === "UTC-0" ? "UTC" : label;
}
function formatPeriod(ms, period) {
  const p = timeParts(ms);
  if (period === "month") return `${p.year}-${p.month}`;
  if (period === "day") return `${p.year}-${p.month}-${p.day}`;
  return `${p.year}-${p.month}-${p.day} ${p.hour}:${p.minute}`;
}
function formatClock(ms) {
  const p = timeParts(ms);
  return `${p.hour}:${p.minute}:${p.second}`;
}
function formatInput(ms) {
  const p = timeParts(ms);
  return `${p.year}-${p.month}-${p.day}T${p.hour}:${p.minute}`;
}
function snapPeriod(ms, period) {
  const hour = 3600000;
  if (period === "hour") return Math.floor(ms / hour) * hour;
  let t = Math.floor(ms / hour) * hour;
  let p = timeParts(t);
  const targetDay = period === "month" ? "01" : p.day;
  if (period === "month" && p.day !== "01") {
    t -= (Number(p.day) - 1) * 24 * hour;
    p = timeParts(t);
    if (p.day !== "01") {
      t += (Number(p.day) >= 28 ? 24 : -24) * hour;
      p = timeParts(t);
    }
  }
  t -= (Number(p.hour) * 60 + Number(p.minute)) * 60000;
  for (let i = 0; i < 4; i++) {
    p = timeParts(t);
    if (p.day === targetDay && p.hour === "00" && p.minute === "00") break;
    if (p.day !== targetDay) {
      t += (p.day > targetDay && !(Number(p.day) >= 28 && targetDay === "01") ? -hour : hour);
    } else {
      t += (Number(p.hour) >= 12 ? 24 - Number(p.hour) : -Number(p.hour)) * hour;
    }
  }
  return t;
}
let chart, scrollingChart = false;
function draw() {
  chart?.destroy();
  chart = null;
  const canvas = $("canvas");
  if (!canvas) return;
  const buckets = JSON.parse(canvas.dataset.values);
  const period = canvas.dataset.group;
  const hour = 3600000;
  const format = ms => formatPeriod(ms, period);
  const last = Number(canvas.dataset.last) * 1000;
  const start = overview ? last - 600000 : Number(canvas.dataset.start) * 1000;
  const values = [], times = [], labels = [];
  // One null breaks a line of any duration. Coordinates retain elapsed Unix time.
  let next = start;
  if (!overview) buckets.reverse();
  for (const bucket of buckets) {
    const at = (overview ? bucket.At : bucket.Start) * 1000;
    if (at > next) {
      times.push(next);
      values.push(null);
      labels.push("");
    }
    times.push(at);
    values.push(bucket);
    labels.push(overview ? formatClock(at) : bucket.Label);
    next = overview ? at + 15000 : bucket.End * 1000;
  }
  const single = start === last;
  const half = period === "month" ? 15 * 24 * hour : period === "day" ? 12 * hour : hour / 2;
  const tick = ms => {
    if (overview) return formatClock(ms).slice(0, 5);
    const label = format(ms);
    if (last - start >= 365 * 24 * hour) return label;
    if (period === "hour" && last - start < 24 * hour) return label.slice(11);
    return period === "month" ? label : label.slice(5);
  };
  const css = getComputedStyle(document.documentElement);
  const muted = css.getPropertyValue("--muted").trim();
  const dataset = (label, field, color) => ({
    label,
    borderColor: color,
    backgroundColor: color,
    borderDash: field === "Up" ? [5, 3] : [],
    pointBackgroundColor: ({dataIndex: i}) => values[i]?.Partial ? css.getPropertyValue("--paper") : color,
    fill: false,
    tension: 0,
    spanGaps: false,
    borderWidth: 2,
    // 固定时间轴两端也要留出圆点和悬停描边的空间。
    clip: 6,
    // Keep isolated samples visible even when adjacent buckets are absent.
    pointRadius: ({ chart, dataIndex: i }) => {
      if (values[i]?.Partial) return chart.width < 500 ? 1.5 : 3;
      return (!overview && values[i]?.[field] === 0) || (!values[i - 1] && !values[i + 1]) ? 3 : 0;
    },
    pointBorderWidth: ({ chart, dataIndex: i }) => values[i]?.Partial && chart.width < 500 ? 1 : 2,
    pointHoverRadius: 4,
    data: values.map((v, i) => ({ x: times[i], y: v?.[field] ?? null })),
  });
  const units = ["B", "KB", "MB", "GB", "TB", "PB", "EB", "ZB"];
  const magnitude = n => {
    let i = 0;
    while (i < units.length - 1 && n >= 1000 ** (i + 1)) i++;
    return i;
  };
  const size = (n, i = magnitude(n)) =>
    +(n / 1000 ** i).toFixed(2) + " " + units[i] + (overview ? "/s" : "");
  const max = values.reduce((n, v) => Math.max(n, v?.Up ?? 0, v?.Down ?? 0), 0);
  const scaleIndex = magnitude(max);
  const unit = 1000 ** scaleIndex;
  // Allow quarter-unit ticks near a unit boundary without fractional bytes.
  const quantum = Math.max(1, unit / 4);
  const step = Math.ceil(max / quantum / 5) * quantum;
  // Never snap across a missing bucket to an unrelated measurement.
  Chart.Interaction.modes.bucket = (chart, event, options) => {
    const items = Chart.Interaction.modes.index(chart, event, options);
    if (!items.length) return items;
    const at = chart.scales.x.getValueForPixel(event.x);
    const radius = overview ? 5000 : period === "month" ? 16 * 24 * hour : period === "day" ? 12 * hour : hour / 2;
    return Math.abs(times[items[0].index] - at) <= radius ? items : [];
  };
  chart = new Chart(canvas, {
    type: "line",
    plugins: [{
      id: "bucketGuide",
      beforeEvent(_, {event}) {
        if (scrollingChart && event.native?.type === "touchmove") return false;
      },
      beforeDatasetsDraw({ctx, tooltip, chartArea}) {
        // 容器宽度有小数时，Chart.js 可能在创建 tooltip 前先绘制一次。
        const point = tooltip?.getActiveElements()[0];
        if (!point) return;
        ctx.save();
        ctx.strokeStyle = css.getPropertyValue("--control");
        ctx.beginPath();
        ctx.moveTo(point.element.x, chartArea.top);
        ctx.lineTo(point.element.x, chartArea.bottom);
        ctx.stroke();
        ctx.restore();
      },
    }],
    data: {
      labels,
      datasets: [
        dataset("上传", "Up", css.getPropertyValue("--chart-up").trim()),
        dataset("下载", "Down", css.getPropertyValue("--chart-down").trim()),
      ],
    },
    options: {
      animation: false,
      color: muted,
      font: { family: getComputedStyle(canvas).fontFamily },
      layout: { padding: { top: 6, right: 8 } },
      maintainAspectRatio: false,
      interaction: { mode: "bucket", axis: "x", intersect: false },
      plugins: {
        legend: { display: false },
        tooltip: {
          usePointStyle: true,
          backgroundColor: css.getPropertyValue("--surface"),
          titleColor: css.getPropertyValue("--ink"),
          bodyColor: css.getPropertyValue("--ink"),
          footerColor: css.getPropertyValue("--ink"),
          borderColor: css.getPropertyValue("--control"),
          borderWidth: 1,
          padding: 12, cornerRadius: 6, bodySpacing: 6, boxPadding: 5,
          callbacks: {
            footer: items => overview ? (values[items[0].dataIndex]?.Partial ? "仅统计部分数据" : "") :
              "合计  " + size(items.reduce((sum, item) => sum + item.parsed.y, 0)),
            title: items => {
              const index = items[0].dataIndex;
              const at = times[index];
              const offset = zoneOffset(at);
              return labels[index].includes("UTC") ? labels[index] : `${labels[index]} ${offset}`;
            },
            label: c => c.dataset.label + "  " + size(c.parsed.y),
          },
        },
      },
      scales: {
        x: {
          border: { display: false },
          grid: { display: false },
          type: "linear",
          min: start - (single ? half : 0),
          max: last + (single ? half : 0),
          afterBuildTicks(scale) {
            if (overview) {
              const step = scale.width < 500 ? 180000 : 120000;
              scale.ticks = [];
              for (let at = Math.ceil(start / step) * step; at <= last; at += step) scale.ticks.push({ value: at });
              return;
            }
            const count = Math.min(7, Math.max(1, Math.floor(scale.width / (period === "hour" ? 132 : 90))));
            const ticks = new Set([start]);
            for (let i = 1; i < count; i++) ticks.add(snapPeriod(start + (last - start) * i / count, period));
            ticks.add(last);
            scale.ticks = [...ticks].map(value => ({ value }));
          },
          ticks: { color: muted, maxRotation: 0, padding: 8,
            maxTicksLimit: context => context.chart.width < 500 ? 4 : 8,
            callback: tick },
        },
        y: {
          beginAtZero: true,
          suggestedMax: max || 1,
          border: { display: false },
          ticks: { color: muted, padding: 8, stepSize: step || 1, maxTicksLimit: 6, callback: n => size(n, scaleIndex) },
          grid: { color: css.getPropertyValue("--border") },
        },
      },
    },
  });
}

draw();
document.addEventListener("themechange", draw);
if (overview) {
  function clearReading() {
    if (!phone.matches || !chart?.tooltip.getActiveElements().length) return;
    chart.setActiveElements([]);
    chart.tooltip.setActiveElements([], { x: 0, y: 0 });
    chart.draw();
  }
  document.addEventListener("pointerdown", event => {
    scrollingChart = false;
    if (event.target !== chart?.canvas) clearReading();
  });
  document.addEventListener("pointercancel", event => {
    if (event.target !== chart?.canvas) return;
    scrollingChart = true;
    clearReading();
  });
}
const nodeFilters = $(".node-filters");
const splitNodes = matchMedia("(min-width: 1100px)");
function filterNodes(root, selectFirst) {
  const selected = nodeFilters.querySelector('[aria-pressed="true"]').dataset.status;
  const rows = root.querySelectorAll("tr[data-state]");
  const counts = new Map([["全部", rows.length]]);
  for (const row of rows) {
    const state = row.dataset.state;
    counts.set(state, (counts.get(state) ?? 0) + 1);
    const serviceIssue = row.hasAttribute("data-service-stale");
    if (serviceIssue && state !== "异常") counts.set("异常", (counts.get("异常") ?? 0) + 1);
    row.hidden = selected !== "全部" && state !== selected && !(serviceIssue && selected === "异常");
    const open = row.querySelector('.node-toggle[aria-expanded="true"]');
    if (row.hidden && open) expand(open, false);
  }
  for (const button of nodeFilters.children) {
    button.querySelector("span").textContent = counts.get(button.dataset.status) ?? 0;
  }
  root.querySelector("#no-nodes").hidden = !rows.length || counts.has(selected);
  if (selectFirst && splitNodes.matches && !root.querySelector('.node-toggle[aria-expanded="true"]')) {
    const first = root.querySelector('tr[data-state]:not([hidden]) .node-toggle');
    if (first) expand(first, true);
  }
}
if (nodeFilters) {
  nodeFilters.addEventListener("click", e => {
    const button = e.target.closest("button");
    if (!button) return;
    for (const item of nodeFilters.children) item.ariaPressed = String(item === button);
    button.scrollIntoView({ block: "nearest", inline: "nearest" });
    filterNodes(document, true);
  });
  filterNodes(document, true);
  splitNodes.addEventListener("change", () => {
    const open = $('.node-toggle[aria-expanded="true"]');
    if (open) expand(open, true);
  });
}

const search = $("#search");
const order = $("#connection-order");
let { column = -1, direction = 1 } = history.state ?? {};
const collator = new Intl.Collator("zh-CN", { numeric: true });
function connections(root = document) {
  if (!search) return;
  const table = root.querySelector("#connections");
  const rows = [...table.querySelectorAll("tr[data-node]")];
  const { node, user, ip } = search.elements;
  const address = ip.value;
  const states = new Map();
  for (const item of root.querySelectorAll(".snapshot")) {
    item.hidden = node.value && item.dataset.node !== node.value;
    const state = item.dataset.state;
    if (!item.hidden) states.set(state, (states.get(state) ?? 0) + 1);
  }
  const snapshots = $(".snapshots");
  snapshots.hidden = !states.size;
  snapshots.querySelector("summary").textContent = [...states].map(([state, count]) => `${count} 个节点${state}`).join(" · ");
  const users = new Set();
  let count = 0, stale = 0;
  for (const row of rows) {
    row.hidden = (node.value && row.dataset.node !== node.value) ||
      !row.dataset.user.toLowerCase().includes(user.value.toLowerCase()) ||
      (address && !row.cells[1].textContent.includes(address) && !row.cells[2].textContent.includes(address));
    if (row.hidden) continue;
    if (row.matches(".stale")) stale++;
    else {
      count++;
      users.add(row.dataset.user);
    }
  }
  const waiting = node.selectedOptions[0]?.hasAttribute("data-waiting") && !stale;
  $("#connection-list-title").textContent = waiting ? "暂无连接数据" : `${count} 条连接 · ${users.size} 位用户` + (stale ? ` · 另有 ${stale} 条未更新` : "");
  root.querySelector("#waiting").hidden = !waiting;
  root.querySelector("#noMatch").hidden = waiting || count + stale > 0;
  order.value = column < 0 ? "-1" : `${column}:${direction}`;
  table.querySelector("[aria-sort]")?.removeAttribute("aria-sort");
  if (column < 0) return;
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
// 实时筛选只属于当前历史条目，历史查询则以服务端渲染的条件为准。
function updateSearch() {
  history.replaceState({ filters: Object.fromEntries(new FormData(search)), column, direction }, "");
  connections();
}
const filters = $(".filters");
if (search) {
  for (const button of document.querySelectorAll("#connections .sort")) {
    const index = button.parentElement.cellIndex;
    order.add(new Option(`${button.textContent} ↓`, `${index}:-1`));
    order.add(new Option(`${button.textContent} ↑`, `${index}:1`));
  }
  order.addEventListener("change", () => {
    [column, direction = 1] = order.value.split(":").map(Number);
    updateSearch();
    if (column < 0) refresh();
  });
  const dialog = $("#connection");
  $("#connections").addEventListener("click", event => {
    const button = event.target.closest(".inspect");
    if (!button) return;
    const row = button.closest("tr");
    $("#connection-title").textContent = `${row.dataset.user} · ${row.cells[8].firstChild.textContent}`;
    $(".connection-body").replaceChildren(button.nextElementSibling.content.cloneNode(true));
    dialog.showModal();
    dialog.scrollTop = 0;
  });
  dialog.querySelector("button").addEventListener("click", () => dialog.close());
  dialog.addEventListener("close", () => {
    $(".connection-body").replaceChildren();
    refresh();
  });
  function restoreSearch() {
    const node = new URLSearchParams(location.search).get("node") ?? "";
    for (const [key, value] of Object.entries(history.state?.filters ?? { node })) {
      search.elements[key].value = value;
    }
    if (search.elements.node.selectedIndex < 0) search.elements.node.selectedIndex = 0;
    connections();
  }
  restoreSearch();
  window.addEventListener("pageshow", e => {
    if (e.persisted) restoreSearch();
  });
  search.elements.node.addEventListener("change", updateSearch);
  search.elements.user.addEventListener("input", updateSearch);
  search.elements.ip.addEventListener("input", updateSearch);
  search.addEventListener("reset", () => requestAnimationFrame(updateSearch));
  search.addEventListener("submit", e => e.preventDefault());
} else if (filters) {
  const { from, to } = filters.elements;
  const timeFields = $(".query-time");
  const narrow = matchMedia("(max-width: 760px)");
  function displayFilters() {
    timeFields.open = !narrow.matches || !!$("#error").textContent;
  }
  displayFilters();
  narrow.addEventListener("change", displayFilters);
  filters.addEventListener("invalid", () => { timeFields.open = true; }, true);
  window.addEventListener("pageshow", () => {
    filters.reset();
    to.setCustomValidity("");
  });
  filters.addEventListener("submit", e => {
    if (from.valueAsNumber >= to.valueAsNumber) {
      e.preventDefault();
      to.setCustomValidity("结束时间须晚于起始时间。");
      to.reportValidity();
    }
  });
  filters.addEventListener("input", () => to.setCustomValidity(""));
}

function range(hours) {
  const end = (Math.floor(Number($("#time").dataset.now) / 3600) + 1) * 3600000;
  if (hours === 24) {
    return { from: formatInput(end - 24 * 3600000), to: formatInput(end), group: "hour" };
  }
  const days = hours / 24;
  // 按页面时区的自然日 00:00 截取近 N 天，并向下对齐到 UTC 整点桶。
  const lastDayStart = snapPeriod(end - 1, "day");
  let start = snapPeriod(lastDayStart - (days - 1) * 24 * 3600000 + 12 * 3600000, "day");
  start = Math.floor(start / 3600000) * 3600000;
  return { from: formatInput(start), to: formatInput(end), group: "day" };
}
for (const button of document.querySelectorAll("[data-hours]")) {
  const preset = range(Number(button.dataset.hours));
  if (Object.entries(preset).every(([key, value]) => filters.elements[key].value === value)) {
    button.classList.add("current");
    button.setAttribute("aria-pressed", "true");
  }
}

function expand(button, open) {
  const root = button.ownerDocument;
  const detail = root.getElementById(button.getAttribute("aria-controls"));
  if (button.matches(".node-toggle")) {
    const current = root.querySelector('.node-toggle[aria-expanded="true"]');
    if (open && current && current !== button) expand(current, false);
    // 同一份详情及确认表单在桌面放到右栏，窄屏放回节点下方。
    const split = open && splitNodes.matches;
    const row = button.closest("tr");
    const target = split ? button.closest(".node-board") : row.nextElementSibling.cells[0];
    if (detail.parentElement !== target) target.append(detail);
    const upgrade = (split ? row : detail).querySelector(".agent-version form");
    if (upgrade) (split ? detail : row).querySelector(".agent-version").append(upgrade);
  }
  button.setAttribute("aria-expanded", String(open));
  detail.hidden = !open;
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

document.addEventListener("click", e => {
  const rename = e.target.closest("[data-rename]");
  if (rename) {
    rename.form.hidePopover();
    editNode(rename.form.elements.id.value, rename.dataset.rename);
  }
  const copy = e.target.closest(".copy");
  if (copy) copyCommand(copy);
  const toggle = e.target.closest(".expand");
  if (toggle) expand(toggle, toggle.getAttribute("aria-expanded") !== "true");
  if (e.target.closest(".node-close")) {
    const current = $('.node-toggle[aria-expanded="true"]');
    expand(current, false);
    current.focus();
  }
  if (e.target.matches(".sort")) {
    const index = e.target.parentElement.cellIndex;
    direction = column === index ? -direction : 1;
    column = index;
    updateSearch();
  }
  if (e.target.matches("[data-hours]")) {
    filters.elements.to.setCustomValidity("");
    for (const [key, value] of Object.entries(range(Number(e.target.dataset.hours)))) {
      filters.elements[key].value = value;
    }
    filters.requestSubmit();
  }
});

let refreshing = null, submitting = false;
function busy(auto) {
  const selection = window.getSelection();
  return submitting || $("dialog[open], :popover-open, #live :active") ||
    (auto && !selection.isCollapsed && selection.containsNode($("#live"), true));
}
async function refresh(auto = false) {
  if (refreshing || document.hidden || busy(auto)) return;
  try {
    const currentTZ = Intl.DateTimeFormat().resolvedOptions().timeZone;
    if (currentTZ && currentTZ.length <= 64 && currentTZ !== tz && !new URLSearchParams(location.search).has("tz")) {
      const cookie = `__Host-tz=${encodeURIComponent(currentTZ)}`;
      document.cookie = `${cookie}; Path=/; Max-Age=31536000; SameSite=Lax; Secure`;
      if (document.cookie.split("; ").includes(cookie) && sessionStorage.getItem("ocpilot.tz.sync") !== currentTZ) {
        sessionStorage.setItem("ocpilot.tz.sync", currentTZ);
        location.reload();
        return;
      }
    }
  } catch {}
  const request = new AbortController();
  refreshing = request;
  const button = $("#refresh");
  if (!auto) {
    button.disabled = true;
    button.setAttribute("aria-busy", "true");
    button.querySelector("span").textContent = "刷新中";
  }
  try {
    const signal = AbortSignal.any([request.signal, AbortSignal.timeout(9000)]);
    const res = await fetch(location.href, { signal });
    if (res.redirected) return location.replace("/login");
    if (!res.ok) throw Error();
    const doc = new DOMParser().parseFromString(await res.text(), "text/html");
    if (request.signal.aborted || document.hidden || busy(auto)) return;
    const time = doc.querySelector("#time");
    const blocks = [...document.querySelectorAll("[data-refresh]")].map(el =>
      [el, doc.querySelector(`[data-refresh="${el.dataset.refresh}"]`)]);
    if (!time || !doc.querySelector("#live") || blocks.some(([, next]) => !next)) throw Error();
    for (const open of document.querySelectorAll('.expand[aria-expanded="true"]')) {
      const toggle = doc.getElementById(open.id);
      if (toggle) expand(toggle, true);
    }
    for (const db of document.querySelectorAll("details.node-db[open]")) {
      doc.getElementById(db.id)?.setAttribute("open", "");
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
    if (nodeFilters) filterNodes(doc, false);
    connections(doc);
    const focused = document.activeElement;
    const panelScroll = nodeFilters && $(".node-board > .epoch-detail")?.scrollTop;
    for (const [current, next] of blocks) {
      // isEqualNode 不比较 template.content，详情可能在基础字段未变时更新。
      if (current.dataset.refresh !== "connections" && current.isEqualNode(next)) continue;
      current.replaceWith(next);
      if (next.matches(".rates")) draw();
      if (panelScroll && next.matches(".node-board")) next.querySelector(":scope > .epoch-detail")?.scrollTo(0, panelScroll);
      if (overview && phone.matches && !matchMedia("(prefers-reduced-motion: reduce)").matches) {
        const fields = ".overview b, .totals b, .totals span";
        const previous = current.querySelectorAll(fields);
        next.querySelectorAll(fields).forEach((field, index) => {
          if (field.textContent !== previous[index]?.textContent) {
            field.animate({ opacity: [0.55, 1] }, { duration: 200, easing: "ease-out" });
          }
        });
      }
    }
    if (focused && !focused.isConnected && focused.id) {
      const replacement = document.getElementById(focused.id);
      if (!replacement && focused.matches(".inspect")) $("#connection-list-title").focus();
      else replacement?.focus({ preventScroll: true });
    }
    $("#time").replaceWith(time);
    if (!auto) $("#error").textContent = "";
  } catch {
    if (request.signal.aborted) return;
    const time = $("#time");
    time.classList.add("warn");
    const at = Number(time.dataset.now) * 1000;
    time.textContent = `刷新失败 · 上次更新 ${formatClock(at)} ${zoneOffset(at)}`;
  } finally {
    if (!auto) {
      button.disabled = false;
      button.removeAttribute("aria-busy");
      button.querySelector("span").textContent = "刷新";
    }
    if (refreshing === request) refreshing = null;
  }
}
if ($("#live")) {
  $("#refresh").addEventListener("click", () => refresh());
  setInterval(() => refresh(true), 10000);
}

const register = $("#register");
function editNode(id, name) {
  const form = register.querySelector("form");
  form.elements.id.value = id;
  form.elements.name.value = name;
  if (form.elements.bootstrap) {
    form.elements.bootstrap.value = form.elements.tuner_scope.value = "";
    form.elements.tuner_install.checked = false;
  }
  $("#register-title").textContent = id ? `重命名节点 #${id}` : "添加节点";
  form.elements.action.value = id ? "rename" : "create";
  form.elements.action.textContent = id ? "保存" : "添加节点";
  register.querySelector("[role=alert]").textContent = "";
  register.showModal();
  form.elements.name.select();
}
$("#add-node")?.addEventListener("click", () => editNode("", ""));
register?.querySelector(".secondary").addEventListener("click", () => register.close());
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

function routeMode(form) {
  const { mode, routes, full_confirmed: confirm } = form.elements;
  const full = mode.value === "full";
  routes.disabled = full;
  routes.required = !full;
  confirm.required = full;
  confirm.checked = false;
  routes.parentElement.hidden = full;
  confirm.parentElement.hidden = !full;
}
document.addEventListener("click", event => {
  const open = event.target.closest(".first-open");
  if (open) {
    const dialog = document.getElementById(open.getAttribute("aria-controls"));
    // 断点切换会搬动节点详情。已打开的原生弹窗一旦被搬动就会退出模态。
    open.closest(".node-board").append(dialog);
    if (dialog.querySelector("[name=routes]")) routeMode(dialog.querySelector("form"));
    dialog.showModal();
  }
  if (!submitting && event.target.matches(".first-dialog .secondary")) event.target.closest("dialog").close();
});
document.addEventListener("change", event => {
  if (event.target.matches(".first-dialog select") && event.target.form.elements.routes) routeMode(event.target.form);
});
document.addEventListener("cancel", event => {
  if (submitting && event.target.matches(".first-dialog")) event.preventDefault();
}, true);

function showToken(text, action, latestVersion, data) {
  const bootstrap = data.get("bootstrap");
  const scope = data.get("tuner_scope");
  const tuner = (data.has("tuner_install") ? "--allow-tuner-install " : "") +
    (scope ? "--allow-tuner " : "") + (scope === "transport" ? "--dedicated-host " : "");
  const [details, command] = token.querySelectorAll("pre");
  details.textContent = text;
  const match = /^node_id: ([1-9]\d*)\ntoken: ([\w-]{43})$/.exec(text);
  const version = latestVersion || token.dataset.version;
  const configure = bootstrap === "configure";
  const install = bootstrap === "install" || configure;
  token.querySelector("strong").textContent = install ? `新主机命令（授权首装 ocserv ${token.dataset.ocserv}${configure ? " 与首次配置" : ""}）`
    : bootstrap ? "新主机命令（仅安装 Agent）" : action === "create" && !latestVersion && !tuner
    ? "Agent 命令（查询失败，使用中心版本）" : "Agent 命令";
  if (tuner) token.querySelector("strong").textContent += " · 含 Tuner 授权";
  const origin = location.origin;
  // 参数通过标准输入交给 Bash，避免 sudo 记录 Token。
  if (match && /^\d+\.\d+\.\d+(-rc\.[1-9]\d*)?$/.test(version) && /^https:\/\/[a-zA-Z0-9.\-:\[\]_]+$/.test(origin)) {
    const flag = action === "rotate" ? "--update-token" : install ? `--allow-ocserv-install --ocserv-version ${token.dataset.ocserv}${configure ? " --allow-ocserv-configure" : ""} --token`
      : bootstrap ? "--allow-ocserv-install --token" : "--token";
    const url = `https://raw.githubusercontent.com/GentleKingson/ocserv-pilot/v${version}/install.sh`;
    command.textContent = `{ printf '%s\\n' 'set -- agent --version ${version} --server "${origin}" --node-id ${match[1]} ${tuner}${flag} ${match[2]}'; curl -fsSL ${url} || echo 'exit 1'; } | sudo bash`;
  }
  command.parentElement.hidden = $("#copy-command").hidden = !command.textContent;
  token.showModal();
}
async function confirmAction(button, message) {
  const dialog = $("#confirm");
  dialog.querySelector("h2").textContent = button.dataset.title;
  const confirm = dialog.querySelector("[value=ok]");
  const upgrade = button.value === "upgrade";
  const install = button.value === "install_ocserv";
  confirm.textContent = upgrade ? "确认升级" : install ? "确认安装" : button.textContent;
  confirm.classList.toggle("destructive", !upgrade && !install && !["reload", "unban", "start_ocserv", "enable_ocserv", "install_tuner"].includes(button.value));
  const target = document.createElement("strong");
  target.textContent = button.form.dataset.nodeName;
  const impact = dialog.querySelector("p");
  impact.replaceChildren("节点 ", target, " · ", message);
  if (upgrade || install) {
    const note = document.createElement("span");
    note.className = "upgrade-note";
    note.append(install ? "将安装软件包及系统依赖，不启动 VPN，也不设开机自启。" : "Agent 重启期间暂停采集，ocserv 照常运行。",
      document.createElement("br"), `60 秒内未开始${install ? "安装" : "升级"}，命令自动失效。`);
    impact.append(note);
  }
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
  const editing = register?.open;
  const preview = form.closest(".first-dialog");
  const first = preview || form.matches(".first-action");
  const error = (editing || preview) ? form.querySelector("[role=alert]") : $("#error");
  if (editing && !data.get("name").trim()) {
    error.textContent = "请输入节点名称，不能只填空格。";
    form.elements.name.focus();
    return;
  }
  if (form.matches(":popover-open")) form.hidePopover();
  submitting = true;
  // 操作前的快照不能覆盖操作结果，也不能挡住提交后的刷新。
  refreshing?.abort();
  refreshing = null;
  try {
    if (operations && !preview && !button.dataset.confirm && button.value !== "diagnose_tuner") return;
    const warning = first ? button.dataset.confirm : operations && !["upgrade", "install_ocserv"].includes(button.value)
      ? `将${button.dataset.confirm}。命令 60 秒内有效，提交后可在操作记录中查看结果。`
      : {
        upgrade: button.dataset.confirm,
        install_ocserv: button.dataset.confirm,
        rotate: `将生成新 Token，旧 Token 会立即失效。`,
        revoke: `将立即失去上报权限，需轮换 Token 才能恢复。`,
        confirm: `将绑定到新数据库 ID ${data.get("epoch")}。中心保留历史数据，停止接收旧数据库的上报。`,
      }[button.value];
    if (warning && !await confirmAction(button, warning)) return;
    if (first && warning) data.set("confirmed", "yes");
    if (preview) form.querySelector(".first-fields").inert = true;
    if (editing) {
      register.querySelector(".secondary").disabled = true;
      form.elements.name.readOnly = true;
      if (form.elements.bootstrap) form.querySelector(".enrollment").inert = true;
    }
    button.disabled = true;
    error.textContent = "";
    // 首启和调优留在节点页；其他操作交给浏览器导航一次。
    const res = await fetch(operations ? "/operations" : "/nodes", {
      method: "POST", body: data, redirect: first ? "follow" : "manual",
    });
    if (first && res.redirected) {
      if (new URL(res.url).pathname === "/login") return location.replace("/login");
      preview?.close();
      feedback("已提交，等待节点回报");
      return;
    }
    if (res.type === "opaqueredirect") {
      if (operations) return location.assign("/operations");
      return location.replace("/login");
    }
    const text = await res.text();
    if (!res.ok) {
      error.textContent = res.headers.get("Content-Type")?.startsWith("text/plain")
        ? text.trim() : "服务端处理失败，请稍后重试";
      return;
    }
    if (editing) register.close();
    if (button.value === "rename") {
      feedback(`已重命名节点 #${data.get("id")}`);
    } else if (text) {
      showToken(text, button.value, res.headers.get("X-Agent-Version"), data);
    } else {
      feedback(button.value === "revoke" ? `已吊销 ${node} 的 Token` : `已为 ${node} 确认新数据库 ID`);
    }
  } catch {
    error.textContent = "请求未收到响应，请刷新页面确认状态。";
  } finally {
    submitting = false;
    button.disabled = false;
    if (preview) form.querySelector(".first-fields").inert = false;
    if (editing) {
      register.querySelector(".secondary").disabled = false;
      form.elements.name.readOnly = false;
      if (form.elements.bootstrap) form.querySelector(".enrollment").inert = false;
    }
    if (error.textContent) error.scrollIntoView({ block: "nearest" });
    if ((!operations || first) && !token?.open && !error.textContent) refresh();
  }
});
