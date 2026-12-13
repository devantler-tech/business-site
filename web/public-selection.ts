import { loadEnv } from "vite";
import { fileURLToPath } from "node:url";
import { resolve } from "node:path";
import { frontendEntries } from "./src/public-routes.ts";

/** Bind promotion to the same dotenv/process settings as the framework build. */
export function publicEntries(directory = fileURLToPath(new URL("./",import.meta.url))) {
  return frontendEntries(loadEnv("production",directory,"FEATURE_").FEATURE_COMPANY_IDENTITY);
}

/** Resolve the exact same production-mode setting as the candidate renderer. */
export function selectedFrontend(directory = fileURLToPath(new URL("./",import.meta.url))): "svelte" {
  const previewBanner = loadEnv("production", directory, "FEATURE_").FEATURE_PREVIEW_BANNER;
  if (previewBanner !== undefined && previewBanner !== "false") {
    throw new Error("Svelte publication profile has unsupported presentation settings");
  }
  return "svelte";
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) console.log(selectedFrontend());
