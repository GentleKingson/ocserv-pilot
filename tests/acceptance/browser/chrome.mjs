import { spawn } from 'node:child_process';
import { EventEmitter, once } from 'node:events';
import { existsSync, mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

// CDP over inherited pipes: no listening port, profile reuse or browser logs.
export function launch() {
  const profile = mkdtempSync(join(tmpdir(), 'ocp-chrome-'));
  const binary = process.env.CHROME || ['google-chrome', 'chromium', 'chromium-browser']
    .find(name => process.env.PATH.split(':').some(dir => existsSync(join(dir, name))));
  const child = spawn(binary || 'chromium', [
    '--headless', '--no-first-run', '--disable-background-networking',
    '--remote-debugging-pipe', `--user-data-dir=${profile}`, 'about:blank',
  ], { stdio: ['ignore', 'ignore', 'ignore', 'pipe', 'pipe'] });
  const events = new EventEmitter();
  const stop = new AbortController();
  const abort = () => stop.abort();
  child.on('error', abort);
  child.stdio[3].on('error', abort);
  child.stdio[4].on('error', abort);
  const closed = new Promise(resolve => child.once('close', () => { abort(); resolve(); }));
  let buffer = '', id = 0, sessionId;
  child.stdio[4].setEncoding('utf8').on('data', chunk => {
    const parts = (buffer + chunk).split('\0');
    buffer = parts.pop();
    for (const part of parts) {
      const message = JSON.parse(part);
      events.emit(message.id || message.method, message);
    }
  });

  function wait(name) {
    return once(events, name, { signal: AbortSignal.any([stop.signal, AbortSignal.timeout(18000)]) });
  }
  async function call(method, params = {}) {
    const reply = wait(++id);
    child.stdio[3].write(JSON.stringify({ id, method, params, sessionId }) + '\0');
    const [message] = await reply;
    if (message.error) throw Error(method);
    return message.result;
  }
  async function evaluate(fn, arg) {
    const { result, exceptionDetails } = await call('Runtime.evaluate', {
      expression: `(${fn})(${JSON.stringify(arg)})`, returnByValue: true, awaitPromise: true,
    });
    if (exceptionDetails) throw Error('page script');
    return result.value;
  }
  async function start() {
    const { product } = await call('Browser.getVersion');
    const { targetId } = await call('Target.createTarget', { url: 'about:blank' });
    ({ sessionId } = await call('Target.attachToTarget', { targetId, flatten: true }));
    await call('Page.enable');
    await call('Emulation.setDeviceMetricsOverride', { width: 1440, height: 1100, deviceScaleFactor: 1, mobile: false });
    return product;
  }
  async function close() {
    if (!stop.signal.aborted) child.stdio[3].end(JSON.stringify({ id: ++id, method: 'Browser.close' }) + '\0');
    const timer = setTimeout(() => child.kill('SIGKILL'), 3000);
    await closed;
    clearTimeout(timer);
    rmSync(profile, { recursive: true, force: true, maxRetries: 3 });
  }
  return { start, call, wait, evaluate, close };
}
