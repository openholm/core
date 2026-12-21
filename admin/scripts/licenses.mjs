// Writes dist/LICENSES.txt: the licence text of every production package the build bundles (fonts included), read
// from the package's own folder. Input: the JSON of `pnpm licenses list --prod --json` on stdin.
import fs from "node:fs";
import path from "node:path";

const input = JSON.parse(fs.readFileSync(0, "utf8"));
const out = ["Licences of the third-party packages built into the Openholm admin.", ""];
const pkgs = Object.entries(input)
  .flatMap(([license, list]) => list.map((p) => ({ ...p, license })))
  .sort((a, b) => a.name.localeCompare(b.name));
for (const p of pkgs) {
  const dir = (p.paths || [])[0];
  const file = dir && fs.readdirSync(dir).find((f) => /^(licen[cs]e|copying|ofl)(\.|$)/i.test(f));
  if (!file) throw new Error(`no licence file for ${p.name} in ${dir}`);
  out.push("=".repeat(80), `${p.name} ${(p.versions || []).join(", ")} (${p.license})`, "=".repeat(80), "");
  out.push(fs.readFileSync(path.join(dir, file), "utf8").trim(), "");
}
fs.writeFileSync("dist/LICENSES.txt", out.join("\n"));
console.log(`dist/LICENSES.txt: ${pkgs.length} packages`);
