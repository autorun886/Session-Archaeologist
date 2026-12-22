'use strict';

const assert = require('node:assert/strict');
const { spawn, spawnSync } = require('node:child_process');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const readline = require('node:readline');
const test = require('node:test');
const { binaryPath } = require('../cli.cjs');

const launcher = process.env.SA_TEST_CLI || path.resolve(__dirname, '../cli.cjs');

test('selects all six binaries and rejects unsupported platforms', () => {
  for (const platform of ['win32', 'linux', 'darwin']) {
    for (const arch of ['x64', 'arm64']) {
      const file = binaryPath(platform, arch);
      assert.ok(fs.statSync(file).size > 0, file);
      assert.equal(path.basename(path.dirname(file)), `${platform}-${arch}`);
    }
  }
  assert.throws(() => binaryPath('freebsd', 'x64'), /Unsupported platform/);
  assert.throws(() => binaryPath('win32', 'ia32'), /Unsupported platform/);
});

test('forwards CLI arguments, output and exit status', () => {
  const help = spawnSync(process.execPath, [launcher, '--help'], { encoding: 'utf8' });
  assert.equal(help.status, 0, help.stderr);
  assert.match(help.stdout, /Session Archaeologist/);
  const version = spawnSync(process.execPath, [launcher, '--version'], { encoding: 'utf8' });
  assert.equal(version.status, 0, version.stderr);
  assert.equal(JSON.parse(version.stdout).version, require('../../package.json').version);
  const invalid = spawnSync(process.execPath, [launcher, 'result', '--unknown', 'value'], { encoding: 'utf8' });
  assert.equal(invalid.status, 1);
  assert.equal(invalid.stdout, '');
  assert.equal(JSON.parse(invalid.stderr).error.code, 'query_failed');
});

test('preserves source paths and search arguments containing spaces', () => {
  const directory = fs.mkdtempSync(path.join(os.tmpdir(), 'sa npm '));
  try {
    const source = path.join(directory, 'session history.jsonl');
    const id = '01a21ce6-0190-7353-921d-a18d7234db89';
    const records = [
      { type: 'session_meta', payload: { id } },
      { type: 'response_item', payload: { type: 'message', id: 'user', role: 'user', content: [{ type: 'input_text', text: 'literal $HOME & two words' }] } },
    ];
    fs.writeFileSync(source, records.map((record) => JSON.stringify(record)).join('\n') + '\n');
    const result = spawnSync(process.execPath, [launcher, 'search', '--source', source, '--query', '$HOME & two words', '--cache', 'off'], { encoding: 'utf8' });
    assert.equal(result.status, 0, result.stderr);
    assert.equal(JSON.parse(result.stdout).total, 1);
  } finally {
    assert.equal(path.dirname(path.resolve(directory)), path.resolve(os.tmpdir()));
    assert.ok(path.basename(directory).startsWith('sa npm '));
    fs.rmSync(directory, { recursive: true, force: true });
  }
});

test('stdio MCP survives the Node launcher and exits on EOF', { timeout: 15000 }, async () => {
  const child = spawn(process.execPath, [launcher, 'mcp', '--cache', 'off'], { stdio: ['pipe', 'pipe', 'pipe'] });
  let stderr = '';
  child.stderr.on('data', (data) => { stderr += data; });
  const replies = new Map();
  const lines = readline.createInterface({ input: child.stdout });
  lines.on('line', (line) => {
    const value = JSON.parse(line);
    replies.get(value.id)?.(value);
  });
  const completion = new Promise((resolve, reject) => {
    child.once('error', reject);
    child.once('close', (code) => resolve(code));
  });
  const request = (id, method, params) => new Promise((resolve) => {
    replies.set(id, resolve);
    child.stdin.write(JSON.stringify({ jsonrpc: '2.0', id, method, params }) + '\n');
  });
  try {
    const init = await request(1, 'initialize', {
      protocolVersion: '2025-11-25', capabilities: {}, clientInfo: { name: 'npm-test', version: '1' },
    });
    assert.equal(init.result.serverInfo.name, 'session-archaeologist');
    child.stdin.write(JSON.stringify({ jsonrpc: '2.0', method: 'notifications/initialized' }) + '\n');
    const tools = await request(2, 'tools/list', {});
    assert.equal(tools.result.tools.length, 16);
    const invalid = await request(3, 'tools/call', { name: 'sa_result', arguments: {} });
    assert.equal(invalid.result.isError, true);
    child.stdin.end();
    assert.equal(await completion, 0, stderr);
  } finally {
    lines.close();
    if (child.exitCode === null) child.kill();
  }
});

