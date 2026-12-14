'use strict';

// Offsets are in the VS Code model (UTF-16). Preserve caret order, including
// the primary selection, even when it is below another one in the document.
function planMany(text, selections, insert = '') {
  if (
    typeof text !== 'string' ||
    !text.isWellFormed() ||
    text.length > 1048576 ||
    !Array.isArray(selections) ||
    !selections.length ||
    selections.length > 128 ||
    typeof insert !== 'string' ||
    !insert.isWellFormed() ||
    /[\0\r\n]/.test(insert) ||
    Buffer.byteLength(insert) > 4096
  )
    throw Error('invalid input');
  function boundary(i) {
    return (
      Number.isSafeInteger(i) &&
      i >= 0 &&
      i <= text.length &&
      !(text[i - 1] === '\r' && text[i] === '\n') &&
      !(text.charCodeAt(i) >= 0xdc00 && text.charCodeAt(i) <= 0xdfff)
    );
  }
  const starts = new Set();
  const ranges = selections
    .map((pair, i) => {
      if (!Array.isArray(pair) || pair.length !== 2 || !pair.every(boundary))
        throw Error('invalid selection');
      let a = Math.min(...pair),
        b = Math.max(...pair);
      if (starts.has(a)) throw Error('duplicate start');
      starts.add(a);
      if (insert && a !== b) throw Error('commit requires collapsed cursors');
      if (!insert && a === b && a > 0) {
        a--;
        if (!boundary(a)) a--;
      }
      return { a, b, i };
    })
    .sort((l, r) => l.a - r.a || l.b - r.b);
  let offset = 0,
    result = '';
  const edits = [],
    carets = [];
  for (const { a, b, i } of ranges) {
    if (a < offset) throw Error('overlapping edits');
    result += text.slice(offset, a) + insert;
    if (insert || a !== b) edits.push([a, b]);
    carets[i] = result.length;
    offset = b;
  }
  // Adjacent deletions can collapse multiple cursors onto one position.
  // Refuse ambiguous cursor ownership before mutating the document.
  if (new Set(carets).size !== carets.length) throw Error('coincident carets');
  result += text.slice(offset);
  if (result.length > 1048576) throw Error('result too large');
  return { edits, carets: carets.map((n) => [n, n]), text: result };
}
module.exports = { planMany };
