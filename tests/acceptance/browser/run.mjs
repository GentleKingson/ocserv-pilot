import { existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { launch } from './chrome.mjs';

const [, , passwordFile, tokenFile, output, fixtureFile] = process.argv;
const origin = 'https://localhost:8443';
const checks = 'login overview refresh online traffic audits operations nodes rotate'.split(' ')
  .map(name => ({ name, status: 'UNVERIFIED', evidence: {} }));
const report = { status: 'UNVERIFIED', browser: null, checks, screenshots: [] };
let browser, current, failure = 'UNVERIFIED';

function requireThat(ok, status = 'FAIL') {
  if (!ok) {
    failure = status;
    throw Error(status);
  }
}

async function check(name, run) {
  current = checks.find(c => c.name === name);
  failure = 'FAIL';
  await run(current.evidence);
  current.status = 'PASS';
}

async function navigate(path, action = () => browser.evaluate(href => {
  document.querySelector(`nav a[href="${href}"]`).click();
}, path)) {
  await Promise.all([browser.wait('Page.loadEventFired'), action()]);
  requireThat(await browser.evaluate(([site, path]) => location.origin === site && isSecureContext &&
    location.pathname === path && (path === '/login' ? !!document.querySelector('input[type=password]') :
      document.querySelector('nav [aria-current]')?.pathname === path), [origin, path]));
}

// Redact in the renderer before requesting pixels. Detach the refresh target so
// a late fetch cannot swap an unredacted table back into the frame.
async function capture(name) {
  failure = 'UNVERIFIED';
  await browser.evaluate(async page => {
    const all = selector => document.querySelectorAll(selector);
    document.querySelector('#live')?.removeAttribute('id');
    all('details, dialog, .audit, .snapshot, input[type=hidden]').forEach(e => e.remove());
    all('select[name=node] option').forEach(e => { if (e.value) e.textContent = 'node-1'; });
    all('input[name=user]').forEach(e => { if (e.value) e.value = 'user-2'; });
    all('.bans .node').forEach(e => e.textContent = 'node-1');
    all('.bans .address').forEach(e => e.textContent = 'peer-1');
    for (const row of all('tbody tr')) {
      const c = row.cells;
      if (c.length === 1) {
        if (!c[0].classList.contains('empty')) c[0].textContent = '•••';
        continue;
      }
      switch (page) {
        case 'overview': case 'nodes':
          c[0].textContent = 'node-1';
          c[2].textContent = '•••';
          break;
        case 'online':
          c[0].textContent = 'user-1';
          c[1].textContent = 'peer-1';
          c[2].textContent = 'vpn-1';
          c[8].textContent = 'node-1';
          break;
        case 'traffic':
          if (row.closest('section') === document.querySelector('.columns section:last-child')) c[0].textContent = 'user-2';
          break;
        case 'audits':
          c[0].textContent = 'node-1 / user-1';
          c[2].textContent = c[2].innerText.split('\n').map((s, i) =>
            !s.trim() || s === '—' ? '—' : i ? 'vpn-1' : 'peer-1').join(' / ');
          break;
        case 'operations':
          if (!row.closest('.bans')) {
            c[1].textContent = 'node-1';
            if (c[2].textContent.startsWith('断开')) c[2].textContent = '断开 user-1';
            else if (c[2].textContent !== '重载配置') c[2].textContent = '解除封禁 peer-1';
            c[4].textContent = '•••';
          }
      }
    }
    await document.fonts.ready;
    await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
  }, name);
  const { data } = await browser.call('Page.captureScreenshot', { format: 'png' });
  const file = `${name}.png`;
  writeFileSync(join(output, file), Buffer.from(data, 'base64'), { flag: 'wx' });
  report.screenshots.push(file);
}

async function run() {
  const password = readFileSync(passwordFile, 'utf8').replace(/\r?\n$/, '');
  const days = JSON.parse(readFileSync(fixtureFile, 'utf8'));
  requireThat(password && !existsSync(tokenFile) && days.length === 2 && days[0].username &&
    days[0].username === days[1].username && Date.parse(days[1].date) - Date.parse(days[0].date) === 86400000 &&
    days.every(d => /^\d{4}-\d\d-\d\d$/.test(d.date) && [d.upload, d.download].every(n => Number.isSafeInteger(n) && n > 0)), 'UNVERIFIED');
  failure = 'BLOCKED';
  browser = launch();
  const { evaluate, call, wait } = browser;
  const product = await browser.start();
  requireThat(/^(HeadlessChrome|Chrome|Chromium)\/[\d.]+$/.test(product), 'BLOCKED');
  report.browser = product;

  await check('login', async e => {
    await navigate('/login', async () => {
      const { errorText } = await call('Page.navigate', { url: origin + '/' });
      requireThat(!errorText, 'BLOCKED');
    });
    e.httpsRedirect = true;
    // Missing CJK fonts render both characters as the same replacement box.
    e.chineseGlyphs = await evaluate(() => {
      const canvas = document.createElement('canvas');
      const ctx = canvas.getContext('2d');
      ctx.font = '24px system-ui, sans-serif';
      const glyph = text => {
        ctx.clearRect(0, 0, canvas.width, canvas.height);
        ctx.fillText(text, 0, 30);
        return canvas.toDataURL();
      };
      return glyph('登') !== glyph('录');
    });
    requireThat(e.chineseGlyphs, 'BLOCKED');
    await navigate('/', () => evaluate(value => {
      document.querySelector('input[type=password]').value = value;
      document.querySelector('form button').click();
    }, password));
    e.authenticated = true;
  });

  await check('overview', async e => {
    Object.assign(e, await evaluate(() => {
      const canvas = document.querySelector('canvas');
      const chart = Chart.getChart(canvas);
      const values = JSON.parse(canvas.dataset.values);
      const metrics = document.querySelectorAll('.metrics b');
      return {
        hours: chart.data.labels.length, connections: Number(metrics[2].innerText),
        rendered: chart.width > 0 && chart.height > 0 && chart.data.datasets.length === 2 &&
          ['Up', 'Down'].every((key, i) => chart.getDatasetMeta(i).data.length === 24 &&
            chart.data.datasets[i].data.every((n, j) => n === (values[j]?.[key] ?? null)) &&
            chart.data.datasets[i].data.some(n => n > 0)),
      };
    }));
    requireThat(e.hours === 24 && e.rendered && e.connections > 0);
  });
  await check('refresh', async e => {
    Object.assign(e, await evaluate(() => new Promise(resolve => {
      const old = document.querySelector('#live'), time = document.querySelector('#time').textContent;
      const observer = new MutationObserver(() => {
        if (old.isConnected) return;
        observer.disconnect();
        const fetches = performance.getEntriesByName(location.href).filter(r => r.initiatorType === 'fetch');
        resolve({ firstFetchMs: Math.round(fetches[0]?.startTime),
          changed: time !== document.querySelector('#time').textContent && !!Chart.getChart(document.querySelector('canvas')) });
      });
      observer.observe(old.parentNode, { childList: true });
    })));
    requireThat(e.changed && e.firstFetchMs >= 9500 && e.firstFetchMs <= 12500);
    await capture('overview');
  });
  await check('online', async e => {
    await navigate('/online');
    const sample = await evaluate(() => {
      for (const { cells: c } of document.querySelectorAll('tbody tr')) {
        if (c.length !== 10) continue;
        const bytes = [4, 5].map(i => Number(/^(\d+) B$/.exec(c[i].title)?.[1]));
        const rates = [6, 7].map(i => /^(\d+(?:\.\d+)?) (?:[KMGTPE]i)?B\/s$/.exec(c[i].innerText));
        if (bytes.every(Number.isSafeInteger) && bytes.some(n => n > 0) && rates.every(Boolean) && rates.some(r => +r[1] > 0))
          return { bytes, rates: rates.map(r => r[0]) };
      }
    });
    requireThat(sample, 'UNVERIFIED');
    Object.assign(e, sample);
    e.filtered = await evaluate(() => {
      const row = document.querySelector('tr[data-node]');
      const { node, user, ip } = document.querySelector('#search').elements;
      node.value = row.dataset.node;
      user.value = row.dataset.user;
      ip.value = row.cells[1].textContent;
      ip.dispatchEvent(new Event('input', { bubbles: true }));
      const visible = [...document.querySelectorAll('tr[data-node]:not([hidden])')];
      const ok = visible.includes(row) && visible.every(r => r.dataset.node === node.value &&
        r.dataset.user.toLowerCase().includes(user.value.toLowerCase()) &&
        [1, 2].some(i => r.cells[i].textContent.includes(ip.value)));
      node.value = user.value = ip.value = '';
      const sort = document.querySelectorAll('.sort')[4];
      sort.click();
      sort.click();
      const bytes = [...document.querySelectorAll('tr[data-node]')].map(r => parseInt(r.cells[4].title) || 0);
      return ok && bytes.every((v, i) => !i || bytes[i-1] >= v);
    });
    requireThat(e.filtered);
    e.refreshState = await evaluate(async () => {
      const node = document.querySelector('#search').elements.node;
      const name = node.options[1].text;
      node.options[1].text = 'outdated';
      node.selectedIndex = 1;
      const id = node.value;
      node.dispatchEvent(new Event('input', { bubbles: true }));
      const link = document.querySelector('tr[data-node]:not([hidden]) a');
      link.focus();
      await refresh();
      return !link.isConnected && document.activeElement.href === link.href &&
        node.value === id && node.options[1].text === name &&
        !!document.querySelector('th[aria-sort=descending]');
    });
    requireThat(e.refreshState);
    await capture('online');
  });
  await check('traffic', async e => {
    e.source = 'controlled';
    await navigate('/traffic');
    await navigate('/traffic', () => evaluate(([a, b]) => {
      const form = document.querySelector('.filters');
      form.elements.from.value = a.date + 'T23:00';
      form.elements.to.value = b.date + 'T01:00';
      form.elements.group.value = 'day';
      form.elements.node.selectedIndex = 1;
      form.querySelector('button').click();
    }, days));
    const ranking = await evaluate(user => {
      const rows = [...document.querySelectorAll('.columns section:last-child tbody tr')];
      const totals = rows.map(r => Number(/^(\d+) B$/.exec(r.cells[3]?.title)?.[1]));
      const total = [...document.querySelectorAll('.columns section:first-child tbody tr')]
        .reduce((sum, r) => sum + parseInt(r.cells[3].title, 10), 0);
      return { shares: rows.every((r, i) => {
        const bar = r.querySelector('progress');
        return bar?.max === total && bar.value === totals[i];
      }), sorted: totals.every((n, i) => Number.isSafeInteger(n) && (!i || totals[i-1] >= n)),
        rank: rows.findIndex(r => r.cells[0].innerText === user) + 1 };
    }, days[0].username);
    Object.assign(e, ranking);
    requireThat(e.shares && e.sorted && e.rank > 0);
    await navigate('/traffic', () => evaluate(rank => document.querySelectorAll('.columns section:last-child tbody a')[rank - 1].click(), e.rank));
    Object.assign(e, await evaluate(user => {
      const tables = [...document.querySelectorAll('.columns tbody')];
      const volumes = table => [...table.rows].map(r => [...r.cells].slice(1, 4).map(c => Number(/^(\d+) B$/.exec(c.title)?.[1])));
      return { filtered: document.querySelector('[name=user]').value === user && document.querySelector('[name=node]').selectedIndex === 1 &&
        tables[1].rows[0].cells[0].innerText === user, dates: [...tables[0].rows].map(r => r.cells[0].innerText.match(/^\d{4}-\d\d-\d\d$/)?.[0]),
        daily: volumes(tables[0]), ranking: volumes(tables[1]) };
    }, days[0].username));
    const expected = days.map(d => [d.upload, d.download, d.upload + d.download]).reverse();
    requireThat(e.filtered && JSON.stringify([e.dates, e.daily, e.ranking]) === JSON.stringify([
      [days[1].date, days[0].date], expected, [expected[0].map((v, i) => v + expected[1][i])],
    ]));
    e.timeline = await evaluate(() => {
      const canvas = document.querySelector('canvas');
      const original = { ...canvas.dataset };
      const points = [10, 1, 0].map(h => ({
        Label: '2026-01-01 ' + String(h).padStart(2, '0') + ':00', Up: h, Down: h,
      }));
      Object.assign(canvas.dataset, { from: '2026-01-01T00:00', to: '2026-01-01T12:00',
        group: 'hour', values: JSON.stringify(points) });
      Chart.getChart(canvas).destroy();
      draw();
      const chart = Chart.getChart(canvas);
      const [zero, one, gap, ten] = chart.getDatasetMeta(0).data;
      const ok = !zero.skip && zero.y === chart.scales.y.getPixelForValue(0) && gap.skip &&
        Math.abs((ten.x - zero.x) / (one.x - zero.x) - 10) < 0.001 &&
        chart.scales.x.max === Date.UTC(2026, 0, 1, 11);
      chart.destroy();
      Object.assign(canvas.dataset, original);
      draw();
      return ok;
    });
    requireThat(e.timeline);
    await capture('traffic');
  });
  await check('audits', async e => {
    await navigate('/audits');
    const rows = await evaluate(() => {
      const samples = [];
      for (const { cells: c } of document.querySelectorAll('tbody tr')) {
        if (c.length !== 7 || c[5].innerText.includes('—')) continue;
        const toggle = c[6].querySelector('.expand');
        const detail = document.getElementById(toggle.getAttribute('aria-controls'));
        const height = c[6].parentElement.offsetHeight;
        toggle.click();
        const expanded = !detail.hidden && detail.cells[0].colSpan === c.length &&
          toggle.getAttribute('aria-expanded') === 'true' && c[6].parentElement.offsetHeight === height;
        toggle.click();
        if (!expanded || !detail.hidden || toggle.getAttribute('aria-expanded') !== 'false') return null;
        const base = /基线 (\d+) \/ (\d+)$/.exec(detail.textContent);
        const pair = i => [...c[i].querySelectorAll('span')].map(s => Number(/^(-?\d+) B$/.exec(s.title)?.[1]));
        samples.push({ base: base.slice(1).map(Number), counted: pair(3), final: pair(4), diff: pair(5) });
      }
      return samples;
    });
    requireThat(rows !== null);
    requireThat(rows.length, 'UNVERIFIED');
    e.samples = rows;
    requireThat(rows.every(r => Object.values(r).every(v => v.length === 2 && v.every(Number.isSafeInteger)) &&
      r.diff.every((d, i) => d === r.final[i] - r.base[i] - r.counted[i])));
    await capture('audits');
  });
  await check('operations', async e => {
    await navigate('/operations');
    Object.assign(e, await evaluate(() => {
      const actions = [...document.querySelectorAll('#live > section:last-of-type tbody tr')]
        .filter(r => r.cells[3]?.innerText === '成功').map(r => r.cells[2].innerText);
      return { disconnect: actions.filter(a => a.startsWith('断开 ')).length,
        unban: actions.filter(a => a.startsWith('解除封禁 ')).length, reload: actions.filter(a => a === '重载配置').length };
    }));
    requireThat(e.disconnect >= 2 && e.unban && e.reload);
    await capture('operations');
  });
  await check('nodes', async e => {
    await navigate('/nodes');
    Object.assign(e, await evaluate(() => {
      const c = document.querySelector('tbody tr').cells;
      return { online: c[1].innerText === '在线', offsetSeconds: Number(/([+-]\d+\.\d{2}) s$/.exec(c[4].innerText)?.[1]),
        targets: document.querySelectorAll('button[value=rotate]').length };
    }));
    requireThat(e.online && Number.isFinite(e.offsetSeconds) && e.targets === 1);
    await capture('nodes');
  });
  await check('rotate', async e => {
    await navigate('/nodes');
    e.confirmed = await evaluate(() => {
      document.querySelector('.menu summary').click();
      document.querySelector('button[value=rotate]').click();
      const dialog = document.querySelector('#confirm[open]');
      const node = document.querySelector('tbody tr td a').textContent;
      if (dialog?.querySelector('h2').textContent !== '轮换节点 Token？' ||
          !dialog.querySelector('#impact').textContent.includes(`节点 ${node} 生成新 Token，旧 Token 会立即失效`) ||
          dialog.querySelector('[value=ok]').textContent !== '轮换 Token') return false;
      dialog.querySelector('[value=ok]').click();
      return true;
    });
    requireThat(e.confirmed);
    const token = await evaluate(() => new Promise(resolve => {
      const poll = () => {
        if (document.querySelector('#error').textContent) return resolve(null);
        const pre = document.querySelector('dialog[open] pre');
        if (!pre) return setTimeout(poll, 50);
        const id = document.querySelector('button[value=rotate]').form.elements.id.value;
        resolve(new RegExp(`^node_id: ${id}\\ntoken: ([\\w-]{43})$`).exec(pre.textContent)?.[1]);
      };
      poll();
    }));
    requireThat(token);
    writeFileSync(tokenFile, token + '\n', { flag: 'wx', mode: 0o600 });
    e.cleared = await evaluate(() => new Promise(resolve => {
      const dialog = document.querySelector('#token');
      dialog.addEventListener('close', () => resolve(!dialog.querySelector('pre').textContent));
      dialog.querySelector('button').click();
    }));
    requireThat(e.cleared);
  });
}

try {
  mkdirSync(output, { recursive: true });
  await run();
  requireThat(report.screenshots.length === 6 && checks.every(c => c.status === 'PASS'), 'UNVERIFIED');
  report.status = 'PASS';
} catch {
  // CDP exceptions can contain credentials, URLs and user-supplied text.
  report.status = failure;
  if (current) current.status = failure;
} finally {
  await browser?.close();
  writeFileSync(join(output, 'report.json'), JSON.stringify(report, null, 2) + '\n');
  if (report.status !== 'PASS') process.exitCode = 1;
}
