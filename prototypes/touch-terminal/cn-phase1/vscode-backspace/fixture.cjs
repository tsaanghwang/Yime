'use strict';
const v = require('vscode');
const fs = require('node:fs');
const path = require('node:path');
const { createEditorRoute } = require('./model.cjs');

// Never run as an installed extension. No workspace, network or user file.
exports.activate = (context) => {
  const home = path.dirname(context.extensionPath);
  if (
    context.extensionMode !== v.ExtensionMode.Development ||
    !/^cn55-[a-zA-Z0-9]+$/.test(path.basename(home)) ||
    v.workspace.workspaceFolders?.length ||
    !fs.existsSync(path.join(home, 'cn55.scratch'))
  )
    return;
  const { surface, selected, series } = JSON.parse(
    fs.readFileSync(path.join(home, 'cn55.scratch')),
  );
  let input,
    route,
    last = 0,
    sequence = 0,
    busy = false,
    stopped = false;
  const changes = [];
  const sample = (s) => {
    if (!/^[测试新]{0,8}$/.test(s)) throw Error('unknown sample');
    return s;
  };
  async function handle(r) {
    if (r.op === 'setup' && r.id === 1) {
      if (surface === 'input') {
        input = v.window.createInputBox();
        input.value = '测试';
        input.valueSelection = [selected ? 1 : 2, 2];
        input.show();
      } else if (surface === 'search') {
        await v.commands.executeCommand('workbench.extensions.search', '@installed 测试');
        await v.commands.executeCommand('cursorEnd');
        if (selected) await v.commands.executeCommand('cursorLeftSelect');
      } else if (surface === 'markdown') {
        const content = series ? '测试'.repeat(4) : '测试';
        const doc = await v.workspace.openTextDocument({ language: 'markdown', content });
        const editor = await v.window.showTextDocument(doc, { preview: false });
        editor.selection = new v.Selection(0, selected ? 1 : content.length, 0, content.length);
        route = createEditorRoute(v, editor);
        context.subscriptions.push(
          v.workspace.onDidChangeTextDocument((e) => {
            if (e.document !== doc || changes.length >= 40) return;
            for (const c of e.contentChanges)
              changes.push([e.document.version, c.rangeOffset, c.rangeLength, c.text.length]);
          }),
        );
      } else throw Error('surface');
      return { setup: true };
    }
    if (!v.window.state.focused) throw Error('lost window');
    if (r.op === 'read') {
      if (input) return { text: sample(input.value) };
      if (route) {
        const snap = route.current();
        sample(snap.text);
        return { ...snap, changes: changes.slice() };
      }
      return { search: true };
    }
    if (
      !['delete', 'insert'].includes(r.op) ||
      !Number.isSafeInteger(r.sequence) ||
      r.sequence <= sequence
    )
      throw Error('bad request');
    sequence = r.sequence;
    if (r.op === 'insert' && r.text !== '新') throw Error('unexpected fixture input');
    if (route) return route.apply(sequence, r.expected, r.op, r.text);
    // Scratch window with the local extensions filter only. Its embedded
    // Monaco control has no public TextEditor. Never use this on a document.
    if (
      surface !== 'search' ||
      v.window.activeTextEditor ||
      r.expected.text !== (r.op === 'delete' ? '测试' : '测')
    )
      throw Error('unavailable route');
    if (r.op === 'delete') await v.commands.executeCommand('deleteLeft');
    else await v.commands.executeCommand('type', { text: r.text });
    return { commands: 1 };
  }
  const timer = setInterval(async () => {
    if (busy || stopped) return;
    let req;
    try {
      req = JSON.parse(fs.readFileSync(path.join(home, 'request.json'), 'utf8'));
    } catch {
      return;
    }
    if (req.id <= last) return;
    busy = true;
    let response;
    try {
      if (req.id !== last + 1) throw Error('id gap');
      last = req.id;
      response = await handle(req);
    } catch {
      stopped = true;
      response = { error: 'case stopped' };
    }
    fs.writeFileSync(path.join(home, 'result.json'), JSON.stringify({ id: last, ...response }));
    busy = false;
  }, 15);
  context.subscriptions.push({
    dispose() {
      clearInterval(timer);
      input?.dispose();
    },
  });
};
