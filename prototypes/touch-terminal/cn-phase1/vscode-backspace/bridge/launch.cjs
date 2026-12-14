'use strict';
const fs = require('node:fs'),
  path = require('node:path'),
  os = require('node:os');
const net = require('node:net'),
  { spawn } = require('node:child_process');
const { once } = require('node:events'),
  { createInterface } = require('node:readline');
const { randomBytes } = require('node:crypto'),
  { setTimeout: delay } = require('node:timers/promises');
const assert = require('node:assert/strict');
const { channel } = require('./protocol.cjs');
const cases = require('./cases.cjs');
const [root, out, mode, ec, eol, dataDir] = process.argv.slice(2);
const sample =
  mode === 'linked'
    ? 'multi'
    : mode === 'lost'
      ? 'series'
      : Object.hasOwn(cases, mode)
        ? mode
        : 'caret';
const negative = ['document', 'selection', 'input', 'late'].includes(mode);
const manual = ['ui', 'smoke'].includes(mode);
const windowed = manual || mode === 'linked';
assert(negative || windowed || mode === 'lost' || Object.hasOwn(cases, mode));
assert(['on', 'off'].includes(ec) && ['lf', 'crlf'].includes(eol));
const code = path.resolve(process.env.LOCALAPPDATA, 'Programs/Microsoft VS Code/Code.exe');
const work = fs.mkdtempSync(path.join(os.tmpdir(), 'cn55-'));
const data = path.join(work, 'data'),
  dev = path.join(work, 'dev');
fs.mkdirSync(path.join(data, 'User'), { recursive: true });
fs.mkdirSync(dev);
fs.mkdirSync(path.join(work, 'empty'));
fs.writeFileSync(
  path.join(data, 'User/settings.json'),
  JSON.stringify({
    'update.mode': 'none',
    'telemetry.telemetryLevel': 'off',
    'workbench.startupEditor': 'none',
    'extensions.autoCheckUpdates': false,
    'extensions.autoUpdate': false,
    'window.restoreWindows': 'none',
    'editor.editContext': ec === 'on',
    'editor.accessibilitySupport': 'off',
    'files.hotExit': 'onExitAndWindowClose',
    'editor.formatOnType': false,
    'editor.minimap.enabled': false,
    'editor.wordWrap': 'off',
  }),
);
for (const n of ['extension.cjs', 'protocol.cjs', 'lease.cjs', 'ranges.cjs', 'cases.cjs'])
  fs.copyFileSync(path.join(__dirname, n), path.join(dev, n));
fs.writeFileSync(
  path.join(dev, 'package.json'),
  JSON.stringify({
    name: 'cn55-test-link',
    publisher: 'local',
    version: '0.1.0',
    engines: { vscode: '^1.150.0' },
    main: './extension.cjs',
    activationEvents: ['*'],
  }),
);
const name = 'cn55-' + randomBytes(24).toString('hex'),
  secret = randomBytes(32).toString('hex');
const env = { ...process.env };
for (const k in env) if (/^(VSCODE_|ELECTRON_|YIME_|CN55_|NODE_OPTIONS)/i.test(k)) delete env[k];
const server = net.createServer();
let wire,
  proc,
  driver,
  ws,
  id = 0,
  owned = false;
function deadline(p, ms) {
  let timer;
  return Promise.race([
    p,
    new Promise((_, fail) => {
      timer = setTimeout(() => fail(Error('timeout')), ms);
    }),
  ]).finally(() => clearTimeout(timer));
}
// This local observer is restricted to the new development instance. Only
// fixed focus/identity queries and closing that instance are allowed.
async function main(expression) {
  const n = ++id;
  return deadline(
    new Promise((ok, fail) => {
      const onmsg = (e) => {
        const r = JSON.parse(e.data);
        if (r.id !== n) return;
        ws.removeEventListener('message', onmsg);
        if (r.result?.exceptionDetails || r.error) fail(Error('observer failed'));
        else ok(r.result.result.value);
      };
      ws.addEventListener('message', onmsg);
      ws.send(
        JSON.stringify({
          id: n,
          method: 'Runtime.evaluate',
          params: { expression, awaitPromise: true, returnByValue: true },
        }),
      );
    }),
    2000,
  );
}
const view = (src) => main('cnWindow.webContents.executeJavaScript(' + JSON.stringify(src) + ')');
async function focus() {
  return main(
    'cnWindow.isFocused() && cnWindow.webContents.executeJavaScript("globalThis.cnFocusOK?.()===true")',
  );
}
async function run() {
  const incoming = once(server, 'connection');
  server.maxConnections = 1;
  server.listen('\\\\.\\pipe\\' + name);
  await once(server, 'listening');
  proc = spawn(
    code,
    [
      '--inspect=127.0.0.1:0',
      '--user-data-dir=' + data,
      '--extensions-dir=' + path.join(work, 'empty'),
      '--extensionDevelopmentPath=' + dev,
      '--new-window',
      '--disable-extensions',
      '--disable-updates',
      '--skip-welcome',
      '--skip-release-notes',
      '--disable-telemetry',
      '--host-resolver-rules=MAP * ~NOTFOUND',
    ],
    { env: { ...env, CN55_PIPE: name, CN55_SECRET: secret }, stdio: ['ignore', 'ignore', 'pipe'] },
  );
  const hello = incoming.then(([socket]) => {
    server.close();
    wire = channel(socket, secret, 'relay');
    return wire.read(5000);
  });
  hello.catch(() => {});
  let url;
  proc.stderr.on('data', (b) => {
    url ??= String(b).match(/ws:\/\/127\.0\.0\.1:\d+\/[0-9a-f-]+/)?.[0];
  });
  for (let i = 0; i < 100 && !url && proc.exitCode === null; i++) await delay(80);
  assert(url, 'no isolated observer');
  ws = new WebSocket(url);
  await deadline(
    new Promise((ok, bad) => {
      ws.onopen = ok;
      ws.onerror = bad;
    }),
    3000,
  );
  assert(await main('process.pid===' + proc.pid + '&&process.type==="browser"'));
  owned = true;
  const h = await deadline(hello, 15000);
  assert(h.kind === 'ready' && h.version === '1.150.0' && path.relative(h.extension, dev) === '');
  const identity = await main(
    'globalThis.cnElectron=process.getBuiltinModule("module").createRequire(process.execPath)("electron");[process.execPath,cnElectron.app.getPath("userData"),cnElectron.app.getVersion(),cnElectron.app.getAppPath(),cnElectron.BrowserWindow.getAllWindows().length]',
  );
  assert.equal(path.resolve(identity[0]), code);
  assert.equal(path.relative(identity[1], data), '');
  assert.equal(identity[2], h.version);
  assert.equal(path.relative(identity[3], h.root), '');
  assert.equal(identity[4], 1);
  const hwnd = await main(
    'globalThis.cnWindow=cnElectron.BrowserWindow.getAllWindows()[0];cnWindow.focus();cnWindow.getNativeWindowHandle().readUInt32LE(0)',
  );
  await delay(350);
  const ready = await wire.call({ kind: 'setup', sample, crlf: eol === 'crlf' });
  assert(ready.ready, 'scratch setup refused');
  await delay(450);
  const witness = await view('(' + installWitness.toString() + ')()');
  assert(witness.valid, 'not focused on a single document editor: ' + JSON.stringify(witness));
  assert.equal(witness.ec, ec === 'on');
  const before = await wire.call({ kind: 'audit' });
  assert.equal(before.text, cases[sample][0].replaceAll('\n', eol === 'crlf' ? '\r\n' : '\n'));
  assert.deepEqual(
    before.selections,
    cases[sample][1].map((pair) =>
      pair.map(
        (i) => cases[sample][0].slice(0, i).replaceAll('\n', eol === 'crlf' ? '\r\n' : '\n').length,
      ),
    ),
  );
  assert(await focus());
  const report = {
    mode,
    ec,
    eol,
    version: h.version,
    element: witness.tag,
    editContext: witness.ec,
    before,
    requests: [],
  };
  const opts = { ...env, CN55_PID: String(proc.pid), CN55_HWND: String(hwnd), CN55_CASE: mode };
  if (windowed) {
    assert(dataDir);
    opts.CN55_DATA = path.resolve(dataDir);
  }
  driver = spawn(
    path.resolve(out, 'cn55-driver.exe'),
    ['-test.run=^TestCN55LinkedEditor$', '-test.timeout=115s'],
    {
      env: opts,
      windowsHide: true,
      cwd: path.resolve(root, 'go-backend/cmd/yime-touch-keyboard'),
      stdio: ['pipe', 'pipe', 'inherit'],
    },
  );
  const done = once(driver, 'exit');
  let denied = false;
  for await (const line of createInterface({ input: driver.stdout })) {
    if (line === 'BOUND') {
      report.bound = true;
      console.log('BOUND');
      continue;
    }
    if (manual && line.startsWith('SESSION ')) {
      report.session = JSON.parse(line.slice(8));
      continue;
    }
    if (line.startsWith('TRACE ')) {
      const events = JSON.parse(line.slice(6));
      report.trace = events.map((e) => [
        e.Index,
        e.Session,
        e.Action,
        e.Sequence,
        e.Operation,
        e.Stage,
        e.Blocked,
        e.Micros,
      ]);
      continue;
    }
    if (!line.startsWith('CN55 ')) {
      if (line.includes('FAIL') || line.includes('.go:')) console.log(line.slice(0, 200));
      continue;
    }
    if (denied) {
      driver.stdin.write('\n');
      continue;
    }
    const q = JSON.parse(Buffer.from(line.slice(5), 'base64'));
    const event = {
      sequence: q.sequence,
      op:
        q.operation === 'edit'
          ? !q.key
            ? 'insert'
            : q.key === 'Backspace'
              ? 'Backspace'
              : 'unsupported'
          : q.operation,
    };
    report.requests.push(event);
    if (q.operation === 'bind') assert.equal(q.window, hwnd);
    if (negative && q.sequence === (mode === 'late' ? 3 : 2)) {
      const response = await wire.call({ kind: 'switch', to: mode === 'late' ? 'input' : mode });
      assert(response.switched);
    }
    if (!(await focus())) {
      event.outcome = 'focus-revoked';
      denied = true;
      driver.stdin.write('\n');
      continue;
    }
    const response = await wire.call({ kind: 'request', body: q }, 2300);
    const held = await focus();
    if (!held || response.rejected) {
      event.outcome = held ? 'lease-revoked' : 'focus-revoked';
      denied = true;
      driver.stdin.write('\n');
      continue;
    }
    if (q.operation === 'edit' && !manual) {
      const actual = await wire.call({ kind: 'audit' });
      assert(actual.otherIntact);
      event.actual = {
        text: actual.text,
        version: actual.version,
        selections: actual.selections,
        changes: actual.changes.at(-1),
      };
    }
    if (mode === 'lost' && q.sequence === 15) {
      // Deliberately lose the receipt after the editor applied deletion seven.
      event.outcome = 'dropped';
      denied = true;
      driver.stdin.write('\n');
      continue;
    }
    const r = response.reply;
    assert.equal(r.sequence, q.sequence);
    event.outcome = r.outcome;
    driver.stdin.write(Buffer.from(JSON.stringify(r)).toString('base64') + '\n');
  }
  const [exit] = await done;
  if (mode === 'ui') {
    assert(exit === 0 && report.bound, 'isolated keyboard stopped before binding');
    assert(report.session);
    const file = path.resolve(out, 'ui-' + ec + '-' + Date.now() + '.json');
    fs.writeFileSync(
      file,
      JSON.stringify({ ec, requests: report.requests, session: report.session }, null, 2) + '\n',
      { flag: 'wx' },
    );
    console.log('UI closed, diagnostics', file);
    return;
  }
  await delay(420);
  const after = await wire.call({ kind: 'audit' });
  report.after = after;
  if (!negative && !manual) {
    assert(await focus());
    report.rendered = await view('(' + readSample.toString() + ')()');
    assert.equal(report.rendered.lines, after.text.replaceAll('\r\n', '\n'));
    if (witness.ec && !after.text.includes('\n')) assert.equal(report.rendered.buffer, after.text);
  }
  assert(exit === 0, 'driver stopped: ' + JSON.stringify(report.requests.slice(-3)));
  assert(after.otherIntact);
  if (windowed) assert(report.bound);
  if (mode === 'smoke') assert(report.session.Recent.some((e) => e.Stage === 'adopt'));
  if (!manual) verify(report);
  fs.writeFileSync(
    path.resolve(out, mode + '-' + ec + '-' + eol + '.json'),
    JSON.stringify(report, null, 2) + '\n',
  );
  console.log('PASS', mode, ec, eol, report.requests.length, after.changes?.length);
}
function readSample() {
  if (!globalThis.cnFocusOK()) return null;
  const el = document.activeElement;
  const lines = Array.from(el.closest('.monaco-editor').querySelectorAll('.view-lines .view-line'))
    .sort((a, b) => a.offsetTop - b.offsetTop)
    .map((line) => line.textContent.replaceAll('\u00a0', ' ').trimEnd())
    .join('\n');
  const buffer = el.editContext?.text ?? null;
  const allowed = /^[测试新甲乙丙丁戊己🧪\r\n]{0,64}$/u;
  if (!allowed.test(lines) || (buffer !== null && !allowed.test(buffer))) return null;
  return { lines, buffer };
}
function installWitness() {
  const el = document.activeElement;
  const editor = el.closest('.monaco-editor');
  const area = el.closest('.part.editor');
  let revoked = false;
  const revoke = () => {
    revoked = true;
  };
  el.addEventListener('blur', revoke, true);
  window.addEventListener('blur', revoke);
  const ec = !!el.editContext;
  globalThis.cnFocusOK = () =>
    !revoked &&
    document.hasFocus() &&
    document.activeElement === el &&
    el.isConnected &&
    !!editor &&
    !!area &&
    editor.closest('.part.editor') === area &&
    !editor.classList.contains('readonly') &&
    editor.querySelectorAll('.view-lines').length === 1 &&
    (ec ? el.classList.contains('native-edit-context') : el.matches('textarea.inputarea'));
  return { valid: globalThis.cnFocusOK(), ec, editor: !!editor, area: !!area, tag: el.tagName };
}
function verify(report) {
  const { requests, trace, before, after } = report;
  assert.equal(requests[0].outcome, 'bound');
  if (negative) {
    assert.equal(requests.length, mode === 'late' ? 3 : 2);
    assert(requests.at(-1).outcome.endsWith('revoked'));
    assert.equal(
      trace.some((e) => e[6]),
      mode === 'late',
    );
    assert.equal(before.text, after.text);
    assert.equal(after.changes.length, 0);
    return;
  }
  const edits = requests.filter((r) => r.op === 'Backspace' || r.op === 'insert');
  const lost = mode === 'lost',
    n = sample === 'series' ? 7 : 1;
  assert.equal(edits.length, n + Number(!lost));
  assert.equal(after.changes.length, edits.length);
  assert.equal(after.version - before.version, edits.length);
  assert.equal(
    trace.some((e) => e[6]),
    lost,
  );
  for (const [i, edit] of edits.entries()) {
    assert.equal(edit.actual.version, before.version + i + 1);
    assert.deepEqual(edit.actual.changes, after.changes[i]);
    assert.equal(edit.sequence, 3 + 2 * i);
    assert.equal(edit.op, i < n ? 'Backspace' : 'insert');
    assert.equal(edit.outcome, lost && i === 6 ? 'dropped' : 'applied');
  }
  const expected = {
    caret: '测新',
    selected: '测新',
    lines: '甲乙新丙丁',
    span: '甲新丁',
    multi: '甲新乙\n新\n戊新',
    middle: '新乙\n新丁\n新己',
    first: '新甲乙\n丙新',
    series: lost ? '测' : '测新',
  };
  assert.equal(after.text, expected[sample].replaceAll('\n', eol === 'crlf' ? '\r\n' : '\n'));
}
run()
  .catch((e) => {
    console.error(e.message);
    process.exitCode = 1;
  })
  .finally(async () => {
    driver?.stdin.destroy();
    wire?.close();
    server.close();
    if (owned && ws?.readyState === 1)
      await main(
        'setTimeout(()=>process.getBuiltinModule("module").createRequire(process.execPath)("electron").app.quit(),100);true',
      ).catch(() => {});
    ws?.close();
    if (proc) {
      proc.stderr.destroy();
      proc.unref();
      for (let i = 0; proc.exitCode === null && i < 100; i++) await delay(50);
      if (proc.exitCode !== 0) {
        console.error('unconfirmed development host exit');
        process.exitCode = 1;
      }
    }
  });
