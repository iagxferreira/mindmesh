import { readdir, readFile } from "node:fs/promises";
for (const file of await readdir("dist/assets")) {
  if (!file.endsWith(".js")) continue;
  const source = await readFile(`dist/assets/${file}`, "utf8");
  if (/__fixture|TEST-ONLY|adapter:/.test(source))
    throw new Error("Test adapter leaked into production");
}
console.log("Production bundle excludes test adapter.");
const models = await readFile("wailsjs/go/models.ts", "utf8");
if (/\bAuthResponse\b|\btoken\s*:/.test(models))
  throw new Error("Secret transport model exposed through bindings");
console.log("Generated bindings expose no token/AuthResponse.");
