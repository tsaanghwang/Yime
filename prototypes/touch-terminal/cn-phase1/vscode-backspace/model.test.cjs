'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const { plan, createEditorRoute } = require('./model.cjs');

function fixture(text = '测试', start = 1, end = 2) {
  let writes = 0;
  const editor = {
    document: { version: 1, lineCount: 1, getText: () => text },
    selections: [null],
    selection: { start: { line: 0, character: start }, end: { line: 0, character: end } },
    async edit(build) {
      const change = (a, b, insert) => {
        writes++;
        text = text.slice(0, a) + insert + text.slice(b);
        editor.document.version++;
        editor.selection.start.character = editor.selection.end.character = a + insert.length;
      };
      build({
        delete: (range) => change(range.a, range.b, ''),
        insert: (pos, payload) => change(pos.a, pos.a, payload),
      });
      return true;
    },
  };
  const v = {
    window: { state: { focused: true }, activeTextEditor: editor },
    Range: class {
      constructor(line, a, last, b) {
        this.a = a;
        this.b = b;
      }
    },
    Position: class {
      constructor(line, a) {
        this.a = a;
      }
    },
  };
  const route = createEditorRoute(v, editor);
  return { editor, v, route, before: route.current(), count: () => writes };
}

test('one scalar or the exact selection, not a fixed test string', () => {
  assert.deepEqual(plan('甲🧪乙', 3, 3), { start: 1, end: 3, result: '甲乙' });
  assert.equal(plan('甲🧪乙', 1, 4).result, '甲');
  assert.equal(plan('xyz', 2, 2).result, 'xz');
  assert.equal(plan('甲乙', 1, 1, '🧪新').result, '甲🧪新乙');
  for (const args of [
    ['🧪', 1, 1],
    ['🧪', 0, 1],
    ['x', -1, 1],
    ['x', 0, 2],
    ['x', 1, 0],
    ['甲\n乙', 1, 1],
    ['\ud800', 0, 0],
    ['x', 1, 1, '\0'],
    ['x', 1, 1, 'a'.repeat(4097)],
  ])
    assert.throws(() => plan(...args));
});

test('no-op at start has no document mutation', async () => {
  const f = fixture('示例', 0, 0);
  const result = await f.route.apply(3, f.before, 'delete');
  assert.equal(result.writes, 0);
  assert.equal(f.count(), 0);
});

test('exactly one edit per fresh sequence, including non-BMP text', async () => {
  const f = fixture('甲🧪乙', 3, 3);
  await f.route.apply(3, f.before, 'delete');
  assert.equal(f.route.current().text, '甲乙');
  await assert.rejects(f.route.apply(3, f.route.current(), 'delete'));
  await f.route.apply(5, f.route.current(), 'insert', '你🌱');
  assert.deepEqual(f.route.current(), { version: 3, text: '甲你🌱乙', start: 4, end: 4 });
  assert.equal(f.count(), 2);
});

test('focus, identity, version, selection and payload are preconditions', async () => {
  for (const mutate of [
    (f) => (f.v.window.state.focused = false),
    (f) => (f.v.window.activeTextEditor = {}),
    (f) => (f.editor.document = { ...f.editor.document }),
    (f) => (f.editor.document.isClosed = true),
    (f) => f.editor.document.version++,
    (f) => (f.editor.selection.end.character = 1),
    (f) => f.editor.selections.push(null),
    (f) => (f.before.text = '其他'),
  ]) {
    const f = fixture();
    mutate(f);
    await assert.rejects(f.route.apply(3, f.before, 'delete'));
    assert.equal(f.count(), 0);
  }
  const f = fixture();
  await assert.rejects(f.route.apply(3, f.before, 'delete', 'x'));
  assert.equal(f.count(), 0);
});

test('unconfirmed, changed and lost outcomes stop without fallback', async () => {
  for (const problem of ['rejected', 'unapplied', 'lost', 'switched']) {
    const f = fixture();
    const original = f.editor.edit;
    let calls = 0;
    f.editor.edit = async (builder) => {
      calls++;
      if (problem === 'rejected') return false;
      if (problem === 'unapplied') return true;
      await original(builder);
      if (problem === 'lost') throw Error('missing receipt');
      f.v.window.state.focused = false;
      return true;
    };
    await assert.rejects(f.route.apply(3, f.before, 'delete'));
    f.v.window.state.focused = true;
    await assert.rejects(f.route.apply(5, f.route.current(), 'insert', '新'));
    assert.equal(calls, 1);
  }
});

test('overlapping and stale operations cannot write twice', async () => {
  const f = fixture(),
    original = f.editor.edit;
  let release;
  f.editor.edit = async (builder) => {
    await new Promise((resolve) => {
      release = resolve;
    });
    return original(builder);
  };
  const first = f.route.apply(3, f.before, 'delete');
  await assert.rejects(f.route.apply(5, f.before, 'delete'));
  release();
  await first;
  await assert.rejects(f.route.apply(3, f.before, 'delete'));
  assert.equal(f.count(), 1);
});
