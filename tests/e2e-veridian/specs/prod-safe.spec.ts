// Tests prod-safe : aucun side-effect, aucun tenant créé/modifié/supprimé.
// Tournés contre l'instance prod après deploy via `gh workflow run` avec
// deploy_prod=true. Le job `e2e-prod` filtre via --grep "@prod-safe".
//
// Règle d'or : un test est @prod-safe SEULEMENT si :
//   - il ne crée jamais de workspace/tenant/user (ni en succès ni en échec)
//   - il ne modifie aucune donnée existante
//   - il ne consomme pas de ressources mesurables (pas de boucle 500 envois)
//   - il vérifie un comportement de sécurité (HMAC reject, auth reject, etc.)
//   - il peut tourner 100x sans laisser de trace en DB ou logs anormaux
//
// Si tu hésites sur un test : il n'est PAS @prod-safe.

import { test, expect } from '@playwright/test';
import * as crypto from 'crypto';
import { hubClient, signHubV2, modeJeton, jetonService, JETON_USER_AGENT } from '../hub-signature';

const NOTIFUSE_URL = process.env.NOTIFUSE_URL!;
// Prod (13/12/2026) : plus de secret HMAC, le jeton du compte de service du Hub (modeJeton, hub-signature.ts).
const HUB_API_SECRET = process.env.HUB_API_SECRET ?? '';

if (!NOTIFUSE_URL || (!HUB_API_SECRET && !modeJeton())) {
  throw new Error('NOTIFUSE_URL et HUB_API_SECRET (ou NOTIFUSE_E2E_CLIENT_ID/_SECRET, jeton de service) requis');
}

const hub = hubClient(NOTIFUSE_URL, HUB_API_SECRET);
const hmacFetch = (path: string, method: string, body: object | null = null, overrides: Partial<{ timestamp: string; secret: string }> = {}) =>
  hub.hubFetch(path, method, { body, ...overrides });

test.describe('Prod-safe smoke — HTTP listener + base routes mountées', () => {
  test('@prod-safe HTTP serveur répond (setup.status existe)', async () => {
    const r = await fetch(`${NOTIFUSE_URL}/api/setup.status`);
    // Doit retourner 200 (setup ok) ou 4xx mais JAMAIS 5xx ni timeout
    expect(r.status).toBeLessThan(500);
  });

  test('@prod-safe route /api/transactional.send mountée (réponse non-404)', async () => {
    // Sans Authorization → 401 attendu. Le but : vérifier que la route existe.
    // Si on reçoit 404 littéral, c'est que le mux upstream n'est pas prêt.
    const r = await fetch(`${NOTIFUSE_URL}/api/transactional.send`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: '{}',
    });
    expect(r.status).not.toBe(404);
    // 401 (auth manquante) ou 400 (body invalide) acceptables
    expect([400, 401]).toContain(r.status);
  });

  test('@prod-safe route /api/tenants/provision mountée (réponse non-404)', async () => {
    // Sans HMAC headers → 401. Vérifie que la route Veridian est mountée.
    const r = await fetch(`${NOTIFUSE_URL}/api/tenants/provision`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: '{}',
    });
    expect(r.status).not.toBe(404);
    expect(r.status).toBe(401);
  });
});

test.describe('Prod-safe HMAC sécurité — toutes adversaires (read-only, no tenant created)', () => {
  test('@prod-safe replay 6 min apres → 401 timestamp drift', async () => {
    const body = JSON.stringify({
      tenant_id: 'prodsafereplay',
      owner_email: 'r@prodsafe.test',
      plan: 'free',
    });
    const oldTs = (Date.now() - 6 * 60 * 1000).toString();

    const res = await fetch(`${NOTIFUSE_URL}/api/tenants/provision`, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        ...signHubV2(HUB_API_SECRET, 'POST', `${NOTIFUSE_URL}/api/tenants/provision`, body, { timestamp: oldTs }),
      },
      body,
    });
    expect(res.status).toBe(401);
    const data = await res.json();
    expect(data.error).toMatch(/drift|timestamp/i);
  });

  test('@prod-safe tampering body 1 byte → 401 invalid signature', async () => {
    const body = JSON.stringify({
      tenant_id: 'prodsafetamper',
      owner_email: 't@prodsafe.test',
      plan: 'free',
    });
    const tamperedBody = body.replace('"plan":"free"', '"plan":"enterprise"');

    const res = await fetch(`${NOTIFUSE_URL}/api/tenants/provision`, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        ...signHubV2(HUB_API_SECRET, 'POST', `${NOTIFUSE_URL}/api/tenants/provision`, body),
      },
      body: tamperedBody,
    });
    expect(res.status).toBe(401);
  });

  test('@prod-safe mauvais secret HMAC → 401', async () => {
    const res = await hmacFetch(
      '/api/tenants/provision',
      'POST',
      { tenant_id: 'prodsafewrongsec', owner_email: 'w@prodsafe.test', plan: 'free' },
      { secret: 'wrong-secret-not-the-real-one' },
    );
    expect(res.status).toBe(401);
  });

  test('@prod-safe signature manquante → 401', async () => {
    const res = await fetch(`${NOTIFUSE_URL}/api/tenants/provision`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ tenant_id: 'prodsafenoSig', owner_email: 'n@prodsafe.test' }),
    });
    expect(res.status).toBe(401);
  });

  test('@prod-safe timestamp non-numerique → 401', async () => {
    const res = await hmacFetch(
      '/api/tenants/provision',
      'POST',
      { tenant_id: 'prodsafebadts', owner_email: 'b@prodsafe.test' },
      { timestamp: 'not-a-number' },
    );
    expect(res.status).toBe(401);
  });

  test('@prod-safe timestamp négatif → 401', async () => {
    const res = await hmacFetch(
      '/api/tenants/provision',
      'POST',
      { tenant_id: 'prodsafenegts', owner_email: 'n@prodsafe.test' },
      { timestamp: '-1000' },
    );
    expect(res.status).toBe(401);
  });

  test('@prod-safe generateMagicLink avec API key fake → 401', async () => {
    // Read-only : aucune ressource créée, juste verif que l'auth refuse.
    const r = await fetch(`${NOTIFUSE_URL}/api/workspaces.generateMagicLink`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Authorization: 'Bearer fake-api-key' },
      body: JSON.stringify({ user_email: 'whatever@prodsafe.test' }),
    });
    expect(r.status).toBe(401);
  });
});

test.describe('Prod-safe route status mountée', () => {
  test('@prod-safe route /api/tenants/{id}/status mountée (HMAC reject sans signature)', async () => {
    // Read-only : GET sans header HMAC. Vérifie juste que la route est mountée
    // dans le mux (sinon 404 littéral). Le middleware HMAC reject avec 401.
    //
    // On utilise ce pattern (vs un GET avec HMAC valide attendant 404) pour
    // que le test soit robuste à un mismatch secret (CI prod utilise le secret
    // prod, mais si quelqu'un run en local avec le secret staging par mégarde,
    // le test qui expect 404 avec HMAC valide fail en 401).
    const r = await fetch(`${NOTIFUSE_URL}/api/tenants/prodsafedoesnotexist123/status`);
    expect(r.status).not.toBe(404);
    expect(r.status).toBe(401);
  });
});

// Compte de service du Hub (13/12/2026, fiche 108) : l'e2e prod n'a plus le secret HMAC. Ces trois cas prouvent le
// chemin qui le remplace, et sa borne : admis sur l'administration, refusé sur les données, refusé s'il est altéré.
// Les tests HMAC adverses ci-dessus signent alors avec un secret vide : ils prouvent qu'une signature qui n'est pas
// celle du Hub est refusée (le rejeu et l'altération avec le VRAI secret restent prouvés par les tests Go du middleware).
test.describe('Prod-safe compte de service du Hub (jeton, lecture seule)', () => {
  test.skip(!modeJeton(), 'mode jeton absent (NOTIFUSE_E2E_CLIENT_ID/_SECRET non posés)');

  const appel = (path: string, jwt: string) =>
    fetch(`${NOTIFUSE_URL}${path}`, { headers: { Authorization: `Bearer ${jwt}`, 'User-Agent': JETON_USER_AGENT } });

  test('@prod-safe jeton de service : route d\'administration admise (200)', async () => {
    const r = await appel('/api/veridian/admin/tenants?prefix=zzzz', await jetonService());
    expect(r.status, await r.text()).toBe(200);
  });

  test('@prod-safe jeton de service : route de données refusée (403)', async () => {
    const r = await appel('/api/contacts.list?workspace_id=canaryfree', await jetonService());
    expect(r.status).toBe(403);
  });

  test('@prod-safe jeton de service altéré → 401', async () => {
    const jwt = await jetonService();
    // Altérer le PREMIER caractère de la signature : le dernier ne porte que 2 bits utiles sur 6 (86 caractères pour 64 octets),
    // le changer de A en B laissait les octets décodés intacts et le jeton valide (200, une fois sur quatre, 14/12).
    const i = jwt.lastIndexOf('.') + 1;
    const altere = jwt.slice(0, i) + (jwt[i] === 'A' ? 'B' : 'A') + jwt.slice(i + 1);
    const r = await appel('/api/veridian/admin/tenants?prefix=zzzz', altere);
    expect(r.status).toBe(401);
  });

  test('@prod-safe jeton de service refusé sur issue-magic-link (401, signature du Hub seule)', async () => {
    const r = await fetch(`${NOTIFUSE_URL}/api/sso/issue-magic-link`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${await jetonService()}`, 'User-Agent': JETON_USER_AGENT },
      body: JSON.stringify({ email: 'jamais@prodsafe.test' }),
    });
    expect(r.status).toBe(401);
  });
});
