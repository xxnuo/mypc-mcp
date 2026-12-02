import { execFileSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const rootDir = path.resolve(__dirname, "..");
const mainPkgSrc = path.join(rootDir, "npm", "mypc-mcp");
const mainPkgJson = JSON.parse(fs.readFileSync(path.join(mainPkgSrc, "package.json"), "utf8"));
const version = process.env.MYPC_MCP_VERSION || mainPkgJson.version;

const TARGETS = [
  { goos: "linux", goarch: "amd64", npmOs: "linux", npmCpu: "x64", dir: "linux-x64", bin: "mypc-mcp" },
  { goos: "linux", goarch: "arm64", npmOs: "linux", npmCpu: "arm64", dir: "linux-arm64", bin: "mypc-mcp" },
  { goos: "darwin", goarch: "amd64", npmOs: "darwin", npmCpu: "x64", dir: "darwin-x64", bin: "mypc-mcp" },
  { goos: "darwin", goarch: "arm64", npmOs: "darwin", npmCpu: "arm64", dir: "darwin-arm64", bin: "mypc-mcp" },
  { goos: "windows", goarch: "amd64", npmOs: "win32", npmCpu: "x64", dir: "win32-x64", bin: "mypc-mcp.exe" },
  { goos: "windows", goarch: "arm64", npmOs: "win32", npmCpu: "arm64", dir: "win32-arm64", bin: "mypc-mcp.exe" },
];

const distNpmDir = path.join(rootDir, "dist", "npm");
fs.rmSync(distNpmDir, { recursive: true, force: true });
fs.mkdirSync(distNpmDir, { recursive: true });

for (const target of TARGETS) {
  const pkgDir = path.join(distNpmDir, "platforms", target.dir);
  const binDir = path.join(pkgDir, "bin");
  fs.mkdirSync(binDir, { recursive: true });

  const outBin = path.join(binDir, target.bin);
  console.log(`Building ${target.goos}/${target.goarch} -> ${path.relative(rootDir, outBin)}`);

  execFileSync(
    "go",
    [
      "build",
      "-trimpath",
      "-ldflags",
      `-s -w -X main.version=${version}`,
      "-o",
      outBin,
      "./cmd/mypc-mcp",
    ],
    {
      cwd: rootDir,
      stdio: "inherit",
      env: {
        ...process.env,
        CGO_ENABLED: "0",
        GOOS: target.goos,
        GOARCH: target.goarch,
      },
    }
  );

  if (target.goos !== "windows") {
    fs.chmodSync(outBin, 0o755);
  }

  const platformPkg = {
    name: `@xxn6141/mypc-mcp-${target.dir}`,
    version,
    description: `Platform binary for mypc-mcp (${target.dir})`,
    license: mainPkgJson.license || "MIT",
    repository: mainPkgJson.repository,
    homepage: mainPkgJson.homepage,
    bugs: mainPkgJson.bugs,
    os: [target.npmOs],
    cpu: [target.npmCpu],
    files: ["bin"],
    preferUnplugged: true,
  };
  fs.writeFileSync(path.join(pkgDir, "package.json"), JSON.stringify(platformPkg, null, 2) + "\n");
}

// Assemble main wrapper package with synced version across optionalDependencies.
const distMainDir = path.join(distNpmDir, "mypc-mcp");
fs.cpSync(mainPkgSrc, distMainDir, { recursive: true });
const readmeSrc = path.join(rootDir, "README.md");
if (fs.existsSync(readmeSrc)) {
  fs.copyFileSync(readmeSrc, path.join(distMainDir, "README.md"));
}

const assembledMainPkg = {
  ...mainPkgJson,
  version,
  optionalDependencies: Object.fromEntries(
    TARGETS.map((t) => [`@xxn6141/mypc-mcp-${t.dir}`, version])
  ),
};
fs.writeFileSync(path.join(distMainDir, "package.json"), JSON.stringify(assembledMainPkg, null, 2) + "\n");
fs.chmodSync(path.join(distMainDir, "bin", "mypc-mcp.js"), 0o755);

console.log(`Assembled npm packages v${version} in ${path.relative(rootDir, distNpmDir)}`);
