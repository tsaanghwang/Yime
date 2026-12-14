"""Verify the frozen finger trials offline. Optionally compare with a probe folder."""
import hashlib
import json
import sys
from pathlib import Path

if not __debug__:
    raise RuntimeError('Run without -O')

# Diagnostic first, then groups 1 through 7. Only the last two probes identify N22.
CASES = [
    ('single-on-1797250712019', 1, 0, None),
    ('commit-on-1797251121138', 1, 1, None),
    ('commit-off-1797251348062', 1, 1, None),
    ('series-on-1797251615275', 7, 1, 4984000),
    ('dense-on-1797251909405', 7, 1, 5022000),
    ('immediate-on-1797252221718', 7, 1, 2874000),
    ('free/free-on-1797252629611', 16, 0, 1462262),
    ('free/confirm-on-1797253017215', 11, 1, 720273),
]


def extract(base, name):
    raw = (base / (name + '.jsonl')).read_bytes()
    rows = [json.loads(line) for line in raw.splitlines()]

    def get(stage):
        return [r for r in rows if r.get('stage') == stage]

    meta = rows[0]
    snap = get('frontend')[0]['session']
    assert snap == json.loads((base / (name + '.json')).read_text('utf8'))['session']
    trace = snap['Recent']
    assert not snap['Incident']
    assert not any(t['Blocked'] or t['ActivationChanged'] or t['Stage'] == 'review' for t in trace)
    probe = get('window')[0]['probe']
    assert probe['dropped'] == 0
    requests, replies = get('request'), get('response')
    assert [r['sequence'] for r in requests] == [r['sequence'] for r in replies] == list(range(1, len(requests)+1))
    for q, r in zip(requests, replies):
        if q['sequence'] > 1:
            assert q['session'] == q['generation'] == 1
        assert r['ok'] and r['session'] == r['generation'] == 1
        assert r['outcome'] == dict(bind='bound', status='ready', Backspace='applied', insert='applied')[q['op']]
    assert requests[0]['op'] == 'bind'
    assert get('exit')[0]['exit'] == 0
    touches = []
    for e in probe['events']:
        if e['Stage'] not in ('down', 'up'):
            continue
        assert e['Bound'] and not e['Busy'] and not e['Fault'] and e['Generation'] == 2
        assert e['Stage'] == 'down' or e['Captured']
        touches.append([e['Contact'], e['Stage'], e.get('SinceStartUs', e['Time']*1000),
                        'B' if e['InBackspace'] else 'N22' if e.get('InN22') else '?'])
    actions = []
    releases = [t for t in trace if t['Stage'].startswith('release')]
    assert len(touches) == len(releases)*2
    closing = None
    for t in releases:
        chain = [u for u in trace if u['Action'] == t['Action']]
        if [u['Stage'] for u in chain] == ['release', 'revoke', 'revoke', 'end']:
            assert t is releases[-1] and not any(u['Sequence'] for u in chain)
            closing = [touches[-1][0], t['Action']]
            assert touches[-1][3] == touches[-2][3] == '?'
            touches = touches[:-2]
            continue
        for u in chain:
            assert not u['Fault'] and u['Session'] == 1
            if u['Operation'] == 'ui':
                assert u['Epoch'] == u['FocusGeneration'] == 2
            if u['Stage'] in ('ready', 'applied'):
                assert u['Generation'] == u['ReplyGeneration'] == 1
        actions.append([t['Action'], t['Stage'], [u['Sequence'] for u in chain if u['Sequence']],
                        [u['Stage'] for u in chain[1:]]])
    docs = [e for e in get('evidence')[0]['host']['events'] if e['stage'] == 'document']
    assert all(e['writing'] for e in docs)
    return dict(source=name, sha256=hashlib.sha256(raw).hexdigest(),
                version=meta['version'], element=meta['element'], ec=meta['editContext'],
                before=meta['before'], trace=[len(trace), snap['Total']], touches=touches,
                requests=len(requests), session=[1, 1], actions=actions, closing=closing,
                edits=[[q['sequence'], q['op'], r['outcome']] for q, r in zip(requests, replies)
                       if q['op'] not in ('status', 'bind')],
                documents=[[h['seq'], h['version'], h['delta']] for h in docs],
                reads=[[r['seq'], r['actual']] for r in get('afterEdit')],
                rendered=[[r['seq'], r['surface']['lines'], r['surface']['buffer']] for r in get('rendered')],
                final=get('final')[0]['actual'])


def check(i, row):
    name, deletes, inserts, gap = CASES[i]
    assert row['source'] == name and row['version'] == '1.150.0'
    assert row['ec'] is (i != 2) and row['element'] == ('TEXTAREA' if i == 2 else 'DIV')
    assert row['session'] == [1, 1]
    if i:
        assert row['closing'][0] == (1044 if i == 6 else 0)
    else:
        assert row['closing'] is None
    seed = '测试' * (1 if i < 3 else 4 if i < 6 else 16)
    assert row['before'] == dict(text=seed, version=1, selections=[[len(seed)]*2], changes=[], otherIntact=True)
    downs, ups = row['touches'][::2], row['touches'][1::2]
    assert len(downs) == len(ups) == len(row['actions']) == deletes + (4 if i else 0) + inserts
    assert len(set(d[0] for d in downs)) == len(downs)
    for j, (d, u) in enumerate(zip(downs, ups)):
        assert d[0] == u[0] and d[1] == 'down' and u[1] == 'up' and d[2] < u[2]
        assert not j or ups[j-1][2] < d[2]
        assert d[3] == u[3] == ('B' if j < deletes else 'N22' if j == deletes and i >= 6 else '?')
    if gap is not None:
        assert downs[deletes][2] - ups[deletes-1][2] == gap
    edits = row['edits']
    assert len(edits) == len(row['documents']) == len(row['reads']) == deletes + inserts
    prior = 0
    for j, (action, release, seqs, stages) in enumerate(row['actions']):
        assert (release == 'release-backspace') == (j < deletes)
        assert seqs[0] > prior and seqs[-1] <= row['requests']
        prior = seqs[-1]
        if deletes <= j < deletes+4:
            assert stages == ['exchange', 'ready', 'end'] and seqs == [prior, prior]
        else:
            assert stages == ['exchange', 'ready', 'submit', 'exchange', 'applied', 'confirmed', 'end']
            assert seqs == [prior-1, prior-1, prior, prior] and edits[min(j, deletes)][0] == prior
    changes, text, seen = [], seed, 0
    for j, (seq, op, outcome) in enumerate(edits):
        assert op == ('Backspace' if j < deletes else 'insert') and outcome == 'applied'
        delta = [[len(text)-1, 1, 0]] if j < deletes else [[len(text), 0, 1]]
        assert row['documents'][j] == [seq, j+2, delta]
        changes.append(delta)
        text = text[:-1] if j < deletes else text+'新'
        assert row['reads'][j] == [seq, dict(text=text, version=j+2, selections=[[len(text)]*2],
                                             changes=changes, otherIntact=True)]
        end = edits[j+1][0] if j+1 < len(edits) else row['requests']+1
        views = [v for v in row['rendered'] if seq < v[0] < end]
        assert views and all(''.join(line.splitlines()) == text and buf == (text if i != 2 else None)
                             for _, line, buf in views)
        seen += len(views)
    assert seen == len(row['rendered']) and row['final'] == row['reads'][-1][1]
    return (deletes, inserts, row['requests'], seen)


if __name__ == '__main__':
    rows = [json.loads(s) for s in Path(__file__).with_name('trials.jsonl').read_text('utf8').splitlines()]
    assert len(rows) == len(CASES)
    counts = []
    for i, row in enumerate(rows):
        if len(sys.argv) > 1:
            assert extract(Path(sys.argv[1]), CASES[i][0]) == row
        counts.append(check(i, row))
    totals = tuple(map(sum, zip(*counts)))
    assert totals == (51, 6, 866, 113)
    print('PASS (deletes, inserts, requests, rendered)', totals)
