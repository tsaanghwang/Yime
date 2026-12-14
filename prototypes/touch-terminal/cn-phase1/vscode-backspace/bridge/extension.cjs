'use strict';
const v = require('vscode');
const net = require('node:net'),
  path = require('node:path'),
  fs = require('node:fs');
const { channel } = require('./protocol.cjs');
const { bind, check } = require('./lease.cjs');
const cases = require('./cases.cjs');
const delay = (ms) => new Promise((r) => setTimeout(r, ms));

exports.activate = async (context) => {
  const { CN55_PIPE: name, CN55_SECRET: secret } = process.env;
  delete process.env.CN55_SECRET;
  delete process.env.CN55_PIPE;
  if (
    context.extensionMode !== v.ExtensionMode.Development ||
    !/^cn55-[0-9a-f]{48}$/.test(name) ||
    v.version !== '1.150.0' ||
    v.env.appName !== 'Visual Studio Code' ||
    v.env.remoteName ||
    v.env.uiKind !== v.UIKind.Desktop ||
    v.workspace.workspaceFolders?.length ||
    process.platform !== 'win32' ||
    process.arch !== 'x64'
  )
    return;
  const product = JSON.parse(fs.readFileSync(path.join(v.env.appRoot, 'product.json'), 'utf8'));
  if (product.commit !== 'c1c08d4bc39acf595a956a93846b9cd257d466af') return;
  const socket = net.connect('\\\\.\\pipe\\' + name);
  const wire = channel(socket, secret, 'host');
  let editor, doc, other, lease, watch;
  const changes = [];
  context.subscriptions.push({
    dispose() {
      wire.close();
      lease?.dispose();
      watch?.dispose();
    },
  });
  async function setup(r) {
    check(!editor && Object.hasOwn(cases, r.sample) && !v.window.activeTextEditor);
    const [sample, pairs] = cases[r.sample];
    other = await v.workspace.openTextDocument({ language: 'markdown', content: '隔离' });
    doc = await v.workspace.openTextDocument({ language: 'markdown', content: sample });
    editor = await v.window.showTextDocument(doc, { preview: false });
    const eol = r.crlf ? v.EndOfLine.CRLF : v.EndOfLine.LF;
    if (doc.eol !== eol) check(await editor.edit((b) => b.setEndOfLine(eol)));
    const position = (i) => {
      const lines = sample.slice(0, i).split('\n');
      return new v.Position(lines.length - 1, lines.at(-1).length);
    };
    editor.selections = pairs.map(([a, b]) => new v.Selection(position(a), position(b)));
    await delay(200);
    watch = v.workspace.onDidChangeTextDocument((e) => {
      if (e.document === doc && e.contentChanges.length && changes.length < 32)
        changes.push(e.contentChanges.map((c) => [c.rangeOffset, c.rangeLength, c.text.length]));
    });
    return { ready: true };
  }
  async function control(r) {
    if (r.kind === 'setup') return setup(r);
    if (r.kind === 'audit') {
      check(doc && !doc.isClosed);
      const text = doc.getText();
      // Return only allowlisted generated samples in the scripted lab.
      check(/^[测试新甲乙丙丁戊己🧪\r\n]{0,64}$/u.test(text));
      return {
        text,
        version: doc.version,
        selections: editor.selections.map((s) => [doc.offsetAt(s.anchor), doc.offsetAt(s.active)]),
        changes,
        otherIntact: other.getText() === '隔离',
      };
    }
    if (r.kind === 'switch') {
      check(lease);
      if (r.to === 'document') {
        await v.window.showTextDocument(other, { preview: false });
        await v.window.showTextDocument(doc, { preview: false });
      } else if (r.to === 'selection') {
        const old = editor.selections;
        editor.selection = new v.Selection(0, 0, 0, 0);
        await delay(80);
        editor.selections = old;
      } else if (r.to === 'input') {
        const box = v.window.createInputBox();
        context.subscriptions.push(box);
        box.show();
      } else throw Error('unsupported');
      await delay(200);
      return { switched: true };
    }
    check(r.kind === 'request' && editor);
    if (!lease) lease = bind(v, editor, r.body);
    return { reply: await lease.handle(r.body) };
  }
  try {
    wire.send({
      kind: 'ready',
      root: v.env.appRoot,
      extension: context.extensionPath,
      version: v.version,
      host: process.pid,
    });
    for (;;) {
      const r = await wire.read(120000);
      try {
        wire.send(await control(r));
      } catch {
        lease?.dispose();
        wire.send({ rejected: true });
      }
    }
  } catch {
  } finally {
    wire.close();
    lease?.dispose();
    watch?.dispose();
  }
};
