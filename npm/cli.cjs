#!/usr/bin/env node
'use strict';

const { spawn } = require('node:child_process');
const fs = require('node:fs');
const path = require('node:path');

function binaryPath(platform = process.platform, arch = process.arch) {
  if (!['win32', 'linux', 'darwin'].includes(platform) || !['x64', 'arm64'].includes(arch)) {
    throw new Error(`Unsupported platform: ${platform}/${arch}. Supported: Windows, Linux and macOS on x64 or arm64.`);
  }
  const name = platform === 'win32' ? 'sa.exe' : 'sa';
  return path.join(__dirname, 'prebuilds', `${platform}-${arch}`, name);
}

function main() {
  let executable;
  try {
    executable = binaryPath();
    // Packages built on Windows may lack Unix executable mode bits.
    if (process.platform !== 'win32') {
      try { fs.accessSync(executable, fs.constants.X_OK); }
      catch { fs.chmodSync(executable, 0o755); }
    }
  } catch (error) {
    console.error(`session-archaeologist: ${error.message}`);
    process.exitCode = 1;
    return;
  }

  // Inherit all streams, including MCP's protocol-only stdout. Never use a shell.
  const child = spawn(executable, process.argv.slice(2), { stdio: 'inherit', windowsHide: true });
  const forward = (signal) => { if (!child.killed) child.kill(signal); };
  const onInterrupt = () => forward('SIGINT');
  const onTerminate = () => forward('SIGTERM');
  process.on('SIGINT', onInterrupt);
  process.on('SIGTERM', onTerminate);
  const cleanup = () => {
    process.off('SIGINT', onInterrupt);
    process.off('SIGTERM', onTerminate);
  };
  child.once('error', (error) => {
    console.error(`session-archaeologist: failed to start ${executable}: ${error.message}`);
    process.exitCode = 1;
  });
  child.once('close', (code, signal) => {
    cleanup();
    process.exitCode = code ?? (signal === 'SIGINT' ? 130 : signal === 'SIGTERM' ? 143 : 1);
  });
}

if (require.main === module) main();
module.exports = { binaryPath };
