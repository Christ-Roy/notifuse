// Tournage de la vidéo d'usage gmail.send pour la vérification Google (VER-297).
// Lancement (le nœud a Node et les navigateurs Playwright, pas pip) :
//   lourd --navigateur --sans-deps --secrets LIEN_SESSION sh -c \
//     'cd /tmp && npm i -s playwright-core@1.57 >/dev/null && NODE_PATH=/tmp/node_modules node "$OLDPWD/scripts/demo/gmail_usage_video.mjs"'
// LIEN_SESSION : lien d'assistance à usage unique (`hub open <email> --app notifuse`), jamais en argument.
// Sortie : vidéo et captures en base64 entre marqueurs (lourd ne rapatrie rien). Adresses : alias r.brunon+…@veridian.site.
import { createRequire } from 'node:module'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
const require = createRequire(path.join(process.env.NODE_PATH || '/tmp/node_modules', 'x.js'))
const { chromium } = require('playwright-core')

const BASE = 'https://notifuse.app.veridian.site/console/workspace/robertbrunon'
const TAG = process.env.DEMO_TAG || 'a'
const OUT = fs.mkdtempSync(path.join(os.tmpdir(), 'demo-'))
const CHURN = path.join(OUT, 'churned-b2b-customers.csv')
const LEADS = path.join(OUT, 'contact-form-leads.csv')
fs.writeFileSync(CHURN, 'email,first_name,last_name,job_title\n' +
  `r.brunon+churn1${TAG}@veridian.site,Alice,Martin,Operations Manager\n` +
  `r.brunon+churn2${TAG}@veridian.site,Bruno,Lefevre,CEO\n` +
  `r.brunon+churn3${TAG}@veridian.site,Chloe,Bernard,Marketing Lead\n` +
  `r.brunon+churn4${TAG}@veridian.site,David,Moreau,Purchasing Manager\n`)
fs.writeFileSync(LEADS, 'email,first_name,last_name,job_title\n' +
  `r.brunon+formlead${TAG}@veridian.site,Claire,Dubois,Office Manager\n`)
const shots = []
const pause = (s) => new Promise((r) => setTimeout(r, s * 1000))

async function snap(page, name) {
  const p = path.join(OUT, `${String(shots.length).padStart(2, '0')}-${name}.jpg`)
  await page.screenshot({ path: p, type: 'jpeg', quality: 45, scale: 'css' })
  shots.push(p)
}

function chromeBin() {
  const base = process.env.PLAYWRIGHT_BROWSERS_PATH || '/ms-playwright'
  const dir = fs.readdirSync(base).filter((d) => /^chromium-\d+$/.test(d)).sort().pop()
  for (const sub of ['chrome-linux64/chrome', 'chrome-linux/chrome']) {
    const p = path.join(base, dir, sub)
    if (fs.existsSync(p)) return p
  }
  throw new Error('chromium introuvable sous ' + base)
}

const langue = (page, lang) => page.evaluate(async (lang) => {
  const t = localStorage.getItem('auth_token')
  const r = await fetch('/api/user.updateLanguage', { method: 'POST',
    headers: { 'Content-Type': 'application/json', Authorization: 'Bearer ' + t }, body: JSON.stringify({ language: lang }) })
  localStorage.setItem('locale', lang); return r.status
}, lang)

async function aller(page, route, attente = 4) {
  await page.goto(BASE + route); await page.waitForLoadState('networkidle'); await pause(attente)
}

async function importer(page, fichier, liste) {
  // Depuis la carte de la liste (« Import Contacts to List », liste présélectionnée) : la page Contacts montrerait
  // les adresses de vrais prospects, rien de tel à l'image.
  await aller(page, '/lists', 2)
  const tete = page.locator('.ant-card-head').filter({ hasText: liste }).first()
  await tete.scrollIntoViewIfNeeded(); await pause(1.5)
  await tete.locator('button:has(.anticon-upload)').first().click(); await pause(1.5)
  await page.locator('.ant-drawer-open input[type=file]').last().setInputFiles(fichier); await pause(3)
  await snap(page, 'import-pret')
  await page.getByRole('button', { name: 'Start Upload' }).click()
  await page.getByText('Upload Complete').waitFor({ timeout: 60000 }); await pause(2.5)
  await snap(page, 'import-fini')
  await page.getByRole('button', { name: 'Close' }).last().click(); await pause(1)
}

const br = await chromium.launch({ executablePath: chromeBin(), args: ['--lang=en-US'] })
const ctx = await br.newContext({ viewport: { width: 1920, height: 1080 }, locale: 'en-US' })
const page = await ctx.newPage()
const ou = () => { const u = new URL(page.url()); return u.host + u.pathname }
await page.goto(process.env.LIEN_SESSION)
try {
  await page.waitForURL(/notifuse\.app\.veridian\.site\/console\/workspace\//, { timeout: 45000 })
} catch {
  console.log('arrivée hors console :', ou()); await snap(page, 'arrivee')
  // La session Hub est posée : la console Mail se connecte par OIDC (bouton unique « Se connecter », prompt=none).
  await page.goto(BASE + '/dashboard'); await pause(8); console.log('après accès direct :', ou())
  const bouton = page.getByRole('button', { name: /sign in|connect|se connecter/i }).first()
  if (await bouton.isVisible().catch(() => false)) { await bouton.click(); await pause(10); console.log('après bouton :', ou()) }
}
try {
  await page.waitForFunction(() => localStorage.getItem('auth_token'), null, { timeout: 60000 })
} catch (e) {
  console.log('pas de session Mail, page :', ou()); await snap(page, 'sans-session')
  for (const p of shots) { console.log(`===FICHIER ${path.basename(p)}===`); console.log(fs.readFileSync(p).toString('base64')); console.log('===FIN===') }
  process.exit(2)
}
console.log('langue en :', await langue(page, 'en'))
const etat = await ctx.storageState()
const rec = await br.newContext({ viewport: { width: 1920, height: 1080 }, locale: 'en-US', storageState: etat,
  recordVideo: { dir: OUT, size: { width: 1920, height: 1080 } } })
const v = await rec.newPage()
try {
  await aller(v, '/lists'); await snap(v, 'listes')
  await importer(v, CHURN, 'Churned B2B customers')
  await aller(v, '/automations'); await snap(v, 'automations')
  await importer(v, LEADS, 'Contact form leads')
  await aller(v, '/automations', 3)
  await v.getByText('Contact form follow-up (Gmail)').first().scrollIntoViewIfNeeded(); await pause(3)
  await snap(v, 'automation-inscrit')
  // Envoi réel par users.messages.send : le test du profil Gmail (Hub), vers l'adresse du propriétaire.
  await aller(v, '/sending-profiles', 3)
  const carte = v.locator('.ant-card').filter({ hasText: 'Gmail, connected' }).first()
  await carte.scrollIntoViewIfNeeded(); await pause(2); await snap(v, 'profil-gmail')
  await carte.getByRole('button', { name: 'Test', exact: true }).click()
  await v.getByText('Test message sent to').first().waitFor({ timeout: 60000 }); await pause(4)
  await snap(v, 'test-envoye')
} catch (e) {
  console.log('ETAPE EN ECHEC :', String(e).slice(0, 400))
  try { await snap(v, 'echec') } catch {}
} finally {
  await rec.close()
  console.log('langue fr :', await langue(page, 'fr'))
  await br.close()
}
// DEMO_OUT : la vidéo brute y est copiée pour le montage sur le nœud (20/12 : 3,5 Mo de base64 sur une seule ligne
// de journal sont arrivés corrompus) ; seules les captures sortent ici.
const videos = fs.readdirSync(OUT).filter((f) => f.endsWith('.webm')).map((f) => path.join(OUT, f))
if (process.env.DEMO_OUT && videos.length) fs.copyFileSync(videos[0], path.join(process.env.DEMO_OUT, 'partA.webm'))
for (const p of [...shots, ...(process.env.DEMO_OUT ? [] : videos)]) {
  console.log(`===FICHIER ${path.basename(p)}===`)
  console.log(fs.readFileSync(p).toString('base64'))
  console.log('===FIN===')
}
