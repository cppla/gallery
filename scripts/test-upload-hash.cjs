#!/usr/bin/env node
// Compare both worker paths to Node's native SHA-256, including block boundaries.
const fs = require('node:fs/promises');
const path = require('node:path');
const vm = require('node:vm');
const crypto = require('node:crypto');
const assert = require('node:assert/strict');

async function testUploadHash() {
  const source = await fs.readFile(path.join(__dirname, '../internal/gallery/web/upload-hash.js'), 'utf8');
  const sizes = [0, 1, 55, 56, 63, 64, 65, 1024 * 1024, 8 * 1024 * 1024, 8 * 1024 * 1024 + 1, 16 * 1024 * 1024 + 17];
  const checks = [];
  for (const native of [false, true]) {
    const messages = [];
    const context = vm.createContext({Uint8Array, Uint32Array, DataView, Math, Array, Error,
      self: {crypto: native ? crypto.webcrypto : undefined, postMessage: message => messages.push(message)}});
    vm.runInContext(source, context, {filename: 'upload-hash.js'});
    const fallback = vm.runInContext('sha256Fallback', context);
    for (const size of sizes) {
      const bytes = Buffer.alloc(size);
      for (let i = 0; i < size; i++) bytes[i] = (i * 137 + (i >>> 17)) & 255;
      const buffer = bytes.buffer.slice(bytes.byteOffset, bytes.byteOffset + size);
      assert.equal(Buffer.from(fallback(buffer)).toString('hex'),
        crypto.createHash('sha256').update(bytes).digest('hex'), `SHA-256 fallback at ${size} bytes`);
      messages.length = 0;
      await context.self.onmessage({data: {file: new Blob([bytes])}});
      const combined = crypto.createHash('sha256');
      for (let offset = 0; offset < size; offset += 8 * 1024 * 1024) {
        combined.update(crypto.createHash('sha256').update(bytes.subarray(offset, offset + 8 * 1024 * 1024)).digest());
      }
      assert.equal(messages.at(-1).fingerprint, combined.digest('hex'), `chunked worker identity at ${size} bytes`);
      const progress = messages.filter(message => 'progress' in message).map(message => message.progress);
      assert.equal(progress.length, Math.ceil(size / (8 * 1024 * 1024)));
      if (progress.length) assert.equal(progress.at(-1), 100);
      assert.ok(progress.every((value, i) => value > 0 && value <= 100 && (!i || value > progress[i - 1])));
    }
    messages.length = 0;
    await context.self.onmessage({data: {file: {size: 131073 * 8 * 1024 * 1024}}});
    assert.ok(messages.at(-1).error, 'oversized worker input is rejected before allocation');
    checks.push(`${native ? 'SubtleCrypto' : 'HTTP fallback'} worker passes ${sizes.length} SHA-256 and chunked identity vectors`);
  }
  return checks;
}

module.exports = {testUploadHash};
if (require.main === module) {
  testUploadHash().then(checks => checks.forEach(check => console.log('PASS ' + check)))
    .catch(error => {console.error(error); process.exitCode = 1;});
}
