'use strict';
const { spawnSync } = require('node:child_process');
const [repo, out, ...cases] = process.argv.slice(2);
for (const id of cases) {
  const r = spawnSync(
    process.execPath,
    [require.resolve('./launch.cjs'), repo, out, ...id.split('-')],
    { stdio: 'inherit' },
  );
  if (r.status !== 0) {
    console.error('STOP', id);
    process.exit(1);
  }
}
