// Test sans dépendance : node --experimental-strip-types --test hub-signature.test.mjs
// Les vecteurs sont produits par le Go (internal/http/middleware/veridian_hmac_vectors_test.go), jamais recalculés ici.
import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { signHubV2, signHubV1, splitHubUrl } from './hub-signature.ts'

const vectors = JSON.parse(readFileSync(new URL('./fixtures/hub-hmac-v2-vectors.json', import.meta.url), 'utf8'))

test('les vecteurs Go sont présents', () => assert.ok(vectors.length >= 4))

for (const v of vectors) {
  test(`v2 identique au Go : ${v.name}`, () => {
    const h = signHubV2(v.secret, v.method, v.url, v.body, { timestamp: v.timestamp })
    assert.equal(h['X-Veridian-Hub-Signature'], v.signature)
    assert.equal(h['X-Veridian-Sig-Version'], '2')
    assert.equal(h['X-Veridian-Timestamp'], v.timestamp)
  })
}

test('chemin encodé et query brute comme Go', () => {
  assert.deepEqual(splitHubUrl('https://h/api/a%20b?x=1&y=%2B'), { path: '/api/a%20b', rawQuery: 'x=1&y=%2B' })
  assert.deepEqual(splitHubUrl('https://h/api/a'), { path: '/api/a', rawQuery: '' })
})

test('deux signatures successives ne réutilisent rien (horodatage à neuf)', async () => {
  const a = signHubV2('s', 'GET', 'https://h/x')
  await new Promise((r) => setTimeout(r, 3))
  const b = signHubV2('s', 'GET', 'https://h/x')
  assert.notEqual(a['X-Veridian-Hub-Signature'], b['X-Veridian-Hub-Signature'])
})

test('v1 : ts.corps, sans en-tête de version', () => {
  const h = signHubV1('s', 'x', { timestamp: '1' })
  assert.equal(h['X-Veridian-Sig-Version'], undefined)
  assert.equal(h['X-Veridian-Hub-Signature'].length, 64)
})

test('même requête signée 500 fois dans la même milliseconde : toutes les signatures sont distinctes (usage unique)', () => {
  const sigs = new Set()
  for (let i = 0; i < 500; i++) sigs.add(signHubV2('s', 'POST', 'https://h/api/tenants/provision', '{"a":1}')['X-Veridian-Hub-Signature'])
  assert.equal(sigs.size, 500)
})

// === Mode jeton du compte de service (13/12/2026) ===
import { modeJeton, jetonService, oublierJeton, hubAuthHeaders, JETON_USER_AGENT, JETON_ESSAIS } from './hub-signature.ts'

function fauxHub(journal, { expiresIn = 900, refus = 0 } = {}) {
  return async (url, init) => {
    const form = Object.fromEntries(new URLSearchParams(init.body))
    journal.push({ url, ua: init.headers['User-Agent'], ...form })
    if (refus) return new Response('{"error":"invalid_client"}', { status: refus })
    const jeton = form.grant_type === 'client_credentials' ? 'mcps_x' : `jwt${journal.length}`
    return new Response(JSON.stringify({ access_token: jeton, expires_in: expiresIn }), { status: 200 })
  }
}
const ENV = { NOTIFUSE_E2E_CLIENT_ID: 'id', NOTIFUSE_E2E_CLIENT_SECRET: 'motdetest' }

test('mode jeton : actif seulement avec les deux identifiants', () => {
  assert.equal(modeJeton({}), false)
  assert.equal(modeJeton({ NOTIFUSE_E2E_CLIENT_ID: 'id' }), false)
  assert.equal(modeJeton(ENV), true)
})

test('jeton : client_credentials puis échange RFC 8693 vers notifuse, User-Agent nommé', async () => {
  oublierJeton()
  const j = []
  const jwt = await jetonService(ENV, fauxHub(j), () => 0)
  assert.equal(jwt, 'jwt2')
  assert.equal(j[0].grant_type, 'client_credentials')
  assert.equal(j[0].client_secret, 'motdetest')
  assert.equal(j[1].grant_type, 'urn:ietf:params:oauth:grant-type:token-exchange')
  assert.equal(j[1].subject_token, 'mcps_x')
  assert.equal(j[1].audience, 'notifuse')
  assert.ok(j.every((x) => x.ua === JETON_USER_AGENT && x.url === 'https://app.veridian.site/api/oauth/token'))
})

test('jeton : en cache tant qu\'il reste plus de 2 min, redemandé ensuite', async () => {
  oublierJeton()
  const j = []
  const hub = fauxHub(j)
  await jetonService(ENV, hub, () => 0)
  await jetonService(ENV, hub, () => 700_000)
  assert.equal(j.length, 2, 'à 11 min 40, le jeton de 15 min sert encore')
  await jetonService(ENV, hub, () => 800_000)
  assert.equal(j.length, 4, 'à moins de 2 min de la fin, un jeton neuf')
})

test('jeton : un refus du Hub casse avec son code, sans rien mettre en cache', async () => {
  oublierJeton()
  await assert.rejects(jetonService(ENV, fauxHub([], { refus: 401 }), () => 0), /client_credentials refusé par le Hub \(HTTP 401\)/)
  const j = []
  await jetonService(ENV, fauxHub(j), () => 0)
  assert.equal(j.length, 2)
})

test('hors mode jeton, les en-têtes restent la signature v2', async () => {
  const garde = process.env.NOTIFUSE_E2E_CLIENT_ID
  delete process.env.NOTIFUSE_E2E_CLIENT_ID
  try {
    const h = await hubAuthHeaders('s', 'GET', 'https://h/x')
    assert.equal(h['X-Veridian-Sig-Version'], '2')
    assert.equal(h.Authorization, undefined)
  } finally {
    if (garde !== undefined) process.env.NOTIFUSE_E2E_CLIENT_ID = garde
  }
})

test('jeton : le Hub endormi (Sablier) redirige au premier appel, le réessai passe', async () => {
  oublierJeton()
  const j = []
  const sain = fauxHub(j)
  let premier = true
  const hub = async (url, init) => {
    if (premier) { premier = false; return new Response('', { status: 307, headers: { Location: url } }) }
    return sain(url, init)
  }
  const pauses = []
  const jwt = await jetonService(ENV, hub, () => 0, async (ms) => { pauses.push(ms) })
  assert.ok(jwt.startsWith('jwt'))
  assert.equal(pauses.length, 1, 'une seule pause avant le second essai')
})

test('jeton : réveil Sablier mesuré le 15/12 (réseau coupé puis 307 ~25 s) aboutit, après au moins 60 s de pauses', async () => {
  // Le run 49495611310 abandonnait après 4 essais (~19 s) quand le Hub de staging mettait ~45 s à se réveiller.
  oublierJeton()
  const j = []
  const sain = fauxHub(j)
  let n = 0
  const hub = async (url, init) => {
    n++
    if (n === 1) throw new Error('fetch failed (timeout)')
    if (n <= 9) return new Response('', { status: 307, headers: { Location: url } })
    return sain(url, init)
  }
  const pauses = []
  const jwt = await jetonService(ENV, hub, () => 0, async (ms) => { pauses.push(ms) })
  assert.ok(jwt.startsWith('jwt'))
  assert.ok(pauses.reduce((a, b) => a + b, 0) >= 60_000, `pauses cumulées ${pauses.reduce((a, b) => a + b, 0)} ms`)
  assert.ok(Math.max(...pauses) <= 10_000, 'aucune pause au-delà de 10 s')
})

test('jeton : Hub muet à chaque essai = non abouti, après le nombre d\'essais prévu, sans pendre la CI', async () => {
  oublierJeton()
  let appels = 0
  const pauses = []
  const hub = async () => { appels++; return new Response('<html>attente</html>', { status: 200 }) }
  await assert.rejects(jetonService(ENV, hub, () => 0, async (ms) => { pauses.push(ms) }), new RegExp(`non abouti après ${JETON_ESSAIS} essais`))
  assert.equal(appels, JETON_ESSAIS)
  const total = pauses.reduce((a, b) => a + b, 0)
  assert.ok(total >= 90_000 && total < 240_000, `budget d'attente ${total} ms`)
})
