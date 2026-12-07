import { readdir, readFile } from "node:fs/promises";
for (const file of await readdir("dist/assets")) {
  if (!file.endsWith(".js")) continue;
  const source = await readFile(`dist/assets/${file}`, "utf8");
  if (/__fixture|TEST-ONLY|adapter:/.test(source))
    throw new Error("Test adapter leaked into production");
}
console.log("Production bundle excludes test adapter.");
