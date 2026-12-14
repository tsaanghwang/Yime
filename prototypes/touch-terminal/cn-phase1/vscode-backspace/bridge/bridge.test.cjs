'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const { EventEmitter } = require('node:events');
const { planMany } = require('./ranges.cjs');
const { bind } = require('./lease.cjs');
const { channel } = require('./protocol.cjs');
const cases = require('./cases.cjs');

test('original primary order, reversed selection, astral and mixed deletion', () => {
  const p = planMany(...cases.multi);
  assert.deepEqual(p, {
    text: '甲乙\n\n戊',
    edits: [
      [1, 3],
      [5, 7],
      [9, 10],
    ],
    carets: [
      [5, 5],
      [1, 1],
      [3, 3],
    ],
  });
  assert.deepEqual(planMany(p.text, p.carets, '新'), {
    text: '甲新乙\n新\n戊新',
    edits: [
      [1, 1],
      [3, 3],
      [5, 5],
    ],
    carets: [
      [8, 8],
      [2, 2],
      [5, 5],
    ],
  });
});
test('one scalar, whole CRLF, LF, document start, across lines', () => {
  for (const eol of ['\n', '\r\n']) {
    const s = '甲' + eol + '乙';
    assert.deepEqual(planMany(s, [[s.length - 1, s.length - 1]]).edits, [[1, s.length - 1]]);
    assert.equal(planMany(s, [[s.length, 0]]).text, '');
  }
  assert.equal(planMany('🧪乙', [[2, 2]]).text, '乙');
  assert.deepEqual(planMany('', [[0, 0]]), { edits: [], text: '', carets: [[0, 0]] });
  assert.equal(planMany(...cases.first).text, '甲乙\n丙');
});
test('reject invalid boundaries, overlap, collapsed results and oversize', () => {
  for (const input of [
    ['\r\n', [[1, 1]]],
    ['🧪', [[1, 1]]],
    ['\udc00', [[0, 0]]],
    [
      'ab',
      [
        [1, 1],
        [1, 1],
      ],
      '新',
    ],
    [
      'abc',
      [
        [2, 0],
        [1, 3],
      ],
    ],
    [
      'abc',
      [
        [1, 1],
        [2, 2],
      ],
    ],
    ['a', [[0, 1]], '新'],
    ['x', [[2, 2]]],
    ['x', []],
    ['x', [[0, 0]], '\n'],
    ['x', [[0, 0]], '新'.repeat(1400)],
    ['x'.repeat(1048576), [[0, 0]], 'y'],
    ['x'.repeat(500), Array.from({ length: 129 }, (_, i) => [2 * i, 2 * i])],
  ])
    assert.throws(() => planMany(...input));
});
async function fixture() {
  const bus = new EventEmitter();
  const on = (k) => (fn) => {
    bus.on(k, fn);
    return { dispose: () => bus.off(k, fn) };
  };
  const doc = {
    isUntitled: true,
    languageId: 'markdown',
    version: 1,
    uri: 'untitled:1',
    getText: () => '测试',
    offsetAt: (n) => n,
    positionAt: (n) => n,
  };
  const editor = { document: doc, selections: [{ anchor: 2, active: 2 }] };
  const v = {
    Range: class {},
    window: {
      state: { focused: true },
      activeTextEditor: editor,
      visibleTextEditors: [editor],
      onDidChangeWindowState: on('window'),
      onDidChangeActiveTextEditor: on('active'),
      onDidChangeTextEditorSelection: on('selection'),
    },
    workspace: { onDidCloseTextDocument: on('close'), onDidChangeTextDocument: on('text') },
  };
  const q = { operation: 'bind', window: 123, focus: 124, version: 2, sequence: 1 };
  const lease = bind(v, editor, q);
  const { activationId, generation } = await lease.handle(q);
  const status = { activationId, generation, operation: 'status', version: 2, sequence: 2 };
  const edit = { ...status, operation: 'edit', extend: false, key: 'Backspace', text: '' };
  return { doc, editor, v, bus, lease, status, edit };
}
test('reject stale identity, generation, replay, unknown fields, disallowed actions permanently', async () => {
  for (const patch of [
    { activationId: 'stale' },
    { generation: 2 },
    { sequence: 1 },
    { sequence: 3 },
    { other: 1 },
    { key: 'Escape' },
    { extend: true },
    { text: '新' },
  ]) {
    const { lease, edit, status } = await fixture();
    await assert.rejects(lease.handle({ ...edit, ...patch }));
    await assert.rejects(lease.handle({ ...status, sequence: 3 }));
  }
});
test('focus, editor, URI, doc object, content, version and selections cannot drift', async () => {
  for (const mutate of [
    (f) => f.bus.emit('window', { focused: false }),
    (f) => f.bus.emit('active', {}),
    (f) => f.bus.emit('selection', { textEditor: f.editor }),
    (f) => f.bus.emit('close', f.doc),
    (f) => f.bus.emit('text', { document: f.doc, contentChanges: [{}] }),
    (f) => (f.doc.uri = 'untitled:2'),
    (f) => (f.doc.getText = () => '覆盖'),
    (f) => f.doc.version++,
    (f) => (f.editor.document = { ...f.doc }),
    (f) => f.editor.selections[0].anchor--,
    (f) => (f.v.window.visibleTextEditors = []),
  ]) {
    const f = await fixture();
    mutate(f);
    await assert.rejects(f.lease.handle(f.status));
    f.lease.dispose();
  }
});
test('a positive edit return without actual body change never yields applied', async () => {
  const f = await fixture();
  let count = 0;
  f.editor.edit = async (fn) => {
    fn({
      delete() {
        count++;
      },
    });
    return true;
  };
  await assert.rejects(f.lease.handle(f.edit));
  await assert.rejects(f.lease.handle(f.edit));
  assert.equal(count, 1);
});
test('a concurrent request during editor.edit retires both operations', async () => {
  const f = await fixture();
  let finish;
  f.editor.edit = (fn) => {
    fn({ delete() {} });
    return new Promise((done) => {
      finish = done;
    });
  };
  const pending = f.lease.handle(f.edit);
  await assert.rejects(f.lease.handle({ ...f.status, sequence: 3 }));
  f.doc.version++;
  f.doc.getText = () => '测';
  f.editor.selections = [{ anchor: 1, active: 1 }];
  finish(true);
  await assert.rejects(pending);
});
function transport(role = 'relay') {
  const socket = new EventEmitter();
  socket.destroy = () => {
    socket.closed = true;
  };
  socket.write = (b) => {
    socket.frame = b;
  };
  return { socket, wire: channel(socket, 'a'.repeat(64), role) };
}
test('authenticated fragmented frame accepted once, replay closes', async () => {
  const { socket, wire } = transport();
  wire.send({ operation: 'status' });
  const peer = transport('host');
  const first = peer.wire.read();
  for (const n of socket.frame) peer.socket.emit('data', Buffer.from([n]));
  assert.deepEqual(await first, { operation: 'status' });
  const replay = peer.wire.read();
  peer.socket.emit('data', socket.frame);
  await assert.rejects(replay);
  assert(peer.socket.closed);
});
test('wrong direction, tampering, malformed length and timeout close the pipe', async () => {
  const { socket, wire } = transport();
  wire.send({ operation: 'edit' });
  const bad = Buffer.from(socket.frame);
  bad[bad.length - 1] ^= 1;
  for (const [role, data] of [
    ['relay', socket.frame],
    ['host', bad],
    ['host', Buffer.alloc(4, 255)],
    ['host', Buffer.alloc(4)],
    ['host', null],
  ]) {
    const p = transport(role);
    const answer = p.wire.read(20);
    if (data) p.socket.emit('data', data);
    await assert.rejects(answer);
    assert.throws(() => p.wire.send({}));
  }
});
