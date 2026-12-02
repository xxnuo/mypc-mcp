#!/usr/bin/env node
"use strict";

const { spawn } = require("node:child_process");
const fs = require("node:fs");
const path = require("node:path");

const PLATFORM_PACKAGES = {
  "linux-x64": "@xxn6141/mypc-mcp-linux-x64",
  "linux-arm64": "@xxn6141/mypc-mcp-linux-arm64",
  "darwin-x64": "@xxn6141/mypc-mcp-darwin-x64",
  "darwin-arm64": "@xxn6141/mypc-mcp-darwin-arm64",
  "win32-x64": "@xxn6141/mypc-mcp-win32-x64",
  "win32-arm64": "@xxn6141/mypc-mcp-win32-arm64",
};

function resolveBinaryPath() {
  if (process.env.MYPC_MCP_BINARY_PATH) {
    return process.env.MYPC_MCP_BINARY_PATH;
  }

  const key = `${process.platform}-${process.arch}`;
  const pkg = PLATFORM_PACKAGES[key];
  if (!pkg) {
    console.error(
      `mypc-mcp: unsupported platform "${key}". Supported platforms: ${Object.keys(PLATFORM_PACKAGES).join(", ")}`
    );
    process.exit(1);
  }

  const binName = process.platform === "win32" ? "mypc-mcp.exe" : "mypc-mcp";
  try {
    return require.resolve(`${pkg}/bin/${binName}`);
  } catch (err) {
    // Fallback: check sibling packages layout if resolved outside node_modules.
    const localPlatformDir = path.resolve(__dirname, "..", "..", "platforms", key, "bin", binName);
    if (fs.existsSync(localPlatformDir)) {
      return localPlatformDir;
    }
    console.error(
      `mypc-mcp: failed to locate platform package "${pkg}" for ${key}.\n` +
        `Try reinstalling without --no-optional, or set MYPC_MCP_BINARY_PATH.\n` +
        `Details: ${err.message}`
    );
    process.exit(1);
  }
}

const binaryPath = resolveBinaryPath();
const child = spawn(binaryPath, process.argv.slice(2), {
  stdio: "inherit",
  windowsHide: true,
});

for (const sig of ["SIGINT", "SIGTERM"]) {
  process.on(sig, () => {
    if (!child.killed) {
      child.kill(sig);
    }
  });
}

child.on("error", (err) => {
  console.error(`mypc-mcp: failed to execute ${binaryPath}: ${err.message}`);
  process.exit(1);
});

child.on("exit", (code, signal) => {
  if (signal) {
    process.kill(process.pid, signal);
    return;
  }
  process.exit(code === null ? 1 : code);
});
