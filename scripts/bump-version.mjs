import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const rootDir = path.resolve(__dirname, "..");

const npmPkgPath = path.join(rootDir, "npm", "mypc-mcp", "package.json");
const rootPkgPath = path.join(rootDir, "package.json");
const mainGoPath = path.join(rootDir, "cmd", "mypc-mcp", "main.go");
const serverGoPath = path.join(rootDir, "internal", "server", "server.go");

const npmPkg = JSON.parse(fs.readFileSync(npmPkgPath, "utf8"));
const currentVersion = npmPkg.version;
const arg = (process.argv[2] || "patch").trim().replace(/^v/, "");

function computeNextVersion(cur, target) {
  const match = /^(\d+)\.(\d+)\.(\d+)$/.exec(cur);
  if (!match) {
    throw new Error(`Invalid current version: ${cur}`);
  }
  const [, majStr, minStr, patStr] = match;
  let maj = Number(majStr);
  let min = Number(minStr);
  let pat = Number(patStr);

  switch (target) {
    case "patch":
      return `${maj}.${min}.${pat + 1}`;
    case "minor":
      return `${maj}.${min + 1}.0`;
    case "major":
      return `${maj + 1}.0.0`;
    default:
      if (!/^\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$/.test(target)) {
        throw new Error(`Invalid bump type or version: ${target}`);
      }
      return target;
  }
}

const nextVersion = computeNextVersion(currentVersion, arg);
if (nextVersion === currentVersion) {
  throw new Error(`Version is already ${nextVersion}`);
}

// 1. Update npm/mypc-mcp/package.json (version + optionalDependencies)
npmPkg.version = nextVersion;
if (npmPkg.optionalDependencies) {
  for (const key of Object.keys(npmPkg.optionalDependencies)) {
    npmPkg.optionalDependencies[key] = nextVersion;
  }
}
fs.writeFileSync(npmPkgPath, JSON.stringify(npmPkg, null, 2) + "\n");

// 2. Update root package.json
const rootPkg = JSON.parse(fs.readFileSync(rootPkgPath, "utf8"));
rootPkg.version = nextVersion;
fs.writeFileSync(rootPkgPath, JSON.stringify(rootPkg, null, 2) + "\n");

// 3. Update cmd/mypc-mcp/main.go
const mainGo = fs.readFileSync(mainGoPath, "utf8");
const updatedMainGo = mainGo.replace(
  /var version = "[^"]+"/,
  `var version = "${nextVersion}"`
);
if (updatedMainGo === mainGo) {
  throw new Error("Failed to update version in cmd/mypc-mcp/main.go");
}
fs.writeFileSync(mainGoPath, updatedMainGo);

// 4. Update internal/server/server.go fallback
const serverGo = fs.readFileSync(serverGoPath, "utf8");
const updatedServerGo = serverGo.replace(
  /ver = "[^"]+"/,
  `ver = "${nextVersion}"`
);
if (updatedServerGo === serverGo) {
  throw new Error("Failed to update fallback version in internal/server/server.go");
}
fs.writeFileSync(serverGoPath, updatedServerGo);

console.log(`Bumped version: ${currentVersion} -> ${nextVersion}`);
