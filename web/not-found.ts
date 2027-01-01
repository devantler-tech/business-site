import { existsSync, readFileSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'

export function writeNotFoundPages (directory: string) {
  for (const [prefix, template] of [['', 'not-found.html'], ['da/', 'not-found.da.html']]) {
    let html = readFileSync(new URL(template, import.meta.url), 'utf8')
    // The production template has all three service pages. In other profiles,
    // lead visitors to the homepage offers when a service page was not emitted.
    for (const service of ['websites', 'web-apps', 'integrations']) {
      const target = `${prefix}${service}/`
      if (!existsSync(join(directory, target, 'index.html'))) {
        html = html.replace(`href="/${target}"`, `href="/${prefix}#services"`)
      }
    }
    writeFileSync(join(directory, prefix, '404.html'), html)
  }
}
