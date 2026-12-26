// Run ts-standard in a copy of the repository that has its packages installed. The linter needs
// their types, and SvelteKit writes the settings that web/tsconfig.json extends into
// web/node_modules. The other scanners run at the same time and must not see those packages.
import { spawnSync } from 'node:child_process'
import { cpSync, mkdtempSync, realpathSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { basename, join } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = realpathSync(fileURLToPath(new URL('..', import.meta.url)))
const work = realpathSync(mkdtempSync(join(tmpdir(), 'lint-typescript-')))
const web = join(work, 'web')

function run (command, args, cwd) {
  const result = spawnSync(command, args, { cwd, encoding: 'utf8', maxBuffer: 64 * 1024 * 1024 })
  if (result.error) throw result.error
  // Report paths as they are in the repository, not in the copy.
  const output = `${result.stdout}${result.stderr}`.replaceAll(`${work}/`, '')
  return { output, status: result.status ?? 1 }
}

function prepare (command, args, cwd) {
  const { output, status } = run(command, args, cwd)
  if (status !== 0) throw new Error(`${command} ${args.join(' ')} failed:\n${output}`)
}

try {
  cpSync(root, work, {
    recursive: true,
    filter: source => !['.git', 'node_modules'].includes(basename(source))
  })
  // The scanner image runs npm in production mode, which would leave these packages out.
  const install = ['ci', '--include=dev', '--ignore-scripts', '--no-audit', '--no-fund']
  prepare('npm', install, work)
  prepare('npm', install, web)
  prepare(join(web, 'node_modules/.bin/svelte-kit'), ['sync'], web)
  const { output, status } = run('ts-standard', process.argv.slice(2), work)
  console.log(output)
  process.exitCode = status
} finally {
  rmSync(work, { recursive: true, force: true })
}
