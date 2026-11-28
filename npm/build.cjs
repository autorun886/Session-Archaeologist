'use strict';

const { spawnSync } = require('node:child_process');
const fs = require('node:fs');
const path = require('node:path');

const root = path.resolve(__dirname, '..');
const { version } = require('../package.json');
fs.mkdirSync(path.join(root, 'dist'), { recursive: true });
const targets = [
  ['win32', 'windows', 'x64', 'amd64'],
  ['win32', 'windows', 'arm64', 'arm64'],
  ['linux', 'linux', 'x64', 'amd64'],
  ['linux', 'linux', 'arm64', 'arm64'],
  ['darwin', 'darwin', 'x64', 'amd64'],
  ['darwin', 'darwin', 'arm64', 'arm64'],
];

for (const [platform, goos, arch, goarch] of targets) {
  const directory = path.join(__dirname, 'prebuilds', `${platform}-${arch}`);
  fs.mkdirSync(directory, { recursive: true });
  const output = path.join(directory, platform === 'win32' ? 'sa.exe' : 'sa');
  console.log(`Building ${platform}/${arch}`);
  const result = spawnSync('go', ['build', '-trimpath', `-ldflags=-s -w -X session-archaeologist/internal/app.Version=${version}`, '-o', output, './cmd/sa'], {
    cwd: root,
    env: { ...process.env, CGO_ENABLED: '0', GOOS: goos, GOARCH: goarch },
    stdio: 'inherit',
  });
  if (result.error || result.status !== 0) {
    console.error(result.error?.message ?? `go build exited with ${result.status}`);
    process.exit(1);
  }
  fs.chmodSync(output, 0o755);
}
