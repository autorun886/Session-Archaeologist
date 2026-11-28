'use strict';

const fs = require('node:fs');
const { binaryPath } = require('./cli.cjs');

// npm archives produced on Windows omit Unix executable bits. Set them during
// installation so a later user can run even a root-owned global installation.
if (process.platform !== 'win32') fs.chmodSync(binaryPath(), 0o755);
