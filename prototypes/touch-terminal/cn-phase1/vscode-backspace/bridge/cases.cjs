'use strict';
// Offsets below refer to LF samples before conversion to the target EOL.
module.exports = {
  caret: ['测试', [[2, 2]]],
  selected: ['测试', [[2, 1]]],
  lines: ['甲乙\n丙丁', [[3, 3]]],
  span: ['甲乙\n丙丁', [[4, 1]]],
  multi: [
    '甲🧪乙\n丙丁\n戊己',
    [
      [10, 9],
      [3, 3],
      [5, 7],
    ],
  ],
  middle: [
    '甲乙\n丙丁\n戊己',
    [
      [7, 7],
      [1, 1],
      [4, 4],
    ],
  ],
  first: [
    '甲乙\n丙丁',
    [
      [0, 0],
      [5, 5],
    ],
  ],
  series: ['测试'.repeat(4), [[8, 8]]],
};
