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

const BASE = 'https://notifuse.app.veridian.site/console/workspace/' + (process.env.DEMO_WS || 'veridiandemo')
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

const MENU = { '/lists': 'Lists', '/automations': 'Automations', '/sending-profiles': 'Sending profiles', '/logs': 'Sending log' }
const ATTENDU = { '/lists': 'Churned B2B customers', '/automations': 'Contact form follow-up (Gmail)', '/sending-profiles': 'Gmail, connected', '/logs': 'Sending log' }
// 20/12 (Robert : « y a que des chargements ») : page.goto rechargeait l'application à chaque étape. On clique dans
// le menu (navigation sans rechargement) et on attend le contenu réel avant de filmer la suite.
async function aller(page, route, attente = 0.4) {
  await page.locator('aside, .ant-layout-sider').first().getByText(MENU[route], { exact: true }).first().click()
  await page.getByText(ATTENDU[route]).first().waitFor({ timeout: 30000 })
  await page.waitForLoadState('networkidle').catch(() => {}); await pause(attente)
}

// Bandeau d'étape incrusté dans la page (Robert : « on comprend pas grand chose »).
async function legende(page, texte) {
  await page.evaluate((texte) => {
    let b = document.getElementById('demo-legende')
    if (!b) {
      b = document.createElement('div'); b.id = 'demo-legende'
      b.style.cssText = 'position:fixed;left:50%;bottom:28px;transform:translateX(-50%);z-index:99999;background:#1f1147;' +
        'color:#fff;font:600 26px/1.35 Inter,Arial,sans-serif;padding:16px 28px;border-radius:12px;box-shadow:0 8px 30px rgba(0,0,0,.25);max-width:1500px;text-align:center'
      document.body.appendChild(b)
    }
    b.textContent = texte
  }, texte)
  await pause(3)
}

async function importer(page, fichier, liste) {
  // Depuis la carte de la liste (« Import Contacts to List », liste présélectionnée) : la page Contacts montrerait
  // les adresses de vrais prospects, rien de tel à l'image.
  await aller(page, '/lists', 1)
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
const t0 = Date.now()
const v = await rec.newPage()
try {
  await v.goto(BASE + '/lists'); await v.getByText('Churned B2B customers').first().waitFor({ timeout: 60000 })
  await v.waitForLoadState('networkidle').catch(() => {}); await pause(1)
  if (process.env.DEMO_OUT) fs.writeFileSync(path.join(process.env.DEMO_OUT, 'debut.txt'), String((Date.now() - t0) / 1000))
  await legende(v, 'Step 2/6 · Import an opt-in list: churned B2B customers who agreed to hear from us')
  await importer(v, CHURN, 'Churned B2B customers')
  await aller(v, '/automations')
  await legende(v, 'Step 3/6 · Live automation: every new contact-form lead gets a thank-you email from the connected Gmail')
  await snap(v, 'automations')
  await aller(v, '/lists')
  await legende(v, 'Step 4/6 · Import a new contact-form lead (test address)')
  await importer(v, LEADS, 'Contact form leads')
  await aller(v, '/automations')
  await legende(v, 'Step 4/6 · The lead is enrolled in the automation (Enrolled: 1)')
  await snap(v, 'automation-inscrit')
  // v4 : l'envoi réel de l'automation par le Gmail connecté, lu dans le journal d'envoi. L'attente est notée
  // (coupes.txt) et coupée au montage.
  const attente0 = (Date.now() - t0) / 1000
  let vu = false
  await aller(v, '/logs', 0.5)
  for (let k = 0; k < 100 && !vu; k++) {
    // Re-cliquer le menu ne recharge pas la liste (20/12 : l'envoi reçu n'apparaissait jamais) : bouton d'actualisation.
    // Aller-retour par le menu : la page du journal est remontée, la liste relue (20/12 : le bouton d'actualisation
    // n'était pas trouvé, 30 s de délai par tentative, prise bloquée 45 min).
    if (k > 0) {
      await v.locator('aside, .ant-layout-sider').first().getByText('Automations', { exact: true }).first().click({ timeout: 5000 }).catch(() => {})
      await pause(1)
      await v.locator('aside, .ant-layout-sider').first().getByText('Sending log', { exact: true }).first().click({ timeout: 5000 }).catch(() => {})
    }
    await pause(2)
    vu = await v.getByText(`r.brunon+formlead${TAG}@veridian.site`).first().isVisible().catch(() => false)
    if (!vu) await pause(5)
  }
  const attente1 = (Date.now() - t0) / 1000
  if (process.env.DEMO_OUT && attente1 - attente0 > 6) fs.writeFileSync(path.join(process.env.DEMO_OUT, 'coupe.txt'), `${attente0 + 2} ${attente1 - 1}`)
  if (!vu) throw new Error('envoi de l\'automation absent du journal après 5 min')
  await legende(v, 'Step 5/6 · The automation sent the email from the connected Gmail (Gmail API, users.messages.send)')
  await pause(3); await snap(v, 'journal-envoye')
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
