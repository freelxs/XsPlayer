const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { test } = require('node:test');

const root = path.resolve(__dirname, '..');
const html = fs.readFileSync(path.join(root, 'web', 'index.html'), 'utf8');
const js = fs.readFileSync(path.join(root, 'web', 'app.js'), 'utf8');

test('magnet page, tracker settings, and RPC calls are wired', () => {
  assert.match(html, /id="btnMagnet"[^>]*>磁力</);
  assert.match(html, /id="sMagnetTrackers"/);
  assert.match(html, /id="sMagnetTrackerURL"/);
  assert.match(js, /function openMagnetPage\(/);
  assert.match(js, /call\('PlayMagnet'/);
  assert.match(js, /call\('ListMagnetSites'/);
  assert.match(js, /call\('AddMagnetSite'/);
  assert.match(js, /call\('OpenMagnetSite'/);
  assert.match(js, /disableMagnetTrackers: !\$\('#sMagnetTrackers'\)\.checked/);
});
