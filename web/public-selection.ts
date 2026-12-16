import { loadEnv } from "vite";
import { fileURLToPath } from "node:url";
import { resolve } from "node:path";
import { frontendEntries } from "./src/public-routes.ts";

/** Bind promotion to the same dotenv/process settings as the framework build. */
export function publicEntries(directory = fileURLToPath(new URL("./",import.meta.url))) {
  return frontendEntries(loadEnv("production",directory,"FEATURE_").FEATURE_COMPANY_IDENTITY);
}

/** Reject presentation settings the public build cannot publish. */
export function validatePublicPresentation(directory = fileURLToPath(new URL("./",import.meta.url))): void {
  const previewBanner = loadEnv("production", directory, "FEATURE_").FEATURE_PREVIEW_BANNER;
  if (previewBanner !== undefined && previewBanner !== "false") {
    throw new Error("Svelte publication profile has unsupported presentation settings");
  }
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) validatePublicPresentation();
