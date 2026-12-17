import { writeFileSync } from "node:fs";

writeFileSync("public/version.json", JSON.stringify({ commit: process.env.COMMIT_REF || "unknown" }) + "\n");
