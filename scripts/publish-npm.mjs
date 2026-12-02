import { execFileSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const rootDir = path.resolve(__dirname, "..");
const distNpmDir = path.join(rootDir, "dist", "npm");
const platformsDir = path.join(distNpmDir, "platforms");
const mainDir = path.join(distNpmDir, "mypc-mcp");

if (!fs.existsSync(platformsDir) || !fs.existsSync(mainDir)) {
  console.error("dist/npm not found. Run `pnpm build:npm` first.");
  process.exit(1);
}

const dryRun = process.argv.includes("--dry-run");
const provenance = process.argv.includes("--provenance") || process.env.GITHUB_ACTIONS === "true";

const publishArgs = ["publish", "--access", "public", "--no-git-checks"];
if (provenance) {
  publishArgs.push("--provenance");
}
if (dryRun) {
  publishArgs.push("--dry-run");
}

// Clear empty NODE_AUTH_TOKEN so npm OIDC Trusted Publishing triggers cleanly.
const publishEnv = { ...process.env };
if (!publishEnv.NODE_AUTH_TOKEN) {
  delete publishEnv.NODE_AUTH_TOKEN;
}

for (const entry of fs.readdirSync(platformsDir).sort()) {
  const pkgDir = path.join(platformsDir, entry);
  if (!fs.statSync(pkgDir).isDirectory()) continue;
  console.log(`Publishing mypc-mcp-${entry}${dryRun ? " (dry-run)" : ""}...`);
  execFileSync("pnpm", publishArgs, { cwd: pkgDir, stdio: "inherit", env: publishEnv });
}

console.log(`Publishing mypc-mcp${dryRun ? " (dry-run)" : ""}...`);
execFileSync("pnpm", publishArgs, { cwd: mainDir, stdio: "inherit", env: publishEnv });
