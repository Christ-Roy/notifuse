// Test sans dépendance : node --experimental-strip-types --test prod-safe-fichiers.test.mjs
import test from 'node:test'
import assert from 'node:assert/strict'
import { mkdtempSync, mkdirSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { fichiersProdSafe } from './prod-safe-fichiers.ts'

test('un test @prod-safe est retenu, une mention en commentaire non, les sous-dossiers sont lus', () => {
  const d = mkdtempSync(join(tmpdir(), 'prodsafe-'))
  mkdirSync(join(d, 'mega'))
  writeFileSync(join(d, 'a.spec.ts'), "test('@prod-safe route montée', async () => {})\n")
  writeFileSync(join(d, 'b.spec.ts'), "// PAS de `@prod-safe` : crée des tenants\ntest('x', async () => {})\n")
  writeFileSync(join(d, 'c.spec.ts'), " * commentaire de bloc @prod-safe\ntest('y', async () => {})\n")
  writeFileSync(join(d, 'mega', 'd.spec.ts'), "test.describe('@mega @prod-safe canary', () => {})\n")
  writeFileSync(join(d, 'e.ts'), "test('@prod-safe hors spec', async () => {})\n")
  assert.deepEqual(fichiersProdSafe(d), ['a.spec.ts', 'mega/d.spec.ts'])
})

test('les specs réelles : les cinq fichiers prod-safe, pas ceux qui le refusent en commentaire', () => {
  const vrais = fichiersProdSafe(new URL('./specs', import.meta.url).pathname)
  for (const f of ['prod-safe.spec.ts', 'canary-witness.spec.ts', 'cold-config.spec.ts', 'cold-lifecycle.spec.ts', 'mega/05-canary-witness-verification.spec.ts']) {
    assert.ok(vrais.includes(f), `${f} doit être chargé en prod`)
  }
  for (const f of ['hub-hmac-v1-compat.spec.ts', 'sso-issue-magic-link.spec.ts', 'provision-idempotence.spec.ts']) {
    assert.ok(!vrais.includes(f), `${f} ne doit pas être chargé en prod (crée des tenants)`)
  }
})
