// Test sans dépendance : node --experimental-strip-types --test prod-residue.test.mjs
import test from 'node:test'
import assert from 'node:assert/strict'
import { diffNewTenants, listManagedTenants } from './prod-residue.ts'

test('un nouveau tenant e2e est à wiper, un inconnu seulement signalé', () => {
  const d = diffNewTenants(['robertbrunon', 'animalsd'], ['robertbrunon', 'animalsd', 'e2e1791709367', 'nouveauclient'])
  assert.deepEqual(d.wipe, ['e2e1791709367'])
  assert.deepEqual(d.reportOnly, ['nouveauclient'])
})
test('rien de nouveau = rien à faire', () => {
  assert.deepEqual(diffNewTenants(['a'], ['a']), { wipe: [], reportOnly: [] })
})
test('liste illisible ou vide = null (non abouti), jamais une liste vide', async () => {
  assert.equal(await listManagedTenants('http://127.0.0.1:1', 's'), null)
})
test('sans secret ni jeton de service, aucune photographie (mesure non lancée)', async () => {
  const { prodResidueSetup } = await import('./prod-residue.ts')
  const avant = { ...process.env }
  Object.assign(process.env, { E2E_PROD_MODE: '1', NOTIFUSE_URL: 'http://127.0.0.1:1', E2E_PROD_TENANTS_BEFORE: 'intact' })
  delete process.env.HUB_API_SECRET
  delete process.env.NOTIFUSE_E2E_CLIENT_ID
  try {
    await prodResidueSetup()
    assert.equal(process.env.E2E_PROD_TENANTS_BEFORE, 'intact')
  } finally {
    for (const k of Object.keys(process.env)) if (!(k in avant)) delete process.env[k]
    Object.assign(process.env, avant)
  }
})
