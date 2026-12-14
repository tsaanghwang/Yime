'use strict';
const { randomUUID } = require('node:crypto');
const { planMany } = require('./ranges.cjs');

function check(ok) {
  if (!ok) throw Error('binding rejected');
}
function same(a, b) {
  return JSON.stringify(a) === JSON.stringify(b);
}
function snapshot(v, editor, doc) {
  check(
    v.window.state.focused &&
      v.window.activeTextEditor === editor &&
      editor.document === doc &&
      !doc.isClosed &&
      doc.isUntitled &&
      v.window.visibleTextEditors.includes(editor) &&
      doc.languageId === 'markdown',
  );
  return {
    version: doc.version,
    text: doc.getText(),
    selections: editor.selections.map((s) => [doc.offsetAt(s.anchor), doc.offsetAt(s.active)]),
  };
}

// This object is not reusable after any loss, including a change away and back.
function bind(v, editor, request) {
  const doc = editor.document;
  check(
    request.operation === 'bind' &&
      Number.isSafeInteger(request.window) &&
      request.window > 0 &&
      Number.isSafeInteger(request.focus) &&
      request.focus > 0,
  );
  const token = randomUUID();
  const uri = doc.uri.toString();
  let state = snapshot(v, editor, doc),
    dead = false,
    writing = false,
    seq = 0,
    busy = false;
  const revoke = () => {
    dead = true;
  };
  const listeners = [
    v.window.onDidChangeWindowState((e) => {
      if (!e.focused) revoke();
    }),
    v.window.onDidChangeActiveTextEditor(revoke),
    v.workspace.onDidCloseTextDocument((d) => {
      if (d === doc) revoke();
    }),
    v.window.onDidChangeTextEditorSelection((e) => {
      if (e.textEditor === editor && !writing) revoke();
    }),
    v.workspace.onDidChangeTextDocument((e) => {
      if (e.document === doc && e.contentChanges.length && !writing) revoke();
    }),
  ];
  function valid() {
    check(!dead && doc.uri.toString() === uri && same(snapshot(v, editor, doc), state));
  }
  async function handle(q) {
    if (dead || busy) {
      revoke();
      throw Error('inactive');
    }
    busy = true;
    try {
      check(q.version === 2 && q.sequence === ++seq);
      const fields = ['version', 'sequence', 'operation'];
      fields.push(...(seq === 1 ? ['window', 'focus'] : ['activationId', 'generation']));
      if (q.operation === 'edit') fields.push('key', 'text', 'extend');
      check(same(Object.keys(q).sort(), fields.sort()));
      valid();
      const reply = {
        version: 2,
        sequence: seq,
        activationId: token,
        generation: 1,
        retryAllowed: false,
        ok: true,
      };
      if (seq === 1) {
        check(q === request);
        return { ...reply, outcome: 'bound' };
      }
      check(q.activationId === token && q.generation === 1);
      if (q.operation === 'status') return { ...reply, outcome: 'ready' };
      check(
        q.operation === 'edit' &&
          q.extend === false &&
          typeof q.text === 'string' &&
          ((q.key === 'Backspace' && q.text === '') || (q.key === '' && q.text !== '')),
      );
      const p = planMany(state.text, state.selections, q.text);
      if (p.edits.length) {
        writing = true;
        const ok = await editor.edit((b) => {
          valid();
          for (const [a, end] of p.edits) {
            const range = new v.Range(doc.positionAt(a), doc.positionAt(end));
            if (q.text) b.replace(range, q.text);
            else b.delete(range);
          }
        });
        writing = false;
        check(ok);
        state = { version: state.version + 1, text: p.text, selections: p.carets };
        valid();
      }
      return { ...reply, outcome: 'applied' };
    } catch (e) {
      revoke();
      throw e;
    } finally {
      writing = false;
      busy = false;
    }
  }
  return {
    handle,
    dispose() {
      revoke();
      for (const d of listeners) d.dispose();
    },
  };
}
module.exports = { bind, check };
