'use strict';

// A single-line, UTF-16 version of the CN55 selection / Unicode scalar rule.
// Do not guess a range when the host did not provide an aligned selection.
function plan(text, start, end, insert = '') {
  if (
    typeof text !== 'string' ||
    /[\r\n]/.test(text) ||
    !text.isWellFormed() ||
    !Number.isSafeInteger(start) ||
    !Number.isSafeInteger(end) ||
    start < 0 ||
    end < start ||
    end > text.length
  )
    throw Error('invalid selection');
  const continuation = (i) =>
    i > 0 && i < text.length && text.charCodeAt(i) >= 0xdc00 && text.charCodeAt(i) <= 0xdfff;
  if (continuation(start) || continuation(end)) throw Error('split scalar');
  if (
    typeof insert !== 'string' ||
    !insert.isWellFormed() ||
    /[\r\n\0]/.test(insert) ||
    Buffer.byteLength(insert) > 4096
  )
    throw Error('invalid commit');
  if (!insert && start === end && start > 0) {
    start--;
    if (continuation(start)) start--;
  }
  return { start, end, result: text.slice(0, start) + insert + text.slice(end) };
}

// Only for the scratch editor. The caller owns the document and selection.
// Consume once before any mutation. An error or unobserved change seals the case.
function createEditorRoute(v, editor) {
  const doc = editor.document;
  let last = 0,
    busy = false,
    stopped = false;
  function current() {
    if (
      !v.window.state.focused ||
      v.window.activeTextEditor !== editor ||
      editor.document !== doc ||
      doc.isClosed ||
      doc.lineCount !== 1 ||
      editor.selections.length !== 1 ||
      editor.selection.start.line !== 0 ||
      editor.selection.end.line !== 0
    )
      throw Error('lost editor');
    return {
      version: doc.version,
      text: doc.getText(),
      start: editor.selection.start.character,
      end: editor.selection.end.character,
    };
  }
  async function apply(sequence, expected, op, text = '') {
    if (busy || stopped || !Number.isSafeInteger(sequence) || sequence <= last)
      throw Error('expired request');
    last = sequence;
    busy = true;
    try {
      const before = current();
      for (const k of ['version', 'text', 'start', 'end'])
        if (expected[k] !== before[k]) throw Error('stale document');
      if (op === 'insert') {
        if (!text || before.start !== before.end) throw Error('invalid insert');
      } else if (op !== 'delete' || text !== '') throw Error('invalid operation');
      const p = plan(before.text, before.start, before.end, text);
      const caret = p.start + text.length;
      if (op === 'delete' && p.start === p.end) return { ...p, writes: 0 };
      const ok = await editor.edit((builder) => {
        if (op === 'insert') builder.insert(new v.Position(0, p.start), text);
        else builder.delete(new v.Range(0, p.start, 0, p.end));
      });
      const after = current();
      if (
        !ok ||
        after.version !== before.version + 1 ||
        after.text !== p.result ||
        after.start !== caret ||
        after.end !== caret
      )
        throw Error('unconfirmed edit');
      return { ...p, writes: 1 };
    } catch (error) {
      stopped = true;
      throw error;
    } finally {
      busy = false;
    }
  }
  return { current, apply };
}

module.exports = { plan, createEditorRoute };
