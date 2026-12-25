import fs from 'node:fs';
import path from 'node:path';
import crypto from 'node:crypto';

const output = 'docs/validation/review-coverage.json';
const roots = ['web/src', 'internal/fileshelf/pan115', 'internal/fileshelf/smbclient', 'internal/fileshelf/storage', 'internal/fileshelf/webdav', 'internal/stackpier'];
const previous = fs.existsSync(output) ? JSON.parse(fs.readFileSync(output, 'utf8')) : { files: [] };
const files = roots.flatMap(root => fs.readdirSync(root, { recursive: true }).map(name => path.posix.join(root, name.replaceAll('\\', '/'))))
  .filter(name => fs.statSync(name).isFile() && !name.endsWith('_test.go')).sort().map(name => {
    const text = fs.readFileSync(name, 'utf8');
    const sha256 = crypto.createHash('sha256').update(text).digest('hex');
    const old = previous.files.find(file => file.path === name && file.sha256 === sha256);
    return old || { path: name, lines: text.split('\n').length, sha256, reviewedRanges: [], notes: [] };
  });
if (process.argv[2] === 'mark') {
  const entry = files.find(file => file.path === process.argv[3]);
  if (!entry) throw new Error('Unknown coverage path');
  const range = process.argv[4] || `1-${entry.lines}`;
  if (!/^\d+-\d+$/.test(range)) throw new Error('Expected start-end');
  const [start, end] = range.split('-').map(Number);
  if (start < 1 || end < start || end > entry.lines) throw new Error('Range is outside file');
  if (!entry.reviewedRanges.includes(range)) entry.reviewedRanges.push(range);
  if (process.argv[5]) entry.notes.push(process.argv[5]);
}
for (const file of files) {
  const ranges = file.reviewedRanges.map(range => range.split('-').map(Number)).sort((a, b) => a[0] - b[0]);
  let last = 0;
  file.reviewedLines = 0;
  for (const [start, end] of ranges) {
    file.reviewedLines += Math.max(0, end - Math.max(last, start - 1));
    last = Math.max(last, end);
  }
  file.fullyReviewed = file.reviewedLines === file.lines;
}
fs.writeFileSync(output, JSON.stringify({ kind: 'manual-source-review', updatedAt: new Date().toISOString(), files }, null, 2) + '\n');
console.log(`Review inventory: ${files.length} files; ${files.filter(file => file.fullyReviewed).length} fully reviewed; ${files.filter(file => file.reviewedRanges.length && !file.fullyReviewed).length} partially reviewed. This is not runtime test coverage.`);
