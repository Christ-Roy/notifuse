// === Signature Hub des E2E : l'UNIQUE endroit qui signe ===
//
// Source de vérité : internal/http/middleware/veridian_hmac.go (veridianHubMACv2, SignVeridianHubRequest).
// Vérifiée contre des vecteurs produits PAR LE GO (fixtures/hub-hmac-v2-vectors.json, hub-signature.test.mjs).
//
// v2 : X-Veridian-Timestamp (ms), X-Veridian-Sig-Version: 2, X-Veridian-Hub-Signature =
//   hex(HMAC-SHA256(secret, ts \n MÉTHODE \n chemin encodé \n query brute \n sha256hex(corps))).
// Une v2 est à usage unique : chaque requête signe à neuf (jamais d'en-têtes réutilisés, retries compris).
//
// La v1 (`${ts}.${corps}`, sans version) n'existe ici QUE pour les tests de rétrocompatibilité volontaires
// (signHubV1, nommés `[v1-volontaire]`). Quand VERIDIAN_HMAC_REQUIRE_V2 sera posé, ils attendront 401 :
// basculer HUB_V1_STILL_ACCEPTED à false.
import crypto from 'node:crypto'

export type HubHeaders = Record<string, string>

/** VERIDIAN_HMAC_REQUIRE_V2=true posé le 29/11/2026 (VER-264) : la v1 est refusée (401). */
export const HUB_V1_STILL_ACCEPTED = false

let lastTimestamp = 0
/** Horodatage ms STRICTEMENT croissant dans le processus : deux requêtes identiques lancées dans la même milliseconde
 *  (5 provisions concurrentes du même corps) auraient sinon la même signature v2, refusée au second (« Signature already used »). */
function nextTimestamp(): string {
  lastTimestamp = Math.max(Date.now(), lastTimestamp + 1)
  return String(lastTimestamp)
}

/** Chemin encodé et query brute de l'URL, comme Go (URL.EscapedPath, URL.RawQuery). */
export function splitHubUrl(url: string): { path: string; rawQuery: string } {
  const u = new URL(url, 'http://placeholder.invalid')
  return { path: u.pathname, rawQuery: u.search.startsWith('?') ? u.search.slice(1) : '' }
}

/** Les trois en-têtes v2 pour (méthode, URL complète, corps brut). `timestamp` : surcharge (tests d'horodatage périmé). */
export function signHubV2(
  secret: string,
  method: string,
  url: string,
  body: string = '',
  opts: { timestamp?: string } = {}
): HubHeaders {
  const ts = opts.timestamp ?? nextTimestamp()
  const { path, rawQuery } = splitHubUrl(url)
  const bodyHash = crypto.createHash('sha256').update(body).digest('hex')
  const sig = crypto
    .createHmac('sha256', secret)
    .update(`${ts}\n${method.toUpperCase()}\n${path}\n${rawQuery}\n${bodyHash}`)
    .digest('hex')
  return {
    'X-Veridian-Timestamp': ts,
    'X-Veridian-Sig-Version': '2',
    'X-Veridian-Hub-Signature': sig,
  }
}

/** v1, RÉSERVÉE aux tests de rétrocompatibilité volontaires. */
export function signHubV1(secret: string, body: string = '', opts: { timestamp?: string } = {}): HubHeaders {
  const ts = opts.timestamp ?? Date.now().toString()
  return {
    'X-Veridian-Timestamp': ts,
    'X-Veridian-Hub-Signature': crypto.createHmac('sha256', secret).update(`${ts}.${body}`).digest('hex'),
  }
}

export interface HubFetchOptions {
  /** Corps JSON (sérialisé) ou chaîne brute. */
  body?: object | string | null
  headers?: Record<string, string>
  /** Surcharges de test : mauvais secret, horodatage périmé. */
  secret?: string
  timestamp?: string
  /** Rend la v1 au lieu de la v2 (tests `[v1-volontaire]` uniquement). */
  v1?: boolean
}

// === Jeton du compte de service du Hub (13/12/2026, fiche 108) ===
// L'e2e prod et le monitoring synthétique n'ont plus le secret HMAC : ils s'authentifient comme le compte de
// service plateforme « e2e prod de Mail » (client_credentials → jeton mcps_ → échange RFC 8693 audience=notifuse
// → JWT d'app de 15 min, en Bearer). AdminOrHMAC l'admet sur les routes d'administration ; le Mux le refuse (403)
// sur les routes de données. Mode actif dès que NOTIFUSE_E2E_CLIENT_ID et NOTIFUSE_E2E_CLIENT_SECRET sont posés.
const JETON_TOKEN_URL = 'https://app.veridian.site/api/oauth/token'
// Cloudflare refuse les clients sans nom (403 1010) : un User-Agent nommé, toujours.
export const JETON_USER_AGENT = 'veridian-e2e-prod-mail/1.0'
const JETON_MARGE_MS = 120_000
let jetonCache: { jwt: string; expire: number } | null = null

/** Vrai si l'e2e doit parler en jeton de service plutôt qu'en signature HMAC. */
export function modeJeton(env: NodeJS.ProcessEnv = process.env): boolean {
  return Boolean(env.NOTIFUSE_E2E_CLIENT_ID && env.NOTIFUSE_E2E_CLIENT_SECRET)
}

/** Oublie le jeton en cache (tests). */
export function oublierJeton(): void {
  jetonCache = null
}

// Le Hub de staging peut dormir (Sablier) : le premier appel prend une redirection ou une page d'attente. On réessaie
// ce qui n'est pas un refus du Hub (réseau, 3xx, 5xx, réponse qui n'est pas du JSON) ; un 4xx casse tout de suite.
// 15/12 : 4 essais (~19 s) ne couvraient pas un réveil mesuré à ~45 s (run 49495611310 rouge). 16 essais, pauses
// 3, 6, 9 puis 10 s : ~140 s de réveil au plus. Même règle que scripts/e2e/jeton_service.py.
export const JETON_ESSAIS = 16
const jetonPause = (essai: number) => Math.min(3000 * essai, 10_000)
async function demanderJeton(
  url: string,
  form: Record<string, string>,
  fetchImpl: typeof fetch,
  attendre: (ms: number) => Promise<void> = (ms) => new Promise((r) => setTimeout(r, ms))
): Promise<any> {
  let derniere = ''
  for (let essai = 1; essai <= JETON_ESSAIS; essai++) {
    try {
      const r = await fetchImpl(url, {
        method: 'POST',
        headers: { 'Content-Type': 'application/x-www-form-urlencoded', 'User-Agent': JETON_USER_AGENT },
        body: new URLSearchParams(form).toString(),
        redirect: 'manual',
      })
      const texte = await r.text()
      if (r.status >= 400 && r.status < 500) {
        throw Object.assign(new Error(`jeton de service : ${form.grant_type} refusé par le Hub (HTTP ${r.status}) ${texte.slice(0, 160)}`), { definitif: true })
      }
      if (r.ok) {
        const j = JSON.parse(texte)
        if (j.access_token) return j
        derniere = 'réponse sans access_token'
      } else {
        derniere = `HTTP ${r.status}`
      }
    } catch (e: any) {
      if (e?.definitif) throw e
      derniere = e?.message ?? String(e)
    }
    if (essai < JETON_ESSAIS) await attendre(jetonPause(essai))
  }
  throw new Error(`jeton de service : ${form.grant_type} non abouti après ${JETON_ESSAIS} essais (${derniere})`)
}

/** JWT d'app du compte de service, en cache jusqu'à 2 min de son expiration (un run dépasse parfois 15 min). */
export async function jetonService(
  env: NodeJS.ProcessEnv = process.env,
  fetchImpl: typeof fetch = fetch,
  now: () => number = Date.now,
  attendre?: (ms: number) => Promise<void>
): Promise<string> {
  if (jetonCache && jetonCache.expire - now() > JETON_MARGE_MS) return jetonCache.jwt
  const url = env.HUB_OAUTH_TOKEN_URL || JETON_TOKEN_URL
  const cc = await demanderJeton(
    url,
    { grant_type: 'client_credentials', client_id: env.NOTIFUSE_E2E_CLIENT_ID!, client_secret: env.NOTIFUSE_E2E_CLIENT_SECRET! },
    fetchImpl,
    attendre
  )
  const app = await demanderJeton(
    url,
    {
      grant_type: 'urn:ietf:params:oauth:grant-type:token-exchange',
      subject_token: cc.access_token,
      subject_token_type: 'urn:ietf:params:oauth:token-type:access_token',
      audience: env.HUB_JETON_AUDIENCE || 'notifuse',
    },
    fetchImpl,
    attendre
  )
  jetonCache = { jwt: app.access_token, expire: now() + (Number(app.expires_in) || 900) * 1000 }
  return jetonCache.jwt
}

/** En-têtes d'authentification d'un appel du Hub : Bearer du compte de service en mode jeton, signature v2 sinon. */
export async function hubAuthHeaders(hubSecret: string, method: string, url: string, body: string = ''): Promise<HubHeaders> {
  if (modeJeton()) return { Authorization: `Bearer ${await jetonService()}`, 'User-Agent': JETON_USER_AGENT }
  return signHubV2(hubSecret, method, url, body)
}

/** Appel du Hub (`url` complète). Mode jeton : Bearer du compte de service. Sinon signature v2, signée à neuf à
 *  chaque appel. Les surcharges adverses (`secret`, `timestamp`, `v1`) signent toujours en HMAC, jeton ou pas :
 *  elles prouvent qu'une signature fausse est refusée. */
export async function hubFetch(
  baseUrl: string,
  hubSecret: string,
  path: string,
  method: string,
  opts: HubFetchOptions = {}
): Promise<Response> {
  const raw = opts.body == null ? '' : typeof opts.body === 'string' ? opts.body : JSON.stringify(opts.body)
  const url = `${baseUrl}${path}`
  const adverse = opts.secret !== undefined || opts.timestamp !== undefined || opts.v1 === true
  let auth: HubHeaders
  if (!adverse) {
    auth = await hubAuthHeaders(hubSecret, method, url, raw)
  } else {
    const secret = opts.secret ?? hubSecret ?? ''
    auth = opts.v1
      ? signHubV1(secret, raw, { timestamp: opts.timestamp })
      : signHubV2(secret, method, url, raw, { timestamp: opts.timestamp })
  }
  return fetch(url, {
    method,
    headers: { 'Content-Type': 'application/json', ...auth, ...(opts.headers ?? {}) },
    body: raw || undefined,
  })
}

/** Client lié à (baseUrl, secret) : `hmacFetch(path, method, body?, extraHeaders?)`. Secret vide en mode jeton. */
export function hubClient(baseUrl: string, hubSecret: string) {
  return {
    hmacFetch: (path: string, method: string, body: object | string | null = null, headers: Record<string, string> = {}) =>
      hubFetch(baseUrl, hubSecret, path, method, { body, headers }),
    hubFetch: (path: string, method: string, opts: HubFetchOptions = {}) => hubFetch(baseUrl, hubSecret, path, method, opts),
  }
}

/** Vérifie la signature d'un webhook SORTANT de Notifuse (`X-Veridian-Notifuse-Signature` = HMAC(secret, `${ts}.${corps}`)) :
 *  protocole distinct de la signature Hub, gardé ici pour que createHmac ne vive qu'en un endroit. */
export function verifyNotifuseWebhookSignature(secret: string, ts: string, rawBody: string, received: string): boolean {
  return crypto.createHmac('sha256', secret).update(`${ts}.${rawBody}`).digest('hex') === received
}
