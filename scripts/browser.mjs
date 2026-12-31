import { existsSync } from "node:fs";
import { chromium } from "playwright-core";

export function launchBrowser() {
  const executablePath = process.env.CHROMIUM_PATH || process.env.PLAYWRIGHT_CHROMIUM ||
    ["/usr/bin/google-chrome", "/usr/bin/chromium"].find(existsSync);
  return chromium.launch({
    executablePath,
    args: ["--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE localhost, EXCLUDE 127.0.0.1"],
  });
}
