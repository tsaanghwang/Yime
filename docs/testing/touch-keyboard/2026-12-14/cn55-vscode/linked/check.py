"""Independently replay observed UTF-16 change offsets against the fixed fixtures."""
import json
from pathlib import Path

if not __debug__:
    raise RuntimeError('Run without -O')

root = Path(__file__).parent
rejections = {'document', 'input', 'selection', 'late'}
normal = {'caret', 'selected', 'lines', 'span', 'multi', 'first', 'middle', 'linked'}
seen = set()


def utf16(s):
    return s.encode('utf-16-le')


def verify(r):
    mode, ec = r['mode'], r['ec']
    assert (mode, ec) not in seen
    seen.add((mode, ec))
    assert r['version'] == '1.150.0' and r['editContext'] == (ec == 'on')
    assert r['element'] == ('DIV' if ec == 'on' else 'TEXTAREA')
    assert r['eol'] in ('crlf', 'lf')
    eol = '\n' if r['eol'] == 'lf' else '\r\n'
    a, b = r['before'], r['after']
    assert not a['changes'] and a['otherIntact'] and b['otherIntact']
    trace, req = r['trace'], r['requests']
    assert req[0] == {'op': 'bind', 'sequence': 1, 'outcome': 'bound'}
    assert {t[1] for t in trace if t[3]} == {1}
    assert [t[3] for t in trace if t[5] == 'exchange'] == list(range(1, len(req) + 1))
    for number, event in enumerate(req, 1):
        assert event['sequence'] == number
        rows = [t for t in trace if t[3] == number]
        assert len(rows) == 2 and rows[0][4] == event['op'].lower()
        failed = event['outcome'] in ('focus-revoked', 'lease-revoked', 'dropped')
        assert rows[1][5] == ('transport-error' if failed else event['outcome'])
        if number >= 3 and number % 2:
            assert rows[0][2] == rows[1][2] != 0
            assert any(t[2] == rows[0][2] and t[3] == number - 1 and t[5] == 'ready' for t in trace)
    assert any(t[6] for t in trace) == (mode in ('lost', 'late'))
    if mode in rejections:
        assert len(req) == (3 if mode == 'late' else 2)
        assert req[-1]['outcome'] == ('lease-revoked' if mode == 'selection' else 'focus-revoked')
        assert a['version'] == b['version'] and a['text'] == b['text'] == '测试' and not b['changes']
        return

    if mode == 'linked':
        assert r['bound']
    n = 7 if mode in ('series', 'lost') else 1
    ops = ['Backspace'] * n + ([] if mode == 'lost' else ['insert'])
    assert len(req) == 2 * len(ops) + 1
    assert [x['op'] for x in req[2::2]] == ops
    assert len(b['changes']) == len(ops)
    text, pairs = a['text'], a['selections']
    for i, item in enumerate(req[2::2]):
        assert item['outcome'] == ('dropped' if mode == 'lost' and i == 6 else 'applied')
        result, data = item['actual'], utf16(text)
        new = utf16('新') if item['op'] == 'insert' else b''
        expected, cursors = [], []
        for index, pair in enumerate(pairs):
            left, right = sorted(pair)
            if new:
                assert left == right
            elif left == right and left:
                prefix = data[:left * 2].decode('utf-16-le')
                left -= 2 if prefix.endswith('\r\n') or ord(prefix[-1]) > 65535 else 1
            if new or left != right:
                expected.append([left, right - left, len(new) // 2])
            cursors.append(left)
        changes = result['changes']
        assert sorted(changes) == sorted(expected) and b['changes'][i] == changes
        for start, size, _ in sorted(changes, reverse=True):
            data = data[:start * 2] + new + data[(start + size) * 2:]
        text = data.decode('utf-16-le')
        pairs = [[p + sum(add - size for s, size, add in changes if s < p) + len(new)//2] * 2
                 for p in cursors]
        assert result['text'] == text and result['selections'] == pairs
        assert result['version'] == a['version'] + i + 1
    assert text == b['text'] and b['selections'] == pairs and b['version'] == result['version']
    goal = dict(caret='测新', selected='测新', lines='甲乙新丙丁', span='甲新丁',
                first='新甲乙\n丙新', middle='新乙\n新丁\n新己', multi='甲新乙\n新\n戊新',
                linked='甲新乙\n新\n戊新', series='测新', lost='测')[mode]
    assert text == goal.replace('\n', eol) and r['rendered']['lines'] == goal
    active = utf16(text)[:2 * pairs[0][0]].decode('utf-16-le').count('\n')
    assert r['rendered']['buffer'] == (goal.split('\n')[active] if ec == 'on' else None)


for file, modes in [('editor.jsonl', normal | rejections), ('series.jsonl', {'series', 'lost'})]:
    for line in (root / file).read_text(encoding='utf8').splitlines():
        record = json.loads(line)
        assert record['mode'] in modes
        verify(record)
assert seen == {(m, e) for m in normal | rejections | {'series', 'lost'} for e in ['on', 'off']}
print('Verified', len(seen), 'isolated editor cases including 4 separate series cases')

smoke = json.loads((root / 'smoke.json').read_text(encoding='utf8'))
assert smoke['mode'] == 'smoke' and smoke['bound'] and smoke['before'] == smoke['after']
assert [e['op'] for e in smoke['requests']] == ['bind']
assert [e['Stage'] for e in smoke['session']['Recent'] if e['Stage'] != 'revoke'] == ['exchange', 'bound', 'adopt']
print('Verified separate keyboard startup without edits')
