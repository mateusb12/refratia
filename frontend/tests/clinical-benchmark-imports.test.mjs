import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'

// backend/benchmark/clinical/run.mjs reads private patient data at import time, so only its imports are checked here.
test('clinical benchmark run.mjs imports resolve to the named exports it uses', async () => {
  const url = new URL('../../backend/benchmark/clinical/run.mjs', import.meta.url)
  const source = readFileSync(url, 'utf8')
  const imports = [...source.matchAll(/^import \{([^}]+)\} from '(\.[^']+)'/gm)]
  assert.ok(imports.length > 0)
  for (const [, names, path] of imports) {
    const module = await import(new URL(path, url))
    for (const name of names.split(',').map((n) => n.trim()).filter(Boolean)) assert.ok(name in module, `${path} exports ${name}`)
  }
})
