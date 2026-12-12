const $ = (selector) => document.querySelector(selector);
$(`nav a[href="${location.pathname}"]`).setAttribute("aria-current", "page");

let chart;
function draw() {
  const canvas = $("canvas");
  if (!canvas) return;
  const values = JSON.parse(canvas.dataset.values);
  const labels = values.map(
    (_, i) =>
      String((Number(canvas.dataset.hour) + i + 1) % 24).padStart(2, "0") +
      ":00",
  );
  const dataset = (label, field, color) => ({
    label,
    borderColor: color,
    backgroundColor: color,
    borderWidth: 2,
    pointRadius: 3,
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
  chart = new Chart(canvas, {
    type: "line",
    data: {
      labels,
      datasets: [
        dataset("上传", "Up", "#087862"),
        dataset("下载", "Down", "#4765de"),
      ],
    },
    options: {
      animation: false,
      maintainAspectRatio: false,
      interaction: { mode: "index", intersect: false },
      plugins: {
        legend: { display: false },
        tooltip: {
          callbacks: { label: (c) => c.dataset.label + " " + size(c.raw) },
        },
      },
      scales: {
        x: {
          grid: { display: false },
          ticks: { maxRotation: 0, maxTicksLimit: 8 },
        },
        y: {
          beginAtZero: true,
          ticks: { precision: 0, callback: size },
          grid: { color: "#edf0f4" },
        },
      },
    },
  });
}

let refreshing = false;
async function refresh() {
  if (refreshing || document.hidden) return;
  refreshing = true;
  try {
    const res = await fetch(location.href, {
      signal: AbortSignal.timeout(9000),
    });
    if (res.redirected) return location.replace("/login");
    if (!res.ok) throw Error();
    const doc = new DOMParser().parseFromString(await res.text(), "text/html");
    chart?.destroy();
    $("#live").replaceWith(doc.querySelector("#live"));
    $("#time").textContent = doc.querySelector("#time").textContent;
    draw();
  } catch {
    $("#time").textContent = "刷新失败，当前数据已陈旧";
  } finally {
    refreshing = false;
  }
}
if ($("#live")) {
  draw();
  setInterval(refresh, 10000);
}

const dialog = $("dialog");
dialog?.addEventListener("close", () => {
  $("pre").textContent = "";
});
document.addEventListener("submit", async (event) => {
  const form = event.target;
  if (form.matches('form[action="/operations"]')) {
    const action = event.submitter?.dataset.confirm;
    if (!action || !confirm(`节点 #${form.elements.id.value}：确认${action}？`))
      event.preventDefault();
    return;
  }
  if (!form.matches(".action")) return;
  event.preventDefault();
  const data = new URLSearchParams(new FormData(form, event.submitter));
  const warning = {
    rotate: "轮换后旧 Token 立即失效。",
    revoke: "吊销后节点将停止上报。",
    confirm: "确认后旧世代将永久退休。",
  }[data.get("action")];
  if (warning && !confirm(`节点 #${data.get("id")}：${warning}继续操作？`))
    return;
  event.submitter.disabled = true;
  $("#error").textContent = "";
  try {
    const res = await fetch("/nodes", { method: "POST", body: data });
    if (res.redirected) return location.replace("/login");
    if (!res.ok) throw Error();
    const text = await res.text();
    if (text) {
      $("pre").textContent = text;
      dialog.showModal();
    }
    form.reset();
    await refresh();
  } catch {
    $("#error").textContent = "未能确认操作结果，请刷新节点状态后核对。";
  } finally {
    event.submitter.disabled = false;
  }
});
